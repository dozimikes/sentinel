/*!
SENTINEL Edge Ingest Service — main entry point.

Fixes applied vs previous version
──────────────────────────────────
  1. Dead `let m = …` bindings removed from the processor and forwarder
     spawn blocks; metrics arcs are now passed directly into the tasks
     that use them.
  2. Legacy ingest tasks now receive the root CancellationToken so they
     can be stopped cleanly on shutdown.
  3. FrameProcessor::run is no longer cancelled mid-frame by an external
     select!.  Instead the processor receives the token and checks it
     between frames, ensuring each frame is either fully committed or
     fully skipped — the hash chain is never left in a partial state.
*/

mod chain;
mod config;
mod forwarder;
mod health;
mod identity;
mod ingest;
mod metrics;
mod queue;
mod rtsp_transport;

use std::sync::Arc;
use std::time::Duration;

use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;
use tracing::{error, info, warn};
use tracing_subscriber::{fmt, EnvFilter};

#[tokio::main]
async fn main() -> anyhow::Result<()> {
    // ── Structured JSON logging (Loki-compatible) ──────────────────────────
    fmt()
        .json()
        .with_env_filter(
            EnvFilter::try_from_env("RUST_LOG")
                .unwrap_or_else(|_| EnvFilter::new("info,sentinel_edge_ingest=debug")),
        )
        .with_target(true)
        .with_thread_ids(true)
        .init();

    info!("SENTINEL Edge Ingest Service starting");

    // ── Config ─────────────────────────────────────────────────────────────
    let cfg = config::Config::from_env()?;
    info!(
        device_id  = %cfg.device_id,
        upstream   = %cfg.upstream_url,
        queue_path = %cfg.queue_db_path,
        "Configuration loaded"
    );

    // ── Metrics ────────────────────────────────────────────────────────────
    let metrics = metrics::Metrics::new();

    // ── Root CancellationToken ─────────────────────────────────────────────
    let root_token = CancellationToken::new();

    // ── Device identity ────────────────────────────────────────────────────
    let identity = Arc::new(identity::DeviceIdentity::load(&cfg.key_path, &cfg.device_id)?);
    info!(key_id = %identity.key_id_hex(), "Device identity loaded");

    // ── SQLite store-and-forward queue ─────────────────────────────────────
    let queue = Arc::new(queue::SqliteQueue::open(&cfg.queue_db_path)?);
    info!("Store-and-forward queue initialised");

    // ── Hash-chain state ───────────────────────────────────────────────────
    let chain = Arc::new(tokio::sync::Mutex::new(
        chain::HashChain::restore_or_new(&cfg.device_id, &queue).await?,
    ));
    {
        let c = chain.lock().await;
        info!(last_seq = c.last_seq(), "Hash-chain state loaded");
        metrics.chain_seq.with_label_values(&[&cfg.device_id]).set(c.last_seq() as i64);
    }

    // ── Frame channel ──────────────────────────────────────────────────────
    let (frame_tx, frame_rx) = async_channel::bounded::<ingest::SensorFrame>(cfg.channel_depth);

    let mut handles: Vec<JoinHandle<()>> = Vec::new();

    // ── RTSP pull transport tasks ──────────────────────────────────────────
    let rtsp_sources = rtsp_transport::parse_rtsp_sources(&cfg.ingest_sources);
    if !rtsp_sources.is_empty() {
        info!(count = rtsp_sources.len(), "Spawning RTSP transport tasks");
        let rtsp_handles = rtsp_transport::spawn_rtsp_tasks(
            &cfg,
            rtsp_sources,
            frame_tx.clone(),
            Arc::clone(&metrics),
            root_token.clone(),
        )
        .await;
        handles.extend(rtsp_handles);
    }

    // ── Legacy ingest tasks (stdin, UDP, file replay) ──────────────────────
    // Fix: pass the CancellationToken so these tasks can be stopped cleanly.
    let legacy_handles = ingest::spawn_ingest_tasks(&cfg, frame_tx.clone(), root_token.clone()).await?;
    info!(task_count = legacy_handles.len(), "Legacy ingest tasks spawned");
    handles.extend(legacy_handles);

    // ── Frame processor ────────────────────────────────────────────────────
    // Fix: processor receives the token and checks it BETWEEN frames so that
    // each frame is atomically committed or skipped — no mid-frame cancellation.
    {
        let device_id = cfg.device_id.clone();
        let processor = ingest::FrameProcessor::new(
            cfg.device_id.clone(),
            Arc::clone(&identity),
            Arc::clone(&chain),
            Arc::clone(&queue),
            Arc::clone(&metrics),      // metrics passed in; no dead binding
        );
        let token = root_token.clone();
        let h = tokio::spawn(async move {
            // processor.run_cancellable checks the token between frames.
            processor.run_cancellable(frame_rx, token).await;
            info!(%device_id, "Frame processor stopped");
        });
        handles.push(h);
    }

    // ── Forwarder ──────────────────────────────────────────────────────────
    {
        let fwd_cfg   = cfg.clone();
        let fwd_queue = Arc::clone(&queue);
        let fwd_metrics = Arc::clone(&metrics);  // passed in; no dead binding
        let device_id = cfg.device_id.clone();
        let token     = root_token.clone();
        let h = tokio::spawn(async move {
            forwarder::Forwarder::new(fwd_cfg, fwd_queue, fwd_metrics)
                .run_with_token(token)
                .await;
            info!(%device_id, "Forwarder stopped");
        });
        handles.push(h);
    }

    // ── Metrics updater ────────────────────────────────────────────────────
    {
        let q      = Arc::clone(&queue);
        let ch     = Arc::clone(&chain);
        let m      = Arc::clone(&metrics);
        let dev_id = cfg.device_id.clone();
        let token  = root_token.clone();
        let h = tokio::spawn(async move {
            let mut interval = tokio::time::interval(Duration::from_secs(5));
            loop {
                tokio::select! {
                    _ = token.cancelled() => break,
                    _ = interval.tick() => {
                        let depth = q.pending_count(&dev_id).unwrap_or(0);
                        let seq   = ch.lock().await.last_seq();
                        m.update_queue_state(&dev_id, depth, seq);
                    }
                }
            }
            info!("Metrics updater stopped");
        });
        handles.push(h);
    }

    // ── HTTP health + metrics server ───────────────────────────────────────
    {
        let m     = Arc::clone(&metrics);
        let port  = cfg.health_port;
        let q     = Arc::clone(&queue);
        let token = root_token.clone();
        let h = tokio::spawn(async move {
            if let Err(e) = health::serve(port, m, q, token).await {
                error!(err = %e, "Health server failed");
            }
        });
        handles.push(h);
    }

    info!(
        task_count = handles.len(),
        "All tasks running — edge ingest service is operational"
    );

    // ── Wait for SIGINT or SIGTERM ─────────────────────────────────────────
    tokio::select! {
        _ = tokio::signal::ctrl_c() => {
            info!("SIGINT received — initiating graceful shutdown");
        }
        _ = async {
            #[cfg(unix)]
            {
                use tokio::signal::unix::{signal, SignalKind};
                if let Ok(mut sigterm) = signal(SignalKind::terminate()) {
                    sigterm.recv().await;
                } else {
                    std::future::pending::<()>().await;
                }
            }
            #[cfg(not(unix))]
            {
                std::future::pending::<()>().await
            }
        } => {
            info!("SIGTERM received — initiating graceful shutdown");
        }
    }

    // ── Cancel all tasks ───────────────────────────────────────────────────
    info!("Cancelling all tasks");
    root_token.cancel();

    // ── Wait for all tasks with a hard 30-second timeout ──────────────────
    tokio::select! {
        _ = futures_util::future::join_all(handles) => {
            info!("All tasks exited cleanly");
        }
        _ = tokio::time::sleep(Duration::from_secs(30)) => {
            warn!("Shutdown timeout elapsed — forcing exit");
        }
    }

    info!("SENTINEL Edge Ingest Service stopped");
    Ok(())
}

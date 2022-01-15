/*!
Sensor frame ingestion — normalisation, hashing, signing, and enqueueing.

Fixes applied vs previous version
──────────────────────────────────
  1. `spawn_ingest_tasks` now accepts a `CancellationToken` and passes it
     to every transport so stdin/UDP/file transports stop cleanly on shutdown.
  2. `FrameProcessor::run_cancellable` checks the token BETWEEN frames so the
     hash chain is never left in a partial state by mid-frame cancellation.
  3. `FrameProcessor::new` accepts `Arc<Metrics>` so `frames_processed` and
     `process_errors` are incremented on every frame outcome.
  4. `metrics::frame_span` is called for each frame for structured tracing.
*/

use crate::chain::HashChain;
use crate::config::Config;
use crate::identity::DeviceIdentity;
use crate::metrics;
use crate::metrics::Metrics;
use crate::queue::SqliteQueue;
use async_channel::Sender;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::sync::Arc;
use tokio::io::{AsyncBufReadExt, BufReader};
use tokio::net::UdpSocket;
use tokio::sync::Mutex;
use tokio_util::sync::CancellationToken;
use tracing::{debug, error, info, warn};

/// A normalised sensor observation ready for processing.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SensorFrame {
    pub sensor_id:    String,
    pub modality:     String,
    pub captured_ns:  i64,
    pub payload:      Vec<u8>,
    pub payload_type: String,
    pub zone:         Option<String>,
}

// ─── Transport spawning ───────────────────────────────────────────────────────

/// Spawn all configured ingest tasks and return their join handles.
/// Each transport receives the `CancellationToken` so it stops cleanly on shutdown.
pub async fn spawn_ingest_tasks(
    cfg:   &Config,
    tx:    Sender<SensorFrame>,
    token: CancellationToken,
) -> anyhow::Result<Vec<tokio::task::JoinHandle<()>>> {
    let mut handles = Vec::new();

    for source in &cfg.ingest_sources {
        let parts: Vec<&str> = source.splitn(2, ':').collect();
        let kind = parts[0];
        let addr = if parts.len() > 1 { parts[1] } else { "" };

        match kind {
            "stdin" => {
                let tx2  = tx.clone();
                let tok  = token.clone();
                let h = tokio::spawn(async move { ingest_stdin(tx2, tok).await });
                handles.push(h);
                info!("Ingest: stdin transport started");
            }
            "udp" => {
                let bind_addr = if addr.is_empty() { "0.0.0.0:5005".to_string() } else { addr.to_string() };
                let tx2  = tx.clone();
                let tok  = token.clone();
                let h = tokio::spawn(async move { ingest_udp(bind_addr, tx2, tok).await });
                handles.push(h);
                info!(addr = %addr, "Ingest: UDP transport started");
            }
            "file" => {
                let path = addr.to_string();
                let tx2  = tx.clone();
                let tok  = token.clone();
                let h = tokio::spawn(async move { ingest_file(path, tx2, tok).await });
                handles.push(h);
                info!(path = %addr, "Ingest: file replay transport started");
            }
            // rtsp: handled exclusively by rtsp_transport module — skip here.
            "rtsp" => {}
            other => {
                warn!(kind = other, "Unknown ingest source type — skipping");
            }
        }
    }

    if handles.is_empty() {
        let tx2 = tx.clone();
        let tok = token.clone();
        let h = tokio::spawn(async move { ingest_stdin(tx2, tok).await });
        handles.push(h);
        info!("No sources configured — falling back to stdin ingest");
    }

    Ok(handles)
}

// ─── Transport implementations ────────────────────────────────────────────────

async fn ingest_stdin(tx: Sender<SensorFrame>, token: CancellationToken) {
    let stdin  = tokio::io::stdin();
    let reader = BufReader::new(stdin);
    let mut lines = reader.lines();
    loop {
        let next = tokio::select! {
            _ = token.cancelled() => { info!("stdin ingest: stopped"); return; }
            r = lines.next_line() => r,
        };
        match next {
            Ok(Some(line)) if !line.trim().is_empty() => {
                match serde_json::from_str::<SensorFrame>(&line) {
                    Ok(frame) => { let _ = tx.send(frame).await; }
                    Err(e)    => warn!(err = %e, "stdin: invalid JSON frame — skipping"),
                }
            }
            Ok(None) => { info!("stdin: EOF"); return; }
            Ok(Some(_)) => {}
            Err(e) => { error!(err = %e, "stdin read error"); return; }
        }
    }
}

async fn ingest_udp(bind_addr: String, tx: Sender<SensorFrame>, token: CancellationToken) {
    let socket = match UdpSocket::bind(&bind_addr).await {
        Ok(s)  => s,
        Err(e) => { error!(err = %e, addr = %bind_addr, "UDP bind failed"); return; }
    };
    info!(addr = %bind_addr, "UDP ingest listening");
    let mut buf = vec![0u8; 65_507];
    loop {
        let result = tokio::select! {
            _ = token.cancelled() => { info!("UDP ingest: stopped"); return; }
            r = socket.recv_from(&mut buf) => r,
        };
        match result {
            Ok((n, peer)) => {
                match serde_json::from_slice::<SensorFrame>(&buf[..n]) {
                    Ok(frame) => {
                        debug!(peer = %peer, "UDP frame received");
                        let _ = tx.send(frame).await;
                    }
                    Err(_) => {
                        let frame = SensorFrame {
                            sensor_id:    peer.to_string(),
                            modality:     "raw_binary".into(),
                            captured_ns:  chrono::Utc::now().timestamp_nanos_opt().unwrap_or(0),
                            payload:      buf[..n].to_vec(),
                            payload_type: "raw".into(),
                            zone:         None,
                        };
                        let _ = tx.send(frame).await;
                    }
                }
            }
            Err(e) => { error!(err = %e, "UDP recv error"); return; }
        }
    }
}

async fn ingest_file(path: String, tx: Sender<SensorFrame>, token: CancellationToken) {
    let file = match tokio::fs::File::open(&path).await {
        Ok(f)  => f,
        Err(e) => { error!(err = %e, path = %path, "Cannot open replay file"); return; }
    };
    let reader = BufReader::new(file);
    let mut lines = reader.lines();
    let mut count = 0usize;
    loop {
        let next = tokio::select! {
            _ = token.cancelled() => { info!(path = %path, frames = count, "File replay stopped"); return; }
            r = lines.next_line() => r,
        };
        match next {
            Ok(Some(line)) if !line.trim().is_empty() => {
                match serde_json::from_str::<SensorFrame>(&line) {
                    Ok(frame) => { let _ = tx.send(frame).await; count += 1; }
                    Err(e)    => warn!(err = %e, "file: invalid JSON frame"),
                }
            }
            Ok(None) => { info!(path = %path, frames = count, "File replay complete"); return; }
            Ok(Some(_)) => {}
            Err(e) => { error!(err = %e, "File read error"); return; }
        }
    }
}

// ─── Frame Processor ──────────────────────────────────────────────────────────

pub struct FrameProcessor {
    device_id: String,
    identity:  Arc<DeviceIdentity>,
    chain:     Arc<Mutex<HashChain>>,
    queue:     Arc<SqliteQueue>,
    metrics:   Arc<Metrics>,
}

impl FrameProcessor {
    pub fn new(
        device_id: String,
        identity:  Arc<DeviceIdentity>,
        chain:     Arc<Mutex<HashChain>>,
        queue:     Arc<SqliteQueue>,
        metrics:   Arc<Metrics>,
    ) -> Self {
        FrameProcessor { device_id, identity, chain, queue, metrics }
    }

    /// Run until the channel closes or the token is cancelled.
    /// The token is checked BETWEEN frames — each frame is atomically
    /// committed or not started, preventing a partial hash-chain state.
    pub async fn run_cancellable(
        self,
        rx:    async_channel::Receiver<SensorFrame>,
        token: CancellationToken,
    ) {
        let mut seq: u64 = 0;
        loop {
            // Check cancellation before blocking on the next frame.
            if token.is_cancelled() {
                info!("FrameProcessor: token cancelled between frames — exiting cleanly");
                return;
            }

            let frame = tokio::select! {
                _ = token.cancelled() => {
                    info!("FrameProcessor: token cancelled while waiting — exiting cleanly");
                    return;
                }
                r = rx.recv() => match r {
                    Ok(f)  => f,
                    Err(_) => { info!("FrameProcessor: channel closed — exiting"); return; }
                }
            };

            seq += 1;
            // Enter the tracing span for this frame.
            let _span  = metrics::frame_span(&frame.sensor_id, seq);
            let _guard = _span.enter();

            match self.process_one(&frame).await {
                Ok(()) => {
                    self.metrics
                        .frames_processed
                        .with_label_values(&[&frame.sensor_id])
                        .inc();
                }
                Err(e) => {
                    error!(err = %e, sensor_id = %frame.sensor_id, "Frame processing error");
                    self.metrics
                        .process_errors
                        .with_label_values(&[&frame.sensor_id])
                        .inc();
                }
            }
        }
    }

    async fn process_one(&self, frame: &SensorFrame) -> anyhow::Result<()> {
        let payload_hash: [u8; 32] = Sha256::digest(&frame.payload).into();

        let link = {
            let mut chain = self.chain.lock().await;
            chain.advance(frame.captured_ns, payload_hash)
        };

        let mut sign_input = Vec::with_capacity(64);
        sign_input.extend_from_slice(&link.hash);
        sign_input.extend_from_slice(&payload_hash);
        let sign_hash: [u8; 32] = Sha256::digest(&sign_input).into();
        let signature = self.identity.sign_evidence(&sign_hash, frame.captured_ns);

        self.queue.enqueue(
            &self.device_id,
            link.seq,
            frame.captured_ns,
            &link.prev_hash,
            &link.hash,
            &payload_hash,
            &signature,
            &frame.payload_type,
            &frame.payload,
        )?;

        {
            let chain = self.chain.lock().await;
            self.queue.save_chain_state(
                &self.device_id,
                chain.last_seq(),
                chain.last_hash(),
                chain.entry_count(),
            )?;
        }

        self.metrics
            .queue_enqueued
            .with_label_values(&[&self.device_id])
            .inc();

        debug!(
            seq  = link.seq,
            hash = %hex::encode(&link.hash[..8]),
            "Frame processed and queued"
        );
        Ok(())
    }
}

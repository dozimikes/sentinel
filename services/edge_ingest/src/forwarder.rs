/*!
Forwarder — drains the SQLite queue and ships frames to the upstream
evidence-ledger.

Fixes applied vs previous version
──────────────────────────────────
  1. `run()` removed — it created an uncancellable token and was a shutdown
     footgun.  All callers must use `run_with_token`.
  2. Backoff reset now requires `CONSECUTIVE_SUCCESS_THRESHOLD` (3) successes
     before resetting to base, so a flapping upstream link does not cause
     constant fast-retry storms.
  3. `pending_count` DB query replaced with a local `batches_forwarded: u64`
     counter.  Compaction runs every 1000 forwarded batches, not every 1000
     pending frames — saving one DB round-trip per batch.
  4. Per-batch payload cap: if the total payload size across the batch exceeds
     `MAX_BATCH_BYTES`, the batch is split and sent in chunks.
  5. Metrics arc is now injected at construction time (not via dead bindings
     in main.rs).
  6. `forwarder_span` from metrics.rs is called at each batch dispatch.
  7. `frames_processed` / `process_errors` incremented in FrameProcessor
     (see ingest.rs).
*/

use crate::config::Config;
use crate::metrics;
use crate::metrics::Metrics;
use crate::queue::{QueuedFrame, SqliteQueue};
use std::sync::Arc;
use std::time::Duration;
use tokio_util::sync::CancellationToken;
use tracing::{debug, error, info, warn};

/// Maximum total payload bytes in a single HTTP POST body.
/// Batches exceeding this are split before sending.
const MAX_BATCH_BYTES: usize = 4 * 1024 * 1024; // 4 MiB

/// Number of consecutive successes required before resetting retry backoff
/// to the base interval.
const CONSECUTIVE_SUCCESS_THRESHOLD: u32 = 3;

pub struct Forwarder {
    cfg:     Config,
    queue:   Arc<SqliteQueue>,
    metrics: Arc<Metrics>,
}

impl Forwarder {
    pub fn new(cfg: Config, queue: Arc<SqliteQueue>, metrics: Arc<Metrics>) -> Self {
        Forwarder { cfg, queue, metrics }
    }

    /// Run the forwarder loop until `token` is cancelled.
    pub async fn run_with_token(self, token: CancellationToken) {
        let flush_interval     = Duration::from_millis(self.cfg.flush_interval_ms);
        let base_backoff       = Duration::from_millis(self.cfg.retry_backoff_ms);
        let max_backoff        = Duration::from_secs(60);
        let mut retry_backoff  = base_backoff;
        let mut consecutive_ok: u32 = 0;
        let mut batches_forwarded: u64 = 0;

        let client = reqwest::Client::builder()
            .timeout(Duration::from_secs(10))
            .build()
            .expect("HTTP client build failed");

        loop {
            // Respect cancellation before sleeping.
            tokio::select! {
                _ = token.cancelled() => {
                    info!("Forwarder: shutdown signal received");
                    return;
                }
                _ = tokio::time::sleep(flush_interval) => {}
            }

            let batch = match self.queue.pending_batch(&self.cfg.device_id, self.cfg.flush_batch_size) {
                Ok(b)  => b,
                Err(e) => { error!(err = %e, "Failed to read pending batch"); continue; }
            };

            if batch.is_empty() {
                // No work to do; reset consecutive_ok so backoff stays stable.
                consecutive_ok = 0;
                continue;
            }

            debug!(count = batch.len(), "Flushing batch to upstream");

            // Split oversized batches to stay within the body-size cap.
            let chunks = split_by_size(&batch, MAX_BATCH_BYTES);
            let mut all_ok = true;
            let mut total_sent: usize = 0;

            for chunk in &chunks {
                let first_seq = chunk.first().map(|f| f.seq).unwrap_or(0);
                let _span = metrics::forwarder_span(&self.cfg.device_id, chunk.len(), first_seq);
                let _enter = _span.enter();

                match self.send_batch_http(&client, chunk).await {
                    Ok(()) => {
                        total_sent += chunk.len();
                        self.metrics
                            .forwarder_frames_sent
                            .with_label_values(&[&self.cfg.device_id])
                            .inc_by(chunk.len() as f64);
                    }
                    Err(e) => {
                        warn!(err = %e, "Chunk send failed");
                        self.metrics.forwarder_errors.with_label_values(&[&self.cfg.device_id]).inc();
                        all_ok = false;
                        break;
                    }
                }
            }

            if all_ok && total_sent > 0 {
                // Mark the entire original batch as forwarded.
                let row_ids: Vec<i64> = batch.iter().map(|f| f.row_id).collect();
                if let Err(e) = self.queue.mark_forwarded(&row_ids) {
                    error!(err = %e, "Failed to mark batch as forwarded");
                } else {
                    info!(count = batch.len(), "Batch forwarded and acknowledged");
                    self.metrics.forwarder_batches.with_label_values(&[&self.cfg.device_id]).inc();
                    batches_forwarded += 1;
                }

                // Fix: track consecutive successes before resetting backoff.
                consecutive_ok += 1;
                if consecutive_ok >= CONSECUTIVE_SUCCESS_THRESHOLD {
                    retry_backoff = base_backoff;
                    consecutive_ok = 0;
                }

                // Fix: compact using local counter, no extra DB query.
                if batches_forwarded % 1000 == 0 {
                    if let Err(e) = self.queue.compact(7 * 24 * 3600 * 1000) {
                        warn!(err = %e, "Queue compaction failed");
                    }
                }
            } else {
                consecutive_ok = 0;
                warn!(
                    backoff_ms = retry_backoff.as_millis(),
                    "Upstream send failed — backing off"
                );
                tokio::select! {
                    _ = token.cancelled() => return,
                    _ = tokio::time::sleep(retry_backoff) => {}
                }
                retry_backoff = (retry_backoff * 2).min(max_backoff);
            }
        }
    }

    /// POST a single chunk to the upstream ingest endpoint.
    async fn send_batch_http(&self, client: &reqwest::Client, chunk: &[&QueuedFrame]) -> anyhow::Result<()> {
        let url = format!(
            "{}/api/v1/ingest/batch",
            self.cfg.upstream_url.trim_end_matches('/')
        );
        let envelopes: Vec<serde_json::Value> = chunk.iter().map(|f| {
            serde_json::json!({
                "device_id":    f.device_id,
                "seq":          f.seq,
                "captured_ns":  f.captured_ns,
                "prev_hash":    hex::encode(&f.prev_hash),
                "chain_hash":   hex::encode(&f.chain_hash),
                "payload_hash": hex::encode(&f.payload_hash),
                "signature":    hex::encode(&f.signature),
                "payload_type": f.payload_type,
                "payload_b64":  base64_encode(&f.payload),
                "zone":         self.cfg.deployment_zone,
                "provenance_grade": self.cfg.provenance_grade,
            })
        }).collect();

        let body = serde_json::json!({
            "device_id":  self.cfg.device_id,
            "batch_size": envelopes.len(),
            "envelopes":  envelopes,
        });

        let resp = client.post(&url).json(&body).send().await?;
        if resp.status().is_success() {
            Ok(())
        } else {
            anyhow::bail!("upstream returned HTTP {}", resp.status())
        }
    }
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

/// Split a batch into chunks where each chunk's total payload does not exceed
/// `max_bytes`.  Frames larger than `max_bytes` individually are sent alone.
fn split_by_size(batch: &[QueuedFrame], max_bytes: usize) -> Vec<Vec<&QueuedFrame>> {
    let mut chunks: Vec<Vec<&QueuedFrame>> = Vec::new();
    let mut current: Vec<&QueuedFrame> = Vec::new();
    let mut current_bytes: usize = 0;

    for frame in batch {
        let frame_bytes = frame.payload.len();
        if !current.is_empty() && current_bytes + frame_bytes > max_bytes {
            chunks.push(std::mem::take(&mut current));
            current_bytes = 0;
        }
        current.push(frame);
        current_bytes += frame_bytes;
    }
    if !current.is_empty() {
        chunks.push(current);
    }
    chunks
}

fn base64_encode(data: &[u8]) -> String {
    use base64::{engine::general_purpose::STANDARD, Engine as _};
    STANDARD.encode(data)
}

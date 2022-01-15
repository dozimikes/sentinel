/*!
Prometheus metrics registry for the SENTINEL edge ingest service.

Fixes applied vs previous version
──────────────────────────────────
  1. Removed the `Default` impl that panicked at runtime — callers must use
     `Metrics::new()`.  A `#[doc(hidden)]` note replaces the impl.
  2. `frames_processed` and `process_errors` are now incremented in
     `FrameProcessor::process_one` (see ingest.rs) so they are live metrics.
  3. `frame_span` and `forwarder_span` are called from their respective sites
     in ingest.rs and forwarder.rs — they are no longer dead code.
*/

use prometheus::{CounterVec, Gauge, GaugeVec, IntGaugeVec, Opts, Registry, TextEncoder, Encoder};
use std::sync::Arc;
use std::time::Instant;

/// Central metrics container shared across all tasks via `Arc<Metrics>`.
///
/// Construct with [`Metrics::new`].  Do **not** use `Default::default()` —
/// that path is intentionally unimplemented.
pub struct Metrics {
    pub rtp_packets_received: CounterVec,
    /// Cumulative RTP packets detected as lost (sequence gaps).
    pub rtp_packets_lost:     CounterVec,
    /// Cumulative out-of-order / reordered RTP packets.
    pub rtp_packets_reordered: CounterVec,
    /// Last measured RTP interarrival jitter in microseconds (gauge-like counter reset each update).
    pub rtp_jitter_us:        GaugeVec,
    /// Malformed / unsupported RTP payloads discarded by the H.264 depacketiser.
    pub rtp_malformed:        CounterVec,
    pub frames_emitted:       CounterVec,
    pub frames_dropped:       CounterVec,
    /// Incremented by FrameProcessor after each successfully signed + enqueued frame.
    pub frames_processed:     CounterVec,
    /// Incremented by FrameProcessor when hashing, signing, or enqueueing fails.
    pub process_errors:       CounterVec,

    pub queue_depth:    IntGaugeVec,
    pub queue_enqueued: CounterVec,
    pub chain_seq:      IntGaugeVec,

    pub rtsp_reconnects:     CounterVec,
    pub rtsp_errors:         CounterVec,
    pub rtsp_streams_active: GaugeVec,

    /// Incremented by Forwarder after each successfully delivered batch.
    pub forwarder_batches:     CounterVec,
    /// Incremented by Forwarder on upstream send failure.
    pub forwarder_errors:      CounterVec,
    /// Incremented by Forwarder for each individual frame in a delivered batch.
    pub forwarder_frames_sent: CounterVec,

    pub uptime_seconds: Gauge,

    pub registry:   Registry,
    start_time:     Instant,
}

impl Metrics {
    /// Create and register all metrics in a private registry.
    /// Panics if a metric name is duplicated (programming error, not runtime error).
    pub fn new() -> Arc<Self> {
        let registry = Registry::new();

        macro_rules! cvec {
            ($n:expr, $h:expr, $l:expr) => {{
                let c = CounterVec::new(Opts::new($n, $h), $l).unwrap();
                registry.register(Box::new(c.clone())).unwrap();
                c
            }};
        }
        macro_rules! igvec {
            ($n:expr, $h:expr, $l:expr) => {{
                let g = IntGaugeVec::new(Opts::new($n, $h), $l).unwrap();
                registry.register(Box::new(g.clone())).unwrap();
                g
            }};
        }
        macro_rules! gvec {
            ($n:expr, $h:expr, $l:expr) => {{
                let g = GaugeVec::new(Opts::new($n, $h), $l).unwrap();
                registry.register(Box::new(g.clone())).unwrap();
                g
            }};
        }
        macro_rules! gauge {
            ($n:expr, $h:expr) => {{
                let g = Gauge::new($n, $h).unwrap();
                registry.register(Box::new(g.clone())).unwrap();
                g
            }};
        }

        Arc::new(Metrics {
            rtp_packets_received: cvec!(
                "sentinel_edge_rtp_packets_received_total",
                "Raw RTP datagrams received from sensor transports.",
                &["sensor_id"]
            ),
            rtp_packets_lost: cvec!(
                "sentinel_edge_rtp_packets_lost_total",
                "Cumulative RTP packets lost (sequence gaps).",
                &["sensor_id"]
            ),
            rtp_packets_reordered: cvec!(
                "sentinel_edge_rtp_packets_reordered_total",
                "Cumulative out-of-order RTP packets.",
                &["sensor_id"]
            ),
            rtp_jitter_us: gvec!(
                "sentinel_edge_rtp_jitter_us",
                "Latest RTP interarrival jitter estimate in microseconds.",
                &["sensor_id"]
            ),
            rtp_malformed: cvec!(
                "sentinel_edge_rtp_malformed_total",
                "Malformed or unsupported RTP payloads discarded by the H.264 depacketiser.",
                &["sensor_id"]
            ),
            frames_emitted: cvec!(
                "sentinel_edge_frames_emitted_total",
                "Complete Annex-B H.264 frames sent to the frame processor channel.",
                &["sensor_id"]
            ),
            frames_dropped: cvec!(
                "sentinel_edge_frames_dropped_total",
                "Frames dropped due to back-pressure on the processor channel.",
                &["sensor_id"]
            ),
            frames_processed: cvec!(
                "sentinel_edge_frames_processed_total",
                "Frames successfully hashed, signed, and enqueued in SQLite.",
                &["sensor_id"]
            ),
            process_errors: cvec!(
                "sentinel_edge_process_errors_total",
                "Errors encountered during frame processing (hash/sign/enqueue).",
                &["sensor_id"]
            ),
            queue_depth: igvec!(
                "sentinel_edge_queue_depth",
                "Current number of pending (unforwarded) frames in the SQLite queue.",
                &["device_id"]
            ),
            queue_enqueued: cvec!(
                "sentinel_edge_queue_enqueued_total",
                "Cumulative number of frames enqueued in SQLite.",
                &["device_id"]
            ),
            chain_seq: igvec!(
                "sentinel_edge_chain_seq",
                "Last committed hash-chain sequence number.",
                &["device_id"]
            ),
            rtsp_reconnects: cvec!(
                "sentinel_edge_rtsp_reconnects_total",
                "Number of RTSP stream reconnection attempts.",
                &["sensor_id"]
            ),
            rtsp_errors: cvec!(
                "sentinel_edge_rtsp_errors_total",
                "RTSP transport errors.",
                &["sensor_id"]
            ),
            rtsp_streams_active: gvec!(
                "sentinel_edge_rtsp_streams_active",
                "Number of currently active RTSP pull sessions.",
                &["sensor_id"]
            ),
            forwarder_batches: cvec!(
                "sentinel_edge_forwarder_batches_total",
                "Number of frame batches successfully sent to the upstream ledger.",
                &["device_id"]
            ),
            forwarder_errors: cvec!(
                "sentinel_edge_forwarder_errors_total",
                "Number of upstream send failures.",
                &["device_id"]
            ),
            forwarder_frames_sent: cvec!(
                "sentinel_edge_forwarder_frames_sent_total",
                "Individual frames forwarded to the upstream evidence ledger.",
                &["device_id"]
            ),
            uptime_seconds: gauge!(
                "sentinel_edge_uptime_seconds",
                "Process uptime in seconds."
            ),
            registry,
            start_time: Instant::now(),
        })
    }

    /// Encode all metrics in Prometheus text format for the /metrics endpoint.
    pub fn encode_text(&self) -> anyhow::Result<String> {
        self.uptime_seconds.set(self.start_time.elapsed().as_secs_f64());
        let encoder = TextEncoder::new();
        let families = self.registry.gather();
        let mut buf = Vec::with_capacity(4096);
        encoder.encode(&families, &mut buf)?;
        Ok(String::from_utf8(buf)?)
    }

    /// Convenience: update queue depth and chain_seq gauges atomically.
    pub fn update_queue_state(&self, device_id: &str, depth: u64, seq: u64) {
        self.queue_depth.with_label_values(&[device_id]).set(depth as i64);
        self.chain_seq.with_label_values(&[device_id]).set(seq as i64);
    }
}

// `Default` is deliberately NOT implemented.  Any attempt to call
// `Metrics::default()` will produce a compile error:
//   "the trait `Default` is not implemented for `Metrics`"
// This is the correct behaviour — all users must call `Metrics::new()`.

// ─── Tracing span constructors ────────────────────────────────────────────────

/// Return a tracing span for one frame-processing operation.
/// Call sites: `ingest.rs :: FrameProcessor::process_one`
///
/// Usage:
/// ```rust
/// let _span = metrics::frame_span(&frame.sensor_id, seq);
/// let _enter = _span.enter();
/// // ... processing ...
/// ```
#[inline]
pub fn frame_span(sensor_id: &str, seq: u64) -> tracing::Span {
    tracing::info_span!("process_frame", sensor_id, seq)
}

/// Return a tracing span for one forwarder batch operation.
/// Call sites: `forwarder.rs :: Forwarder::run_with_token`
///
/// Usage:
/// ```rust
/// let _span = metrics::forwarder_span(&device_id, batch.len(), first_seq);
/// let _enter = _span.enter();
/// // ... send_batch_http ...
/// ```
#[inline]
pub fn forwarder_span(device_id: &str, batch_size: usize, seq_start: u64) -> tracing::Span {
    tracing::info_span!("forward_batch", device_id, batch_size, seq_start)
}

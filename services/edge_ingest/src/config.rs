use std::env;

/// Runtime configuration sourced entirely from environment variables.
/// No configuration file is required — all fields have sensible defaults
/// for a development / simulation environment.
#[derive(Debug, Clone)]
pub struct Config {
    /// Unique device identifier (must match the enrollment record in the fleet registry).
    pub device_id: String,

    /// Path to the Ed25519 private-key PEM file.  In production this is a
    /// reference to a TPM-sealed key; in development a raw file is used.
    pub key_path: String,

    /// SQLite database path for the store-and-forward queue.
    pub queue_db_path: String,

    /// gRPC endpoint of the upstream evidence-ledger service.
    pub upstream_url: String,

    /// Ingest sources: comma-separated list of `type:address` pairs.
    /// Supported types: `rtsp`, `udp`, `file`, `stdin`.
    /// Example: `rtsp:rtsp://192.168.1.10:554/stream,udp:0.0.0.0:5005`
    pub ingest_sources: Vec<String>,

    /// TCP port for the HTTP health endpoint (default 9090).
    pub health_port: u16,

    /// Bounded channel depth between ingest tasks and the frame processor.
    pub channel_depth: usize,

    /// Maximum queue depth in SQLite before oldest frames are dropped
    /// (protects against unbounded disk usage on long-disconnected nodes).
    pub max_queue_depth: u64,

    /// Flush batch size: number of frames sent per gRPC call.
    pub flush_batch_size: usize,

    /// Flush interval in milliseconds when the queue is non-empty.
    pub flush_interval_ms: u64,

    /// Retry backoff base in milliseconds for upstream connection failures.
    pub retry_backoff_ms: u64,

    /// Deployment geographic zone (embedded in provenance metadata).
    pub deployment_zone: String,

    /// Provenance grade for this device class (P0–P4).
    pub provenance_grade: u32,
}

impl Config {
    pub fn from_env() -> anyhow::Result<Self> {
        let sources_raw = env::var("INGEST_SOURCES")
            .unwrap_or_else(|_| "stdin:".to_string());
        let ingest_sources: Vec<String> = sources_raw
            .split(',')
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .collect();

        Ok(Config {
            device_id: env::var("DEVICE_ID")
                .unwrap_or_else(|_| format!("dev-{}", &uuid::Uuid::new_v4().to_string()[..8])),
            key_path: env::var("DEVICE_KEY_PATH")
                .unwrap_or_else(|_| "device_key.pem".to_string()),
            queue_db_path: env::var("QUEUE_DB_PATH")
                .unwrap_or_else(|_| "/tmp/sentinel_edge_queue.db".to_string()),
            upstream_url: env::var("UPSTREAM_GRPC_URL")
                .unwrap_or_else(|_| "http://127.0.0.1:50051".to_string()),
            ingest_sources,
            health_port: env::var("HEALTH_PORT")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(9090),
            channel_depth: env::var("CHANNEL_DEPTH")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(1024),
            max_queue_depth: env::var("MAX_QUEUE_DEPTH")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(100_000),
            flush_batch_size: env::var("FLUSH_BATCH_SIZE")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(32),
            flush_interval_ms: env::var("FLUSH_INTERVAL_MS")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(500),
            retry_backoff_ms: env::var("RETRY_BACKOFF_MS")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(2000),
            deployment_zone: env::var("DEPLOYMENT_ZONE")
                .unwrap_or_else(|_| "UNASSIGNED".to_string()),
            provenance_grade: env::var("PROVENANCE_GRADE")
                .ok()
                .and_then(|v| v.parse().ok())
                .unwrap_or(2), // P2 default for generic edge nodes
        })
    }
}

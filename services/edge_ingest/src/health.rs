/*!
HTTP health and metrics server for the SENTINEL edge ingest service.

Fixes applied vs previous version
──────────────────────────────────
  1. /readyz now performs a real SQLite write-then-rollback probe instead of
     just encoding metrics.  A pod is not marked ready until the queue DB is
     writable and the metrics registry is initialised.
  2. Per-request timeout via tower_http::timeout::TimeoutLayer (5 s) prevents
     a hung encode_text() or DB probe from stalling the health endpoint.
  3. SqliteQueue is injected into AppState so /readyz can probe it directly.
*/

use std::net::SocketAddr;
use std::sync::Arc;
use std::time::Duration;

use axum::{
    extract::State,
    http::StatusCode,
    response::{IntoResponse, Response},
    routing::get,
    Router,
};
use serde_json::json;
use tower_http::timeout::TimeoutLayer;
use tokio_util::sync::CancellationToken;
use tracing::info;

use crate::metrics::Metrics;
use crate::queue::SqliteQueue;

#[derive(Clone)]
struct AppState {
    metrics: Arc<Metrics>,
    queue:   Arc<SqliteQueue>,
}

/// Start the health + metrics HTTP server.  Returns when `token` is cancelled
/// or a fatal bind error occurs.
pub async fn serve(
    port:    u16,
    metrics: Arc<Metrics>,
    queue:   Arc<SqliteQueue>,
    token:   CancellationToken,
) -> anyhow::Result<()> {
    let state = AppState { metrics, queue };

    let app = Router::new()
        .route("/healthz", get(liveness))
        .route("/readyz",  get(readiness))
        .route("/metrics", get(metrics_scrape))
        .with_state(state)
        // Apply a 5-second timeout to all health requests so a hung probe
        // does not stall the load balancer or Kubernetes health controller.
        .layer(TimeoutLayer::new(Duration::from_secs(5)));

    let addr = SocketAddr::from(([0, 0, 0, 0], port));
    let listener = tokio::net::TcpListener::bind(addr).await?;
    info!(port, "Health/metrics endpoint listening");

    axum::serve(listener, app)
        .with_graceful_shutdown(async move {
            token.cancelled().await;
            info!("Health server: shutdown signal received");
        })
        .await?;

    Ok(())
}

// ─── Handlers ────────────────────────────────────────────────────────────────

async fn liveness() -> impl IntoResponse {
    axum::Json(json!({
        "status":  "alive",
        "service": "sentinel-edge-ingest",
    }))
}

/// Readiness probe: the pod is only marked ready when both:
///   (a) the SQLite queue is writable (BEGIN IMMEDIATE + ROLLBACK), and
///   (b) the Prometheus registry can encode metrics.
async fn readiness(State(state): State<AppState>) -> Response {
    // Probe 1: SQLite write-ability.
    // SqliteQueue::probe_write() runs "BEGIN IMMEDIATE; ROLLBACK" to confirm
    // the file is writable and not locked.
    if let Err(e) = state.queue.probe_write() {
        return (
            StatusCode::SERVICE_UNAVAILABLE,
            axum::Json(json!({
                "status": "not_ready",
                "reason": format!("queue db not writable: {}", e),
            })),
        )
            .into_response();
    }

    // Probe 2: metrics registry reachable.
    if let Err(e) = state.metrics.encode_text() {
        return (
            StatusCode::SERVICE_UNAVAILABLE,
            axum::Json(json!({
                "status": "not_ready",
                "reason": format!("metrics encode failed: {}", e),
            })),
        )
            .into_response();
    }

    axum::Json(json!({ "status": "ready" })).into_response()
}

/// Prometheus text-format scrape endpoint.
async fn metrics_scrape(State(state): State<AppState>) -> Response {
    match state.metrics.encode_text() {
        Ok(body) => (
            StatusCode::OK,
            [("content-type", "text/plain; version=0.0.4; charset=utf-8")],
            body,
        )
            .into_response(),
        Err(e) => (
            StatusCode::INTERNAL_SERVER_ERROR,
            format!("metrics encode error: {}", e),
        )
            .into_response(),
    }
}

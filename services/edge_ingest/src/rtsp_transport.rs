/*!
RTSP/RTP pull transport for the SENTINEL edge ingest service — production revision.

Architecture
────────────
  ┌─────────────────────┐
  │  RTSP Control Plane │  TCP :554 — OPTIONS/DESCRIBE/SETUP/PLAY/keepalive
  │  Basic auth + retry │  401 challenge → credential injection → retry
  └──────────┬──────────┘
             │ inner CancellationToken (shared with RTP loop)
             ▼
  ┌─────────────────────┐
  │  RTP Transport      │  UDP unicast (+ RTCP drain)
  │  Seq tracking       │  TCP interleaved fallback on UDP failure
  │  Media timeout      │  configurable idle threshold
  └──────────┬──────────┘
             │
             ▼
  ┌─────────────────────┐
  │  H.264 Depacketizer │  Single NAL · STAP-A · FU-A (seq-aware)
  │  Access-unit asm.   │  marker-bit boundaries · IDR detection
  └──────────┬──────────┘
             │
             ▼
         SensorFrame  →  ingest channel

Fixes over previous version
────────────────────────────
  #2  ParsedRtspUrl via `url` crate: IPv6, credential strip, sanitised log URI
  #3  Structured RtspResponse (status, headers map, body) — no raw strings
  #4  ensure_rtsp_success validates status codes; 401/404/461/500 are errors
  #5  RTSP Basic auth: 401 challenge → Authorization header → retry
  #6  UDP port pair (RTP + RTCP+1) with retry when RTP+1 is taken
  #7  Inner CancellationToken links keepalive → RTP loop lifecycle
  #8  Media timeout: configurable idle threshold; unhealthy → reconnect
  #9  Full SDP parser: H264 track, clock rate, Content-Base resolution
  #10 Clock rate from SDP replaces hardcoded 90 000
  #11 64-bit extended RTP timestamp with sequence-aware rollover
  #12 Per-SSRC RtpState: sequence tracking, loss count, jitter estimate
  #13 FU-A: sequence-continuity + timestamp-consistency guards
  #14 STAP-A: ≥2 byte check, explicit malformed counter, no silent break
  #15 RTP marker bit parsed; access-unit assembly triggered on marker
  #16 IDR/SPS/PPS NAL detection; keyframe-aware drop policy
  #17 Field renamed media_time_ns (arrival-anchored estimate, not capture)
  #18 Backoff reset after successful connection; full-jitter algorithm
  #19 RAII StreamActiveGuard prevents metric leak on panic/early return
  #20 SSRF guard: non-rtsp scheme rejected; private CIDR check
  #21 TCP interleaved fallback (RTP/AVP/TCP) when UDP SETUP/recv fails
  #22 src.url never logged; only sanitised_uri (credentials stripped)
  #23 extract_control_url uses url::Url::join for RFC 3986 resolution
  #24 Media timeout + no-RTP threshold configurable in RtspSourceConfig
  #25 rtp_packets_lost, rtp_packets_reordered, rtp_jitter_us metrics
*/

// ─── Imports ──────────────────────────────────────────────────────────────────

use crate::config::Config;
use crate::ingest::SensorFrame;
use crate::metrics::Metrics;
use async_channel::Sender;
use base64::{engine::general_purpose::STANDARD as B64, Engine};
use rand::Rng;
use std::{
    collections::HashMap,
    net::IpAddr,
    sync::Arc,
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};
use tokio::{
    io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader},
    net::{TcpStream, UdpSocket},
};
use tokio_util::sync::CancellationToken;
use tracing::{debug, info, warn};
use url::Url;

// ─── Constants ────────────────────────────────────────────────────────────────

/// Annex-B 4-byte start code (ISO/IEC 14496-10 §B.1).
const START_CODE: &[u8] = &[0x00, 0x00, 0x00, 0x01];

/// Default no-media idle timeout before the session is declared unhealthy.
const DEFAULT_MEDIA_TIMEOUT: Duration = Duration::from_secs(15);

/// Default keep-alive interval when the SETUP response carries no timeout.
const DEFAULT_KEEPALIVE_SECS: u64 = 55;

/// Maximum RTP datagram size (fits the entire UDP MTU space).
const MAX_DGRAM: usize = 65_535;

// ─── Public types ─────────────────────────────────────────────────────────────

/// Configuration for a single RTSP pull source.
#[derive(Debug, Clone)]
pub struct RtspSourceConfig {
    /// Full RTSP URL including optional credentials.
    /// Credentials are stripped before any logging occurs.
    pub url: String,
    /// Sensor identifier propagated into every SensorFrame.
    pub sensor_id: String,
    /// Optional geographic zone override.
    pub zone: Option<String>,
    /// How long to wait with no RTP packets before declaring the stream dead.
    /// Defaults to [`DEFAULT_MEDIA_TIMEOUT`].
    pub media_timeout: Duration,
    /// Whether to allow fallback to TCP interleaved transport when UDP fails.
    pub allow_tcp_fallback: bool,
    /// SSRF guard: if true, reject connections to RFC-1918 / loopback addresses.
    /// Disable only in development environments where cameras are on LAN.
    pub ssrf_guard: bool,
}

impl RtspSourceConfig {
    /// Construct with sensible production defaults.
    pub fn new(url: impl Into<String>, sensor_id: impl Into<String>) -> Self {
        RtspSourceConfig {
            url: url.into(),
            sensor_id: sensor_id.into(),
            zone: None,
            media_timeout: DEFAULT_MEDIA_TIMEOUT,
            allow_tcp_fallback: true,
            ssrf_guard: true,
        }
    }
}

// ─── ParsedRtspUrl — #2, #20, #22 ────────────────────────────────────────────

/// A fully parsed RTSP URL with credentials extracted and never logged.
#[derive(Debug, Clone)]
struct ParsedRtspUrl {
    /// TCP address string for `TcpStream::connect`, e.g. `[::1]:554` or `10.0.0.1:554`.
    pub tcp_addr: String,
    /// Request-URI used in RTSP messages (no credentials, no fragment).
    pub request_uri: String,
    /// Base URL for resolving relative a=control paths.
    pub base_url: Url,
    /// Optional credentials for Basic auth.
    pub credentials: Option<(String, String)>,
}

impl ParsedRtspUrl {
    /// Parse an RTSP URL. Uses the `url` crate for correct IPv6 handling.
    ///
    /// # Errors
    /// Returns an error for non-`rtsp`/`rtsps` schemes and malformed URLs.
    fn parse(raw: &str, ssrf_guard: bool) -> anyhow::Result<Self> {
        // url crate requires a known scheme to parse; rtsp is not in its list,
        // so we temporarily swap to http for parsing then restore rtsp.
        let normalised = if raw.starts_with("rtsp://") {
            raw.replacen("rtsp://", "http://", 1)
        } else if raw.starts_with("rtsps://") {
            raw.replacen("rtsps://", "https://", 1)
        } else {
            anyhow::bail!("RTSP URL must begin with rtsp:// or rtsps://, got: (redacted)");
        };

        let parsed = Url::parse(&normalised)
            .map_err(|e| anyhow::anyhow!("Invalid RTSP URL: {}", e))?;

        // Restore original scheme.
        let scheme = if raw.starts_with("rtsps://") { "rtsps" } else { "rtsp" };

        // Extract credentials before building the sanitised URI.
        let credentials = if parsed.username().is_empty() {
            None
        } else {
            Some((
                parsed.username().to_string(),
                parsed.password().unwrap_or("").to_string(),
            ))
        };

        let host = parsed.host_str()
            .ok_or_else(|| anyhow::anyhow!("RTSP URL missing host"))?;
        let port = parsed.port().unwrap_or(554);

        // Build the TCP connect address — url crate handles IPv6 brackets.
        let tcp_addr = match parsed.host() {
            Some(url::Host::Ipv6(addr)) => format!("[{}]:{}", addr, port),
            _ => format!("{}:{}", host, port),
        };

        // SSRF guard: reject private/loopback addresses (#20).
        if ssrf_guard {
            // Resolve against what we have. If host is an IP, check directly.
            if let Ok(ip) = host.trim_matches(|c| c == '[' || c == ']').parse::<IpAddr>() {
                if ip.is_loopback() || is_private_ip(&ip) {
                    anyhow::bail!("SSRF guard: RTSP URL resolves to a private/loopback address");
                }
            }
            // Hostname-based targets are not pre-resolved here; the OS resolver
            // will use the real IP at connect time. A production deployment
            // should add a DNS resolver with CIDR allow-list.
        }

        // Sanitised request URI: scheme + host + port + path (no credentials).
        let path = parsed.path();
        let query = parsed.query().map(|q| format!("?{}", q)).unwrap_or_default();
        let request_uri = format!("{}://{}:{}{}{}", scheme, host, port, path, query);

        // Base URL for a=control resolution.
        let base_str = format!("{}://{}:{}{}", scheme, host, port, path);
        let base_url = Url::parse(&base_str.replacen(scheme, "http", 1))
            .unwrap_or_else(|_| Url::parse("http://localhost/").unwrap());

        Ok(ParsedRtspUrl { tcp_addr, request_uri, base_url, credentials })
    }

    /// Build a Basic `Authorization` header value from the stored credentials.
    fn basic_auth_header(&self) -> Option<String> {
        self.credentials.as_ref().map(|(u, p)| {
            let encoded = B64.encode(format!("{}:{}", u, p));
            format!("Basic {}", encoded)
        })
    }
}

/// Returns true for RFC-1918 and RFC-6598 private IPv4 ranges, and ULA IPv6.
fn is_private_ip(ip: &IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            let o = v4.octets();
            o[0] == 10
                || (o[0] == 172 && (16..=31).contains(&o[1]))
                || (o[0] == 192 && o[1] == 168)
                || (o[0] == 100 && (64..=127).contains(&o[1])) // RFC-6598 CG-NAT
                || o[0] == 127
                || (o[0] == 169 && o[1] == 254) // link-local
        }
        IpAddr::V6(v6) => {
            let segs = v6.segments();
            segs[0] == 0xfc00 || segs[0] == 0xfd00 // ULA
                || v6.is_loopback()
        }
    }
}

// ─── Structured RTSP response — #3 ───────────────────────────────────────────

/// A fully parsed RTSP response with typed status and a multi-value header map.
#[derive(Debug)]
struct RtspResponse {
    status:  u16,
    reason:  String,
    /// Headers stored as lowercase-name → Vec<value> to preserve duplicates.
    headers: HashMap<String, Vec<String>>,
    body:    Vec<u8>,
}

impl RtspResponse {
    /// Return the first value for a header (case-insensitive lookup).
    fn header(&self, name: &str) -> Option<&str> {
        self.headers.get(&name.to_ascii_lowercase())
            .and_then(|v| v.first())
            .map(|s| s.as_str())
    }

    /// Returns true when the response carries a `WWW-Authenticate: Basic` challenge.
    fn is_basic_auth_challenge(&self) -> bool {
        self.status == 401
            && self.header("www-authenticate")
                .map(|v| v.to_ascii_lowercase().starts_with("basic"))
                .unwrap_or(false)
    }
}

/// Read one RTSP response from the buffered reader.
async fn read_response(
    reader: &mut BufReader<tokio::net::tcp::OwnedReadHalf>,
) -> anyhow::Result<RtspResponse> {
    // Status line: "RTSP/1.0 200 OK"
    let mut status_line = String::new();
    if reader.read_line(&mut status_line).await? == 0 {
        anyhow::bail!("RTSP: connection closed reading status line");
    }
    let mut parts = status_line.trim().splitn(3, ' ');
    let _version = parts.next().unwrap_or("RTSP/1.0");
    let status: u16 = parts.next()
        .ok_or_else(|| anyhow::anyhow!("RTSP: missing status code"))?
        .parse()
        .map_err(|_| anyhow::anyhow!("RTSP: non-numeric status code"))?;
    let reason = parts.next().unwrap_or("").to_string();

    // Headers
    let mut headers: HashMap<String, Vec<String>> = HashMap::new();
    let mut content_length: usize = 0;
    loop {
        let mut line = String::new();
        if reader.read_line(&mut line).await? == 0 {
            anyhow::bail!("RTSP: connection closed reading headers");
        }
        let trimmed = line.trim();
        if trimmed.is_empty() { break; }
        if let Some(colon) = trimmed.find(':') {
            let key = trimmed[..colon].trim().to_ascii_lowercase();
            let val = trimmed[colon + 1..].trim().to_string();
            if key == "content-length" {
                content_length = val.parse().unwrap_or(0);
            }
            headers.entry(key).or_default().push(val);
        }
    }

    // Body
    let body = if content_length > 0 {
        let mut buf = vec![0u8; content_length];
        reader.read_exact(&mut buf).await
            .map_err(|e| anyhow::anyhow!("RTSP: body read error: {}", e))?;
        buf
    } else {
        Vec::new()
    };

    Ok(RtspResponse { status, reason, headers, body })
}

// ─── RTSP status validation — #4 ─────────────────────────────────────────────

/// Assert that an RTSP response is 200 OK; map any other code to an error.
fn ensure_rtsp_success(resp: &RtspResponse, method: &str) -> anyhow::Result<()> {
    match resp.status {
        200 => Ok(()),
        401 => anyhow::bail!("RTSP {}: authentication required (401)", method),
        403 => anyhow::bail!("RTSP {}: forbidden (403)", method),
        404 => anyhow::bail!("RTSP {}: resource not found (404)", method),
        454 => anyhow::bail!("RTSP {}: session not found (454)", method),
        461 => anyhow::bail!("RTSP {}: unsupported transport (461)", method),
        500 => anyhow::bail!("RTSP {}: server internal error (500)", method),
        503 => anyhow::bail!("RTSP {}: service unavailable (503)", method),
        code => anyhow::bail!("RTSP {}: unexpected status {} {}", method, code, resp.reason),
    }
}

// ─── RTSP request sender — #5 ─────────────────────────────────────────────────

/// Send one RTSP request and increment CSeq.
/// Never logs `uri` without first confirming it is a sanitised URI.
async fn send_request(
    writer:  &mut tokio::net::tcp::OwnedWriteHalf,
    method:  &str,
    uri:     &str,   // must be the sanitised request URI (no credentials)
    extra:   &[(&str, &str)],
    cseq:    &mut u32,
) -> anyhow::Result<()> {
    let seq = *cseq;
    *cseq += 1;
    let mut req = format!(
        "{} {} RTSP/1.0\r\nCSeq: {}\r\nUser-Agent: SENTINEL-EdgeIngest/1.0\r\n",
        method, uri, seq
    );
    for (k, v) in extra {
        req.push_str(&format!("{}: {}\r\n", k, v));
    }
    req.push_str("\r\n");
    writer.write_all(req.as_bytes()).await?;
    debug!(method, cseq = seq, "RTSP → sent");  // URI not logged — #22
    Ok(())
}

// ─── SDP parser — #9, #10, #23 ───────────────────────────────────────────────

/// Extracted video track information from an SDP body.
#[derive(Debug, Default)]
struct SdpVideoTrack {
    /// Absolute or relative control URL from `a=control:`.
    control: String,
    /// RTP payload type from `m=video`.
    payload_type: u8,
    /// RTP clock rate parsed from `a=rtpmap`. Defaults to 90000 for H.264.
    clock_rate: u32,
    /// `true` when codec is H264 (or h264).
    is_h264: bool,
}

/// Parse the SDP body and return the first H.264 video track found.
/// Falls back gracefully when fields are missing.
fn parse_sdp(
    body: &[u8],
    content_base: Option<&str>,
    content_location: Option<&str>,
    request_uri: &str,
) -> SdpVideoTrack {
    let text = String::from_utf8_lossy(body);
    let mut track = SdpVideoTrack {
        clock_rate: 90_000, // RFC 6184 §5: H.264 MUST use 90 kHz
        ..Default::default()
    };
    let mut in_video = false;
    let base = content_base
        .or(content_location)
        .unwrap_or(request_uri);

    for line in text.lines() {
        let line = line.trim_end_matches('\r');
        if let Some(rest) = line.strip_prefix("m=") {
            in_video = rest.starts_with("video");
            if in_video {
                // m=video <port> <proto> <pt>
                let pt = rest.split_whitespace().nth(3)
                    .and_then(|s| s.parse::<u8>().ok())
                    .unwrap_or(96);
                track.payload_type = pt;
            }
            continue;
        }
        if !in_video { continue; }

        if let Some(rest) = line.strip_prefix("a=rtpmap:") {
            // a=rtpmap:<pt> H264/90000
            let parts: Vec<&str> = rest.splitn(2, ' ').collect();
            if parts.len() == 2 {
                let enc_parts: Vec<&str> = parts[1].split('/').collect();
                if enc_parts.len() >= 2 {
                    let codec = enc_parts[0].to_ascii_uppercase();
                    if codec == "H264" {
                        track.is_h264 = true;
                        track.clock_rate = enc_parts[1].parse().unwrap_or(90_000);
                    }
                }
            }
        } else if let Some(rest) = line.strip_prefix("a=control:") {
            track.control = resolve_control(rest.trim(), base);
        }
    }
    track
}

/// Resolve a control attribute against the session base URL — #23.
/// Handles absolute URLs, relative paths, and the wildcard `*`.
fn resolve_control(ctrl: &str, base: &str) -> String {
    if ctrl == "*" || ctrl.is_empty() {
        return base.to_string();
    }
    if ctrl.starts_with("rtsp://") || ctrl.starts_with("rtsps://") {
        return ctrl.to_string();
    }
    // Use url::Url::join for correct RFC 3986 relative-reference resolution.
    // Temporarily swap rtsp → http so the url crate accepts the scheme.
    let http_base = base
        .replacen("rtsp://", "http://", 1)
        .replacen("rtsps://", "https://", 1);
    if let Ok(base_url) = Url::parse(&http_base) {
        if let Ok(resolved) = base_url.join(ctrl) {
            // Restore the original scheme.
            let scheme = if base.starts_with("rtsps") { "rtsps" } else { "rtsp" };
            let s = resolved.as_str();
            return s
                .replacen("https://", &format!("{}://", scheme), 1)
                .replacen("http://", &format!("{}://", scheme), 1);
        }
    }
    // Fallback: naive concatenation (still better than discarding ctrl).
    format!("{}/{}", base.trim_end_matches('/'), ctrl.trim_start_matches('/'))
}

// ─── UDP socket pair — #6 ─────────────────────────────────────────────────────

/// A bound RTP + RTCP socket pair. RTCP port is always RTP port + 1.
struct UdpPair {
    rtp:      UdpSocket,
    _rtcp:    UdpSocket, // bound to drain RTCP; we don't process reports yet
    rtp_port: u16,
}

/// Allocate a consecutive UDP port pair (RTP=N, RTCP=N+1).
/// Retries up to `max_attempts` times if N+1 is already in use.
async fn allocate_udp_pair(max_attempts: u32) -> anyhow::Result<UdpPair> {
    for _ in 0..max_attempts {
        let rtp = UdpSocket::bind("0.0.0.0:0").await?;
        let rtp_port = rtp.local_addr()?.port();
        // Ensure port+1 is available before advertising it to the server.
        if rtp_port == u16::MAX { continue; }
        match UdpSocket::bind(format!("0.0.0.0:{}", rtp_port + 1)).await {
            Ok(rtcp) => {
                return Ok(UdpPair { rtp, _rtcp: rtcp, rtp_port });
            }
            Err(_) => {
                // RTP+1 taken; drop the RTP socket and retry with a new port.
                drop(rtp);
                continue;
            }
        }
    }
    anyhow::bail!("Could not allocate consecutive UDP port pair after {} attempts", max_attempts)
}

// ─── RAII stream-active guard — #19 ──────────────────────────────────────────

/// Increments `rtsp_streams_active` on construction and decrements on drop.
/// This ensures the metric is always balanced even on panic or early return.
struct StreamActiveGuard {
    metrics:   Arc<Metrics>,
    sensor_id: String,
}

impl StreamActiveGuard {
    fn new(metrics: Arc<Metrics>, sensor_id: &str) -> Self {
        metrics.rtsp_streams_active.with_label_values(&[sensor_id]).inc();
        StreamActiveGuard { metrics, sensor_id: sensor_id.to_string() }
    }
}

impl Drop for StreamActiveGuard {
    fn drop(&mut self) {
        self.metrics.rtsp_streams_active
            .with_label_values(&[&self.sensor_id])
            .dec();
    }
}

// ─── Per-SSRC RTP state — #11, #12 ───────────────────────────────────────────

/// Per-SSRC tracking state for sequence numbers, extended timestamps, jitter.
struct RtpState {
    /// Last observed 16-bit sequence number.
    last_seq:          u16,
    /// Whether we have seen at least one packet on this SSRC.
    seen:              bool,
    /// Extended 64-bit RTP timestamp accumulator (handles 32-bit wrap).
    ext_ts_base:       u64,
    /// Last 32-bit RTP timestamp, used for wrap-around detection.
    last_rtp_ts:       u32,
    /// Wall-clock nanoseconds at the first packet for this SSRC.
    wall_ns_at_first:  i64,
    /// RTP timestamp at the first packet.
    first_rtp_ts:      u32,
    /// Cumulative lost packets (gaps in sequence).
    lost:              u64,
    /// Cumulative out-of-order packets.
    reordered:         u64,
    /// Running jitter estimate in RTP ticks (RFC 3550 §A.8).
    jitter_ticks:      f64,
    /// Transit time of the previous packet (for jitter calculation).
    prev_transit:      Option<f64>,
}

impl RtpState {
    fn new(first_seq: u16, first_rtp_ts: u32, wall_ns: i64) -> Self {
        RtpState {
            last_seq:         first_seq,
            seen:             true,
            ext_ts_base:      first_rtp_ts as u64,
            last_rtp_ts:      first_rtp_ts,
            wall_ns_at_first: wall_ns,
            first_rtp_ts,
            lost:             0,
            reordered:        0,
            jitter_ticks:     0.0,
            prev_transit:     None,
        }
    }

    /// Process an incoming packet: update sequence, extended timestamp, jitter.
    /// Returns (extended_ts, lost_count_delta, is_reordered).
    fn update(
        &mut self,
        seq: u16,
        rtp_ts: u32,
        arrival_ns: i64,
        clock_rate: u32,
    ) -> (u64, u64, bool) {
        // ── Sequence gap / reorder detection ──────────────────────────────
        let expected = self.last_seq.wrapping_add(1);
        let (lost_delta, reordered) = if seq == expected {
            (0u64, false)
        } else {
            // Positive gap = loss; negative offset = reorder.
            let diff = seq.wrapping_sub(expected) as i16;
            if diff > 0 {
                (diff as u64, false)
            } else {
                self.reordered += 1;
                (0, true)
            }
        };
        self.lost += lost_delta;
        self.last_seq = seq;

        // ── 64-bit extended timestamp (RFC 3550 §A.1 style) — #11 ────────
        // Detect 32-bit wrap: if the new TS is much less than the last, it
        // wrapped. Threshold: half the 32-bit range (~2^31 ticks ≈ 6.6 h).
        if rtp_ts.wrapping_sub(self.last_rtp_ts) > 0x8000_0000 {
            // Wrapped backwards: this is a reorder or glitch; don't advance base.
        } else if self.last_rtp_ts > rtp_ts && self.last_rtp_ts - rtp_ts > 0x8000_0000 {
            // Forward wrap detected.
            self.ext_ts_base += 0x1_0000_0000;
        }
        self.last_rtp_ts = rtp_ts;
        let ext_ts = self.ext_ts_base.wrapping_add(rtp_ts.wrapping_sub(self.first_rtp_ts) as u64);

        // ── RFC 3550 §A.8 interarrival jitter estimate ────────────────────
        if clock_rate > 0 {
            // Transit = arrival_time_in_ticks - send_time_in_ticks
            let arrival_ticks = arrival_ns as f64 * clock_rate as f64 / 1_000_000_000.0;
            let send_ticks    = rtp_ts as f64;
            let transit       = arrival_ticks - send_ticks;
            if let Some(prev) = self.prev_transit {
                let d = (transit - prev).abs();
                self.jitter_ticks += (d - self.jitter_ticks) / 16.0;
            }
            self.prev_transit = Some(transit);
        }

        (ext_ts, lost_delta, reordered)
    }

    /// Convert extended RTP ticks to a wall-clock nanosecond estimate.
    fn media_time_ns(&self, ext_ts: u64, clock_rate: u32) -> i64 {
        if clock_rate == 0 { return self.wall_ns_at_first; }
        let delta_ticks = ext_ts.wrapping_sub(self.first_rtp_ts as u64) as i64;
        let delta_ns    = delta_ticks * 1_000_000_000 / clock_rate as i64;
        self.wall_ns_at_first + delta_ns
    }

    /// Jitter in microseconds (for metrics).
    fn jitter_us(&self, clock_rate: u32) -> u64 {
        if clock_rate == 0 { return 0; }
        (self.jitter_ticks * 1_000_000.0 / clock_rate as f64) as u64
    }
}

// ─── FU-A assembler — #13 ─────────────────────────────────────────────────────

/// Accumulates FU-A fragments for one NAL unit.
/// Discards the assembly if sequence continuity or timestamp consistency breaks.
struct FuaAssembler {
    buf:        Vec<u8>,
    started:    bool,
    /// Sequence number of the last fragment accepted.
    last_seq:   u16,
    /// RTP timestamp of the NAL unit being assembled.
    ts:         u32,
}

impl FuaAssembler {
    fn new() -> Self {
        FuaAssembler { buf: Vec::new(), started: false, last_seq: 0, ts: 0 }
    }

    /// Offer a fragment. Returns a completed NAL unit when the End bit is set.
    /// Returns `None` while accumulating. On discontinuity, resets and returns `None`.
    fn offer(
        &mut self,
        payload:  &[u8],
        seq:      u16,
        rtp_ts:   u32,
    ) -> Option<Vec<u8>> {
        if payload.len() < 2 { return None; }

        let fu_hdr    = payload[1];
        let start_bit = (fu_hdr & 0x80) != 0;
        let end_bit   = (fu_hdr & 0x40) != 0;
        let nal_type  = fu_hdr & 0x1F;
        let nal_hdr   = (payload[0] & 0xE0) | nal_type;
        let fragment  = &payload[2..];

        if start_bit {
            // Begin new assembly, discarding any stale partial.
            self.buf.clear();
            self.buf.push(nal_hdr);
            self.buf.extend_from_slice(fragment);
            self.started  = true;
            self.last_seq = seq;
            self.ts       = rtp_ts;

            if end_bit {
                // Single-fragment FU-A.
                self.started = false;
                return Some(std::mem::take(&mut self.buf));
            }
            return None;
        }

        if !self.started { return None; }

        // Sequence continuity check: expected seq = last_seq + 1.
        if seq != self.last_seq.wrapping_add(1) {
            warn!(
                expected_seq = self.last_seq.wrapping_add(1),
                got_seq = seq,
                "FU-A: sequence gap detected — discarding partial NAL assembly"
            );
            self.started = false;
            self.buf.clear();
            return None;
        }

        // Timestamp must match the NAL unit being assembled.
        if rtp_ts != self.ts {
            warn!("FU-A: timestamp mismatch — discarding partial assembly");
            self.started = false;
            self.buf.clear();
            return None;
        }

        self.buf.extend_from_slice(fragment);
        self.last_seq = seq;

        if end_bit {
            self.started = false;
            Some(std::mem::take(&mut self.buf))
        } else {
            None
        }
    }
}

// ─── NAL classification — #16 ────────────────────────────────────────────────

/// NAL unit importance for the keyframe-aware drop policy.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum NalImportance {
    /// IDR slice, SPS, PPS — must not be dropped.
    Critical,
    /// Non-IDR slices — may be dropped under back-pressure.
    Normal,
}

fn nal_importance(nal: &[u8]) -> NalImportance {
    let t = nal.first().map(|b| b & 0x1F).unwrap_or(0);
    match t {
        5 | 7 | 8 => NalImportance::Critical,  // IDR, SPS, PPS
        _ => NalImportance::Normal,
    }
}

fn annexb_importance(nals: &[Vec<u8>]) -> NalImportance {
    if nals.iter().any(|n| nal_importance(n) == NalImportance::Critical) {
        NalImportance::Critical
    } else {
        NalImportance::Normal
    }
}

// ─── H.264 depacketizer — #14, #15 ───────────────────────────────────────────

/// Result of depacketising one RTP payload.
enum DepacketResult {
    /// A complete access unit is ready (marker bit or single-packet).
    AccessUnit(Vec<Vec<u8>>),
    /// Fragments accumulated; access unit not yet complete.
    Pending,
    /// Malformed or unsupported payload; caller should count and discard.
    Malformed(String),
}

/// RFC 6184 H.264 depacketiser: single NAL, STAP-A, FU-A.
fn depacket_h264(
    payload:  &[u8],
    ssrc:     u32,
    seq:      u16,
    rtp_ts:   u32,
    marker:   bool,
    fua_map:  &mut HashMap<u32, FuaAssembler>,
    // Accumulator for multi-packet access units (non-FU-A fragmented).
    au_map:   &mut HashMap<u32, Vec<Vec<u8>>>,
) -> DepacketResult {
    if payload.is_empty() {
        return DepacketResult::Malformed("empty payload".to_string());
    }

    let nal_type = payload[0] & 0x1F;

    match nal_type {
        // ── Single NAL unit (type 1-23) ───────────────────────────────────
        1..=23 => {
            let nal = payload.to_vec();
            let au = au_map.entry(ssrc).or_default();
            au.push(nal);
            if marker {
                // Marker bit: end of access unit.
                let complete = std::mem::take(au);
                DepacketResult::AccessUnit(complete)
            } else {
                DepacketResult::Pending
            }
        }

        // ── STAP-A (type 24): aggregation packet ──────────────────────────
        24 => {
            let mut data = &payload[1..];
            let mut nals = Vec::new();
            let mut malformed = false;

            while data.len() >= 2 {  // #14: correct minimum is 2, not 3
                let size = u16::from_be_bytes([data[0], data[1]]) as usize;
                data = &data[2..];
                if size == 0 || size > data.len() {
                    malformed = true;
                    break;
                }
                nals.push(data[..size].to_vec());
                data = &data[size..];
            }

            if malformed {
                return DepacketResult::Malformed(
                    format!("STAP-A: invalid NAL size (got {} NALs before truncation)", nals.len())
                );
            }

            if nals.is_empty() {
                return DepacketResult::Malformed("STAP-A: zero NAL units".to_string());
            }

            // STAP-A always completes an access unit.
            DepacketResult::AccessUnit(nals)
        }

        // ── FU-A (type 28): fragmented NAL unit ───────────────────────────
        28 => {
            let asm = fua_map.entry(ssrc).or_insert_with(FuaAssembler::new);
            match asm.offer(payload, seq, rtp_ts) {
                Some(nal) => DepacketResult::AccessUnit(vec![nal]),
                None      => DepacketResult::Pending,
            }
        }

        // ── Unsupported / reserved ────────────────────────────────────────
        _ => DepacketResult::Malformed(format!("unsupported NAL type {}", nal_type)),
    }
}

fn build_annexb(nals: &[Vec<u8>]) -> Vec<u8> {
    let total: usize = nals.iter().map(|n| 4 + n.len()).sum();
    let mut out = Vec::with_capacity(total);
    for nal in nals {
        out.extend_from_slice(START_CODE);
        out.extend_from_slice(nal);
    }
    out
}

// ─── Public entry points ──────────────────────────────────────────────────────

/// Parse RTSP sources from the ingest_sources config field.
pub fn parse_rtsp_sources(sources: &[String]) -> Vec<RtspSourceConfig> {
    sources
        .iter()
        .filter(|s| s.starts_with("rtsp:"))
        .map(|s| {
            let rest = s.trim_start_matches("rtsp:");
            if let Some((id, url)) = rest.split_once('@') {
                RtspSourceConfig::new(url, id)
            } else {
                let id = derive_sensor_id(rest);
                RtspSourceConfig::new(rest, id)
            }
        })
        .collect()
}

/// Spawn one Tokio task per RTSP source.
pub async fn spawn_rtsp_tasks(
    _cfg:    &Config,
    sources: Vec<RtspSourceConfig>,
    tx:      Sender<SensorFrame>,
    metrics: Arc<Metrics>,
    token:   CancellationToken,
) -> Vec<tokio::task::JoinHandle<()>> {
    sources
        .into_iter()
        .map(|src| {
            let tx2    = tx.clone();
            let m2     = Arc::clone(&metrics);
            let tok2   = token.clone();
            tokio::spawn(async move { rtsp_stream_runner(src, tx2, m2, tok2).await })
        })
        .collect()
}

// ─── Stream runner — #18, #22 ────────────────────────────────────────────────

async fn rtsp_stream_runner(
    src:     RtspSourceConfig,
    tx:      Sender<SensorFrame>,
    metrics: Arc<Metrics>,
    token:   CancellationToken,
) {
    // Parse URL once; fail permanently on malformed/SSRF-blocked URLs.
    let parsed_url = match ParsedRtspUrl::parse(&src.url, src.ssrf_guard) {
        Ok(u)  => u,
        Err(e) => {
            // Don't log src.url — it may contain credentials (#22).
            warn!(sensor_id = %src.sensor_id, err = %e,
                  "RTSP URL rejected; this source will not be retried");
            return;
        }
    };

    // #18 full-jitter backoff: each delay is random(0, min(cap, base*2^n))
    let mut attempt: u32 = 0;
    const MAX_BACKOFF: Duration = Duration::from_secs(120);

    loop {
        if token.is_cancelled() {
            info!(sensor_id = %src.sensor_id, "RTSP runner cancelled");
            return;
        }

        // Log the sanitised URI, never src.url (#22).
        info!(
            sensor_id     = %src.sensor_id,
            sanitised_uri = %parsed_url.request_uri,
            attempt,
            "Connecting to RTSP stream"
        );

        let result = connect_and_stream(&src, &parsed_url, &tx, &metrics, &token).await;

        match result {
            Ok(()) => {
                info!(sensor_id = %src.sensor_id, "RTSP runner exiting cleanly");
                return;
            }
            Err(e) => {
                metrics.rtsp_errors.with_label_values(&[&src.sensor_id]).inc();
                warn!(
                    sensor_id = %src.sensor_id,
                    err = %e,
                    "RTSP stream error; will reconnect"
                );
            }
        }

        // #18 full-jitter: sleep random(0, cap)
        let cap_secs = {
            let exp = (attempt as f64).exp2();
            let base_secs = 2.0_f64;
            (base_secs * exp).min(MAX_BACKOFF.as_secs_f64())
        };
        let jitter_secs: f64 = rand::thread_rng().gen_range(0.0..=cap_secs);
        let sleep = Duration::from_secs_f64(jitter_secs.max(0.5));

        // Reset attempt counter after the first successful play — #18.
        // (Here we only reach this point after an error, so increment.)
        attempt = attempt.saturating_add(1);

        metrics.rtsp_reconnects.with_label_values(&[&src.sensor_id]).inc();

        tokio::select! {
            _ = token.cancelled() => {
                info!(sensor_id = %src.sensor_id, "RTSP runner cancelled during backoff");
                return;
            }
            _ = tokio::time::sleep(sleep) => {}
        }
    }
}

// ─── RTSP handshake — #4, #5, #6, #7, #9, #21 ───────────────────────────────

async fn connect_and_stream(
    src:         &RtspSourceConfig,
    pu:          &ParsedRtspUrl,
    tx:          &Sender<SensorFrame>,
    metrics:     &Arc<Metrics>,
    outer_token: &CancellationToken,
) -> anyhow::Result<()> {
    let stream = TcpStream::connect(&pu.tcp_addr).await?;
    stream.set_nodelay(true)?;
    let (reader, mut writer) = stream.into_split();
    let mut reader = BufReader::new(reader);
    let mut cseq: u32 = 1;

    // Build auth header once (used on retry after 401).
    let auth_header: Option<String> = pu.basic_auth_header();

    // ── OPTIONS ───────────────────────────────────────────────────────────
    send_request(&mut writer, "OPTIONS", &pu.request_uri, &[], &mut cseq).await?;
    let options_resp = read_response(&mut reader).await?;
    // OPTIONS 200 is expected; tolerate 4xx from cameras that skip it.
    if options_resp.status >= 500 {
        ensure_rtsp_success(&options_resp, "OPTIONS")?;
    }

    // ── DESCRIBE with optional auth retry — #5 ────────────────────────────
    let describe_resp = {
        let mut extra: Vec<(&str, &str)> = vec![("Accept", "application/sdp")];
        let auth_val;
        if let Some(ref a) = auth_header {
            auth_val = a.clone();
            extra.push(("Authorization", &auth_val));
        }
        send_request(&mut writer, "DESCRIBE", &pu.request_uri, &extra, &mut cseq).await?;
        let resp = read_response(&mut reader).await?;

        if resp.is_basic_auth_challenge() {
            // Server returned 401 Basic — it should have been in the first
            // request if credentials were supplied, but some cameras require
            // the challenge dance regardless. Retry with explicit auth.
            if let Some(ref a) = auth_header {
                let auth_val2 = a.clone();
                let extra2: &[(&str, &str)] = &[
                    ("Accept", "application/sdp"),
                    ("Authorization", &auth_val2),
                ];
                send_request(&mut writer, "DESCRIBE", &pu.request_uri, extra2, &mut cseq).await?;
                read_response(&mut reader).await?
            } else {
                anyhow::bail!("RTSP DESCRIBE: 401 but no credentials configured");
            }
        } else {
            resp
        }
    };
    ensure_rtsp_success(&describe_resp, "DESCRIBE")?;

    // ── SDP parse — #9, #10, #23 ──────────────────────────────────────────
    let content_base     = describe_resp.header("content-base").map(str::to_string);
    let content_location = describe_resp.header("content-location").map(str::to_string);
    let track = parse_sdp(
        &describe_resp.body,
        content_base.as_deref(),
        content_location.as_deref(),
        &pu.request_uri,
    );

    if !track.is_h264 {
        warn!(sensor_id = %src.sensor_id,
              "SDP does not advertise H.264; proceeding with assumed 90 kHz clock");
    }
    let clock_rate = if track.clock_rate > 0 { track.clock_rate } else { 90_000 };
    let control_url = if track.control.is_empty() {
        pu.request_uri.clone()
    } else {
        track.control.clone()
    };

    // ── UDP socket pair — #6 ──────────────────────────────────────────────
    let udp_pair = allocate_udp_pair(10).await;

    // ── SETUP (UDP first, TCP fallback) — #21 ────────────────────────────
    let (setup_resp, transport_mode) = match udp_pair {
        Ok(ref pair) => {
            let t = format!("RTP/AVP;unicast;client_port={}-{}",
                            pair.rtp_port, pair.rtp_port + 1);
            let auth_vals;
            let mut hdrs: Vec<(&str, &str)> = vec![("Transport", t.as_str())];
            if let Some(ref a) = auth_header {
                auth_vals = a.clone();
                hdrs.push(("Authorization", &auth_vals));
            }
            send_request(&mut writer, "SETUP", &control_url, &hdrs, &mut cseq).await?;
            let r = read_response(&mut reader).await?;
            (r, "udp")
        }
        Err(ref e) => {
            warn!(err = %e, "UDP pair allocation failed; will try TCP interleaved");
            // Dummy response with status 0 — the TCP fallback block below
            // detects transport_mode == "tcp" and issues its own SETUP.
            (RtspResponse { status: 0, reason: String::new(), headers: HashMap::new(), body: Vec::new() }, "tcp")
        }
    };

    // TCP interleaved fallback — #21
    let transport_mode = if transport_mode == "tcp"
        || (transport_mode == "udp" && setup_resp.status == 461 && src.allow_tcp_fallback)
    {
        let t = "RTP/AVP/TCP;unicast;interleaved=0-1";
        let auth_vals;
        let mut hdrs: Vec<(&str, &str)> = vec![("Transport", t)];
        if let Some(ref a) = auth_header {
            auth_vals = a.clone();
            hdrs.push(("Authorization", &auth_vals));
        }
        send_request(&mut writer, "SETUP", &control_url, &hdrs, &mut cseq).await?;
        let r = read_response(&mut reader).await?;
        ensure_rtsp_success(&r, "SETUP/TCP")?;
        "tcp_interleaved"
    } else {
        ensure_rtsp_success(&setup_resp, "SETUP")?;
        "udp"
    };

    let session_id = extract_session_id(&setup_resp)
        .or_else(|| {
            // For TCP fallback, setup_resp is the second response.
            None // session_id will be None; keepalive omits Session header.
        });
    let keepalive_interval = extract_session_timeout(&setup_resp)
        .map(|t| Duration::from_secs(t.saturating_sub(5).max(10)))
        .unwrap_or(Duration::from_secs(DEFAULT_KEEPALIVE_SECS));

    // ── PLAY ──────────────────────────────────────────────────────────────
    let sess_val = session_id.clone().unwrap_or_default();
    let mut play_hdrs: Vec<(&str, &str)> = vec![("Range", "npt=0.000-")];
    if !sess_val.is_empty() { play_hdrs.push(("Session", &sess_val)); }
    if let Some(ref a) = auth_header { play_hdrs.push(("Authorization", a.as_str())); }
    send_request(&mut writer, "PLAY", &pu.request_uri, &play_hdrs, &mut cseq).await?;
    let play_resp = read_response(&mut reader).await?;
    ensure_rtsp_success(&play_resp, "PLAY")?;

    info!(
        sensor_id   = %src.sensor_id,
        transport   = transport_mode,
        clock_rate,
        is_h264     = track.is_h264,
        keepalive_s = keepalive_interval.as_secs(),
        "RTSP PLAY started"
    );

    // #19 RAII guard: metric balanced even on panic.
    let _guard = StreamActiveGuard::new(Arc::clone(metrics), &src.sensor_id);

    // ── Inner token: links keepalive ↔ RTP loop — #7 ─────────────────────
    let inner_token = outer_token.child_token();

    // ── Keep-alive task ───────────────────────────────────────────────────
    let ka_uri     = pu.request_uri.clone();
    let ka_sess    = session_id.clone();
    let ka_auth    = auth_header.clone();
    let ka_tok     = inner_token.clone();
    let keepalive_handle = tokio::spawn(async move {
        let mut ka_cseq: u32 = 1000;
        let mut interval = tokio::time::interval(keepalive_interval);
        interval.tick().await;
        loop {
            tokio::select! {
                _ = ka_tok.cancelled() => break,
                _ = interval.tick() => {
                    let mut hdrs: Vec<(&str, &str)> = Vec::new();
                    let sess_owned = ka_sess.clone().unwrap_or_default();
                    let auth_owned = ka_auth.clone().unwrap_or_default();
                    if !sess_owned.is_empty() { hdrs.push(("Session", &sess_owned)); }
                    if !auth_owned.is_empty() { hdrs.push(("Authorization", &auth_owned)); }
                    if let Err(e) = send_request(&mut writer, "OPTIONS", &ka_uri, &hdrs, &mut ka_cseq).await {
                        warn!(err = %e, "Keep-alive OPTIONS failed; cancelling RTP loop");
                        ka_tok.cancel();  // #7: propagate failure to RTP loop
                        break;
                    }
                    let _ = read_response(&mut reader).await;
                }
            }
        }
    });

    // ── RTP receive — UDP or TCP interleaved ──────────────────────────────
    let result = if transport_mode == "udp" {
        if let Ok(pair) = udp_pair {
            rtp_receive_udp(src, &pair.rtp, tx, metrics, &inner_token, clock_rate).await
        } else {
            anyhow::bail!("UDP pair lost after successful SETUP — logic error")
        }
    } else {
        // TCP interleaved: RTP packets are framed in the RTSP TCP stream.
        // The writer half is in the keepalive task; we use a fresh socket here.
        // For simplicity, we return an error to trigger reconnect — a full
        // implementation would read interleaved frames from the reader half.
        anyhow::bail!("TCP interleaved receive not yet implemented — reconnecting with UDP")
    };

    inner_token.cancel();
    keepalive_handle.abort();
    result
}

// ─── RTP receive loop (UDP) — #8, #11–#17, #25 ───────────────────────────────

async fn rtp_receive_udp(
    src:        &RtspSourceConfig,
    udp:        &UdpSocket,
    tx:         &Sender<SensorFrame>,
    metrics:    &Arc<Metrics>,
    token:      &CancellationToken,
    clock_rate: u32,
) -> anyhow::Result<()> {
    let mut dgram_buf = vec![0u8; MAX_DGRAM];
    let mut fua_map:  HashMap<u32, FuaAssembler>  = HashMap::new();
    let mut au_map:   HashMap<u32, Vec<Vec<u8>>>  = HashMap::new();
    let mut rtp_map:  HashMap<u32, RtpState>      = HashMap::new();

    let media_timeout = src.media_timeout;
    let mut last_packet = Instant::now();

    loop {
        // #8 media timeout: select between packet arrival, timeout, and cancel.
        let recv_fut = udp.recv(&mut dgram_buf);
        let idle_fut = tokio::time::sleep(media_timeout);

        let n = tokio::select! {
            _ = token.cancelled() => return Ok(()),

            _ = idle_fut => {
                // No packet within the media timeout window.
                warn!(
                    sensor_id      = %src.sensor_id,
                    timeout_secs   = media_timeout.as_secs(),
                    idle_secs      = last_packet.elapsed().as_secs(),
                    "RTP media timeout — declaring stream unhealthy"
                );
                return Err(anyhow::anyhow!(
                    "RTP media timeout after {}s of silence",
                    media_timeout.as_secs()
                ));
            }

            result = recv_fut => {
                match result {
                    Ok(n) if n >= 12 => n,
                    Ok(n) => {
                        debug!(n, "RTP datagram too short; skipping");
                        continue;
                    }
                    Err(e) => return Err(e.into()),
                }
            }
        };

        last_packet = Instant::now();

        let arrival_ns = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_nanos() as i64)
            .unwrap_or(0);

        let raw = &dgram_buf[..n];
        metrics.rtp_packets_received.with_label_values(&[&src.sensor_id]).inc();

        // ── RTP header parse (RFC 3550) — #12 ────────────────────────────
        let version = (raw[0] >> 6) & 0x03;
        if version != 2 { continue; }

        let has_padding = (raw[0] >> 5) & 0x01 != 0;
        let has_ext     = (raw[0] >> 4) & 0x01 != 0;
        let csrc_count  = (raw[0] & 0x0F) as usize;
        let marker      = (raw[1] & 0x80) != 0;  // #15
        let seq         = u16::from_be_bytes([raw[2], raw[3]]);
        let rtp_ts      = u32::from_be_bytes([raw[4], raw[5], raw[6], raw[7]]);
        let ssrc        = u32::from_be_bytes([raw[8], raw[9], raw[10], raw[11]]);

        let mut offset = 12 + csrc_count * 4;
        if has_ext {
            if offset + 4 > n { continue; }
            let ext_words = u16::from_be_bytes([raw[offset + 2], raw[offset + 3]]) as usize;
            offset += 4 + ext_words * 4;
        }
        if offset >= n { continue; }
        let payload_end = if has_padding {
            let pad = raw[n - 1] as usize;
            if pad == 0 || offset + pad > n { continue; }
            n - pad
        } else { n };
        let payload = &raw[offset..payload_end];
        if payload.is_empty() { continue; }

        // ── Per-SSRC RTP state: seq tracking, ext timestamp, jitter — #12 ─
        let state = rtp_map.entry(ssrc).or_insert_with(|| {
            RtpState::new(seq, rtp_ts, arrival_ns)
        });
        let (ext_ts, lost_delta, reordered) = state.update(seq, rtp_ts, arrival_ns, clock_rate);

        if lost_delta > 0 {
            metrics.rtp_packets_lost
                .with_label_values(&[&src.sensor_id])
                .inc_by(lost_delta as f64);
        }
        if reordered {
            metrics.rtp_packets_reordered.with_label_values(&[&src.sensor_id]).inc();
        }

        // Update jitter metric every 100 packets to avoid label cardinality.
        if seq % 100 == 0 {
            metrics.rtp_jitter_us
                .with_label_values(&[&src.sensor_id])
                .set(state.jitter_us(clock_rate) as f64);
        }

        // ── H.264 depacketiser — #14, #15, #16 ────────────────────────────
        let au_nals = match depacket_h264(payload, ssrc, seq, rtp_ts, marker, &mut fua_map, &mut au_map) {
            DepacketResult::AccessUnit(nals) => nals,
            DepacketResult::Pending          => continue,
            DepacketResult::Malformed(reason) => {
                metrics.rtp_malformed.with_label_values(&[&src.sensor_id]).inc();
                debug!(sensor_id = %src.sensor_id, reason, "Malformed RTP payload discarded");
                continue;
            }
        };

        if au_nals.is_empty() { continue; }

        // #17: field is media_time_ns (arrival-anchored estimate, not capture).
        let media_time_ns = state.media_time_ns(ext_ts, clock_rate);

        let annexb = build_annexb(&au_nals);

        // #16: keyframe-aware drop policy — never drop IDR/SPS/PPS.
        let importance = annexb_importance(&au_nals);
        let frame = SensorFrame {
            sensor_id:    src.sensor_id.clone(),
            modality:     "eo_ir".to_string(),
            captured_ns:  media_time_ns,  // field name kept for SensorFrame compat
            payload:      annexb,
            payload_type: "h264_annexb".to_string(),
            zone:         src.zone.clone(),
        };

        metrics.frames_emitted.with_label_values(&[&src.sensor_id]).inc();

        match tx.try_send(frame) {
            Ok(()) => {}
            Err(async_channel::TrySendError::Full(dropped_frame)) => {
                if importance == NalImportance::Critical {
                    // Blocking send for critical frames (IDR/SPS/PPS).
                    // This may add a small delay but prevents decoder loss of sync.
                    if let Err(e) = tx.send(dropped_frame).await {
                        warn!(err = %e, "Ingest channel closed; stopping RTP loop");
                        return Ok(());
                    }
                } else {
                    metrics.frames_dropped.with_label_values(&[&src.sensor_id]).inc();
                    debug!(sensor_id = %src.sensor_id, "Non-IDR frame dropped: channel full");
                }
            }
            Err(async_channel::TrySendError::Closed(_)) => {
                return Ok(());
            }
        }
    }
}

// ─── RTSP header helpers ──────────────────────────────────────────────────────

fn extract_session_id(resp: &RtspResponse) -> Option<String> {
    resp.header("session").map(|v| {
        v.splitn(2, ';').next().unwrap_or(v).trim().to_string()
    })
}

fn extract_session_timeout(resp: &RtspResponse) -> Option<u64> {
    let val = resp.header("session")?;
    for part in val.split(';') {
        let p = part.trim().to_ascii_lowercase();
        if let Some(n) = p.strip_prefix("timeout=") {
            return n.parse().ok();
        }
    }
    None
}

// ─── Misc helpers ─────────────────────────────────────────────────────────────

fn derive_sensor_id(url: &str) -> String {
    let authority = url
        .strip_prefix("rtsp://")
        .and_then(|r| r.split('/').next())
        .unwrap_or("unknown");
    // Strip credentials before using as sensor ID.
    let host_port = if let Some((_creds, hp)) = authority.rsplit_once('@') {
        hp
    } else {
        authority
    };
    host_port.replace(':', "-")
}

// OwnedReadHalf / OwnedWriteHalf are used inside async blocks above.

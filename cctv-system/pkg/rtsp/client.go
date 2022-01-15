// Package rtsp implements a minimal RTSP/1.0 client capable of negotiating
// a unicast RTP session for H.264 video streams.
//
// Supported methods: OPTIONS, DESCRIBE, SETUP, PLAY, TEARDOWN.
// The client speaks plain TCP for RTSP signalling and opens separate UDP
// sockets for RTP (even port) and RTCP (odd port = RTP+1).
//
// # Concurrency contract
//
// A Client is NOT safe for concurrent use. All methods (Dial, Options,
// Describe, Setup, Play, Teardown, Close) must be called from a single
// goroutine. The goroutine returned by Play (readRTPLoop) runs internally
// and must not call any Client methods. Close is the only method safe to
// call from a different goroutine after Play has been started; it signals
// readRTPLoop to exit by closing the UDP socket.
package rtsp

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultDialTimeout  = 10 * time.Second
	defaultReadTimeout  = 30 * time.Second
	defaultWriteTimeout = 10 * time.Second
	rtspVersion         = "RTSP/1.0"
	userAgent           = "SENTINEL-CCTV/1.0"
	maxResponseSize     = 1 << 16 // 64 KiB
)

// Client is a single-stream RTSP client (not goroutine-safe; see package doc).
type Client struct {
	rawURL  string
	parsed  *url.URL
	conn    net.Conn
	reader  *bufio.Reader
	cseq    atomic.Int64
	session string // RTSP Session header value (stripped of timeout parameter)

	// RTP + RTCP UDP sockets allocated during Setup.
	rtpConn  *net.UDPConn
	rtcpConn *net.UDPConn
	rtpPort  int
}

// Response is a parsed RTSP response.
// If a server sends the same header more than once, all values are preserved
// in slice order under the lowercased key in Headers.
type Response struct {
	StatusCode int
	Status     string
	// Headers maps lowercased header name → ordered list of values.
	Headers map[string][]string
	Body    []byte
}

// Header returns the first value for the given header name (case-insensitive),
// or "" if not present.
func (r *Response) Header(name string) string {
	vals := r.Headers[strings.ToLower(name)]
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

// NewClient creates an un-connected client for the given RTSP URL.
func NewClient(rawURL string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("rtsp: invalid URL %q: %w", rawURL, err)
	}
	if u.Scheme != "rtsp" {
		return nil, fmt.Errorf("rtsp: unsupported scheme %q (want rtsp)", u.Scheme)
	}
	return &Client{rawURL: rawURL, parsed: u}, nil
}

// Dial establishes the TCP control connection to the RTSP server.
func (c *Client) Dial() error {
	host := c.parsed.Host
	if !strings.Contains(host, ":") {
		host += ":554"
	}
	conn, err := net.DialTimeout("tcp", host, defaultDialTimeout)
	if err != nil {
		return fmt.Errorf("rtsp: dial %s: %w", host, err)
	}
	c.conn = conn
	c.reader = bufio.NewReaderSize(conn, maxResponseSize)
	return nil
}

// Options sends an OPTIONS request and returns the supported methods.
func (c *Client) Options() ([]string, error) {
	resp, err := c.request("OPTIONS", c.rawURL, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("rtsp: OPTIONS returned %d %s", resp.StatusCode, resp.Status)
	}
	public := resp.Header("public")
	if public == "" {
		return nil, nil
	}
	parts := strings.Split(public, ",")
	methods := make([]string, 0, len(parts))
	for _, p := range parts {
		methods = append(methods, strings.TrimSpace(p))
	}
	return methods, nil
}

// Describe sends a DESCRIBE request and returns the parsed SDP.
func (c *Client) Describe() (*SDPInfo, error) {
	headers := map[string]string{"Accept": "application/sdp"}
	resp, err := c.request("DESCRIBE", c.rawURL, headers)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 401 {
		return nil, fmt.Errorf("rtsp: DESCRIBE requires authentication (401)")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("rtsp: DESCRIBE returned %d %s", resp.StatusCode, resp.Status)
	}
	sdp, err := ParseSDP(string(resp.Body))
	if err != nil {
		return nil, fmt.Errorf("rtsp: SDP parse error: %w", err)
	}
	return sdp, nil
}

// Setup negotiates the transport for the given control URL (from SDP).
// It allocates a local UDP port pair (RTP even, RTCP = RTP+1) and requests
// unicast delivery. Returns the server-assigned RTP port if available.
func (c *Client) Setup(controlURL string) (serverRTPPort int, err error) {
	// Allocate the RTP socket on an ephemeral port.
	laddr, err := net.ResolveUDPAddr("udp4", ":0")
	if err != nil {
		return 0, fmt.Errorf("rtsp: resolve UDP addr: %w", err)
	}
	rtpConn, err := net.ListenUDP("udp4", laddr)
	if err != nil {
		return 0, fmt.Errorf("rtsp: open RTP socket: %w", err)
	}
	rtpPort := rtpConn.LocalAddr().(*net.UDPAddr).Port

	// RFC 3550 §11: RTCP port must be RTP port + 1.
	// Try rtpPort+1 first; if already in use, retry with a fresh RTP port.
	rtcpAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf(":%d", rtpPort+1))
	if err != nil {
		rtpConn.Close()
		return 0, fmt.Errorf("rtsp: resolve RTCP addr: %w", err)
	}
	rtcpConn, err := net.ListenUDP("udp4", rtcpAddr)
	if err != nil {
		// Port N+1 is taken; close RTP and let the OS pick a new pair.
		rtpConn.Close()
		return c.allocAndSetup(controlURL)
	}

	c.rtpConn = rtpConn
	c.rtcpConn = rtcpConn
	c.rtpPort = rtpPort
	return c.sendSetup(controlURL, rtpPort, rtpPort+1)
}

// allocAndSetup is a fallback that lets the OS pick both ports independently,
// then tries SETUP with the resulting pair (RTCP may not be port+1).
func (c *Client) allocAndSetup(controlURL string) (int, error) {
	rtp, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return 0, fmt.Errorf("rtsp: open RTP socket (retry): %w", err)
	}
	rtcp, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		rtp.Close()
		return 0, fmt.Errorf("rtsp: open RTCP socket (retry): %w", err)
	}
	c.rtpConn = rtp
	c.rtcpConn = rtcp
	c.rtpPort = rtp.LocalAddr().(*net.UDPAddr).Port
	rtcpPort := rtcp.LocalAddr().(*net.UDPAddr).Port
	return c.sendSetup(controlURL, c.rtpPort, rtcpPort)
}

func (c *Client) sendSetup(controlURL string, rtpPort, rtcpPort int) (int, error) {
	transport := fmt.Sprintf("RTP/AVP;unicast;client_port=%d-%d", rtpPort, rtcpPort)
	resp, err := c.request("SETUP", resolveControl(c.rawURL, controlURL),
		map[string]string{"Transport": transport})
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("rtsp: SETUP returned %d %s", resp.StatusCode, resp.Status)
	}
	if s := resp.Header("session"); s != "" {
		c.session = strings.SplitN(s, ";", 2)[0]
	}
	serverPort := 0
	if t := resp.Header("transport"); t != "" {
		serverPort = parseServerRTPPort(t)
	}
	return serverPort, nil
}

// Play sends PLAY and returns a channel on which raw RTP packets are delivered.
// The channel is closed when the UDP socket is closed or an error occurs.
// bufSize controls the channel buffer depth.
func (c *Client) Play(bufSize int) (<-chan []byte, error) {
	resp, err := c.request("PLAY", c.rawURL, map[string]string{"Range": "npt=0.000-"})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("rtsp: PLAY returned %d %s", resp.StatusCode, resp.Status)
	}
	ch := make(chan []byte, bufSize)
	go c.readRTPLoop(ch)
	// Start a goroutine to drain RTCP; we don't process reports but we must
	// read the socket to prevent the kernel buffer from filling.
	if c.rtcpConn != nil {
		go c.drainRTCP()
	}
	return ch, nil
}

// Teardown gracefully ends the RTSP session.
func (c *Client) Teardown() error {
	if c.conn == nil {
		return nil
	}
	_, err := c.request("TEARDOWN", c.rawURL, nil)
	return err
}

// Close releases all resources: RTSP TCP connection, RTP and RTCP UDP sockets.
// Safe to call from any goroutine.
func (c *Client) Close() {
	if c.rtpConn != nil {
		_ = c.rtpConn.Close()
	}
	if c.rtcpConn != nil {
		_ = c.rtcpConn.Close()
	}
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func (c *Client) request(method, uri string, extra map[string]string) (*Response, error) {
	if c.conn == nil {
		return nil, fmt.Errorf("rtsp: not connected")
	}
	seq := c.cseq.Add(1)

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %s %s\r\n", method, uri, rtspVersion)
	fmt.Fprintf(&sb, "CSeq: %d\r\n", seq)
	fmt.Fprintf(&sb, "User-Agent: %s\r\n", userAgent)
	if c.session != "" {
		fmt.Fprintf(&sb, "Session: %s\r\n", c.session)
	}
	for k, v := range extra {
		fmt.Fprintf(&sb, "%s: %s\r\n", k, v)
	}
	sb.WriteString("\r\n")

	_ = c.conn.SetWriteDeadline(time.Now().Add(defaultWriteTimeout))
	if _, err := io.WriteString(c.conn, sb.String()); err != nil {
		return nil, fmt.Errorf("rtsp: write %s: %w", method, err)
	}

	_ = c.conn.SetReadDeadline(time.Now().Add(defaultReadTimeout))
	return c.readResponse()
}

func (c *Client) readResponse() (*Response, error) {
	statusLine, err := c.reader.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("rtsp: read status line: %w", err)
	}
	statusLine = strings.TrimSpace(statusLine)
	parts := strings.SplitN(statusLine, " ", 3)
	if len(parts) < 3 {
		return nil, fmt.Errorf("rtsp: malformed status line: %q", statusLine)
	}
	code, err := strconv.Atoi(parts[1])
	if err != nil {
		return nil, fmt.Errorf("rtsp: invalid status code %q", parts[1])
	}

	// Use []string values to preserve duplicate headers (RFC 2616 §4.2).
	headers := make(map[string][]string)
	contentLength := 0
	for {
		line, err := c.reader.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("rtsp: read header: %w", err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		headers[key] = append(headers[key], val)
		if key == "content-length" {
			contentLength, _ = strconv.Atoi(val)
		}
	}

	var body []byte
	if contentLength > 0 {
		body = make([]byte, contentLength)
		if _, err := io.ReadFull(c.reader, body); err != nil {
			return nil, fmt.Errorf("rtsp: read body: %w", err)
		}
	}

	return &Response{
		StatusCode: code,
		Status:     parts[2],
		Headers:    headers,
		Body:       body,
	}, nil
}

func (c *Client) readRTPLoop(ch chan<- []byte) {
	defer close(ch)
	buf := make([]byte, 65535)
	for {
		_ = c.rtpConn.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, _, err := c.rtpConn.ReadFromUDP(buf)
		if err != nil {
			return // normal shutdown when socket is closed
		}
		if n < 12 {
			continue // too small for a valid RTP header
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		select {
		case ch <- pkt:
		default:
			// drop packet under back-pressure; consumer is too slow
		}
	}
}

// drainRTCP reads and discards RTCP packets so the kernel buffer never fills.
// A production implementation would parse RR/SR for quality metrics.
func (c *Client) drainRTCP() {
	buf := make([]byte, 1500)
	for {
		_ = c.rtcpConn.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, _, err := c.rtcpConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
	}
}

// resolveControl returns an absolute RTSP URL for the given control attribute.
// It correctly handles absolute URLs, relative paths, and the wildcard "*".
func resolveControl(base, control string) string {
	if control == "" || control == "*" {
		return base
	}
	if strings.HasPrefix(control, "rtsp://") || strings.HasPrefix(control, "rtsps://") {
		return control
	}
	// Use url.Parse + ResolveReference for correct RFC 3986 resolution.
	b, err := url.Parse(base)
	if err != nil {
		// Fallback: naive concatenation.
		return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(control, "/")
	}
	ref, err := url.Parse(control)
	if err != nil {
		return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(control, "/")
	}
	return b.ResolveReference(ref).String()
}

// parseServerRTPPort extracts the server RTP port from a Transport header value.
// e.g. "RTP/AVP;unicast;client_port=12000-12001;server_port=45000-45001" → 45000
func parseServerRTPPort(transport string) int {
	for _, field := range strings.Split(transport, ";") {
		field = strings.TrimSpace(field)
		if strings.HasPrefix(field, "server_port=") {
			ports := strings.TrimPrefix(field, "server_port=")
			parts := strings.SplitN(ports, "-", 2)
			if p, err := strconv.Atoi(parts[0]); err == nil {
				return p
			}
		}
	}
	return 0
}

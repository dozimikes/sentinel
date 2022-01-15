// Package camera manages RTSP stream lifecycle, H.264 reassembly and
// reconnection with exponential backoff.
package camera

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/rtsp"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// StreamStatus represents the current lifecycle state of a stream.
type StreamStatus string

const (
	StatusIdle         StreamStatus = "idle"
	StatusConnecting   StreamStatus = "connecting"
	StatusStreaming    StreamStatus = "streaming"
	StatusReconnecting StreamStatus = "reconnecting"
	StatusStopped      StreamStatus = "stopped"
	StatusError        StreamStatus = "error"
)

// FrameSink is called for every complete, Annex-B encoded H.264 access unit.
// Implementations must be non-blocking; heavy work must be dispatched to a
// separate goroutine inside the sink. The sink must not retain the annexB
// slice beyond the call; copy if needed.
type FrameSink func(cameraID string, annexB []byte, pts time.Duration)

// StreamConfig holds per-stream operational parameters.
type StreamConfig struct {
	CameraID   string
	RTSPURL    string
	BufferSize int

	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	BackoffFactor  float64 // typically 2.0
	JitterFraction float64 // 0.0–1.0

	Sink FrameSink
}

// streamStats holds per-stream counters as atomics so the hot RTP path never
// takes the stream mutex just to increment a number.
type streamStats struct {
	PacketsReceived uint64
	PacketsDropped  uint64
	FramesDecoded   uint64
	DecodeErrors    uint64
	BytesReceived   uint64
}

// StreamStats is the exported snapshot returned by Stats().
type StreamStats struct {
	PacketsReceived uint64
	PacketsDropped  uint64
	FramesDecoded   uint64
	DecodeErrors    uint64
	BytesReceived   uint64
}

// Stream manages a single RTSP camera stream end-to-end.
type Stream struct {
	cfg StreamConfig
	log *zap.Logger

	// mu protects status, lastError, connectedAt and fuaBuf.
	// It is NEVER held while calling methods on the rtsp.Client.
	mu          sync.RWMutex
	status      StreamStatus
	lastError   error
	connectedAt time.Time

	// stats uses atomics — no mutex needed on the hot path.
	stats streamStats

	cancelFn context.CancelFunc
	done     chan struct{}

	// fuaBuf accumulates FU-A fragments keyed by SSRC.
	fuaBuf map[uint32]*fuaAssembler
}

// NewStream creates a Stream but does not start it.
func NewStream(cfg StreamConfig) *Stream {
	if cfg.BufferSize <= 0 {
		cfg.BufferSize = 512
	}
	if cfg.InitialBackoff <= 0 {
		cfg.InitialBackoff = 2 * time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 120 * time.Second
	}
	if cfg.BackoffFactor < 1 {
		cfg.BackoffFactor = 2.0
	}
	if cfg.JitterFraction <= 0 {
		cfg.JitterFraction = 0.2
	}
	return &Stream{
		cfg:    cfg,
		log:    utils.Named("camera.stream").With(zap.String("camera_id", cfg.CameraID)),
		status: StatusIdle,
		done:   make(chan struct{}),
		fuaBuf: make(map[uint32]*fuaAssembler),
	}
}

// Start launches the stream processing loop. Idempotent.
func (s *Stream) Start(ctx context.Context) {
	s.mu.Lock()
	if s.status != StatusIdle && s.status != StatusStopped && s.status != StatusError {
		s.mu.Unlock()
		return
	}
	ctx, s.cancelFn = context.WithCancel(ctx)
	s.status = StatusConnecting
	s.done = make(chan struct{})
	s.mu.Unlock()

	go s.processLoop(ctx)
}

// Stop signals shutdown and blocks until the loop exits.
func (s *Stream) Stop() {
	s.mu.Lock()
	fn := s.cancelFn
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
	<-s.done
}

// Status returns the current status and last error.
func (s *Stream) Status() (StreamStatus, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status, s.lastError
}

// Stats returns an atomic snapshot of the runtime counters.
func (s *Stream) Stats() StreamStats {
	return StreamStats{
		PacketsReceived: atomic.LoadUint64(&s.stats.PacketsReceived),
		PacketsDropped:  atomic.LoadUint64(&s.stats.PacketsDropped),
		FramesDecoded:   atomic.LoadUint64(&s.stats.FramesDecoded),
		DecodeErrors:    atomic.LoadUint64(&s.stats.DecodeErrors),
		BytesReceived:   atomic.LoadUint64(&s.stats.BytesReceived),
	}
}

// ConnectedAt returns when the stream last successfully connected.
func (s *Stream) ConnectedAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connectedAt
}

// ---------------------------------------------------------------------------
// Core processing loop with exponential backoff reconnection
// ---------------------------------------------------------------------------

func (s *Stream) processLoop(ctx context.Context) {
	defer close(s.done)
	defer s.setStatus(StatusStopped, nil)

	backoff := s.cfg.InitialBackoff

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		s.setStatus(StatusConnecting, nil)
		s.log.Info("connecting to RTSP stream", zap.String("url", s.cfg.RTSPURL))

		err := s.runSession(ctx)
		if err == nil || ctx.Err() != nil {
			return // clean stop
		}

		s.setStatus(StatusReconnecting, err)
		s.log.Warn("stream error; will reconnect",
			zap.Error(err),
			zap.Duration("backoff", backoff),
		)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}

		backoff = s.nextBackoff(backoff)
	}
}

func (s *Stream) runSession(ctx context.Context) error {
	client, err := rtsp.NewClient(s.cfg.RTSPURL)
	if err != nil {
		return fmt.Errorf("build client: %w", err)
	}
	if err := client.Dial(); err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer client.Close()

	sdp, err := client.Describe()
	if err != nil {
		return fmt.Errorf("describe: %w", err)
	}
	track, err := sdp.VideoTrack()
	if err != nil {
		return fmt.Errorf("no video track: %w", err)
	}
	if _, err := client.Setup(track.Control); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	rtpCh, err := client.Play(s.cfg.BufferSize)
	if err != nil {
		return fmt.Errorf("play: %w", err)
	}

	s.setStatus(StatusStreaming, nil)
	s.mu.Lock()
	s.connectedAt = time.Now()
	s.fuaBuf = make(map[uint32]*fuaAssembler) // reset reassembly state
	s.mu.Unlock()

	s.log.Info("RTSP stream active",
		zap.String("codec", track.Codec),
		zap.Int("clock_rate", track.ClockRate),
	)
	return s.readRTPLoop(ctx, rtpCh, track.ClockRate)
}

// ---------------------------------------------------------------------------
// RTP read loop
// ---------------------------------------------------------------------------

func (s *Stream) readRTPLoop(ctx context.Context, rtpCh <-chan []byte, clockRate int) error {
	if clockRate <= 0 {
		clockRate = 90000
	}

	// Extended timestamp tracking for uint32 wrap-around (wraps ~every 13 h).
	var prevTS uint32
	var tsOffset uint64

	for {
		select {
		case <-ctx.Done():
			return nil
		case raw, ok := <-rtpCh:
			if !ok {
				return fmt.Errorf("RTP channel closed unexpectedly")
			}

			atomic.AddUint64(&s.stats.PacketsReceived, 1)
			atomic.AddUint64(&s.stats.BytesReceived, uint64(len(raw)))

			var pkt rtp.Packet
			if err := pkt.Unmarshal(raw); err != nil {
				atomic.AddUint64(&s.stats.DecodeErrors, 1)
				continue
			}

			// Detect uint32 timestamp wrap-around.
			if pkt.Timestamp < prevTS && prevTS-pkt.Timestamp > 1<<31 {
				tsOffset += 1 << 32
			}
			prevTS = pkt.Timestamp
			extTS := tsOffset + uint64(pkt.Timestamp)

			nalUnits, err := s.extractH264FromRTP(&pkt)
			if err != nil {
				atomic.AddUint64(&s.stats.DecodeErrors, 1)
				s.log.Debug("H.264 extract error", zap.Error(err))
				continue
			}
			if len(nalUnits) == 0 {
				continue
			}

			annexB := buildAnnexB(nalUnits)
			atomic.AddUint64(&s.stats.FramesDecoded, 1)

			if s.cfg.Sink != nil {
				pts := extendedTSDuration(extTS, uint64(clockRate))
				s.cfg.Sink(s.cfg.CameraID, annexB, pts)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// H.264 RTP payload demultiplexing (RFC 6184)
// ---------------------------------------------------------------------------

func (s *Stream) extractH264FromRTP(pkt *rtp.Packet) ([][]byte, error) {
	payload := pkt.Payload
	if len(payload) == 0 {
		return nil, nil
	}
	naluType := payload[0] & 0x1F

	switch {
	case naluType >= 1 && naluType <= 23:
		nal := make([]byte, len(payload))
		copy(nal, payload)
		return [][]byte{nal}, nil
	case naluType == 24:
		return parseSTAPA(payload[1:])
	case naluType == 28:
		return s.parseFUA(pkt)
	default:
		return nil, fmt.Errorf("unsupported NAL type %d", naluType)
	}
}

func parseSTAPA(data []byte) ([][]byte, error) {
	var nalus [][]byte
	for len(data) > 0 {
		if len(data) < 2 {
			return nalus, fmt.Errorf("STAP-A: truncated size field")
		}
		size := int(binary.BigEndian.Uint16(data[:2]))
		data = data[2:]
		if size == 0 || size > len(data) {
			return nalus, fmt.Errorf("STAP-A: invalid NAL size %d (remaining %d)", size, len(data))
		}
		nal := make([]byte, size)
		copy(nal, data[:size])
		nalus = append(nalus, nal)
		data = data[size:]
	}
	return nalus, nil
}

// fuaAssembler accumulates FU-A fragments for a single NAL unit.
type fuaAssembler struct {
	buf     []byte
	started bool
}

// parseFUA reassembles FU-A fragmented NAL units.
//
// Lock discipline: acquire s.mu once at the top, hold for the entire function,
// release on every exit path. This eliminates the double-lock bug where the
// start+end single-fragment path would release and re-acquire mid-function.
func (s *Stream) parseFUA(pkt *rtp.Packet) ([][]byte, error) {
	payload := pkt.Payload
	if len(payload) < 2 {
		return nil, fmt.Errorf("FU-A: packet too short (%d bytes)", len(payload))
	}

	fuHeader := payload[1]
	startBit := (fuHeader & 0x80) != 0
	endBit := (fuHeader & 0x40) != 0
	nalType := fuHeader & 0x1F
	nalHeader := (payload[0] & 0xE0) | nalType
	fragment := payload[2:]

	ssrc := pkt.SSRC

	s.mu.Lock()
	defer s.mu.Unlock()

	asm, exists := s.fuaBuf[ssrc]
	if !exists {
		asm = &fuaAssembler{}
		s.fuaBuf[ssrc] = asm
	}

	if startBit {
		if exists && asm.started {
			s.log.Debug("FU-A: discarding stale assembly on new Start",
				zap.Uint32("ssrc", ssrc))
		}
		asm.buf = make([]byte, 0, 1+len(fragment)+512)
		asm.buf = append(asm.buf, nalHeader)
		asm.buf = append(asm.buf, fragment...)
		asm.started = true

		if endBit {
			// Single-fragment FU-A (uncommon but valid).
			nal := make([]byte, len(asm.buf))
			copy(nal, asm.buf)
			asm.started = false
			asm.buf = nil
			return [][]byte{nal}, nil
		}
		return nil, nil
	}

	// Middle or end fragment — must have seen a Start already.
	if !asm.started {
		return nil, fmt.Errorf("FU-A: continuation without Start (ssrc=%d)", ssrc)
	}

	asm.buf = append(asm.buf, fragment...)

	if endBit {
		nal := make([]byte, len(asm.buf))
		copy(nal, asm.buf)
		asm.started = false
		asm.buf = nil
		return [][]byte{nal}, nil
	}
	return nil, nil
}

// ---------------------------------------------------------------------------
// Annex-B helpers
// ---------------------------------------------------------------------------

var annexBStartCode = []byte{0x00, 0x00, 0x00, 0x01}

func buildAnnexB(nalus [][]byte) []byte {
	total := 0
	for _, n := range nalus {
		total += 4 + len(n)
	}
	buf := make([]byte, 0, total)
	for _, n := range nalus {
		buf = append(buf, annexBStartCode...)
		buf = append(buf, n...)
	}
	return buf
}

// extendedTSDuration converts a 64-bit extended RTP timestamp to a Duration,
// correctly handling uint32 wrap-around over long streams.
func extendedTSDuration(extTS, clockRate uint64) time.Duration {
	if clockRate == 0 {
		return 0
	}
	secs := extTS / clockRate
	frac := extTS % clockRate
	return time.Duration(secs)*time.Second +
		time.Duration(frac*uint64(time.Second)/clockRate)
}

// ---------------------------------------------------------------------------
// Backoff
// ---------------------------------------------------------------------------

func (s *Stream) nextBackoff(current time.Duration) time.Duration {
	next := time.Duration(math.Min(
		float64(current)*s.cfg.BackoffFactor,
		float64(s.cfg.MaxBackoff),
	))
	if s.cfg.JitterFraction > 0 {
		jitter := time.Duration(float64(next) * s.cfg.JitterFraction * rand.Float64()) //nolint:gosec
		next += jitter
	}
	return next
}

func (s *Stream) setStatus(st StreamStatus, err error) {
	s.mu.Lock()
	s.status = st
	s.lastError = err
	s.mu.Unlock()
}

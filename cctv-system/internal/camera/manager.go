package camera

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// CameraRecord holds the registration details for a camera.
type CameraRecord struct {
	ID       string
	Name     string
	Location string
	RTSPURL  string
	Enabled  bool
}

// StreamEntry combines a camera record with its running stream.
type StreamEntry struct {
	Camera CameraRecord
	Stream *Stream
}

// Manager supervises all registered camera streams.
//
// # Locking discipline
//
// Manager.mu guards the `streams` map only. It is NEVER held while calling
// any method on a Stream (Stream has its own mutex). To avoid data races on
// StreamEntry.Camera, UpdateStatus snapshots a full copy of the CameraRecord
// value (not a pointer) while holding the read lock, then releases the lock
// before calling into the stream.
//
// The monitoring loop lives in main.go (runMonitoringCycle). The Manager
// itself does not run a ticker loop — doing so from two places caused
// duplicate Prometheus gauge updates and unclear ownership.
type Manager struct {
	cfg     *config.Config
	log     *zap.Logger
	metrics *utils.Metrics

	mu      sync.RWMutex
	streams map[string]*StreamEntry

	sink   FrameSink
	ctx    context.Context
	cancel context.CancelFunc
}

// NewManager creates a Manager. Call Start to accept the background context.
func NewManager(cfg *config.Config, metrics *utils.Metrics, sink FrameSink) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		cfg:     cfg,
		log:     utils.Named("camera.manager"),
		metrics: metrics,
		streams: make(map[string]*StreamEntry),
		sink:    sink,
		ctx:     ctx,
		cancel:  cancel,
	}
}

// Start is a no-op kept for API compatibility. The manager no longer runs its
// own ticker loop; health-check duties belong to main.go's monitoring cycle.
func (m *Manager) Start() {}

// Stop cancels the manager context and stops all streams concurrently.
func (m *Manager) Stop() {
	m.cancel()

	m.mu.RLock()
	streams := make([]*Stream, 0, len(m.streams))
	for _, e := range m.streams {
		if e.Stream != nil {
			streams = append(streams, e.Stream)
		}
	}
	m.mu.RUnlock()

	var wg sync.WaitGroup
	for _, s := range streams {
		wg.Add(1)
		go func(s *Stream) {
			defer wg.Done()
			s.Stop()
		}(s)
	}
	wg.Wait()
	m.log.Info("manager stopped; all streams shut down")
}

// AddCamera registers a camera and starts its stream if enabled.
func (m *Manager) AddCamera(cam CameraRecord) error {
	m.mu.Lock()
	if _, exists := m.streams[cam.ID]; exists {
		m.mu.Unlock()
		return fmt.Errorf("manager: camera %q already registered", cam.ID)
	}
	entry := &StreamEntry{Camera: cam}
	if cam.Enabled {
		entry.Stream = m.newStream(cam)
	}
	m.streams[cam.ID] = entry
	m.mu.Unlock()

	if entry.Stream != nil {
		entry.Stream.Start(m.ctx)
		m.metrics.StreamsTotal.Inc()
		m.metrics.StreamsActive.Inc()
		m.log.Info("camera added and stream started", zap.String("id", cam.ID))
	} else {
		m.log.Info("camera added (disabled)", zap.String("id", cam.ID))
	}
	return nil
}

// RemoveCamera stops and unregisters a camera.
func (m *Manager) RemoveCamera(id string) error {
	m.mu.Lock()
	entry, ok := m.streams[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("manager: camera %q not found", id)
	}
	delete(m.streams, id)
	m.mu.Unlock()

	if entry.Stream != nil {
		entry.Stream.Stop()
		m.metrics.StreamsActive.Dec()
	}
	m.log.Info("camera removed", zap.String("id", id))
	return nil
}

// EnableCamera starts the stream for a disabled camera.
func (m *Manager) EnableCamera(id string) error {
	m.mu.Lock()
	entry, ok := m.streams[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("manager: camera %q not found", id)
	}
	if entry.Stream != nil {
		m.mu.Unlock()
		return fmt.Errorf("manager: camera %q stream already running", id)
	}
	stream := m.newStream(entry.Camera)
	entry.Stream = stream
	entry.Camera.Enabled = true
	m.mu.Unlock()

	stream.Start(m.ctx)
	m.metrics.StreamsTotal.Inc()
	m.metrics.StreamsActive.Inc()
	m.log.Info("camera enabled", zap.String("id", id))
	return nil
}

// DisableCamera stops the stream for a camera without removing it.
func (m *Manager) DisableCamera(id string) error {
	m.mu.Lock()
	entry, ok := m.streams[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("manager: camera %q not found", id)
	}
	stream := entry.Stream
	entry.Stream = nil
	entry.Camera.Enabled = false
	m.mu.Unlock()

	if stream != nil {
		stream.Stop()
		m.metrics.StreamsActive.Dec()
	}
	m.log.Info("camera disabled", zap.String("id", id))
	return nil
}

// StreamStatusInfo is a read-only snapshot of a camera's current state.
type StreamStatusInfo struct {
	CameraID    string
	Name        string
	Enabled     bool
	Status      StreamStatus
	LastError   string
	Stats       StreamStats
	ConnectedAt time.Time
}

// UpdateStatus returns a snapshot of every camera's state.
//
// Safe locking: under the read lock we copy the full CameraRecord value and
// the *Stream pointer. We release the lock before calling any Stream methods,
// so Stream.mu is never acquired while Manager.mu is held.
func (m *Manager) UpdateStatus() map[string]StreamStatusInfo {
	type snapshot struct {
		cam    CameraRecord // value copy, not a pointer
		stream *Stream
	}

	m.mu.RLock()
	snaps := make([]snapshot, 0, len(m.streams))
	for _, e := range m.streams {
		snaps = append(snaps, snapshot{cam: e.Camera, stream: e.Stream})
	}
	m.mu.RUnlock()

	result := make(map[string]StreamStatusInfo, len(snaps))
	for _, sn := range snaps {
		info := StreamStatusInfo{
			CameraID: sn.cam.ID,
			Name:     sn.cam.Name,
			Enabled:  sn.cam.Enabled,
		}
		if sn.stream != nil {
			status, err := sn.stream.Status()
			info.Status = status
			if err != nil {
				info.LastError = err.Error()
			}
			info.Stats = sn.stream.Stats()
			info.ConnectedAt = sn.stream.ConnectedAt()
		} else {
			info.Status = StatusIdle
		}
		result[sn.cam.ID] = info
	}
	return result
}

// ListCameras returns all registered camera records.
func (m *Manager) ListCameras() []CameraRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]CameraRecord, 0, len(m.streams))
	for _, e := range m.streams {
		out = append(out, e.Camera) // value copy
	}
	return out
}

// newStream builds a Stream from a CameraRecord using manager-wide config.
func (m *Manager) newStream(cam CameraRecord) *Stream {
	return NewStream(StreamConfig{
		CameraID:       cam.ID,
		RTSPURL:        cam.RTSPURL,
		BufferSize:     m.cfg.RTSP.BufferSize,
		InitialBackoff: m.cfg.RTSP.InitialReconnectInterval,
		MaxBackoff:     m.cfg.RTSP.MaxReconnectInterval,
		BackoffFactor:  2.0,
		JitterFraction: 0.2,
		Sink:           m.sink,
	})
}

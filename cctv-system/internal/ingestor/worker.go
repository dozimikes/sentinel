// Package ingestor implements a thin RTSP aggregation layer that sits on top
// of camera.Stream and camera.Manager.
//
// The StreamManager in this package is deliberately minimal — it delegates
// all RTSP lifecycle, backoff, and H.264 reassembly to the camera package
// (which contains the correct, production-grade implementation).  The only
// responsibilities retained here are:
//
//   - Accepting a flat list of IP addresses and constructing camera.CameraRecord
//     objects for each one, then registering them with the camera.Manager.
//   - Exposing a health-check loop that logs stale/offline streams and updates
//     Prometheus gauges.
//   - Providing a clean DisconnectAll path for signal-based shutdown.
//
// FU-A reassembly, Annex-B construction, exponential backoff, and all per-stream
// locking are owned by camera.Stream — not duplicated here.
package ingestor

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Ingestor wraps camera.Manager with a convenience API for bulk IP-list
// registration and periodic health logging.
type Ingestor struct {
	manager *camera.Manager
	log     *zap.Logger
	metrics *utils.Metrics
}

// New creates an Ingestor backed by the given camera.Manager.
func New(manager *camera.Manager, metrics *utils.Metrics) *Ingestor {
	return &Ingestor{
		manager: manager,
		log:     utils.Named("ingestor"),
		metrics: metrics,
	}
}

// ConnectCCTVs registers a camera for every IP in the list and starts streaming.
// Already-registered cameras are skipped (idempotent).
// streamID is derived as "CAM-NNN" from the slice index.
func (ing *Ingestor) ConnectCCTVs(ips []string, port int, sink camera.FrameSink) error {
	ing.log.Info("initialising CCTV aggregation layer",
		zap.Int("count", len(ips)))

	for i, ip := range ips {
		id := fmt.Sprintf("CAM-%03d", i)
		rec := camera.CameraRecord{
			ID:      id,
			Name:    fmt.Sprintf("Camera %d", i),
			RTSPURL: fmt.Sprintf("rtsp://%s:%d/h264", ip, port),
			Enabled: true,
		}
		if err := ing.manager.AddCamera(rec); err != nil {
			// Log but continue — idempotent registration of other cameras should succeed.
			ing.log.Warn("add camera failed",
				zap.String("id", id),
				zap.Error(err),
			)
		}
	}
	return nil
}

// DisconnectAll stops every active stream registered through this ingestor.
func (ing *Ingestor) DisconnectAll() {
	ing.manager.Stop()
	ing.log.Info("all streams stopped")
}

// RunHealthLoop logs stream health on every tick until ctx is cancelled.
// Call in a goroutine.
func (ing *Ingestor) RunHealthLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			statuses := ing.manager.UpdateStatus()
			active := 0
			for _, info := range statuses {
				if info.Status == camera.StatusStreaming {
					active++
					continue
				}
				switch {
				case info.Status != camera.StatusStreaming && info.Status != camera.StatusConnecting:
					ing.log.Warn("health: camera OFFLINE",
						zap.String("id", info.CameraID),
						zap.String("status", string(info.Status)),
						zap.String("last_error", info.LastError),
					)
				default:
					// Stream is connecting or streaming — log at debug only.
					ing.log.Debug("health: camera OK",
						zap.String("id", info.CameraID),
						zap.String("status", string(info.Status)),
					)
				}
			}
			ing.metrics.StreamsActive.Set(float64(active))
		}
	}
}

// RunStandalone is a convenience entry point for running the ingestor as a
// standalone process (e.g. in integration tests or the legacy cctv-system binary).
// It blocks until SIGINT or SIGTERM is received, then shuts down cleanly.
//
// cameraIPs is the list of camera IP addresses to connect to.
// port is the RTSP port (typically 554).
// cfg is the application config used to construct the camera.Manager.
func RunStandalone(cameraIPs []string, port int, cfg *config.Config) {
	log := utils.InitLogger(cfg.Log.Level, cfg.Log.JSON)
	defer func() { _ = log.Sync() }()

	metrics := utils.NewMetrics("cctv")

	// Sink: hand frames off to downstream pipeline.  In standalone mode this
	// is a no-op — integrate with pipeline.FramePipeline.FrameSink() in the
	// real binary.
	sink := camera.FrameSink(func(cameraID string, annexB []byte, pts time.Duration) {
		_ = cameraID
		_ = annexB
		_ = pts
	})

	manager := camera.NewManager(cfg, metrics, sink)
	manager.Start()

	ing := New(manager, metrics)
	if err := ing.ConnectCCTVs(cameraIPs, port, sink); err != nil {
		log.Fatal("ConnectCCTVs failed", zap.Error(err))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go ing.RunHealthLoop(ctx, 10*time.Second)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	sig := <-quit
	log.Info("shutdown signal received", zap.String("signal", sig.String()))
	cancel()
	ing.DisconnectAll()
	log.Info("CCTV ingestor stopped cleanly")
}

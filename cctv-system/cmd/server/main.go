// Command server is the SENTINEL CCTV backend entry point.
//
// Startup sequence:
//  1. Load .env and parse config
//  2. Initialise logger and Prometheus metrics
//  3. Connect to PostgreSQL and Redis
//  4. Build the WebSocket hub
//  5. Build the camera manager with a frame sink wired to analytics
//  6. Seed cameras from the database
//  7. Start the HTTP server
//  8. Run the monitoring loop (single location — no duplicate ticker)
//  9. Block on OS signal; drain all subsystems on shutdown
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/analytics"
	"github.com/survetic/sentinel/cctv-system/internal/api"
	"github.com/survetic/sentinel/cctv-system/internal/auth"
	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/internal/storage"
	ws "github.com/survetic/sentinel/cctv-system/internal/websocket"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

func main() {
	os.Exit(run())
}

// run contains the full application lifecycle and returns an exit code.
// Using a separate function (rather than putting everything in main) means
// deferred cleanup always runs — unlike log.Fatal / os.Exit inside main which
// would skip defers.
func run() int {
	// -------------------------------------------------------------------------
	// 1. Config
	// -------------------------------------------------------------------------
	if err := config.LoadEnvFile(".env"); err != nil {
		fmt.Fprintf(os.Stderr, "warn: could not load .env: %v\n", err)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: config: %v\n", err)
		return 1
	}

	// -------------------------------------------------------------------------
	// 2. Logger + metrics
	// -------------------------------------------------------------------------
	log := utils.InitLogger(cfg.Log.Level, cfg.Log.JSON)
	defer func() { _ = log.Sync() }()

	metrics := utils.NewMetrics("sentinel_cctv")
	log.Info("SENTINEL CCTV starting up", zap.String("version", "1.0.0"))

	// -------------------------------------------------------------------------
	// 3. Storage layer
	// -------------------------------------------------------------------------
	db, err := storage.NewDB(cfg.Database)
	if err != nil {
		log.Error("database init failed", zap.Error(err))
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Warn("db close error", zap.Error(err))
		}
	}()

	cache, err := storage.NewCache(cfg.Redis)
	if err != nil {
		log.Warn("redis unavailable; caching disabled", zap.Error(err))
		cache = nil
	} else {
		defer func() { _ = cache.Close() }()
	}

	recStore, err := storage.NewRecordingStore(
		cfg.Storage.RecordingsDir,
		cfg.Storage.MaxDiskUsageGB,
		db,
	)
	if err != nil {
		log.Error("recording store init failed", zap.Error(err))
		return 1
	}
	_ = recStore

	// -------------------------------------------------------------------------
	// 4. WebSocket hub — pass CORS origins so origin validation is consistent
	// -------------------------------------------------------------------------
	hub := ws.NewHub(metrics, cfg.Server.CORSOrigins)
	hubCtx, hubCancel := context.WithCancel(context.Background())
	defer hubCancel()
	go hub.Run(hubCtx)

	// -------------------------------------------------------------------------
	// 5. Analytics pipeline
	// -------------------------------------------------------------------------
	motionDetector := analytics.NewMotionDetector(analytics.MotionConfig{
		Threshold:   12.0,
		MinRegionPx: 1024,
		Cooldown:    3 * time.Second,
	}, metrics)

	aiDetector := analytics.NewAIDetector(
		analytics.StubBackend{},
		0.7,
		500*time.Millisecond,
		metrics,
	)

	eventRouter := analytics.NewEventRouter(db, hub, metrics)
	frameSink := buildFrameSink(motionDetector, aiDetector, eventRouter, log)

	// -------------------------------------------------------------------------
	// 6. Camera manager — Start() is now a no-op; monitoring lives below
	// -------------------------------------------------------------------------
	mgr := camera.NewManager(cfg, metrics, frameSink)
	mgr.Start()
	defer mgr.Stop()

	seedCameras(context.Background(), db, mgr, log)

	// -------------------------------------------------------------------------
	// 7. Auth + HTTP server
	// -------------------------------------------------------------------------
	jwtSvc, err := auth.NewJWTService(
		cfg.JWT.Secret,
		cfg.JWT.AccessTokenTTL,
		cfg.JWT.RefreshTokenTTL,
	)
	if err != nil {
		log.Error("jwt service init failed", zap.Error(err))
		return 1
	}

	router := api.NewRouter(
		api.NewHandlers(mgr, db, cache, jwtSvc, metrics),
		hub, jwtSvc, metrics, cfg.Server.CORSOrigins,
	)

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      router,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("HTTP server listening", zap.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// -------------------------------------------------------------------------
	// 8. Monitoring loop — single canonical location; manager has no ticker
	// -------------------------------------------------------------------------
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	monitorTick := time.NewTicker(30 * time.Second)
	defer monitorTick.Stop()

	log.Info("server ready — press Ctrl+C to stop")

	for {
		select {

		// HTTP server died unexpectedly — log, shut down cleanly, return error.
		case err := <-serverErr:
			log.Error("HTTP server error; initiating shutdown", zap.Error(err))
			shutdown(srv, cfg.Server.ShutdownTimeout, log)
			return 1

		case <-monitorTick.C:
			runMonitoringCycle(mgr, metrics, hub, log)

		case sig := <-quit:
			log.Info("shutdown signal received", zap.String("signal", sig.String()))
			shutdown(srv, cfg.Server.ShutdownTimeout, log)
			return 0
		}
	}
}

// ---------------------------------------------------------------------------
// Monitoring loop (single location — not duplicated in manager)
// ---------------------------------------------------------------------------

func runMonitoringCycle(
	mgr *camera.Manager,
	metrics *utils.Metrics,
	hub *ws.Hub,
	log *zap.Logger,
) {
	statuses := mgr.UpdateStatus()

	var streaming, reconnecting, errored int
	for _, info := range statuses {
		switch info.Status {
		case camera.StatusStreaming:
			streaming++
		case camera.StatusReconnecting:
			reconnecting++
		case camera.StatusError:
			errored++
		}

		hub.BroadcastEvent(ws.MsgTypeStreamStatus, info.CameraID, ws.StreamStatusPayload{
			Status:    string(info.Status),
			LastError: info.LastError,
			PacketsRx: info.Stats.PacketsReceived,
			FramesDec: info.Stats.FramesDecoded,
		})
	}

	metrics.StreamsActive.Set(float64(streaming))

	log.Debug("monitoring cycle",
		zap.Int("total", len(statuses)),
		zap.Int("streaming", streaming),
		zap.Int("reconnecting", reconnecting),
		zap.Int("errored", errored),
		zap.Int("ws_clients", hub.ClientCount()),
	)
}

// ---------------------------------------------------------------------------
// Frame sink
// ---------------------------------------------------------------------------

func buildFrameSink(
	motion *analytics.MotionDetector,
	ai *analytics.AIDetector,
	router *analytics.EventRouter,
	log *zap.Logger,
) camera.FrameSink {
	var frameCounter uint64 // owned by the returned closure; no shared state

	return func(cameraID string, annexB []byte, pts time.Duration) {
		frameCounter++
		ctx := context.Background()

		// TODO: decode annexB → luma plane, then:
		//   evt := motion.Detect(ctx, cameraID, luma, width, height)
		//   router.HandleMotion(ctx, evt)

		// TODO: decode annexB → RGB frame, then:
		//   result, _ := ai.Analyze(ctx, cameraID, frameCounter, rgb, width, height)
		//   router.HandleAIResult(ctx, result)

		_, _, _ = motion, ai, router // suppress unused until decoder is wired

		if frameCounter%300 == 0 {
			log.Debug("frame sink heartbeat",
				zap.String("camera_id", cameraID),
				zap.Uint64("frame", frameCounter),
				zap.Duration("pts", pts),
				zap.Int("bytes", len(annexB)),
			)
		}
	}
}

// ---------------------------------------------------------------------------
// Camera seeding
// ---------------------------------------------------------------------------

func seedCameras(ctx context.Context, db *storage.DB, mgr *camera.Manager, log *zap.Logger) {
	rows, err := db.ListCameras(ctx)
	if err != nil {
		log.Warn("seed cameras: db list error", zap.Error(err))
		return
	}
	if len(rows) == 0 {
		log.Info("no cameras in database; add via POST /api/v1/cameras")
		return
	}
	for _, row := range rows {
		if err := mgr.AddCamera(camera.CameraRecord{
			ID:       row.ID,
			Name:     row.Name,
			Location: row.Location,
			RTSPURL:  row.RTSPURL,
			Enabled:  row.Enabled,
		}); err != nil {
			log.Warn("seed: could not add camera",
				zap.String("id", row.ID),
				zap.Error(err),
			)
		}
	}
	log.Info("cameras seeded from database", zap.Int("count", len(rows)))
}

// ---------------------------------------------------------------------------
// Graceful shutdown
// ---------------------------------------------------------------------------

func shutdown(srv *http.Server, timeout time.Duration, log *zap.Logger) {
	log.Info("graceful shutdown initiated", zap.Duration("timeout", timeout))
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Error("HTTP server shutdown error", zap.Error(err))
	} else {
		log.Info("HTTP server stopped")
	}
}

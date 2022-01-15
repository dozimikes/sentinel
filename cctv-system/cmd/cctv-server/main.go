// SENTINEL CCTV Server — main entry point.
//
// Boot sequence
// ─────────────
//  1.  Load & validate config (all fields, including Kafka brokers + motion config)
//  2.  Initialise structured logger (zap) and Prometheus metrics registry
//  3.  Open PostgreSQL connection pool and run readiness probe
//  4.  Open Redis connection and run readiness probe
//  5.  Open on-disk RecordingStore
//  6.  Construct MotionDetector (thresholds from cfg.Analytics)
//  7.  Construct AIDetector
//  8.  Construct WebSocket Hub and start Hub.Run goroutine (with a cancel ctx)
//  9.  Construct EventRouter (DB + Hub)
// 10.  Construct KafkaPublisher (Redpanda, brokers from cfg.Kafka.Brokers)
// 11.  Construct FrameDecoder (StubDecoder until real model is wired)
// 12.  Construct FramePipeline
// 13.  Construct camera.Manager; bootstrap cameras from DB; start manager
// 14.  Construct and start HTTP API server (non-blocking)
// 15.  Block on OS signal (SIGINT / SIGTERM)
// 16.  Graceful shutdown: drain HTTP → stop hub → stop pipeline → stop manager → close Kafka
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/analytics"
	"github.com/survetic/sentinel/cctv-system/internal/api"
	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/internal/pipeline"
	"github.com/survetic/sentinel/cctv-system/internal/storage"
	ws "github.com/survetic/sentinel/cctv-system/internal/websocket"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

func main() {
	// ── 1. Config ──────────────────────────────────────────────────────────
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: config load: %v\n", err)
		os.Exit(1)
	}

	// ── 2. Logger + Metrics ────────────────────────────────────────────────
	log := utils.InitLogger(cfg.Log.Level, cfg.Log.JSON)
	defer func() { _ = log.Sync() }()

	metrics := utils.NewMetrics("cctv")
	log.Info("SENTINEL CCTV Server starting",
		zap.String("version", version),
		zap.String("env", os.Getenv("SENTINEL_ENV")),
	)

	// ── 3. PostgreSQL ──────────────────────────────────────────────────────
	db, err := storage.NewDB(cfg.Database)
	if err != nil {
		log.Fatal("database init failed", zap.Error(err))
	}
	defer func() { _ = db.Close() }()
	log.Info("database ready")

	// ── 4. Redis ───────────────────────────────────────────────────────────
	cache, err := storage.NewCache(cfg.Redis)
	if err != nil {
		log.Fatal("redis init failed", zap.Error(err))
	}
	defer func() { _ = cache.Close() }()
	log.Info("redis ready")

	// ── 5. Recording store ─────────────────────────────────────────────────
	recorder, err := storage.NewRecordingStore(
		cfg.Storage.RecordingsDir,
		cfg.Storage.MaxDiskUsageGB,
		db,
	)
	if err != nil {
		log.Fatal("recording store init failed", zap.Error(err))
	}
	log.Info("recording store ready", zap.String("dir", cfg.Storage.RecordingsDir))

	// ── 6. Motion detector — thresholds from config, not hard-coded ────────
	motionDetector := analytics.NewMotionDetector(analytics.MotionConfig{
		Threshold:   cfg.Analytics.MotionThreshold,
		MinRegionPx: cfg.Analytics.MotionMinRegionPx,
		Cooldown:    cfg.Analytics.MotionCooldown,
	}, metrics)
	log.Info("motion detector ready",
		zap.Float64("threshold", cfg.Analytics.MotionThreshold),
		zap.Int("min_region_px", cfg.Analytics.MotionMinRegionPx),
		zap.Duration("cooldown", cfg.Analytics.MotionCooldown),
	)

	// ── 7. AI detector ─────────────────────────────────────────────────────
	// StubBackend is safe until a real Triton / ONNX Runtime client is wired.
	aiBackend := analytics.StubBackend{}
	aiDetector := analytics.NewAIDetector(
		aiBackend,
		cfg.Analytics.AIMinConfidence,
		cfg.Analytics.AICooldown,
		metrics,
	)
	log.Info("AI detector ready", zap.String("backend", aiBackend.Name()))

	// ── 8. WebSocket Hub ───────────────────────────────────────────────────
	// The hub is given its own context so it can be stopped after the HTTP
	// server is drained but before the pipeline stops.
	hubCtx, hubCancel := context.WithCancel(context.Background())
	hub := ws.NewHub(metrics)
	go hub.RunWithContext(hubCtx)
	log.Info("WebSocket hub started")

	// ── 9. EventRouter ─────────────────────────────────────────────────────
	router := analytics.NewEventRouter(db, hub, metrics)

	// ── 10. Kafka publisher ────────────────────────────────────────────────
	// Brokers come from cfg.Kafka.Brokers (validated at config load time),
	// not from an environment variable read here.
	var kafkaPublisher *pipeline.KafkaPublisher
	if len(cfg.Kafka.Brokers) > 0 {
		kafkaCfg := pipeline.DefaultKafkaConfig(cfg.Kafka.Brokers)
		kafkaPublisher = pipeline.NewKafkaPublisher(kafkaCfg, metrics)
		log.Info("Kafka publisher ready", zap.Strings("brokers", cfg.Kafka.Brokers))
	} else {
		log.Warn("no Kafka brokers configured — event publishing disabled")
	}

	// ── 11. Frame decoder ──────────────────────────────────────────────────
	// StubDecoder is used until a real H.264 software decoder is integrated.
	// See pipeline.FrameDecoder for the interface to implement.
	decoder := pipeline.StubDecoder{
		MotionW: 320, MotionH: 240,
		AIW: 640, AIH: 480,
	}

	// ── 12. Frame pipeline ─────────────────────────────────────────────────
	plCfg := pipeline.DefaultConfig()
	plCfg.RecordingEnabled   = cfg.Storage.RecordingsDir != ""
	plCfg.KafkaFramesEnabled = cfg.Kafka.FramesEnabled // explicit opt-in

	framePipeline := pipeline.NewFramePipeline(
		plCfg,
		decoder,
		motionDetector,
		aiDetector,
		router,
		recorder,
		kafkaPublisher, // nil is safe; pipeline checks internally
		metrics,
	)
	log.Info("frame pipeline ready",
		zap.Bool("recording", plCfg.RecordingEnabled),
		zap.Bool("kafka_frames", plCfg.KafkaFramesEnabled),
		zap.Int("max_ai_concurrent", plCfg.MaxConcurrentAI),
	)

	// ── 13. Camera manager ─────────────────────────────────────────────────
	manager := camera.NewManager(cfg, metrics, framePipeline.FrameSink())

	if err := bootstrapCameras(db, manager, framePipeline, log); err != nil {
		log.Warn("camera bootstrap partial failure", zap.Error(err))
	}
	manager.Start()
	log.Info("camera manager started",
		zap.Int("cameras", len(manager.ListCameras())),
	)

	// ── 14. HTTP API server ────────────────────────────────────────────────
	srv := api.NewServer(cfg, db, cache, manager, framePipeline, hub, recorder, metrics)
	serverErr := make(chan error, 1)
	go func() {
		if err := srv.Start(); err != nil {
			serverErr <- err
		}
	}()
	log.Info("HTTP API server started",
		zap.String("addr", fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)),
	)

	// ── 15. Block on OS signal ─────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		log.Info("shutdown signal received", zap.String("signal", sig.String()))
	case err := <-serverErr:
		log.Error("HTTP server error — initiating shutdown", zap.Error(err))
	}

	// ── 16. Graceful shutdown ──────────────────────────────────────────────
	log.Info("beginning graceful shutdown")
	shutdownCtx, shutdownCancel := context.WithTimeout(
		context.Background(),
		cfg.Server.ShutdownTimeout,
	)
	defer shutdownCancel()

	// 1. Drain in-flight HTTP requests.
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("HTTP server shutdown error", zap.Error(err))
	}
	log.Info("HTTP server drained")

	// 2. Stop the WebSocket hub (after HTTP so upgrade requests are finished).
	hubCancel()
	log.Info("WebSocket hub stopped")

	// 3. Stop the pipeline (flushes per-camera worker channels, waits for goroutines).
	framePipeline.Stop()
	log.Info("frame pipeline stopped")

	// 4. Stop camera manager (cancels all RTSP reconnect loops).
	manager.Stop()
	log.Info("camera manager stopped")

	// 5. Flush and close Kafka writers.
	if kafkaPublisher != nil {
		if err := kafkaPublisher.Close(); err != nil {
			log.Warn("kafka close error", zap.Error(err))
		}
		log.Info("kafka publisher closed")
	}

	log.Info("SENTINEL CCTV Server stopped cleanly")
}

// ---------------------------------------------------------------------------
// Bootstrap helpers
// ---------------------------------------------------------------------------

func bootstrapCameras(
	db  *storage.DB,
	mgr *camera.Manager,
	pl  *pipeline.FramePipeline,
	log *zap.Logger,
) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	rows, err := db.ListCameras(ctx)
	if err != nil {
		return fmt.Errorf("bootstrapCameras: list: %w", err)
	}

	var lastErr error
	for _, row := range rows {
		rec := camera.CameraRecord{
			ID: row.ID, Name: row.Name, Location: row.Location,
			RTSPURL: row.RTSPURL, Enabled: row.Enabled,
		}
		if err := mgr.AddCamera(rec); err != nil {
			log.Warn("bootstrap: add camera failed",
				zap.String("id", row.ID), zap.Error(err))
			lastErr = err
			continue
		}
		if row.Enabled {
			pl.AddCamera(row.ID)
		}
		log.Info("bootstrap: camera registered",
			zap.String("id", row.ID), zap.Bool("enabled", row.Enabled))
	}
	return lastErr
}

// ---------------------------------------------------------------------------
// Build-time version
// ---------------------------------------------------------------------------

// version is set at build time via -ldflags "-X main.version=v1.2.3".
// It is intentionally unexported — the main package cannot be imported.
var version = "dev"

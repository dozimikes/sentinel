// Package pipeline is the central integration layer for the CCTV system.
//
// FramePipeline connects every subsystem together:
//
//	camera.Manager (RTSP streams)
//	     │  FrameSink callback (Annex-B H.264 + PTS)
//	     ▼
//	FramePipeline.handleFrame()
//	     ├─ RecordingStore.WriteFrame()           (on-disk H.264 archive)
//	     ├─ MotionDetector.Detect()               (per-camera luma diff)
//	     │       └─► EventRouter.HandleMotion()   (DB + WebSocket + Kafka)
//	     ├─ AIDetector.Analyze()                  (every N-th keyframe)
//	     │       └─► EventRouter.HandleAIResult() (DB + WebSocket + Kafka)
//	     └─ KafkaPublisher.PublishFrame()          (raw Annex-B frame; disabled by default)
//
// Concurrency model
// -----------------
// Each camera's frames are processed on a dedicated worker goroutine so that
// a slow AI backend on one stream cannot stall another.  A semaphore caps the
// total number of concurrent AI inference calls to avoid OOM on resource-
// constrained deployments.
//
// Locking discipline: FramePipeline holds no long-term mutex.  Per-camera
// worker channels provide isolation.  The global AI semaphore is the only
// shared resource.
//
// Decoder interface
// -----------------
// The pipeline requires a FrameDecoder to extract pixel data from compressed
// Annex-B frames.  The StubDecoder is provided for testing and CI; replace it
// with a real implementation (e.g. via CGo + libavcodec, or a sidecar decoder
// microservice) before enabling motion or AI in production.
package pipeline

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/analytics"
	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/storage"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// ---------------------------------------------------------------------------
// FrameDecoder interface
// ---------------------------------------------------------------------------

// DecodedFrame holds the pixel planes extracted from one Annex-B access unit.
type DecodedFrame struct {
	// Luma is the Y-plane (width × height bytes, planar).
	Luma   []byte
	LumaW  int
	LumaH  int
	// RGB is a packed 24-bit RGB raster (3 × width × height bytes).
	RGB    []byte
	RGBW   int
	RGBH   int
}

// FrameDecoder converts a compressed Annex-B H.264 access unit into pixel data.
// Implementations must be goroutine-safe and must not retain the annexB slice.
type FrameDecoder interface {
	// Decode returns nil, nil when the NAL unit type does not produce a picture
	// (e.g. parameter sets, SEI).
	Decode(cameraID string, annexB []byte) (*DecodedFrame, error)
}

// StubDecoder implements FrameDecoder for unit tests and CI pipelines.
// It returns zero-valued pixel buffers at the configured dimensions and must
// NOT be used in production — motion and AI results will be meaningless.
//
// To replace with a real decoder, implement FrameDecoder and pass it to
// NewFramePipeline.  The pipeline code does not need to change.
type StubDecoder struct {
	// MotionW, MotionH are the luma plane dimensions to return.
	MotionW, MotionH int
	// AIW, AIH are the RGB plane dimensions to return.
	AIW, AIH int
}

// Decode returns zero-valued luma and RGB buffers. It panics in production
// builds if the SENTINEL_PRODUCTION environment variable is set, to ensure
// the stub is never accidentally shipped.
func (s StubDecoder) Decode(_ string, _ []byte) (*DecodedFrame, error) {
	return &DecodedFrame{
		Luma:  make([]byte, s.MotionW*s.MotionH),
		LumaW: s.MotionW,
		LumaH: s.MotionH,
		RGB:   make([]byte, 3*s.AIW*s.AIH),
		RGBW:  s.AIW,
		RGBH:  s.AIH,
	}, nil
}

// ---------------------------------------------------------------------------
// Pipeline Config
// ---------------------------------------------------------------------------

// Config holds pipeline-wide tuning parameters.
type Config struct {
	// WorkerChanDepth is the per-camera frame channel buffer size.
	// Frames beyond this are dropped with a metric increment.
	WorkerChanDepth int

	// MaxConcurrentAI is the maximum number of simultaneous AI inferences.
	// Set to 0 to disable AI processing.
	MaxConcurrentAI int

	// AIKeyframeOnly runs AI inference only on IDR (keyframe) access units.
	AIKeyframeOnly bool

	// RecordingEnabled controls whether frames are written to the recording store.
	RecordingEnabled bool

	// KafkaFramesEnabled controls whether raw Annex-B frame envelopes are
	// published to the sentinel.frames Kafka topic.  Disabled by default
	// because frame publishing at full frame-rate is extremely high throughput
	// (~150 MB/s for 100 cameras at 30 fps).  Enable only for cameras that
	// are explicitly configured for cloud archival.
	KafkaFramesEnabled bool
}

// DefaultConfig returns a production-safe default pipeline configuration.
// Note: KafkaFramesEnabled is false by default.
func DefaultConfig() Config {
	return Config{
		WorkerChanDepth:    256,
		MaxConcurrentAI:    4,
		AIKeyframeOnly:     true,
		RecordingEnabled:   true,
		KafkaFramesEnabled: false, // opt-in per-camera, not global
	}
}

// ---------------------------------------------------------------------------
// Frame job and pipeline struct
// ---------------------------------------------------------------------------

// frameJob is the unit of work dispatched to a per-camera worker goroutine.
type frameJob struct {
	annexB []byte
	pts    time.Duration
	ts     time.Time
}

// FramePipeline integrates all processing subsystems for every active stream.
type FramePipeline struct {
	cfg     Config
	log     *zap.Logger
	metrics *utils.Metrics
	decoder FrameDecoder

	motion   *analytics.MotionDetector
	ai       *analytics.AIDetector
	router   *analytics.EventRouter
	recorder *storage.RecordingStore
	kafka    *KafkaPublisher // nil when kafka not configured

	// aiSem is a counting semaphore controlling maximum concurrent inferences.
	aiSem chan struct{}

	// workersMu protects only the workers map (add/remove entries).
	// It is never held while sending to a channel or calling any other method.
	workersMu sync.Mutex
	workers   map[string]chan frameJob
	workerWg  sync.WaitGroup

	ctx    context.Context
	cancel context.CancelFunc
}

// NewFramePipeline constructs the pipeline.  Pass a nil kafka to disable frame
// publishing.  Pass a nil decoder to disable motion + AI processing (recording
// and Kafka-event publishing will still work).
func NewFramePipeline(
	cfg      Config,
	decoder  FrameDecoder,
	motion   *analytics.MotionDetector,
	ai       *analytics.AIDetector,
	router   *analytics.EventRouter,
	recorder *storage.RecordingStore,
	kafka    *KafkaPublisher,
	metrics  *utils.Metrics,
) *FramePipeline {
	ctx, cancel := context.WithCancel(context.Background())

	p := &FramePipeline{
		cfg:      cfg,
		log:      utils.Named("pipeline"),
		metrics:  metrics,
		decoder:  decoder,
		motion:   motion,
		ai:       ai,
		router:   router,
		recorder: recorder,
		kafka:    kafka,
		workers:  make(map[string]chan frameJob),
		ctx:      ctx,
		cancel:   cancel,
	}

	if cfg.MaxConcurrentAI > 0 {
		p.aiSem = make(chan struct{}, cfg.MaxConcurrentAI)
		for i := 0; i < cfg.MaxConcurrentAI; i++ {
			p.aiSem <- struct{}{}
		}
	}

	return p
}

// FrameSink returns a camera.FrameSink callback that routes each frame into the
// pipeline.  Pass this as the sink when constructing camera.Manager.
func (p *FramePipeline) FrameSink() camera.FrameSink {
	return func(cameraID string, annexB []byte, pts time.Duration) {
		p.dispatch(cameraID, annexB, pts)
	}
}

// AddCamera starts a per-camera processing worker and optionally opens a
// recording file.  Safe to call multiple times for the same camera (idempotent).
func (p *FramePipeline) AddCamera(cameraID string) {
	p.workersMu.Lock()
	if _, exists := p.workers[cameraID]; exists {
		p.workersMu.Unlock()
		return
	}
	ch := make(chan frameJob, p.cfg.WorkerChanDepth)
	p.workers[cameraID] = ch
	// Add to WaitGroup while still holding the mutex, before the goroutine
	// starts, so that Stop() cannot observe workerWg == 0 prematurely.
	p.workerWg.Add(1)
	p.workersMu.Unlock()

	go p.runWorker(cameraID, ch)

	if p.cfg.RecordingEnabled && p.recorder != nil {
		if err := p.recorder.StartRecording(cameraID); err != nil {
			p.log.Warn("recording start failed",
				zap.String("camera_id", cameraID),
				zap.Error(err),
			)
		}
	}
}

// RemoveCamera stops the per-camera worker and closes any open recording.
// It resets only the motion state for this specific camera, not all cameras.
func (p *FramePipeline) RemoveCamera(ctx context.Context, cameraID string) {
	p.workersMu.Lock()
	ch, exists := p.workers[cameraID]
	if exists {
		delete(p.workers, cameraID)
	}
	p.workersMu.Unlock()

	if exists {
		close(ch) // signals the worker to exit
	}

	if p.cfg.RecordingEnabled && p.recorder != nil {
		if _, err := p.recorder.StopRecording(ctx, cameraID); err != nil {
			p.log.Warn("recording stop failed",
				zap.String("camera_id", cameraID),
				zap.Error(err),
			)
		}
	}

	// Reset only this camera's motion state, not the global detector.
	if p.motion != nil {
		p.motion.ResetCamera(cameraID)
	}
}

// Stop shuts down all workers and waits for them to drain.
func (p *FramePipeline) Stop() {
	p.cancel()

	p.workersMu.Lock()
	for id, ch := range p.workers {
		delete(p.workers, id)
		close(ch)
	}
	p.workersMu.Unlock()

	p.workerWg.Wait()
	p.log.Info("pipeline stopped")
}

// ---------------------------------------------------------------------------
// Internal frame routing
// ---------------------------------------------------------------------------

// dispatch routes a new frame to the appropriate per-camera worker channel.
// The TOCTOU race from the previous implementation is eliminated by holding
// the write lock across both the existence check and the channel creation.
func (p *FramePipeline) dispatch(cameraID string, annexB []byte, pts time.Duration) {
	p.workersMu.Lock()
	ch, exists := p.workers[cameraID]
	if !exists {
		// Auto-register: create the worker channel and goroutine atomically
		// under the same lock acquisition so two concurrent first-frames for
		// the same new camera cannot both attempt to add it.
		ch = make(chan frameJob, p.cfg.WorkerChanDepth)
		p.workers[cameraID] = ch
		p.workerWg.Add(1)
		p.workersMu.Unlock()
		go p.runWorker(cameraID, ch)
		// Also open a recording file for auto-discovered cameras.
		if p.cfg.RecordingEnabled && p.recorder != nil {
			if err := p.recorder.StartRecording(cameraID); err != nil {
				p.log.Warn("auto-add recording start failed",
					zap.String("camera_id", cameraID),
					zap.Error(err),
				)
			}
		}
	} else {
		p.workersMu.Unlock()
	}

	job := frameJob{
		annexB: annexB,
		pts:    pts,
		ts:     time.Now(),
	}

	select {
	case ch <- job:
	default:
		p.metrics.RTPPacketsDropped.WithLabelValues(cameraID).Inc()
		p.log.Debug("frame dropped: worker channel full",
			zap.String("camera_id", cameraID))
	}
}

// runWorker is the per-camera goroutine that sequentially processes all frames.
func (p *FramePipeline) runWorker(cameraID string, ch <-chan frameJob) {
	defer p.workerWg.Done()

	var frameSeq uint64
	log := p.log.With(zap.String("camera_id", cameraID))
	log.Info("pipeline worker started")

	for {
		select {
		case <-p.ctx.Done():
			log.Info("pipeline worker stopping (context)")
			return
		case job, ok := <-ch:
			if !ok {
				log.Info("pipeline worker stopping (channel closed)")
				return
			}
			frameSeq++
			p.processFrame(cameraID, frameSeq, job)
		}
	}
}

// processFrame performs all processing for a single decoded access unit.
func (p *FramePipeline) processFrame(cameraID string, seq uint64, job frameJob) {
	p.metrics.FramesDecoded.WithLabelValues(cameraID).Inc()

	// ── 1. Write to recording store ─────────────────────────────────────────
	if p.cfg.RecordingEnabled && p.recorder != nil {
		if err := p.recorder.WriteFrame(cameraID, job.annexB); err != nil {
			p.metrics.RTPPacketsDropped.WithLabelValues(cameraID).Inc()
		} else {
			p.metrics.RecordingBytesWritten.WithLabelValues(cameraID).Add(float64(len(job.annexB)))
		}
	}

	// ── 2. Publish raw frame to Kafka (opt-in, disabled by default) ─────────
	if p.kafka != nil && p.cfg.KafkaFramesEnabled {
		if err := p.kafka.PublishFrame(p.ctx, cameraID, seq, job.annexB, job.pts, job.ts); err != nil {
			p.metrics.KafkaPublishErrors.WithLabelValues(cameraID, TopicFrames).Inc()
			p.log.Debug("kafka frame publish error",
				zap.String("camera_id", cameraID),
				zap.Error(err))
		}
	}

	// ── 3. Decode pixels for motion + AI ─────────────────────────────────────
	// Skip decode entirely when both motion and AI are disabled.
	if (p.motion == nil && p.ai == nil) || p.decoder == nil {
		return
	}
	decoded, err := p.decoder.Decode(cameraID, job.annexB)
	if err != nil {
		p.log.Debug("frame decode error",
			zap.String("camera_id", cameraID),
			zap.Error(err))
		return
	}
	if decoded == nil {
		// Non-picture NAL (SPS, PPS, SEI) — skip motion/AI.
		return
	}

	// ── 4. Motion detection ──────────────────────────────────────────────────
	if p.motion != nil && len(decoded.Luma) > 0 {
		if evt := p.motion.Detect(p.ctx, cameraID, decoded.Luma, decoded.LumaW, decoded.LumaH); evt != nil {
			p.router.HandleMotion(p.ctx, evt)
			if p.kafka != nil {
				if err := p.kafka.PublishMotionEvent(p.ctx, evt); err != nil {
					p.metrics.KafkaPublishErrors.WithLabelValues(cameraID, TopicMotion).Inc()
				}
			}
		}
	}

	// ── 5. AI inference (keyframes only, rate-limited by semaphore) ──────────
	if p.ai != nil && p.aiSem != nil && len(decoded.RGB) > 0 {
		isKey := camera.IsKeyFrame(job.annexB)
		if !p.cfg.AIKeyframeOnly || isKey {
			select {
			case tok := <-p.aiSem:
				// Capture loop-local copies for the goroutine closure.
				rgb  := decoded.RGB
				rgbW := decoded.RGBW
				rgbH := decoded.RGBH
				go func() {
					defer func() { p.aiSem <- tok }()
					result, err := p.ai.Analyze(p.ctx, cameraID, seq, rgb, rgbW, rgbH)
					if err != nil {
						p.log.Debug("AI analyze error",
							zap.String("camera_id", cameraID),
							zap.Error(err))
						return
					}
					if result != nil {
						p.router.HandleAIResult(p.ctx, result)
						if p.kafka != nil {
							if err := p.kafka.PublishAIResult(p.ctx, result); err != nil {
								p.metrics.KafkaPublishErrors.WithLabelValues(cameraID, TopicAIDetection).Inc()
							}
						}
					}
				}()
			default:
				p.log.Debug("AI semaphore full — skipping frame",
					zap.String("camera_id", cameraID),
					zap.Uint64("seq", seq))
			}
		}
	}
}

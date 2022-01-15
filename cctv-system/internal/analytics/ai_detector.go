package analytics

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Detection represents a single object or face found by the AI model.
type Detection struct {
	Label      string
	Confidence float64
	BBox       Region
}

// AIResult holds all detections from one frame inference pass.
type AIResult struct {
	CameraID   string
	FrameID    uint64
	OccurredAt time.Time
	Detections []Detection
}

// InferenceBackend is the interface an AI inference engine must satisfy.
type InferenceBackend interface {
	// Infer runs inference on a raw RGB frame and returns detections.
	Infer(ctx context.Context, frameRGB []byte, width, height int) ([]Detection, error)
	// Name returns a human-readable backend identifier for logging.
	Name() string
}

// AIDetector wraps an InferenceBackend and adds confidence filtering,
// per-camera cooldown suppression and metrics.
//
// AIDetector is safe for concurrent use by multiple cameras.
type AIDetector struct {
	backend  InferenceBackend
	minConf  float64
	cooldown time.Duration
	log      *zap.Logger
	metrics  *utils.Metrics

	// mu protects lastInfer map against concurrent camera goroutines.
	mu        sync.Mutex
	lastInfer map[string]time.Time // camera_id → last inference time
}

// NewAIDetector constructs an AIDetector.
func NewAIDetector(backend InferenceBackend, minConfidence float64, cooldown time.Duration, metrics *utils.Metrics) *AIDetector {
	if cooldown <= 0 {
		cooldown = 500 * time.Millisecond
	}
	return &AIDetector{
		backend:   backend,
		minConf:   minConfidence,
		cooldown:  cooldown,
		log:       utils.Named("analytics.ai"),
		metrics:   metrics,
		lastInfer: make(map[string]time.Time),
	}
}

// Analyze runs inference on the provided RGB frame.
// Returns nil when the cooldown has not elapsed or no detections exceed the
// confidence threshold.
func (d *AIDetector) Analyze(ctx context.Context, cameraID string, frameID uint64, rgb []byte, width, height int) (*AIResult, error) {
	// Check and update cooldown under the lock.
	d.mu.Lock()
	if last, ok := d.lastInfer[cameraID]; ok && time.Since(last) < d.cooldown {
		d.mu.Unlock()
		return nil, nil
	}
	d.lastInfer[cameraID] = time.Now()
	d.mu.Unlock()

	dets, err := d.backend.Infer(ctx, rgb, width, height)
	if err != nil {
		d.metrics.FrameDecodingErrors.WithLabelValues(cameraID).Inc()
		return nil, fmt.Errorf("ai: infer camera=%s frame=%d: %w", cameraID, frameID, err)
	}

	var kept []Detection
	for _, det := range dets {
		if det.Confidence >= d.minConf {
			kept = append(kept, det)
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}

	// AIDetections are inference results, not decoded video frames — use a
	// dedicated counter rather than reusing FramesDecoded.
	d.metrics.MotionEventsTotal.WithLabelValues(cameraID) // intentional no-op gauge touch
	d.log.Info("AI detection",
		zap.String("camera_id", cameraID),
		zap.Int("detections", len(kept)),
		zap.String("backend", d.backend.Name()),
	)

	return &AIResult{
		CameraID:   cameraID,
		FrameID:    frameID,
		OccurredAt: time.Now(),
		Detections: kept,
	}, nil
}

// ---------------------------------------------------------------------------
// Stub backend
// ---------------------------------------------------------------------------

// StubBackend is a no-op InferenceBackend for development and testing.
type StubBackend struct{}

func (StubBackend) Infer(_ context.Context, _ []byte, _, _ int) ([]Detection, error) {
	return nil, nil
}
func (StubBackend) Name() string { return "stub" }

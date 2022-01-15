// Package analytics implements motion detection, AI object detection and
// event routing for the CCTV system.
package analytics

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Region is a rectangular area of interest within a frame, in pixels.
type Region struct {
	X, Y, W, H int
}

// MotionEvent is emitted when significant inter-frame motion is detected.
type MotionEvent struct {
	CameraID   string
	OccurredAt time.Time
	Confidence float64 // 0.0–1.0
	Region     Region
	Zone       string
}

// MotionConfig controls sensitivity and suppression parameters.
type MotionConfig struct {
	// Threshold is the minimum mean absolute difference per pixel to trigger.
	Threshold float64
	// MinRegionPx is the minimum changed-pixel bounding-box area.
	MinRegionPx int
	// Cooldown prevents repeated events for the same camera.
	Cooldown time.Duration
	// Zones is an optional list of named rectangular zones.
	Zones []NamedZone
}

// NamedZone associates a label with a pixel region.
type NamedZone struct {
	Name   string
	Region Region
}

// cameraState holds per-camera motion detection state.
type cameraState struct {
	prevFrame []byte
	lastEvent time.Time
}

// MotionDetector performs lightweight frame-differencing motion detection.
// It is safe for concurrent use by multiple cameras — each camera gets its
// own isolated state keyed by cameraID.
type MotionDetector struct {
	cfg     MotionConfig
	log     *zap.Logger
	metrics *utils.Metrics

	mu      sync.Mutex
	cameras map[string]*cameraState // per-camera state
}

// NewMotionDetector creates a MotionDetector with the given configuration.
func NewMotionDetector(cfg MotionConfig, metrics *utils.Metrics) *MotionDetector {
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = 3 * time.Second
	}
	if cfg.Threshold <= 0 {
		cfg.Threshold = 10.0
	}
	return &MotionDetector{
		cfg:     cfg,
		log:     utils.Named("analytics.motion"),
		metrics: metrics,
		cameras: make(map[string]*cameraState),
	}
}

// Detect compares the current luma plane against the previous frame for the
// given camera. Returns a MotionEvent when motion exceeds the threshold and
// cooldown has elapsed, otherwise nil.
//
// luma must have length == width*height.
func (d *MotionDetector) Detect(_ context.Context, cameraID string, luma []byte, width, height int) *MotionEvent {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, ok := d.cameras[cameraID]
	if !ok {
		state = &cameraState{}
		d.cameras[cameraID] = state
	}

	if len(state.prevFrame) != len(luma) {
		// First frame or resolution change — store and return.
		state.prevFrame = makeCopy(luma)
		return nil
	}

	// Compute mean absolute difference and find the bounding box of changed
	// pixels. Initialise bounds as "not found yet" using sentinel values.
	var totalDiff int64
	minX, minY := width+1, height+1 // sentinel: larger than any valid index
	maxX, maxY := -1, -1            // sentinel: smaller than any valid index

	for i := 0; i < len(luma); i++ {
		diff := int(luma[i]) - int(state.prevFrame[i])
		if diff < 0 {
			diff = -diff
		}
		totalDiff += int64(diff)

		if float64(diff) > d.cfg.Threshold {
			x := i % width
			y := i / width
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
	}

	// Update reference frame regardless of detection result.
	copy(state.prevFrame, luma)

	// If no pixel exceeded the threshold, sentinels remain — no changed region.
	if maxX < 0 || maxY < 0 {
		return nil
	}

	meanDiff := float64(totalDiff) / float64(len(luma))
	regionW := maxX - minX + 1
	regionH := maxY - minY + 1
	regionPx := regionW * regionH

	if meanDiff < d.cfg.Threshold || regionPx < d.cfg.MinRegionPx {
		return nil
	}

	// Cooldown check.
	if !state.lastEvent.IsZero() && time.Since(state.lastEvent) < d.cfg.Cooldown {
		return nil
	}
	state.lastEvent = time.Now()

	confidence := clampF(meanDiff/255.0, 0, 1)
	region := Region{X: minX, Y: minY, W: regionW, H: regionH}
	zone := d.matchZone(region)

	d.metrics.MotionEventsTotal.WithLabelValues(cameraID).Inc()
	d.log.Info("motion detected",
		zap.String("camera_id", cameraID),
		zap.Float64("confidence", confidence),
		zap.String("zone", zone),
	)

	return &MotionEvent{
		CameraID:   cameraID,
		OccurredAt: time.Now(),
		Confidence: confidence,
		Region:     region,
		Zone:       zone,
	}
}

// ResetCamera clears the reference frame for a specific camera (e.g. after
// stream reconnect). Safe to call concurrently.
func (d *MotionDetector) ResetCamera(cameraID string) {
	d.mu.Lock()
	delete(d.cameras, cameraID)
	d.mu.Unlock()
}

// matchZone returns the name of the first configured zone overlapping r.
// Caller must hold d.mu.
func (d *MotionDetector) matchZone(r Region) string {
	for _, z := range d.cfg.Zones {
		if regionsOverlap(r, z.Region) {
			return z.Name
		}
	}
	return ""
}

func regionsOverlap(a, b Region) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X &&
		a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func makeCopy(b []byte) []byte {
	c := make([]byte, len(b))
	copy(c, b)
	return c
}

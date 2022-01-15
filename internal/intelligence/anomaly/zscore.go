package anomaly

// Fixes applied:
//  1. mid-file `import "strconv"` removed — import moved to top-level block.
//  2. f2s / f2s_internal indirection collapsed into a single inline function.
//  3. WarmupSamples field added to ZScoreConfig so the 30-sample warmup
//     threshold is configurable instead of hardcoded.
//  4. NewZScoreEngine replaced with NewZScoreEngineWithConfig(cfg ZScoreConfig).
//     Backward-compatible NewZScoreEngine() wrapper calls it with defaults.

import (
	"context"
	"math"
	"strconv"
	"sync"
	"time"

	ev "github.com/survetic/sentinel/pkg/evidence"
)

// ─── Detector types ──────────────────────────────────────────────────────────

type DetectorType string

const (
	DetectorZScore          DetectorType = "zscore"
	DetectorIsolationForest DetectorType = "isolation_forest"
	DetectorSeq2Seq         DetectorType = "seq2seq"
	DetectorRule            DetectorType = "rule"
)

// ─── Domain types ─────────────────────────────────────────────────────────────

type Finding struct {
	FindingID      string
	Detector       DetectorType
	Severity       float64
	Score          float64
	DeviceID       string
	TrackIDs       []string
	EvidenceIDs    []string
	FeatureKeys    []string
	BaselineWindow time.Duration
	DeviationPct   float64
	DetectedAt     time.Time
	Description    string
}

type BaselineSample struct {
	Metric   string
	DeviceID string
	Value    float64
	At       time.Time
}

// ─── Engine interface ─────────────────────────────────────────────────────────

type Engine interface {
	AddSample(ctx context.Context, s BaselineSample)
	CheckDetection(ctx context.Context, d *ev.Detection) ([]Finding, error)
	CheckTrack(ctx context.Context, t *ev.TrackUpdate) ([]Finding, error)
}

// ─── ZScore configuration ────────────────────────────────────────────────────

// ZScoreConfig holds tuneable parameters for the ZScoreEngine.
type ZScoreConfig struct {
	// WarmupSamples is the minimum number of samples required before anomaly
	// detection fires for a given metric+device key.  Must be >= 2 (variance
	// requires at least 2 points).  Defaults to 30 when zero.
	WarmupSamples int64

	// ZThreshold is the z-score magnitude above which a finding is emitted.
	// Defaults to 3.0 (three-sigma) when zero.
	ZThreshold float64

	// SeverityDivisor scales z-score to a [0,1] severity value.
	// Severity = min(1.0, z / SeverityDivisor).  Defaults to 6.0.
	SeverityDivisor float64
}

func defaultZScoreConfig() ZScoreConfig {
	return ZScoreConfig{
		WarmupSamples:   30,
		ZThreshold:      3.0,
		SeverityDivisor: 6.0,
	}
}

// ─── ZScore engine ────────────────────────────────────────────────────────────

// ZScoreEngine detects anomalies using Welford's online algorithm for computing
// running mean and variance without storing the full history.
type ZScoreEngine struct {
	mu     sync.RWMutex
	series map[string]*seriesStat
	cfg    ZScoreConfig
}

type seriesStat struct {
	mean float64
	m2   float64
	n    int64
}

// NewZScoreEngine returns an engine with default configuration
// (warmup=30, threshold=3σ, severity_divisor=6).
func NewZScoreEngine() *ZScoreEngine {
	return NewZScoreEngineWithConfig(defaultZScoreConfig())
}

// NewZScoreEngineWithConfig returns an engine with the provided configuration.
// Any zero-value fields are replaced with their defaults.
func NewZScoreEngineWithConfig(cfg ZScoreConfig) *ZScoreEngine {
	if cfg.WarmupSamples < 2 {
		cfg.WarmupSamples = defaultZScoreConfig().WarmupSamples
	}
	if cfg.ZThreshold <= 0 {
		cfg.ZThreshold = defaultZScoreConfig().ZThreshold
	}
	if cfg.SeverityDivisor <= 0 {
		cfg.SeverityDivisor = defaultZScoreConfig().SeverityDivisor
	}
	return &ZScoreEngine{
		series: make(map[string]*seriesStat),
		cfg:    cfg,
	}
}

// AddSample updates the running statistics for a metric+device key using
// Welford's online algorithm (numerically stable, O(1) memory).
func (e *ZScoreEngine) AddSample(ctx context.Context, s BaselineSample) {
	key := s.Metric + "|" + s.DeviceID
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.series[key]
	if !ok {
		st = &seriesStat{}
		e.series[key] = st
	}
	st.n++
	delta := s.Value - st.mean
	st.mean += delta / float64(st.n)
	delta2 := s.Value - st.mean
	st.m2 += delta * delta2
}

func (e *ZScoreEngine) variance(st *seriesStat) float64 {
	if st.n < 2 {
		return 0
	}
	return st.m2 / float64(st.n-1)
}

// CheckDetection evaluates every entity in the detection against the baseline
// statistics for its class+device key and emits Findings for z-score outliers.
func (e *ZScoreEngine) CheckDetection(ctx context.Context, d *ev.Detection) ([]Finding, error) {
	findings := []Finding{}
	for _, ent := range d.Entities {
		key := ent.EntityClass + "|" + d.DeviceID
		e.mu.RLock()
		st, ok := e.series[key]
		e.mu.RUnlock()
		if !ok || st.n < e.cfg.WarmupSamples {
			continue
		}

		topScore := 0.0
		for _, c := range ent.Candidates {
			topScore = math.Max(topScore, c.Score)
		}

		sd := math.Sqrt(e.variance(st))
		if sd <= 0 {
			continue
		}
		z := math.Abs(topScore-st.mean) / sd
		if z > e.cfg.ZThreshold {
			findings = append(findings, Finding{
				FindingID:   "anom-" + d.DetectionID + "-" + ent.EntityID,
				Detector:    DetectorZScore,
				Severity:    math.Min(1.0, z/e.cfg.SeverityDivisor),
				Score:       z,
				DeviceID:    d.DeviceID,
				EvidenceIDs: []string{d.DetectionID},
				TrackIDs:    []string{ent.EntityID},
				DetectedAt:  time.Now().UTC(),
				Description: "z-score deviation z=" + strconv.FormatFloat(z, 'f', 2, 64),
			})
		}
	}
	return findings, nil
}

func (e *ZScoreEngine) CheckTrack(_ context.Context, _ *ev.TrackUpdate) ([]Finding, error) {
	return nil, nil
}

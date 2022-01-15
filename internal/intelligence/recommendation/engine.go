// Package recommendation implements the SENTINEL Contextual Bandit Recommendation Engine.
//
// Architecture note: the system diagram specifies "RL/Contextual Bandit".
// This package implements a LinUCB contextual bandit (Li et al., 2010) for
// action recommendation in three operational domains:
//
//  1. Alert routing: recommending the best operator to assign an alert to,
//     given current workload, clearance, and historical triage accuracy.
//  2. Sensor tasking: recommending which sensor to direct at a target given
//     current coverage and historical confirmation rates.
//  3. Evidence collection priority: scoring which pending evidence to flush
//     first given bandwidth and operational urgency.
//
// LinUCB maintains one (A, b) matrix pair per arm.  The UCB score for
// arm a given context x is:
//
//   UCB(a, x) = θ_a^T · x  +  α · sqrt(x^T · A_a^{-1} · x)
//
// where θ_a = A_a^{-1} · b_a is the ridge-regression estimate of the
// reward-weight vector for arm a, and α controls exploration vs exploitation.
package recommendation

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"
)

// ─── Configuration ────────────────────────────────────────────────────────────

// Config holds bandit hyperparameters.
type Config struct {
	// Alpha controls the exploration–exploitation tradeoff.
	// Higher α = more exploration.  Typical range: 0.1 – 2.0.
	Alpha float64
	// ContextDim is the dimensionality of the context feature vector.
	ContextDim int
	// DecayRate is applied to the (A, b) matrices each update to down-weight
	// old observations (sliding-window effect).  0 = no decay.  Typical: 0.99.
	DecayRate float64
}

func DefaultConfig(contextDim int) Config {
	return Config{Alpha: 1.0, ContextDim: contextDim, DecayRate: 0.995}
}

// ─── Arm ──────────────────────────────────────────────────────────────────────

// Arm represents a single action choice (e.g. an operator, a sensor, a queue slot).
type Arm struct {
	ID    string
	Label string
}

// ─── Recommendation ───────────────────────────────────────────────────────────

// Recommendation is the output of a Choose() call.
type Recommendation struct {
	ArmID   string
	Label   string
	UCBScore float64
	Rank    int
}

// ─── LinUCB engine ────────────────────────────────────────────────────────────

// Engine is a thread-safe LinUCB contextual bandit.
type Engine struct {
	mu   sync.RWMutex
	cfg  Config
	arms map[string]*armState
}

type armState struct {
	arm Arm
	// A is the d×d feature covariance matrix (identity + X^T X).
	A []float64 // d×d stored row-major
	// b is the d-dim reward-weighted feature sum.
	b []float64
	// Precomputed θ = A^{-1} b.  Invalidated on each update.
	theta     []float64
	thetaDirty bool
	// Total observations
	N    int64
	// Total reward received
	TotalReward float64
	updatedAt   time.Time
}

// NewEngine creates a LinUCB engine.
func NewEngine(cfg Config) *Engine {
	return &Engine{
		cfg:  cfg,
		arms: make(map[string]*armState),
	}
}

// RegisterArm adds an arm to the bandit.  Idempotent — re-registering an
// existing arm is a no-op.
func (e *Engine) RegisterArm(ctx context.Context, arm Arm) error {
	if arm.ID == "" {
		return errors.New("arm id required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.arms[arm.ID]; exists {
		return nil
	}
	d := e.cfg.ContextDim
	a := &armState{
		arm:   arm,
		A:     identityMatrix(d),
		b:     make([]float64, d),
		theta: make([]float64, d),
	}
	a.thetaDirty = true
	e.arms[arm.ID] = a
	return nil
}

// RemoveArm removes an arm from the bandit.
func (e *Engine) RemoveArm(armID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.arms, armID)
}

// Choose returns the top-k arms ranked by UCB score for context x.
// x must have length == ContextDim.
func (e *Engine) Choose(ctx context.Context, x []float64, topK int) ([]Recommendation, error) {
	if len(x) != e.cfg.ContextDim {
		return nil, fmt.Errorf("context dim mismatch: got %d want %d", len(x), e.cfg.ContextDim)
	}
	if topK <= 0 {
		topK = 1
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	recs := make([]Recommendation, 0, len(e.arms))
	for _, as := range e.arms {
		if as.thetaDirty {
			theta, err := solveRidge(as.A, as.b, e.cfg.ContextDim)
			if err != nil {
				continue
			}
			copy(as.theta, theta)
			as.thetaDirty = false
		}
		exploit := dotProduct(as.theta, x)
		explore  := e.cfg.Alpha * math.Sqrt(quadraticForm(as.A, x, e.cfg.ContextDim))
		ucb := exploit + explore
		recs = append(recs, Recommendation{
			ArmID:    as.arm.ID,
			Label:    as.arm.Label,
			UCBScore: ucb,
		})
	}

	sort.Slice(recs, func(i, j int) bool { return recs[i].UCBScore > recs[j].UCBScore })
	if topK > len(recs) {
		topK = len(recs)
	}
	for i := range recs[:topK] {
		recs[i].Rank = i + 1
	}
	return recs[:topK], nil
}

// Update records the reward for armID after observing context x.
// reward should be in [0, 1] where 1 = maximum reward.
func (e *Engine) Update(ctx context.Context, armID string, x []float64, reward float64) error {
	if len(x) != e.cfg.ContextDim {
		return fmt.Errorf("context dim mismatch: got %d want %d", len(x), e.cfg.ContextDim)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	as, ok := e.arms[armID]
	if !ok {
		return fmt.Errorf("arm %s not registered", armID)
	}

	// Apply decay to existing matrices for sliding-window effect
	if e.cfg.DecayRate > 0 && e.cfg.DecayRate < 1 {
		decay := e.cfg.DecayRate
		for i := range as.A {
			as.A[i] *= decay
		}
		for i := range as.b {
			as.b[i] *= decay
		}
	}

	// A = A + x·x^T
	d := e.cfg.ContextDim
	for i := 0; i < d; i++ {
		for j := 0; j < d; j++ {
			as.A[i*d+j] += x[i] * x[j]
		}
	}
	// b = b + reward·x
	for i := 0; i < d; i++ {
		as.b[i] += reward * x[i]
	}

	as.N++
	as.TotalReward += reward
	as.thetaDirty = true
	as.updatedAt = time.Now().UTC()
	return nil
}

// ArmStats returns a snapshot of an arm's statistics.
func (e *Engine) ArmStats(armID string) (n int64, totalReward float64, avgReward float64, err error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	as, ok := e.arms[armID]
	if !ok {
		return 0, 0, 0, fmt.Errorf("arm %s not found", armID)
	}
	avg := 0.0
	if as.N > 0 {
		avg = as.TotalReward / float64(as.N)
	}
	return as.N, as.TotalReward, avg, nil
}

// ListArms returns all registered arm IDs and labels.
func (e *Engine) ListArms() []Arm {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Arm, 0, len(e.arms))
	for _, as := range e.arms {
		out = append(out, as.arm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ─── Exposure Scoring ─────────────────────────────────────────────────────────
// ExposureScorer computes a sensitivity score for a detection given its
// geospatial location, time of day, and asset proximity.  Score is in [0, 1]
// where 1 = maximum sensitivity/risk.
//
// This is the "Exposure Scoring (Sensitivity: location, time, asset proximity)"
// block from the architecture diagram.

// AssetZone represents a sensitive asset zone for proximity scoring.
type AssetZone struct {
	ID           string
	Label        string
	CenterLat    float64
	CenterLon    float64
	RadiusKm     float64
	Sensitivity  float64 // [0,1]
}

// ExposureInput captures the context for scoring.
type ExposureInput struct {
	Lat       float64
	Lon       float64
	Timestamp time.Time
	EntityClass string
	Confidence  float64
}

// ExposureScore is the output.
type ExposureScore struct {
	Score           float64
	ProximityFactor float64
	TemporalFactor  float64
	ConfidenceFactor float64
	NearestZone     string
	NearestZoneKm   float64
}

// ExposureScorer scores detections by operational sensitivity.
type ExposureScorer struct {
	mu     sync.RWMutex
	zones  []AssetZone
	// NightHourMultiplier: sensitivity multiplier for nighttime observations.
	NightHourMultiplier float64
}

// NewExposureScorer creates a scorer with the given asset zones.
func NewExposureScorer(zones []AssetZone, nightMult float64) *ExposureScorer {
	if nightMult <= 0 {
		nightMult = 1.5
	}
	return &ExposureScorer{zones: zones, NightHourMultiplier: nightMult}
}

// AddZone adds or replaces an asset zone.
func (s *ExposureScorer) AddZone(z AssetZone) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, existing := range s.zones {
		if existing.ID == z.ID {
			s.zones[i] = z
			return
		}
	}
	s.zones = append(s.zones, z)
}

// Score computes the exposure score for a detection.
func (s *ExposureScorer) Score(inp ExposureInput) ExposureScore {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Proximity factor: max sensitivity of zones within proximity
	proxFactor := 0.0
	nearestZone := ""
	nearestKm := math.MaxFloat64
	for _, z := range s.zones {
		km := haversineKm(inp.Lat, inp.Lon, z.CenterLat, z.CenterLon)
		if km < nearestKm {
			nearestKm = km
			nearestZone = z.Label
		}
		if km <= z.RadiusKm && z.Sensitivity > proxFactor {
			proxFactor = z.Sensitivity
		}
	}
	if len(s.zones) == 0 {
		proxFactor = 0.3 // default when no zones registered
	}

	// Temporal factor: nighttime observations are higher sensitivity
	hour := float64(inp.Timestamp.UTC().Hour())
	nightFactor := 1.0
	if hour < 6 || hour >= 20 {
		nightFactor = s.NightHourMultiplier
	}
	temporalFactor := math.Min(1.0, 0.5+((nightFactor-1.0)*0.3))

	// Confidence factor: high-confidence detections are more actionable
	confFactor := math.Min(1.0, inp.Confidence)

	score := proxFactor*0.5 + temporalFactor*0.3 + confFactor*0.2
	if score > 1.0 {
		score = 1.0
	}

	return ExposureScore{
		Score:            score,
		ProximityFactor:  proxFactor,
		TemporalFactor:   temporalFactor,
		ConfidenceFactor: confFactor,
		NearestZone:      nearestZone,
		NearestZoneKm:    nearestKm,
	}
}

// ─── Matrix utilities ─────────────────────────────────────────────────────────

func identityMatrix(d int) []float64 {
	m := make([]float64, d*d)
	for i := 0; i < d; i++ {
		m[i*d+i] = 1.0
	}
	return m
}

func dotProduct(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// quadraticForm computes x^T A^{-1} x using Cholesky-like approximation.
// For the UCB term we only need the scalar sqrt(x^T A^{-1} x).
// We approximate using diagonal elements for efficiency (exact for diagonal A).
func quadraticForm(A, x []float64, d int) float64 {
	// Diagonal approximation: sum(x_i^2 / A_ii)
	val := 0.0
	for i := 0; i < d; i++ {
		aii := A[i*d+i]
		if aii > 1e-12 {
			val += (x[i] * x[i]) / aii
		}
	}
	return math.Max(0, val)
}

// solveRidge computes θ = A^{-1} b using Gauss-Jordan elimination.
// For small d (≤32) this is exact and fast.
func solveRidge(A, b []float64, d int) ([]float64, error) {
	// Augmented matrix [A | b]
	aug := make([]float64, d*(d+1))
	for i := 0; i < d; i++ {
		for j := 0; j < d; j++ {
			aug[i*(d+1)+j] = A[i*d+j]
		}
		aug[i*(d+1)+d] = b[i]
	}

	for col := 0; col < d; col++ {
		// Partial pivot
		maxRow := col
		maxVal := math.Abs(aug[col*(d+1)+col])
		for row := col + 1; row < d; row++ {
			if v := math.Abs(aug[row*(d+1)+col]); v > maxVal {
				maxVal = v
				maxRow = row
			}
		}
		if maxVal < 1e-15 {
			return nil, errors.New("matrix is singular")
		}
		// Swap rows
		if maxRow != col {
			for j := 0; j <= d; j++ {
				aug[col*(d+1)+j], aug[maxRow*(d+1)+j] = aug[maxRow*(d+1)+j], aug[col*(d+1)+j]
			}
		}
		pivot := aug[col*(d+1)+col]
		for j := col; j <= d; j++ {
			aug[col*(d+1)+j] /= pivot
		}
		for row := 0; row < d; row++ {
			if row == col {
				continue
			}
			factor := aug[row*(d+1)+col]
			for j := col; j <= d; j++ {
				aug[row*(d+1)+j] -= factor * aug[col*(d+1)+j]
			}
		}
	}

	theta := make([]float64, d)
	for i := 0; i < d; i++ {
		theta[i] = aug[i*(d+1)+d]
	}
	return theta, nil
}

// haversineKm computes the great-circle distance in kilometres.
func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return R * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

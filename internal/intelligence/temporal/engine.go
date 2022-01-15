package temporal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

// ─── Domain types ─────────────────────────────────────────────────────────────

// Observation is a geo-timestamped detection of an entity at a known location.
type Observation struct {
	ObsID      string
	EntityID   string
	TrackID    string
	Timestamp  time.Time
	Position   api.GeoPoint
	Heading    float64 // degrees, 0 = North
	SpeedMPS   float64
	Confidence float64
	SensorID   string
	Provenance api.ProvenanceGrade
	Raw        *ev.Detection
}

// TrackState is the Kalman-filter state estimate for one entity track.
// State vector: [lat, lon, vLat, vLon] (velocities in deg/s).
type TrackState struct {
	TrackID      string
	EntityID     string
	UpdatedAt    time.Time
	// State estimate [lat, lon, dLat/dt, dLon/dt]
	X            [4]float64
	// Error covariance (4×4, stored row-major)
	P            [16]float64
	Observations []Observation
	DwellZone    string
	DwellSince   time.Time
	LastSeen     time.Time
	Closed       bool
}

// PatternEvent captures a detected temporal pattern for an entity.
type PatternEvent struct {
	EventID    string
	EntityID   string
	Kind       string // "recurrence", "synchrony", "gap_anomaly", "dwell_exceeded"
	Score      float64
	Details    string
	DetectedAt time.Time
}

// ─── TrackPredictor interface ─────────────────────────────────────────────────

// TrackPredictor is the pluggable sequence model backend.
// The default implementation is KalmanPredictor; a Transformer can be
// substituted without changing any call sites.
type TrackPredictor interface {
	// Predict advances state X forward by dt seconds and returns predicted [lat, lon].
	Predict(state *TrackState, dt time.Duration) (lat, lon float64)
	// Update incorporates a new observation and returns the corrected state.
	Update(state *TrackState, obs *Observation) *TrackState
}

// ─── Kalman-filter predictor ──────────────────────────────────────────────────

// KalmanPredictor implements a linear constant-velocity Kalman filter.
//
// State: x = [lat, lon, vLat, vLon]
// Process model: x_{k+1} = F·x_k + noise
// Observation model: z_k = H·x_k + noise
type KalmanPredictor struct {
	// Process noise variance for position and velocity
	SigmaPos float64 // degrees²/s
	SigmaVel float64 // (degrees/s)²/s
	// Measurement noise variance
	SigmaMeas float64 // degrees²
}

func DefaultKalmanPredictor() *KalmanPredictor {
	return &KalmanPredictor{
		SigmaPos:  1e-10,
		SigmaVel:  1e-12,
		SigmaMeas: 1e-8,
	}
}

// Predict projects the state forward by dt using the constant-velocity model.
func (k *KalmanPredictor) Predict(state *TrackState, dt time.Duration) (float64, float64) {
	dtS := dt.Seconds()
	lat := state.X[0] + state.X[2]*dtS
	lon := state.X[1] + state.X[3]*dtS
	return lat, lon
}

// Update runs one Kalman filter update step with the new observation.
func (k *KalmanPredictor) Update(state *TrackState, obs *Observation) *TrackState {
	if state == nil || obs == nil {
		return state
	}
	next := *state

	dtS := obs.Timestamp.Sub(state.UpdatedAt).Seconds()
	if dtS < 0 {
		dtS = 0
	}

	// Predict step: x_pred = F·x  (F is constant-velocity transition)
	xp := [4]float64{
		state.X[0] + state.X[2]*dtS,
		state.X[1] + state.X[3]*dtS,
		state.X[2],
		state.X[3],
	}

	// Simplified P propagation: P_pred = F·P·F^T + Q
	// For the 4×4 case we use the analytic form of the constant-velocity Q matrix.
	dt2 := dtS * dtS
	dt3 := dt2 * dtS
	dt4 := dt3 * dtS
	qPos := k.SigmaPos
	qVel := k.SigmaVel
	// Q diagonal approximation (position blocks)
	pNew := next.P
	pNew[0]  += qPos*dt4/4 + state.P[0]
	pNew[5]  += qPos*dt4/4 + state.P[5]
	pNew[10] += qVel*dt2   + state.P[10]
	pNew[15] += qVel*dt2   + state.P[15]
	pNew[2]  += qPos*dt3/2
	pNew[8]  += qPos*dt3/2
	pNew[7]  += qPos*dt3/2
	pNew[13] += qPos*dt3/2

	// Innovation: z - H·x_pred  (H projects to [lat, lon])
	innov := [2]float64{
		obs.Position.Latitude  - xp[0],
		obs.Position.Longitude - xp[1],
	}

	// S = H·P_pred·H^T + R  (simplified: just diagonal elements)
	s00 := pNew[0] + k.SigmaMeas
	s11 := pNew[5] + k.SigmaMeas

	// Kalman gain K = P_pred·H^T·S^-1
	k00 := pNew[0] / s00
	k11 := pNew[5] / s11
	k20 := pNew[8] / s00
	k31 := pNew[13] / s11

	// State update
	next.X[0] = xp[0] + k00*innov[0]
	next.X[1] = xp[1] + k11*innov[1]
	next.X[2] = xp[2] + k20*innov[0]
	next.X[3] = xp[3] + k31*innov[1]

	// Covariance update: P = (I - K·H)·P_pred
	next.P[0]  = (1-k00)*pNew[0]
	next.P[5]  = (1-k11)*pNew[5]
	next.P[10] = pNew[10] - k20*pNew[2]
	next.P[15] = pNew[15] - k31*pNew[7]

	next.UpdatedAt = obs.Timestamp
	next.LastSeen  = obs.Timestamp
	next.Observations = append(next.Observations, *obs)
	if len(next.Observations) > 500 {
		next.Observations = next.Observations[len(next.Observations)-500:]
	}
	return &next
}

// ─── TemporalEngine ───────────────────────────────────────────────────────────

// EngineConfig holds tunable parameters.
type EngineConfig struct {
	// TrackTimeoutIdle: close a track after this long with no observations.
	TrackTimeoutIdle time.Duration
	// MaxDeadReckonDuration: maximum gap to fill with dead-reckoning.
	MaxDeadReckonDuration time.Duration
	// DwellThreshold: minimum dwell time before a dwell event is reported.
	DwellThreshold time.Duration
	// RecurrenceWindow: look-back window for recurrence pattern detection.
	RecurrenceWindow time.Duration
	// GapAnomalyThreshold: inter-arrival gap z-score threshold.
	GapAnomalyThreshold float64
	// SynchronyWindowSec: maximum time between two entity observations to flag as synchronised.
	SynchronyWindowSec float64
}

func DefaultEngineConfig() EngineConfig {
	return EngineConfig{
		TrackTimeoutIdle:       5 * time.Minute,
		MaxDeadReckonDuration:  2 * time.Minute,
		DwellThreshold:         3 * time.Minute,
		RecurrenceWindow:       24 * time.Hour,
		GapAnomalyThreshold:    3.5,
		SynchronyWindowSec:     30,
	}
}

// Engine is the main temporal reasoning service.
type Engine struct {
	mu        sync.RWMutex
	cfg       EngineConfig
	predictor TrackPredictor
	tracks    map[string]*TrackState        // trackID → state
	byEntity  map[string][]string           // entityID → []trackID
	patterns  []PatternEvent
	// gap statistics per entity: Welford running mean/variance
	gapStats  map[string]*welfordStat
}

type welfordStat struct {
	n    int64
	mean float64
	m2   float64
}

func (w *welfordStat) update(x float64) {
	w.n++
	delta := x - w.mean
	w.mean += delta / float64(w.n)
	w.m2 += delta * (x - w.mean)
}

func (w *welfordStat) variance() float64 {
	if w.n < 2 {
		return 0
	}
	return w.m2 / float64(w.n-1)
}

// NewEngine creates a TemporalEngine with the given config and predictor.
// Pass nil for predictor to use the default KalmanPredictor.
func NewEngine(cfg EngineConfig, predictor TrackPredictor) *Engine {
	if predictor == nil {
		predictor = DefaultKalmanPredictor()
	}
	return &Engine{
		cfg:       cfg,
		predictor: predictor,
		tracks:    make(map[string]*TrackState),
		byEntity:  make(map[string][]string),
		gapStats:  make(map[string]*welfordStat),
	}
}

// IngestObservation processes a new sensor observation, updates or creates the
// corresponding track state, and returns any pattern events triggered.
func (e *Engine) IngestObservation(ctx context.Context, obs Observation) ([]PatternEvent, error) {
	if obs.EntityID == "" {
		return nil, errors.New("entity id required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	// Find or create track for this entity
	trackID := obs.TrackID
	if trackID == "" {
		trackID = e.activeTrackForEntity(obs.EntityID)
	}
	if trackID == "" {
		trackID = fmt.Sprintf("trk-%s-%d", obs.EntityID, time.Now().UnixNano())
	}

	state, exists := e.tracks[trackID]
	if !exists {
		state = &TrackState{
			TrackID:  trackID,
			EntityID: obs.EntityID,
			UpdatedAt: obs.Timestamp,
			X: [4]float64{obs.Position.Latitude, obs.Position.Longitude, 0, 0},
		}
		// Initialize P to large uncertainty
		state.P[0] = 1e-4; state.P[5] = 1e-4; state.P[10] = 1e-6; state.P[15] = 1e-6
		e.tracks[trackID] = state
		e.byEntity[obs.EntityID] = append(e.byEntity[obs.EntityID], trackID)
	}

	// Update gap statistics
	if !state.LastSeen.IsZero() {
		gap := obs.Timestamp.Sub(state.LastSeen).Seconds()
		if _, ok := e.gapStats[obs.EntityID]; !ok {
			e.gapStats[obs.EntityID] = &welfordStat{}
		}
		e.gapStats[obs.EntityID].update(gap)
	}

	// Kalman update
	e.tracks[trackID] = e.predictor.Update(state, &obs)

	events := e.detectPatterns(obs)
	e.patterns = append(e.patterns, events...)
	return events, nil
}

// DeadReckon projects a track forward to `at` if the gap is within MaxDeadReckonDuration.
// Returns nil if the track is closed or the gap exceeds the maximum.
func (e *Engine) DeadReckon(trackID string, at time.Time) (*api.GeoPoint, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	state, ok := e.tracks[trackID]
	if !ok {
		return nil, fmt.Errorf("track %s not found", trackID)
	}
	if state.Closed {
		return nil, fmt.Errorf("track %s is closed", trackID)
	}
	dt := at.Sub(state.UpdatedAt)
	if dt < 0 {
		return nil, errors.New("cannot project backward in time")
	}
	if dt > e.cfg.MaxDeadReckonDuration {
		return nil, fmt.Errorf("gap %.0fs exceeds max dead-reckoning window %.0fs",
			dt.Seconds(), e.cfg.MaxDeadReckonDuration.Seconds())
	}
	lat, lon := e.predictor.Predict(state, dt)
	return &api.GeoPoint{Latitude: lat, Longitude: lon}, nil
}

// TrackSnapshot returns a copy of the current track state.
func (e *Engine) TrackSnapshot(trackID string) (*TrackState, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s, ok := e.tracks[trackID]
	if !ok {
		return nil, fmt.Errorf("track %s not found", trackID)
	}
	cp := *s
	return &cp, nil
}

// RecentPatterns returns pattern events newer than since.
func (e *Engine) RecentPatterns(since time.Time) []PatternEvent {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := []PatternEvent{}
	for _, p := range e.patterns {
		if p.DetectedAt.After(since) {
			out = append(out, p)
		}
	}
	return out
}

// PruneStale closes tracks that have not received observations within TrackTimeoutIdle.
func (e *Engine) PruneStale(ctx context.Context) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	cutoff := time.Now().UTC().Add(-e.cfg.TrackTimeoutIdle)
	closed := 0
	for id, state := range e.tracks {
		if !state.Closed && state.LastSeen.Before(cutoff) && !state.LastSeen.IsZero() {
			e.tracks[id].Closed = true
			closed++
		}
	}
	return closed
}

// Trajectory returns the smoothed position history for a track.
func (e *Engine) Trajectory(trackID string) ([]api.GeoPoint, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	state, ok := e.tracks[trackID]
	if !ok {
		return nil, fmt.Errorf("track %s not found", trackID)
	}
	pts := make([]api.GeoPoint, len(state.Observations))
	for i, o := range state.Observations {
		pts[i] = o.Position
	}
	return pts, nil
}

// DwellTime returns how long entity has been in the current zone.
func (e *Engine) DwellTime(entityID string) (time.Duration, string, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	tid := e.activeTrackForEntity(entityID)
	if tid == "" {
		return 0, "", false
	}
	s := e.tracks[tid]
	if s.DwellSince.IsZero() {
		return 0, "", false
	}
	return time.Since(s.DwellSince), s.DwellZone, true
}

// SynchronyCheck tests whether two entities were observed within SynchronyWindowSec
// of each other at any point in their recent history.
func (e *Engine) SynchronyCheck(ctx context.Context, entityA, entityB string) (bool, float64, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	obsA := e.allObservationsForEntity(entityA)
	obsB := e.allObservationsForEntity(entityB)
	if len(obsA) == 0 || len(obsB) == 0 {
		return false, 0, nil
	}
	// Sort both by time
	sort.Slice(obsA, func(i, j int) bool { return obsA[i].Timestamp.Before(obsA[j].Timestamp) })
	sort.Slice(obsB, func(i, j int) bool { return obsB[i].Timestamp.Before(obsB[j].Timestamp) })

	minGap := math.MaxFloat64
	j := 0
	for _, a := range obsA {
		for j < len(obsB) && obsB[j].Timestamp.Before(a.Timestamp) {
			j++
		}
		if j < len(obsB) {
			gap := math.Abs(obsB[j].Timestamp.Sub(a.Timestamp).Seconds())
			if gap < minGap {
				minGap = gap
			}
		}
	}

	synced := minGap <= e.cfg.SynchronyWindowSec
	score := 1.0 - math.Min(1.0, minGap/e.cfg.SynchronyWindowSec)
	return synced, score, nil
}

// ─── Internal helpers ─────────────────────────────────────────────────────────

// activeTrackForEntity finds the most recently updated open track for entityID.
// Caller must hold at least a read lock.
func (e *Engine) activeTrackForEntity(entityID string) string {
	tids := e.byEntity[entityID]
	if len(tids) == 0 {
		return ""
	}
	var best *TrackState
	var bestID string
	for _, tid := range tids {
		s, ok := e.tracks[tid]
		if !ok || s.Closed {
			continue
		}
		if best == nil || s.UpdatedAt.After(best.UpdatedAt) {
			best = s
			bestID = tid
		}
	}
	return bestID
}

func (e *Engine) allObservationsForEntity(entityID string) []Observation {
	out := []Observation{}
	for _, tid := range e.byEntity[entityID] {
		if s, ok := e.tracks[tid]; ok {
			out = append(out, s.Observations...)
		}
	}
	return out
}

// detectPatterns checks the new observation against known temporal patterns.
// Caller must hold the write lock.
func (e *Engine) detectPatterns(obs Observation) []PatternEvent {
	events := []PatternEvent{}
	now := time.Now().UTC()

	// 1. Gap anomaly detection via z-score on inter-arrival times
	if ws, ok := e.gapStats[obs.EntityID]; ok && ws.n >= 10 {
		tid := e.activeTrackForEntity(obs.EntityID)
		if tid != "" {
			state := e.tracks[tid]
			if !state.LastSeen.IsZero() {
				gap := obs.Timestamp.Sub(state.LastSeen).Seconds()
				sd := math.Sqrt(ws.variance())
				if sd > 0 {
					z := math.Abs(gap-ws.mean) / sd
					if z > e.cfg.GapAnomalyThreshold {
						events = append(events, PatternEvent{
							EventID:    fmt.Sprintf("gap-anom-%s-%d", obs.EntityID, now.UnixNano()),
							EntityID:   obs.EntityID,
							Kind:       "gap_anomaly",
							Score:      math.Min(1.0, z/10.0),
							Details:    fmt.Sprintf("inter-arrival gap %.1fs is %.1fσ from mean %.1fs", gap, z, ws.mean),
							DetectedAt: now,
						})
					}
				}
			}
		}
	}

	// 2. Dwell time exceeded
	tid := e.activeTrackForEntity(obs.EntityID)
	if tid != "" {
		state := e.tracks[tid]
		if !state.DwellSince.IsZero() && !state.Closed {
			dwell := obs.Timestamp.Sub(state.DwellSince)
			if dwell > e.cfg.DwellThreshold {
				events = append(events, PatternEvent{
					EventID:    fmt.Sprintf("dwell-%s-%d", obs.EntityID, now.UnixNano()),
					EntityID:   obs.EntityID,
					Kind:       "dwell_exceeded",
					Score:      math.Min(1.0, dwell.Seconds()/e.cfg.DwellThreshold.Seconds()),
					Details:    fmt.Sprintf("entity has dwelled in zone %s for %.0f minutes", state.DwellZone, dwell.Minutes()),
					DetectedAt: now,
				})
			}
		}
	}

	return events
}

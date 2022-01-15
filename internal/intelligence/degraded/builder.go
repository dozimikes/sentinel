package degraded

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type SensorStatus struct {
	SensorID   string
	Modality   string
	LastSeen   time.Time
	Health     float64
	Online     bool
	StaleAfter time.Duration
}

type CoverageTracker struct {
	mu          sync.RWMutex
	zoneID      string
	sensors     map[string]*SensorStatus
	modToSensors map[string][]string
}

func NewCoverageTracker(zoneID string) *CoverageTracker {
	return &CoverageTracker{
		zoneID:       zoneID,
		sensors:      make(map[string]*SensorStatus),
		modToSensors: make(map[string][]string),
	}
}

func (t *CoverageTracker) Register(s SensorStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s.StaleAfter == 0 {
		s.StaleAfter = 5 * time.Minute
	}
	cp := s
	t.sensors[s.SensorID] = &cp
	t.modToSensors[s.Modality] = appendUnique(t.modToSensors[s.Modality], s.SensorID)
}

func appendUnique(list []string, id string) []string {
	for _, x := range list {
		if x == id {
			return list
		}
	}
	return append(list, id)
}

func (t *CoverageTracker) Heartbeat(sensorID string, health float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.sensors[sensorID]
	if !ok {
		return
	}
	s.LastSeen = time.Now().UTC()
	if health >= 0 && health <= 1 {
		s.Health = health
	}
	s.Online = true
}

func (t *CoverageTracker) MarkOffline(sensorID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.sensors[sensorID]; ok {
		s.Online = false
	}
}

func (t *CoverageTracker) BuildState(ctx context.Context) *api.SystemEvidenceState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	now := time.Now().UTC()
	state := &api.SystemEvidenceState{
		ZoneID:             t.zoneID,
		AsOf:               now,
		PerModalityCoverage: make(map[string]api.SensorCoverageState),
		PerSensorCoverage:  make(map[string]api.SensorCoverageState),
		Reasons:            []string{},
	}
	if len(t.sensors) == 0 {
		state.Reasons = append(state.Reasons, "no_sensors_registered")
		state.OverallConfidenceCap = 0.2
		state.OverallObservationConfidence = 0.1
		return state
	}
	onlinePerMod := make(map[string]int)
	totalPerMod := make(map[string]int)
	onlineCount := 0
	healthySum := 0.0
	modesOffline := []string{}
	modesDegraded := []string{}
	unavailableModalities := []string{}
	for _, s := range t.sensors {
		mod := s.Modality
		if mod == "" {
			mod = "unknown"
		}
		totalPerMod[mod]++
		age := now.Sub(s.LastSeen)
		stale := s.LastSeen.IsZero() || age > s.StaleAfter
		online := s.Online && !stale
		health := s.Health
		if health < 0 {
			health = 0
		}
		if health > 1 {
			health = 1
		}
		cov := api.CoverageAvailable
		if !online {
			cov = api.CoverageUnavailable
		} else if health < 0.5 || age > (s.StaleAfter/2) {
			cov = api.CoverageDegraded
		} else if health < 0.85 {
			cov = api.CoveragePartial
		}
		state.PerSensorCoverage[s.SensorID] = cov
		if online {
			onlinePerMod[mod]++
			onlineCount++
			healthySum += health
		}
	}
	for mod, total := range totalPerMod {
		online := onlinePerMod[mod]
		switch {
		case online == 0:
			state.PerModalityCoverage[mod] = api.CoverageUnavailable
			unavailableModalities = append(unavailableModalities, mod)
		case online == total && online >= 1:
			state.PerModalityCoverage[mod] = api.CoverageAvailable
		case float64(online)/float64(total) >= 0.5:
			state.PerModalityCoverage[mod] = api.CoveragePartial
			modesDegraded = append(modesDegraded, mod)
		default:
			state.PerModalityCoverage[mod] = api.CoverageDegraded
			modesOffline = append(modesOffline, mod)
		}
	}
	ratioOnline := float64(onlineCount) / float64(len(t.sensors))
	avgHealth := 0.0
	if onlineCount > 0 {
		avgHealth = healthySum / float64(onlineCount)
	}
	overall := 0.5*ratioOnline + 0.5*avgHealth
	if overall < 0 {
		overall = 0
	}
	if overall > 1 {
		overall = 1
	}
	state.OverallObservationConfidence = overall
	cap := 1.0
	if len(unavailableModalities) > 0 {
		cap -= 0.15 * float64(len(unavailableModalities))
		state.Reasons = append(state.Reasons, fmt.Sprintf("%s corroboration unavailable", strings.Join(unavailableModalities, "/")))
	}
	if len(modesDegraded) > 0 {
		cap -= 0.08 * float64(len(modesDegraded))
		state.Reasons = append(state.Reasons, fmt.Sprintf("%s coverage degraded", strings.Join(modesDegraded, "/")))
	}
	if len(modesOffline) > 0 {
		cap -= 0.10 * float64(len(modesOffline))
		state.Reasons = append(state.Reasons, fmt.Sprintf("%s sensors mostly offline", strings.Join(modesOffline, "/")))
	}
	if cap > 1 {
		cap = 1
	}
	if cap < 0.2 {
		cap = 0.2
	}
	state.OverallConfidenceCap = cap
	if overall > cap {
		state.OverallObservationConfidence = cap
	}
	if math.Abs(overall-cap) < 0.001 && len(state.Reasons) > 0 {
		state.Reasons = append(state.Reasons, fmt.Sprintf("confidence capped at %.2f due to coverage", cap))
	}
	if len(state.Reasons) == 0 {
		state.Reasons = append(state.Reasons, "all_modalities_available")
	}
	return state
}

func CapConfidenceGivenState(state *api.SystemEvidenceState, conf float64, modality string) (capped float64, reasons []string) {
	if state == nil {
		return conf, nil
	}
	capped = conf
	reasons = []string{}
	if state.OverallConfidenceCap > 0 && conf > state.OverallConfidenceCap {
		capped = state.OverallConfidenceCap
		reasons = append(reasons, fmt.Sprintf("capped to %.2f by overall system cap", state.OverallConfidenceCap))
	}
	if modality != "" {
		if mcov, ok := state.PerModalityCoverage[modality]; ok {
			switch mcov {
			case api.CoverageUnavailable:
				cap := 0.5
				if capped > cap {
					capped = cap
					reasons = append(reasons, fmt.Sprintf("%s offline, confidence capped %.2f", modality, cap))
				}
			case api.CoverageDegraded:
				cap := 0.6
				if capped > cap {
					capped = cap
					reasons = append(reasons, fmt.Sprintf("%s degraded, confidence capped %.2f", modality, cap))
				}
			case api.CoveragePartial:
				cap := 0.8
				if capped > cap {
					capped = cap
					reasons = append(reasons, fmt.Sprintf("%s partial, confidence capped %.2f", modality, cap))
				}
			}
		}
	}
	if len(reasons) == 0 {
		return conf, nil
	}
	return capped, reasons
}

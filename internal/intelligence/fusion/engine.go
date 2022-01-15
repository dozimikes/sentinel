package fusion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/survetic/sentinel/internal/data/provenance"
	"github.com/survetic/sentinel/internal/intelligence/uncertainty"
	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

type SensorObservation struct {
	ID                string
	SensorID          string
	SensorModality    string
	EventClass        string
	Timestamp         time.Time
	ModelConfidence   float64
	SensorHealth      float64
	DataQuality       float64
	TemporalReliab    float64
	ZoneID            string
	Location          *api.GeoPoint
	Uncertainty       *api.Uncertainty
	ProvenanceGrade   api.ProvenanceGrade
	AttestationVerd   api.AttestationVerdict
	ConflictingWith   []string
	CorrelatedWith    []string
	RawDetection      *ev.Detection
}

type FusionTier int

const (
	TierOnNode FusionTier = iota
	TierCentral
)

type Params struct {
	Weights           map[string]float64
	ContradictionPen  float64
	CorrelationDiscount float64
	MinSensorsAgree   int
	HighConfThreshold float64
}

func DefaultParams() *Params {
	return &Params{
		ContradictionPen:    0.7,
		CorrelationDiscount: 0.3,
		MinSensorsAgree:     1,
		HighConfThreshold:   0.85,
	}
}

type Engine struct {
	mu     sync.RWMutex
	tier   FusionTier
	params *Params
}

func NewEngine(tier FusionTier, p *Params) *Engine {
	if p == nil {
		p = DefaultParams()
	}
	return &Engine{tier: tier, params: p}
}

type SensorPair struct {
	A, B string
}

type Result struct {
	FusionEvent          *api.FusionEvent
	EffectiveWeights     map[string]float64
	WeightReasons        map[string][]string
	Contradictions       int
	CorrelatedPairs      []SensorPair
	AgreeCount           int
	DisagreeCount        int
}

func (e *Engine) Fuse(ctx context.Context, observations []*SensorObservation, evidenceState *api.SystemEvidenceState) (*Result, error) {
	if len(observations) == 0 {
		return nil, errors.New("no observations")
	}
	e.mu.RLock()
	p := e.params
	e.mu.RUnlock()

	effWeights := make(map[string]float64, len(observations))
	weightReasons := make(map[string][]string, len(observations))
	agreeCount := 0
	contradictionCount := 0
	corrSet := make(map[string]SensorPair)
	primaryClass := primaryEventClass(observations)
	zoneID := ""
	ts := time.Time{}
	contrib := make([]string, 0, len(observations))
	modalities := make(map[string]bool)
	uncList := make([]*api.Uncertainty, 0, len(observations))
	provSum := 0.0
	healthSum := 0.0
	temporalConsistency := computeTemporalConsistency(observations)

	for _, o := range observations {
		if o == nil {
			continue
		}
		if zoneID == "" {
			zoneID = o.ZoneID
		}
		if ts.IsZero() || o.Timestamp.After(ts) {
			ts = o.Timestamp
		}
		contrib = append(contrib, o.SensorID)
		if o.SensorModality != "" {
			modalities[o.SensorModality] = true
		}
		w, reasons := provenance.EffectiveEvidenceWeight(provenance.WeightInputs{
			ModelConfidence:     o.ModelConfidence,
			SensorHealth:        o.SensorHealth,
			ProvenanceGrade:     o.ProvenanceGrade,
			DataQuality:         o.DataQuality,
			TemporalReliability: o.TemporalReliab,
		})
		effWeights[o.ID] = w
		weightReasons[o.ID] = reasons
		if o.EventClass == primaryClass {
			agreeCount++
		}
		for _, cid := range o.ConflictingWith {
			if cid > o.ID {
				contradictionCount++
			}
		}
		for _, cid := range o.CorrelatedWith {
			if cid > o.ID {
				key := o.ID + "|" + cid
				if _, ok := corrSet[key]; !ok {
					corrSet[key] = SensorPair{A: o.ID, B: cid}
				}
			}
		}
		if o.Uncertainty != nil {
			uncList = append(uncList, o.Uncertainty)
		}
		provSum += o.ProvenanceGrade.NumericWeight()
		healthSum += o.SensorHealth
	}
	n := float64(len(observations))
	if n == 0 {
		return nil, errors.New("zero valid observations")
	}
	disagreeCount := len(observations) - agreeCount

	corrPairs := make([]SensorPair, 0, len(corrSet))
	for _, p := range corrSet {
		corrPairs = append(corrPairs, p)
	}

	combinedUnc := uncertainty.CombineFusion(uncertainty.CombineInputs{
		Inputs:             uncList,
		CorrelatedPairs:    len(corrPairs),
		ContradictionCount: contradictionCount,
	})

	totalWeight := 0.0
	weightedClass := 0.0
	for _, o := range observations {
		w := effWeights[o.ID]
		totalWeight += w
		if o.EventClass == primaryClass {
			weightedClass += w
		}
	}
	if totalWeight <= 0 {
		totalWeight = 1
	}
	rawConf := weightedClass / totalWeight
	if evidenceState != nil && evidenceState.OverallConfidenceCap > 0 {
		if rawConf > evidenceState.OverallConfidenceCap {
			rawConf = evidenceState.OverallConfidenceCap
			if combinedUnc.Confidence > evidenceState.OverallConfidenceCap {
				combinedUnc.Confidence = evidenceState.OverallConfidenceCap
			}
		}
	}
	conf := rawConf
	if conf < combinedUnc.Confidence {
		conf = combinedUnc.Confidence
	}
	if conf > 1 {
		conf = 1
	}

	basis := api.FusionConfidenceBasis{
		SensorAgreementCount:    agreeCount,
		SensorContradictionCount: contradictionCount,
		CorrelatedObservationPairs: len(corrPairs),
		TemporalConsistency:     temporalConsistency,
		SensorHealthAverage:     healthSum / n,
		ProvenanceGradeAverage:  provSum / n,
		EnvironmentalConditions: "",
		BaselineDeviation:       "",
		AdditionalFactors:       map[string]string{},
	}
	if evidenceState != nil && len(evidenceState.Reasons) > 0 {
		basis.AdditionalFactors["coverage_reasons"] = strings.Join(evidenceState.Reasons, "; ")
	}

	// Autonomy class assignment — escalate from the most permissive class
	// upward based on confidence and sensor agreement.
	//
	// ClassA (informational/automated): health, telemetry, or very low
	//         confidence with no agreement — no human review needed.
	// ClassB (investigative): default for all tactical observations;
	//         requires human-in-the-loop.
	// ClassC (consequential): high confidence (≥0.95), strong multi-sensor
	//         agreement (≥3), and no contradictions — requires explicit
	//         human authorization.
	reqAutonomy := classifyAutonomy(primaryClass, conf, agreeCount, contradictionCount, p)

	fusionID := ComputeFusionEventID(zoneID, primaryClass, ts, contrib)
	evt := &api.FusionEvent{
		FusionEventID:       fusionID,
		ZoneID:              zoneID,
		ContributingSensors: contrib,
		EventClass:          primaryClass,
		Confidence:          conf,
		ConfidenceBasis:     basis,
		Timestamp:           ts.UTC(),
		ProvenanceChainRef:  computeChainRef(fusionID, observations),
		Uncertainty:         *combinedUnc,
		SystemEvidenceState: evidenceState,
		RequiredAutonomy:    reqAutonomy,
	}

	return &Result{
		FusionEvent:     evt,
		EffectiveWeights: effWeights,
		WeightReasons:   weightReasons,
		Contradictions:  contradictionCount,
		CorrelatedPairs: corrPairs,
		AgreeCount:      agreeCount,
		DisagreeCount:   disagreeCount,
	}, nil
}

func primaryEventClass(obs []*SensorObservation) string {
	counts := map[string]float64{}
	for _, o := range obs {
		if o == nil {
			continue
		}
		counts[o.EventClass] += o.ModelConfidence
	}
	best := ""
	bestV := -1.0
	for k, v := range counts {
		if v > bestV {
			bestV = v
			best = k
		}
	}
	return best
}

func computeTemporalConsistency(obs []*SensorObservation) float64 {
	if len(obs) < 2 {
		return 1.0
	}
	var minT, maxT time.Time
	for _, o := range obs {
		if o == nil {
			continue
		}
		if minT.IsZero() || o.Timestamp.Before(minT) {
			minT = o.Timestamp
		}
		if maxT.IsZero() || o.Timestamp.After(maxT) {
			maxT = o.Timestamp
		}
	}
	spread := maxT.Sub(minT).Seconds()
	halfLife := 10.0
	cons := math.Exp(-spread / halfLife)
	if cons < 0 {
		return 0
	}
	if cons > 1 {
		return 1
	}
	return cons
}

func ComputeFusionEventID(zone, class string, ts time.Time, sensors []string) string {
	h := sha256.New()
	h.Write([]byte("SENTINEL-FUSION-V1"))
	h.Write([]byte(zone))
	h.Write([]byte(class))
	tb := make([]byte, 8)
	us := ts.UnixNano()
	tb[0] = byte(us >> 56)
	tb[1] = byte(us >> 48)
	tb[2] = byte(us >> 40)
	tb[3] = byte(us >> 32)
	tb[4] = byte(us >> 24)
	tb[5] = byte(us >> 16)
	tb[6] = byte(us >> 8)
	tb[7] = byte(us)
	h.Write(tb)
	for _, s := range sensors {
		h.Write([]byte(s))
	}
	return "fev_" + hex.EncodeToString(h.Sum(nil)[:16])
}

func computeChainRef(fevID string, obs []*SensorObservation) string {
	h := sha256.New()
	h.Write([]byte("CHAIN-V1"))
	h.Write([]byte(fevID))
	for _, o := range obs {
		if o != nil && o.RawDetection != nil {
			h.Write([]byte(o.RawDetection.DetectionID))
		}
	}
	return "chain_" + hex.EncodeToString(h.Sum(nil)[:16])
}

// classifyAutonomy assigns the correct OutputAutonomyClass for a fusion event.
//
// Logic (ascending escalation):
//  ClassA — health/telemetry events, or single-sensor low-confidence events
//            that require no human review.
//  ClassB — default for all tactical observations; requires human-in-the-loop.
//  ClassC — high-confidence (≥0.95), multi-sensor (≥3 agree), zero
//            contradictions; requires explicit human authorization.
//
// The previous implementation had three flaws:
//  1. The first `if` set ClassB (the default) — no effect.
//  2. The "insufficient agreement" branch also set ClassB — no effect.
//  3. There was no path to ClassA except via the primaryClass check, which
//     came after ClassC could already be set — order mattered incorrectly.
func classifyAutonomy(primaryClass string, conf float64, agreeCount, contradictionCount int, p *Params) api.OutputAutonomyClass {
	// Informational / infrastructure classes never need human review.
	if primaryClass == "health" || primaryClass == "telemetry" {
		return api.ClassA
	}

	// Consequential: strong multi-sensor corroboration, no contradictions.
	if conf >= 0.95 && agreeCount >= 3 && contradictionCount == 0 {
		return api.ClassC
	}

	// All remaining tactical observations require human-in-the-loop (ClassB).
	// This includes:
	//   - High-confidence but fewer than 3 agreeing sensors
	//   - Any contradictions present
	//   - Low/medium confidence events
	//   - Events with fewer sensors than MinSensorsAgree
	return api.ClassB
}

// ClassifyZoneAutonomy is the exported version of classifyAutonomy for use
// by external packages that need the same classification logic without a full
// Fuse() call.
func ClassifyZoneAutonomy(primaryClass string, conf float64, agreeCount, contradictCount int) api.OutputAutonomyClass {
	return classifyAutonomy(primaryClass, conf, agreeCount, contradictCount, DefaultParams())
}

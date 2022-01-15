package provenance

import (
	"fmt"
	"math"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

type GradeDef struct {
	Grade       api.ProvenanceGrade
	Label       string
	Description string
	Admissible  bool
	MinSources  int
	MaxAge      time.Duration
}

var GradeTable = map[api.ProvenanceGrade]GradeDef{
	api.ProvenanceGradeP0: {
		Grade:       api.ProvenanceGradeP0,
		Label:       "P0 — Trusted Corroborated",
		Description: "≥2 independent high-fidelity sensors (e.g., radar+EO), synchronized timing, <2m HPE, GREEN attestation.",
		Admissible:  true,
		MinSources:  2,
		MaxAge:      24 * time.Hour,
	},
	api.ProvenanceGradeP1: {
		Grade:       api.ProvenanceGradeP1,
		Label:       "P1 — High-Fidelity Single",
		Description: "Single radar/EO with HPE <5m, GREEN attestation, FRESH trust state.",
		Admissible:  true,
		MinSources:  1,
		MaxAge:      48 * time.Hour,
	},
	api.ProvenanceGradeP2: {
		Grade:       api.ProvenanceGradeP2,
		Label:       "P2 — Medium Fidelity",
		Description: "Single sensor HPE <25m, GREEN or AMBER attestation.",
		Admissible:  true,
		MinSources:  1,
		MaxAge:      7 * 24 * time.Hour,
	},
	api.ProvenanceGradeP3: {
		Grade:       api.ProvenanceGradeP3,
		Label:       "P3 — Low Fidelity",
		Description: "Acoustic/seismic, degraded GPS, AMBER attestation.",
		Admissible:  false,
		MinSources:  1,
		MaxAge:      30 * 24 * time.Hour,
	},
	api.ProvenanceGradeP4: {
		Grade:       api.ProvenanceGradeP4,
		Label:       "P4 — Not Admissible",
		Description: "Unhealthy sensor, synthetic, unknown source, RED attestation. Indicator-only.",
		Admissible:  false,
		MinSources:  1,
		MaxAge:      90 * 24 * time.Hour,
	},
}

func PromoteIfCorroborated(g api.ProvenanceGrade, corrCount int) api.ProvenanceGrade {
	if corrCount < 2 {
		return g
	}
	if g == api.ProvenanceGradeP1 {
		return api.ProvenanceGradeP0
	}
	if g == api.ProvenanceGradeP2 {
		return api.ProvenanceGradeP1
	}
	if g == api.ProvenanceGradeP3 {
		return api.ProvenanceGradeP2
	}
	return g
}

func DemoteIfStale(g api.ProvenanceGrade, age time.Duration) (api.ProvenanceGrade, string) {
	def, ok := GradeTable[g]
	if !ok {
		return api.ProvenanceGradeP4, "grade_undefined"
	}
	if age > def.MaxAge {
		if g < api.ProvenanceGradeP4 {
			return g + 1, fmt.Sprintf("age_exceeds_%s", def.MaxAge)
		}
	}
	return g, ""
}

func DowngradeFromAttestation(g api.ProvenanceGrade, v api.AttestationVerdict) (api.ProvenanceGrade, string) {
	switch v {
	case api.AttestationVerdictRed:
		return api.ProvenanceGradeP4, "attestation_red"
	case api.AttestationVerdictAmber:
		if g <= api.ProvenanceGradeP1 {
			return api.ProvenanceGradeP2, "attestation_amber"
		}
	}
	return g, ""
}

type WeightInputs struct {
	ModelConfidence   float64
	SensorHealth      float64
	ProvenanceGrade   api.ProvenanceGrade
	DataQuality       float64
	TemporalReliability float64
}

func EffectiveEvidenceWeight(in WeightInputs) (float64, []string) {
	reasons := []string{}
	mc := clamp01(in.ModelConfidence)
	sh := clamp01(in.SensorHealth)
	pw := clamp01(in.ProvenanceGrade.NumericWeight())
	dq := clamp01(in.DataQuality)
	tr := clamp01(in.TemporalReliability)
	if in.ModelConfidence < 0 || in.ModelConfidence > 1 {
		reasons = append(reasons, "model_confidence_clamped")
	}
	if in.SensorHealth < 0 || in.SensorHealth > 1 {
		reasons = append(reasons, "sensor_health_clamped")
	}
	if in.DataQuality < 0 || in.DataQuality > 1 {
		reasons = append(reasons, "data_quality_clamped")
	}
	if in.TemporalReliability < 0 || in.TemporalReliability > 1 {
		reasons = append(reasons, "temporal_reliability_clamped")
	}
	w := mc * sh * pw * dq * tr
	if math.IsNaN(w) {
		w = 0
		reasons = append(reasons, "nan_zeroed")
	}
	return w, reasons
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

type Grader struct{}

func (Grader) Apply(d *ev.Detection, v api.AttestationVerdict, age time.Duration, corrCount int) (api.ProvenanceGrade, []string) {
	g := d.Provenance.Grade
	reasons := []string{}
	var r string
	if v != api.AttestationVerdictUnspecified {
		g, r = DowngradeFromAttestation(g, v)
		if r != "" {
			reasons = append(reasons, r)
		}
	}
	g, r = DemoteIfStale(g, age)
	if r != "" {
		reasons = append(reasons, r)
	}
	if corrCount >= 2 {
		promoted := PromoteIfCorroborated(g, corrCount)
		if promoted != g {
			reasons = append(reasons, fmt.Sprintf("corroborated_by_%d", corrCount))
			g = promoted
		}
	}
	return g, reasons
}

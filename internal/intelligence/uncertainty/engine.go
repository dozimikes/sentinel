package uncertainty

import (
	"errors"
	"math"

	api "github.com/survetic/sentinel/pkg/api"
)

type Engine struct {
	calibration map[string]CalibrationData
}

type CalibrationData struct {
	EntityClass       string
	BinEdges          []float64
	EmpiricalAccuracy []float64
	SampleCount       int
	AvgAleatoric      float64
	AvgEpistemic      float64
}

func NewEngine() *Engine {
	return &Engine{calibration: make(map[string]CalibrationData)}
}

func (e *Engine) Calibrate(class string, data CalibrationData) {
	if len(data.BinEdges) < 2 || len(data.BinEdges) != len(data.EmpiricalAccuracy)+1 {
		return
	}
	e.calibration[class] = data
}

type RefineInputs struct {
	RawConfidence      float64
	Class              string
	NumSamples         int
	Aleatoric          float64
	Epistemic          float64
	SourceReliability  float64
	DataQuality        float64
	TemporalSeconds    float64
	SpatialMeters      float64
	ModelUncertainty   float64
	ContradictionScore float64
}

func (e *Engine) Refine(in RefineInputs) (*api.Uncertainty, error) {
	if math.IsNaN(in.RawConfidence) || in.RawConfidence < 0 || in.RawConfidence > 1 {
		return nil, errors.New("invalid raw confidence")
	}
	u := &api.Uncertainty{
		Confidence:         in.RawConfidence,
		SourceReliability:  clamp01(in.SourceReliability),
		DataQuality:        clamp01(in.DataQuality),
		TemporalUncertainty: math.Max(0, in.TemporalSeconds),
		SpatialUncertaintyM: math.Max(0, in.SpatialMeters),
		ModelUncertainty:   clamp01(in.ModelUncertainty),
		ContradictionScore: clamp01(in.ContradictionScore),
		Aleatoric:          clamp01(in.Aleatoric),
		Epistemic:          clamp01(in.Epistemic),
		SampleCount:        int32(in.NumSamples),
	}
	budget := 1.0 - in.RawConfidence
	if budget < 0 {
		budget = 0
	}
	budget += in.ModelUncertainty*0.4 + in.ContradictionScore*0.5 + (1.0 - in.SourceReliability)*0.3
	if budget > 1 {
		budget = 1
	}
	u.UncertaintyBudget = budget
	data, ok := e.calibration[in.Class]
	if ok {
		calErr, err := expectedCalibrationError(in.RawConfidence, data)
		if err == nil {
			u.CalibrationError = calErr
			u.Confidence = applyCalibration(in.RawConfidence, data)
			adj := u.UncertaintyBudget + calErr
			if adj > 1 {
				adj = 1
			}
			u.UncertaintyBudget = adj
		}
	}
	if u.Confidence > 1 {
		u.Confidence = 1
	}
	if u.Confidence < 0 {
		u.Confidence = 0
	}
	return u, nil
}

func expectedCalibrationError(conf float64, d CalibrationData) (float64, error) {
	for i := 0; i < len(d.BinEdges)-1; i++ {
		if conf >= d.BinEdges[i] && conf < d.BinEdges[i+1] {
			if i < len(d.EmpiricalAccuracy) {
				return math.Abs(conf - d.EmpiricalAccuracy[i]), nil
			}
		}
	}
	return 0, nil
}

func applyCalibration(conf float64, d CalibrationData) float64 {
	for i := 0; i < len(d.BinEdges)-1; i++ {
		if conf >= d.BinEdges[i] && conf < d.BinEdges[i+1] {
			if i < len(d.EmpiricalAccuracy) {
				return d.EmpiricalAccuracy[i]
			}
		}
	}
	return conf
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

type CombineInputs struct {
	Inputs            []*api.Uncertainty
	CorrelatedPairs   int
	ContradictionCount int
}

func CombineFusion(in CombineInputs) *api.Uncertainty {
	if len(in.Inputs) == 0 {
		return &api.Uncertainty{Confidence: 0, SampleCount: 0}
	}
	valid := make([]*api.Uncertainty, 0, len(in.Inputs))
	for _, u := range in.Inputs {
		if u != nil {
			valid = append(valid, u)
		}
	}
	if len(valid) == 0 {
		return &api.Uncertainty{Confidence: 0, SampleCount: 0}
	}
	n := float64(len(valid))
	prodConf := 1.0
	sumA, sumE := 0.0, 0.0
	sumSrcRel, sumDQ, sumMU, sumContr := 0.0, 0.0, 0.0, 0.0
	sumTemp, sumSpat := 0.0, 0.0
	sumCalErr := 0.0
	totalSamples := int32(0)
	minSrcRel := 1.0
	minDQ := 1.0
	maxContr := 0.0
	maxTemp := 0.0
	maxSpat := 0.0
	for _, u := range valid {
		c := u.Confidence
		if c <= 0 {
			c = 0.01
		}
		prodConf *= c
		sumA += u.Aleatoric * u.Aleatoric
		sumE += u.Epistemic * u.Epistemic
		sumSrcRel += u.SourceReliability
		sumDQ += u.DataQuality
		sumMU += u.ModelUncertainty
		sumContr += u.ContradictionScore
		sumTemp += u.TemporalUncertainty
		sumSpat += u.SpatialUncertaintyM
		sumCalErr += u.CalibrationError
		totalSamples += u.SampleCount
		if u.SourceReliability < minSrcRel {
			minSrcRel = u.SourceReliability
		}
		if u.DataQuality < minDQ {
			minDQ = u.DataQuality
		}
		if u.ContradictionScore > maxContr {
			maxContr = u.ContradictionScore
		}
		if u.TemporalUncertainty > maxTemp {
			maxTemp = u.TemporalUncertainty
		}
		if u.SpatialUncertaintyM > maxSpat {
			maxSpat = u.SpatialUncertaintyM
		}
	}
	geomConf := math.Pow(prodConf, 1.0/n)
	corrDiscount := 1.0
	if in.CorrelatedPairs > 0 && len(valid) > 1 {
		ratio := float64(in.CorrelatedPairs) / float64(len(valid)*(len(valid)-1)/2)
		if ratio > 1 {
			ratio = 1
		}
		corrDiscount = 1.0 - 0.3*ratio
	}
	adjConf := geomConf * corrDiscount
	adjConf *= (0.6*minSrcRel + 0.4*(sumSrcRel/n))
	adjConf *= (0.6*minDQ + 0.4*(sumDQ/n))
	if adjConf > 1 {
		adjConf = 1
	}
	contr := maxContr
	if in.ContradictionCount > 0 {
		contr = math.Max(contr, float64(in.ContradictionCount)/float64(len(valid)))
		if contr > 1 {
			contr = 1
		}
		adjConf *= (1.0 - 0.7*contr)
		if adjConf < 0 {
			adjConf = 0
		}
	}
	budget := (1.0 - adjConf)
	budget = math.Max(budget, sumCalErr/n+sumMU/n*0.5)
	if budget > 1 {
		budget = 1
	}
	return &api.Uncertainty{
		Confidence:          adjConf,
		UncertaintyBudget:   budget,
		SourceReliability:   sumSrcRel / n,
		DataQuality:         sumDQ / n,
		TemporalUncertainty: maxTemp,
		SpatialUncertaintyM: maxSpat,
		ModelUncertainty:    sumMU / n,
		ContradictionScore:  contr,
		Aleatoric:           math.Sqrt(sumA / n),
		Epistemic:           math.Sqrt(sumE / n),
		CalibrationError:    sumCalErr / n,
		SampleCount:         totalSamples,
	}
}

func CombineIndependent(us ...*api.Uncertainty) *api.Uncertainty {
	return CombineFusion(CombineInputs{Inputs: us})
}

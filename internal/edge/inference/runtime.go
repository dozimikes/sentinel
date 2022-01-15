package inference

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

type RuntimeKind string

const (
	RuntimeONNX     RuntimeKind = "onnxruntime"
	RuntimeTensorRT RuntimeKind = "tensorrt"
	RuntimePyTorch  RuntimeKind = "pytorch"
	RuntimeTFLite   RuntimeKind = "tflite"
)

const MaxModelVersionsRetained = 3

type PrecisionMode string

const (
	PrecisionINT8      PrecisionMode = "int8"
	PrecisionFP16      PrecisionMode = "fp16"
	PrecisionFP32Full  PrecisionMode = "fp32"
)

type DeploymentLocation string

const (
	DeployEdge    DeploymentLocation = "edge"
	DeployCentral DeploymentLocation = "central"
)

type ModelHandle struct {
	ID                  string
	Version             string
	Kind                RuntimeKind
	InputSpec           map[string]interface{}
	OutputSpec          map[string]interface{}
	LoadedAt            time.Time
	Warm                bool

	CentralModelID      string
	CentralTrainingRun  string
	DatasetVersion      string
	PreprocessingVer    string
	ConfigVersion       string
	HardwareRuntime     string
	Precision           PrecisionMode
	Location            DeploymentLocation
	LinkedEdgeQuantized string
	LinkedCentralFull   string

	FirmwareBaselineMin string
	AttestationMin      api.AttestationVerdict
	Signature           []byte
	PackageHash         []byte
}

type Result struct {
	ModelID       string
	Detections    []ev.ClassifiedEntity
	LatencyMS     float64
	OutputTensors map[string][]float32
	Error         error
}

type Runtime interface {
	Kind() RuntimeKind
	Load(ctx context.Context, modelID, version, path string) (*ModelHandle, error)
	Run(ctx context.Context, modelID string, input map[string][]byte) (*Result, error)
	Unload(modelID string) error
	Status(modelID string) (*ModelHandle, error)
	VersionsForEntity(entityClass string) []*ModelHandle
}

type AttestationGateFn func() api.AttestationVerdict

type MemoryRuntime struct {
	mu             sync.RWMutex
	models         map[string]*ModelHandle
	byEntityClass  map[string][]string
	delay          time.Duration
	pendingStaged  []stagedModel
	attestGate     AttestationGateFn
	lastCanaryFail map[string]time.Time
}

type stagedModel struct {
	Handle      *ModelHandle
	EntityClass string
	StagedAt    time.Time
	Applied     bool
}

func NewMemoryRuntime(simulatedLatency time.Duration, gate AttestationGateFn) *MemoryRuntime {
	return &MemoryRuntime{
		models:         make(map[string]*ModelHandle),
		byEntityClass:  make(map[string][]string),
		delay:          simulatedLatency,
		attestGate:     gate,
		lastCanaryFail: make(map[string]time.Time),
	}
}

func (r *MemoryRuntime) Kind() RuntimeKind { return RuntimeONNX }

func (r *MemoryRuntime) Load(ctx context.Context, modelID, version, path string) (*ModelHandle, error) {
	return r.LoadExtended(ctx, modelID, version, path, ModelHandle{})
}

func (r *MemoryRuntime) LoadExtended(ctx context.Context, modelID, version, path string, meta ModelHandle) (*ModelHandle, error) {
	if modelID == "" {
		return nil, errors.New("model id required")
	}
	if r.attestGate != nil {
		v := r.attestGate()
		if meta.AttestationMin != 0 {
			if int32(v) < int32(meta.AttestationMin) {
				return nil, fmt.Errorf("attestation verdict %s below minimum %s required by model", v.PolicyLabel(), meta.AttestationMin.PolicyLabel())
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	h := &ModelHandle{
		ID:                 modelID,
		Version:            version,
		Kind:               r.Kind(),
		LoadedAt:           time.Now().UTC(),
		Warm:               true,
		InputSpec:          map[string]interface{}{"input": []int{1, 3, 640, 640}},
		OutputSpec:         map[string]interface{}{"output0": []int{1, 25200, 85}},
		CentralModelID:     meta.CentralModelID,
		CentralTrainingRun: meta.CentralTrainingRun,
		DatasetVersion:     meta.DatasetVersion,
		PreprocessingVer:   meta.PreprocessingVer,
		ConfigVersion:      meta.ConfigVersion,
		HardwareRuntime:    meta.HardwareRuntime,
		Precision:          meta.Precision,
		Location:           meta.Location,
		LinkedEdgeQuantized: meta.LinkedEdgeQuantized,
		LinkedCentralFull:  meta.LinkedCentralFull,
		FirmwareBaselineMin: meta.FirmwareBaselineMin,
		AttestationMin:     meta.AttestationMin,
		Signature:          append([]byte(nil), meta.Signature...),
		PackageHash:        append([]byte(nil), meta.PackageHash...),
	}
	if h.Precision == "" {
		h.Precision = PrecisionINT8
	}
	if h.Location == "" {
		h.Location = DeployEdge
	}
	if h.HardwareRuntime == "" {
		h.HardwareRuntime = "generic_npu"
	}
	r.models[modelID] = h
	r.enforceRetentionLocked(modelID, "")
	r.mu.Unlock()
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	return copyHandle(h), nil
}

func (r *MemoryRuntime) RegisterEntityClass(modelID, entityClass string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.models[modelID]; !ok {
		return fmt.Errorf("model %s not loaded", modelID)
	}
	r.byEntityClass[entityClass] = append(r.byEntityClass[entityClass], modelID)
	return r.enforceRetentionLocked("", entityClass)
}

func (r *MemoryRuntime) enforceRetentionLocked(newModelID, entityClass string) error {
	if entityClass == "" {
		return nil
	}
	ids := r.byEntityClass[entityClass]
	if len(ids) <= MaxModelVersionsRetained {
		return nil
	}
	toUnload := ids[:len(ids)-MaxModelVersionsRetained]
	keep := ids[len(ids)-MaxModelVersionsRetained:]
	for _, id := range toUnload {
		if id == newModelID {
			continue
		}
		delete(r.models, id)
	}
	r.byEntityClass[entityClass] = keep
	return nil
}

func (r *MemoryRuntime) VersionsForEntity(entityClass string) []*ModelHandle {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := r.byEntityClass[entityClass]
	out := make([]*ModelHandle, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		if h, ok := r.models[ids[i]]; ok {
			out = append(out, copyHandle(h))
		}
	}
	return out
}

func copyHandle(h *ModelHandle) *ModelHandle {
	cp := *h
	if h.InputSpec != nil {
		cp.InputSpec = make(map[string]interface{}, len(h.InputSpec))
		for k, v := range h.InputSpec {
			cp.InputSpec[k] = v
		}
	}
	if h.OutputSpec != nil {
		cp.OutputSpec = make(map[string]interface{}, len(h.OutputSpec))
		for k, v := range h.OutputSpec {
			cp.OutputSpec[k] = v
		}
	}
	cp.Signature = append([]byte(nil), h.Signature...)
	cp.PackageHash = append([]byte(nil), h.PackageHash...)
	return &cp
}

func (r *MemoryRuntime) Run(ctx context.Context, modelID string, input map[string][]byte) (*Result, error) {
	r.mu.RLock()
	h, ok := r.models[modelID]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("model %s not loaded", modelID)
	}
	start := time.Now()
	time.Sleep(r.delay)
	_ = h
	return &Result{
		ModelID: modelID,
		Detections: []ev.ClassifiedEntity{{
			EntityID:    fmt.Sprintf("sim-%x", []byte(time.Now().String())[:12]),
			EntityClass: "object",
			Candidates:  []ev.ClassCandidate{{ClassName: "vehicle", Score: 0.92}},
			Uncertainty: api.Uncertainty{Confidence: 0.92, SampleCount: 1},
		}},
		LatencyMS: float64(time.Since(start).Milliseconds()),
	}, nil
}

func (r *MemoryRuntime) Unload(modelID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.models, modelID)
	return nil
}

func (r *MemoryRuntime) Status(modelID string) (*ModelHandle, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.models[modelID]
	if !ok {
		return nil, errors.New("not loaded")
	}
	return copyHandle(h), nil
}

type OTAResult struct {
	RolledBack      bool
	Reason          string
	PreAttestation  api.AttestationVerdict
	PostAttestation api.AttestationVerdict
	PreHealthOK     bool
	PostHealthOK    bool
}

func (r *MemoryRuntime) StageOTA(ctx context.Context, entityClass string, h *ModelHandle) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h == nil {
		return errors.New("nil handle")
	}
	r.pendingStaged = append(r.pendingStaged, stagedModel{
		Handle:      copyHandle(h),
		EntityClass: entityClass,
		StagedAt:    time.Now().UTC(),
		Applied:     false,
	})
	return nil
}

func (r *MemoryRuntime) ApplyStaged(ctx context.Context, disconnected bool) (applied int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if disconnected {
		return 0, errors.New("staged OTA apply blocked while disconnected; must validate on reconnect with central")
	}
	applied = 0
	remaining := make([]stagedModel, 0, len(r.pendingStaged))
	for _, s := range r.pendingStaged {
		if time.Since(s.StagedAt) < 0 {
			remaining = append(remaining, s)
			continue
		}
		r.models[s.Handle.ID] = copyHandle(s.Handle)
		r.byEntityClass[s.EntityClass] = append(r.byEntityClass[s.EntityClass], s.Handle.ID)
		_ = r.enforceRetentionLocked(s.Handle.ID, s.EntityClass)
		s.Applied = true
		applied++
	}
	r.pendingStaged = remaining
	return applied, nil
}

func (r *MemoryRuntime) VerifyPostUpdateHealth(ctx context.Context, modelID string, health func() bool) (*OTAResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := &OTAResult{PreHealthOK: true, PostHealthOK: true}
	if r.attestGate != nil {
		res.PreAttestation = r.attestGate()
	}
	if health != nil && !health() {
		res.PreHealthOK = false
	}
	if r.attestGate != nil {
		res.PostAttestation = r.attestGate()
		if res.PostAttestation == api.AttestationVerdictRed {
			res.RolledBack = true
			res.Reason = "post-update attestation RED"
			delete(r.models, modelID)
			r.lastCanaryFail[modelID] = time.Now().UTC()
			return res, errors.New(res.Reason)
		}
	}
	if health != nil {
		res.PostHealthOK = health()
		if !res.PostHealthOK {
			res.RolledBack = true
			res.Reason = "post-update health check failed"
			delete(r.models, modelID)
			r.lastCanaryFail[modelID] = time.Now().UTC()
			return res, errors.New(res.Reason)
		}
	}
	return res, nil
}

type StagedSyncPlan struct {
	PerTick     int
	TickEvery   time.Duration
	TotalModels int
}

func (r *MemoryRuntime) PlanReconnectSync() StagedSyncPlan {
	r.mu.RLock()
	defer r.mu.RUnlock()
	total := len(r.pendingStaged)
	perTick := 1
	if total > 10 {
		perTick = 2
	}
	if total > 50 {
		perTick = 4
	}
	return StagedSyncPlan{
		PerTick:     perTick,
		TickEvery:   500 * time.Millisecond,
		TotalModels: total,
	}
}

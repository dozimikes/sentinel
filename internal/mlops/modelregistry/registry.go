package modelregistry

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type ModelStage string

const (
	StageShadow   ModelStage = "shadow"
	StageCanary   ModelStage = "canary"
	StagePrimary  ModelStage = "primary"
	StageRollback ModelStage = "rollback_target"
	StageArchived ModelStage = "archived"
)

type ModelArtifact struct {
	ID              string
	Version         string
	EntityClass     string
	Framework       string
	SizeBytes       int64
	Hash            api.HashRef
	Signature       *api.Signature
	Stage           ModelStage
	CanaryPct       int
	Performance     ModelPerformance
	TrainedAt       time.Time
	Tags            []string
	TrainingDataset string
	MetricsHash     []byte
}

type ModelPerformance struct {
	Precision     float64
	Recall        float64
	F1            float64
	LatencyMsP50  float64
	LatencyMsP99  float64
	TestF1Drift   float64
	CalibrationECE float64
}

type Registry interface {
	Register(ctx context.Context, m *ModelArtifact, payload []byte) (*api.HashRef, error)
	Promote(ctx context.Context, id, version string, to ModelStage, canaryPct int) error
	Rollback(ctx context.Context, id string) error
	Current(ctx context.Context, class string, stage ModelStage) (*ModelArtifact, error)
	ListByClass(ctx context.Context, class string) ([]*ModelArtifact, error)
}

type MemoryRegistry struct {
	mu      sync.RWMutex
	models  map[string][]ModelArtifact
	storage map[string][]byte
}

func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{
		models:  make(map[string][]ModelArtifact),
		storage: make(map[string][]byte),
	}
}

func (r *MemoryRegistry) Register(ctx context.Context, m *ModelArtifact, payload []byte) (*api.HashRef, error) {
	if m == nil || m.ID == "" {
		return nil, errors.New("invalid model artifact")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	h := sha256.Sum256(payload)
	m.Hash = api.HashRef{Algorithm: "sha256", Digest: append([]byte(nil), h[:]...)}
	m.TrainedAt = time.Now().UTC()
	if m.Stage == "" {
		m.Stage = StageShadow
	}
	r.models[m.EntityClass] = append(r.models[m.EntityClass], *m)
	key := fmt.Sprintf("%s:%s", m.ID, m.Version)
	r.storage[key] = append([]byte(nil), payload...)
	hashCopy := m.Hash
	return &hashCopy, nil
}

func (r *MemoryRegistry) Promote(ctx context.Context, id, version string, to ModelStage, canaryPct int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for class, list := range r.models {
		for i := range list {
			if list[i].ID == id && list[i].Version == version {
				if to == StagePrimary {
					for j := range list {
						if list[j].Stage == StagePrimary {
							list[j].Stage = StageRollback
						}
					}
				}
				r.models[class][i].Stage = to
				r.models[class][i].CanaryPct = canaryPct
				return nil
			}
		}
	}
	return fmt.Errorf("model %s version %s not found", id, version)
}

func (r *MemoryRegistry) Rollback(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for class, list := range r.models {
		primaryIdx := -1
		rbIdx := -1
		for i := range list {
			if list[i].ID == id && list[i].Stage == StagePrimary {
				primaryIdx = i
			}
			if list[i].ID == id && list[i].Stage == StageRollback {
				rbIdx = i
			}
		}
		if primaryIdx >= 0 && rbIdx >= 0 {
			r.models[class][primaryIdx].Stage = StageShadow
			r.models[class][rbIdx].Stage = StagePrimary
			return nil
		}
	}
	return fmt.Errorf("no rollback target for %s", id)
}

func (r *MemoryRegistry) Current(ctx context.Context, class string, stage ModelStage) (*ModelArtifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for i := len(r.models[class]) - 1; i >= 0; i-- {
		if r.models[class][i].Stage == stage {
			cp := r.models[class][i]
			return &cp, nil
		}
	}
	return nil, nil
}

func (r *MemoryRegistry) ListByClass(ctx context.Context, class string) ([]*ModelArtifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ModelArtifact, 0, len(r.models[class]))
	for i := range r.models[class] {
		cp := r.models[class][i]
		out = append(out, &cp)
	}
	return out, nil
}

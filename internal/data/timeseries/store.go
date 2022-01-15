package timeseries

import (
	"context"
	"sync"
	"time"
)

type Sample struct {
	Metric    string
	DeviceID  string
	Tags      map[string]string
	Value     float64
	Timestamp time.Time
}

type Store interface {
	Write(ctx context.Context, samples ...Sample) error
	Query(ctx context.Context, metric, deviceID string, from, to time.Time) ([]Sample, error)
	Latest(ctx context.Context, metric, deviceID string) (*Sample, error)
}

type MemoryStore struct {
	mu    sync.RWMutex
	data  map[string][]Sample
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{data: make(map[string][]Sample)}
}

func key(m, d string) string { return m + "|" + d }

func (s *MemoryStore) Write(ctx context.Context, samples ...Sample) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sm := range samples {
		k := key(sm.Metric, sm.DeviceID)
		s.data[k] = append(s.data[k], sm)
	}
	return nil
}

func (s *MemoryStore) Query(ctx context.Context, metric, deviceID string, from, to time.Time) ([]Sample, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	samples := s.data[key(metric, deviceID)]
	out := make([]Sample, 0, len(samples))
	for _, sm := range samples {
		if (from.IsZero() || !sm.Timestamp.Before(from)) && (to.IsZero() || !sm.Timestamp.After(to)) {
			out = append(out, sm)
		}
	}
	return out, nil
}

func (s *MemoryStore) Latest(ctx context.Context, metric, deviceID string) (*Sample, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	samples := s.data[key(metric, deviceID)]
	if len(samples) == 0 {
		return nil, nil
	}
	latest := samples[len(samples)-1]
	return &latest, nil
}

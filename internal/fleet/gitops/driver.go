package gitops

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type DesiredState struct {
	DeviceID        string
	Zone            string
	FirmwareVersion string
	ModelIDs        map[string]string
	FlushPolicyName string
	TrustState      string
	Labels          map[string]string
	AppliedAt       time.Time
	AppliedBy       string
}

type ManifestStatus struct {
	DeviceID      string
	LastSync      time.Time
	LastApply     time.Time
	ApplyOK       bool
	LastMessage   string
	SHA           string
}

type Driver interface {
	Apply(ctx context.Context, s DesiredState) (string, error)
	SyncStatus(ctx context.Context, deviceID string) (*ManifestStatus, error)
	Watch(ctx context.Context, zone string, cb func(ManifestStatus)) error
}

type MemoryDriver struct {
	mu       sync.RWMutex
	state    map[string]*DesiredState
	status   map[string]*ManifestStatus
	watchers map[string][]func(ManifestStatus)
}

func NewMemoryDriver() *MemoryDriver {
	return &MemoryDriver{
		state:    make(map[string]*DesiredState),
		status:   make(map[string]*ManifestStatus),
		watchers: make(map[string][]func(ManifestStatus)),
	}
}

func (d *MemoryDriver) Apply(ctx context.Context, s DesiredState) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.AppliedAt.IsZero() {
		s.AppliedAt = time.Now().UTC()
	}
	d.state[s.DeviceID] = &s
	sha := fmt.Sprintf("sha-%x", []byte(s.DeviceID+s.FirmwareVersion+s.AppliedAt.String()))
	d.status[s.DeviceID] = &ManifestStatus{
		DeviceID:    s.DeviceID,
		LastSync:    time.Now().UTC(),
		LastApply:   s.AppliedAt,
		ApplyOK:     true,
		LastMessage: "applied: " + sha,
		SHA:         sha,
	}
	if cbs, ok := d.watchers[s.Zone]; ok {
		ms := *d.status[s.DeviceID]
		for _, cb := range cbs {
			cb(ms)
		}
	}
	return sha, nil
}

func (d *MemoryDriver) SyncStatus(ctx context.Context, deviceID string) (*ManifestStatus, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	ms, ok := d.status[deviceID]
	if !ok {
		return nil, nil
	}
	cp := *ms
	return &cp, nil
}

func (d *MemoryDriver) Watch(ctx context.Context, zone string, cb func(ManifestStatus)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.watchers[zone] = append(d.watchers[zone], cb)
	return nil
}

type DeviceImage struct {
	DeviceClass       string
	FirmwareVersion   string
	MinRiskClass      string
	SupportedSensors  []string
	HashSHA256        string
}

package cases

import (
	"context"
	"errors"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type Severity string

const (
	SevInfo     Severity = "INFO"
	SevWarning  Severity = "WARNING"
	SevCritical Severity = "CRITICAL"
)

type Case struct {
	ID            string
	Title         string
	Severity      Severity
	Status        string
	AssignedTo    string
	Zone          string
	EvidenceIDs   []string
	TrackIDs      []string
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Tags          []string
	Notes         []Note
}

type Note struct {
	Author    string
	Body      string
	CreatedAt time.Time
}

type Manager struct {
	mu    sync.RWMutex
	cases map[string]*Case
}

func NewManager() *Manager {
	return &Manager{cases: make(map[string]*Case)}
}

func (m *Manager) Create(ctx context.Context, c *Case) error {
	if c == nil || c.ID == "" {
		return errors.New("invalid case")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.cases[c.ID]; exists {
		return errors.New("case exists")
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	c.UpdatedAt = c.CreatedAt
	m.cases[c.ID] = c
	return nil
}

func (m *Manager) AddEvidence(ctx context.Context, caseID string, evIDs ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cases[caseID]
	if !ok {
		return errors.New("case not found")
	}
	c.EvidenceIDs = append(c.EvidenceIDs, evIDs...)
	c.UpdatedAt = time.Now().UTC()
	return nil
}

func (m *Manager) Get(ctx context.Context, id string) (*Case, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.cases[id]
	if !ok {
		return nil, errors.New("case not found")
	}
	cp := *c
	return &cp, nil
}

func (m *Manager) ListBySeverity(ctx context.Context, min Severity) []*Case {
	m.mu.RLock()
	defer m.mu.RUnlock()
	order := map[Severity]int{SevInfo: 0, SevWarning: 1, SevCritical: 2}
	threshold := order[min]
	out := []*Case{}
	for _, c := range m.cases {
		if order[c.Severity] >= threshold {
			cp := *c
			out = append(out, &cp)
		}
	}
	return out
}

type TimelineEntry struct {
	Time        time.Time
	Provenance  api.ProvenanceGrade
	Type        string
	ReferenceID string
	Description string
}

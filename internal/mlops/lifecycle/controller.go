package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	registry "github.com/survetic/sentinel/internal/mlops/modelregistry"
)

type DeploymentPhase string

const (
	PhaseShadow   DeploymentPhase = "shadow"
	PhaseCanary   DeploymentPhase = "canary"
	PhasePromoted  DeploymentPhase = "promoted"
	PhaseRollback DeploymentPhase = "rollback"
)

type TrafficSplit struct {
	Primary string
	Canary  string
	CanaryPct int
	Shadow    string
}

type ShadowResult struct {
	PrimaryID      string
	CandidateID    string
	PrimaryMatches   int
	CandidateMatches int
	Disagreements int
	MeanDiffScore  float64
	Window       time.Duration
	StartedAt    time.Time
	EndedAt      time.Time
}

type Controller struct {
	mu          sync.RWMutex
	reg         registry.Registry
	shadows     map[string]*ShadowResult
	canaries map[string]TrafficSplit
}

func NewController(reg registry.Registry) *Controller {
	return &Controller{
		reg:     reg,
		shadows: make(map[string]*ShadowResult),
		canaries: make(map[string]TrafficSplit),
	}
}

func (c *Controller) StartShadow(ctx context.Context, entityClass, primaryID, candidateID string, window time.Duration) error {
	if primaryID == "" || candidateID == "" {
		return errors.New("ids required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := entityClass
	if _, exists := c.shadows[key]; exists {
		return fmt.Errorf("shadow already running for %s", entityClass)
	}
	c.shadows[key] = &ShadowResult{
		PrimaryID:   primaryID,
		CandidateID: candidateID,
		Window:      window,
		StartedAt:   time.Now().UTC(),
	}
	return nil
}

func (c *Controller) RecordShadowDisagreement(entityClass string, primaryScore, candidateScore float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.shadows[entityClass]
	if !ok {
		return
	}
	s.Disagreements++
	s.MeanDiffScore += (candidateScore - primaryScore)
	s.CandidateMatches++
	s.PrimaryMatches++
}

func (c *Controller) CompleteShadow(ctx context.Context, entityClass string) (*ShadowResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.shadows[entityClass]
	if !ok {
		return nil, fmt.Errorf("no shadow for %s", entityClass)
	}
	s.EndedAt = time.Now().UTC()
	if s.Disagreements > 0 {
		s.MeanDiffScore /= float64(s.Disagreements)
	}
	return s, nil
}

func (c *Controller) StartCanary(ctx context.Context, entityClass, id string, pct int) error {
	if pct < 0 || pct > 100 {
		return errors.New("canary pct must be 0-100")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cur := c.canaries[entityClass]
	cur.Canary = id
	cur.CanaryPct = pct
	c.canaries[entityClass] = cur
	return c.reg.Promote(ctx, id, "", registry.StageCanary, pct)
}

func (c *Controller) PromoteCanary(ctx context.Context, entityClass string) error {
	c.mu.Lock()
	id := c.canaries[entityClass].Canary
	c.mu.Unlock()
	if id == "" {
		return errors.New("no active canary")
	}
	return c.reg.Promote(ctx, id, "", registry.StagePrimary, 100)
}

func (c *Controller) Rollback(ctx context.Context, entityClass string) error {
	return c.reg.Rollback(ctx, c.canaries[entityClass].Primary)
}

func (c *Controller) SplitFor(entityClass string) TrafficSplit {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.canaries[entityClass]
}

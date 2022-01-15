package autonomy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type Authorization struct {
	AuthorizedBy     string
	AuthorizedAt     time.Time
	DecisionID       string
	Reason           string
	PreAuthPolicyID  string
}

type Disposition struct {
	Allowed       bool
	DenialReason  string
	RequiredClass api.OutputAutonomyClass
	AutonomyMeta  *api.AutonomyMeta
}

type ClassGateFn func(ctx context.Context, class api.OutputAutonomyClass, eventRef string) (bool, string)

type HumanReviewerFn func(ctx context.Context, class api.OutputAutonomyClass, fusionEvent *api.FusionEvent) (*Authorization, error)

type Enforcer struct {
	mu sync.RWMutex

	preAuthPolicies map[string]bool
	decisionLog     map[string]Authorization
	reviewer        HumanReviewerFn
	classGate       ClassGateFn
	classOverrides  map[string]api.OutputAutonomyClass
}

func NewEnforcer(reviewer HumanReviewerFn, gate ClassGateFn) *Enforcer {
	if reviewer == nil {
		reviewer = defaultDeclineReviewer
	}
	return &Enforcer{
		preAuthPolicies: make(map[string]bool),
		decisionLog:     make(map[string]Authorization),
		reviewer:        reviewer,
		classGate:       gate,
		classOverrides:  make(map[string]api.OutputAutonomyClass),
	}
}

func defaultDeclineReviewer(ctx context.Context, class api.OutputAutonomyClass, fusionEvent *api.FusionEvent) (*Authorization, error) {
	return nil, fmt.Errorf("no human reviewer registered; Class %s requires authorization but none available", class)
}

func (e *Enforcer) RegisterPreAuthPolicy(policyID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.preAuthPolicies[policyID] = true
}

func (e *Enforcer) RevokePreAuthPolicy(policyID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.preAuthPolicies, policyID)
}

func (e *Enforcer) OverrideClassForEvent(eventClass string, req api.OutputAutonomyClass) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.classOverrides[eventClass] = req
}

func (e *Enforcer) RequiredClassForEvent(eventClass string, defaultClass api.OutputAutonomyClass) api.OutputAutonomyClass {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if v, ok := e.classOverrides[eventClass]; ok {
		return v
	}
	return defaultClass
}

func (e *Enforcer) Enforce(ctx context.Context, event *api.FusionEvent, stateConnected bool, preAuthPolicyID string) (*Disposition, error) {
	if event == nil {
		return nil, errors.New("nil event")
	}
	dispo := &Disposition{}
	req := e.RequiredClassForEvent(event.EventClass, event.RequiredAutonomy)
	dispo.RequiredClass = req
	dispo.AutonomyMeta = &api.AutonomyMeta{
		RequiredClass:  req,
		HumanInTheLoop: req.RequiresHumanInTheLoop(),
	}
	if req == api.ClassD {
		return &Disposition{
			Allowed:        false,
			DenialReason:   "Class D permanently out of scope (weapons control, autonomous engagement)",
			RequiredClass:  req,
			AutonomyMeta:   &api.AutonomyMeta{RequiredClass: req},
		}, nil
	}
	if e.classGate != nil {
		ok, reason := e.classGate(ctx, req, event.FusionEventID)
		if !ok {
			return &Disposition{
				Allowed:       false,
				DenialReason:  reason,
				RequiredClass: req,
				AutonomyMeta:  &api.AutonomyMeta{RequiredClass: req, HumanInTheLoop: req.RequiresHumanInTheLoop()},
			}, nil
		}
	}
	switch req {
	case api.ClassA:
		dispo.Allowed = true
		dispo.AutonomyMeta.AuthorizedBy = "system:class_a_automated"
		dispo.AutonomyMeta.DecisionID = newDecisionID()
		now := time.Now().UTC()
		dispo.AutonomyMeta.AuthorizedAt = &now
		return dispo, nil
	case api.ClassB:
		auth, err := e.ensureReview(ctx, req, event)
		if err != nil {
			dispo.Allowed = false
			dispo.DenialReason = fmt.Sprintf("Class B human review failed: %v", err)
			return dispo, nil
		}
		dispo.Allowed = true
		dispo.AutonomyMeta.HumanInTheLoop = true
		dispo.AutonomyMeta.AuthorizedBy = auth.AuthorizedBy
		t := auth.AuthorizedAt
		dispo.AutonomyMeta.AuthorizedAt = &t
		dispo.AutonomyMeta.DecisionID = auth.DecisionID
		return dispo, nil
	case api.ClassC:
		if !stateConnected {
			if preAuthPolicyID != "" {
				e.mu.RLock()
				preOK := e.preAuthPolicies[preAuthPolicyID]
				e.mu.RUnlock()
				if preOK {
					now := time.Now().UTC()
					dispo.Allowed = true
					dispo.AutonomyMeta.AuthorizedBy = "system:preauth_policy:" + preAuthPolicyID
					dispo.AutonomyMeta.AuthorizedAt = &now
					dispo.AutonomyMeta.DecisionID = newDecisionID()
					return dispo, nil
				}
			}
			dispo.Allowed = false
			dispo.DenialReason = "Class C requires human authorization; system offline and no pre-authorized policy in effect"
			return dispo, nil
		}
		auth, err := e.ensureReview(ctx, req, event)
		if err != nil {
			dispo.Allowed = false
			dispo.DenialReason = fmt.Sprintf("Class C authorization failed: %v", err)
			return dispo, nil
		}
		dispo.Allowed = true
		dispo.AutonomyMeta.HumanInTheLoop = true
		dispo.AutonomyMeta.AuthorizedBy = auth.AuthorizedBy
		t := auth.AuthorizedAt
		dispo.AutonomyMeta.AuthorizedAt = &t
		dispo.AutonomyMeta.DecisionID = auth.DecisionID
		return dispo, nil
	}
	return &Disposition{Allowed: false, DenialReason: fmt.Sprintf("unsupported autonomy class %s", req)}, nil
}

func (e *Enforcer) ensureReview(ctx context.Context, req api.OutputAutonomyClass, event *api.FusionEvent) (*Authorization, error) {
	e.mu.Lock()
	existing, ok := e.decisionLog[event.FusionEventID]
	e.mu.Unlock()
	if ok {
		cp := existing
		return &cp, nil
	}
	if e.reviewer == nil {
		return nil, fmt.Errorf("no reviewer function configured for class %s", req)
	}
	auth, err := e.reviewer(ctx, req, event)
	if err != nil {
		return nil, err
	}
	if auth == nil {
		return nil, errors.New("reviewer returned nil authorization without error")
	}
	if auth.AuthorizedBy == "" {
		auth.AuthorizedBy = "unknown_reviewer"
	}
	if auth.AuthorizedAt.IsZero() {
		auth.AuthorizedAt = time.Now().UTC()
	}
	if auth.DecisionID == "" {
		auth.DecisionID = newDecisionID()
	}
	e.mu.Lock()
	e.decisionLog[event.FusionEventID] = *auth
	e.mu.Unlock()
	return auth, nil
}

func (e *Enforcer) RecordDecision(eventID string, auth Authorization) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if auth.DecisionID == "" {
		auth.DecisionID = newDecisionID()
	}
	if auth.AuthorizedAt.IsZero() {
		auth.AuthorizedAt = time.Now().UTC()
	}
	e.decisionLog[eventID] = auth
}

func (e *Enforcer) DecisionFor(eventID string) (*Authorization, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	a, ok := e.decisionLog[eventID]
	if !ok {
		return nil, false
	}
	cp := a
	return &cp, true
}

func newDecisionID() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("dec-%d", time.Now().UnixNano())
	}
	return "dec-" + hex.EncodeToString(b)
}

type EnforceBatch struct {
	Event          *api.FusionEvent
	StateConnected bool
	PreAuthPolicy  string
	Result         *Disposition
	Error          error
}

func (e *Enforcer) EnforceAll(ctx context.Context, items []EnforceBatch) {
	for i := range items {
		items[i].Result, items[i].Error = e.Enforce(ctx, items[i].Event, items[i].StateConnected, items[i].PreAuthPolicy)
	}
}

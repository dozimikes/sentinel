package truststate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/trace"
)

type Decision string

const (
	DecisionIngest            Decision = "ingest"
	DecisionCommand       Decision = "command"
	DecisionSignEvidence  Decision = "sign_evidence"
	DecisionForward       Decision = "forward"
	DecisionFusionFull    Decision = "fusion_full"
	DecisionFusionRestricted Decision = "fusion_restricted"
)

type AttestationPolicy struct {
	GreenAllowIngest          bool
	GreenAllowCommand         bool
	GreenAllowSignEvidence    bool
	GreenAllowForward         bool
	GreenAllowFusionFull      bool
	AmberAllowIngest          bool
	AmberAllowCommand         bool
	AmberAllowSignEvidence    bool
	AmberAllowForward         bool
	AmberAllowFusionFull      bool
	AmberAllowFusionRestricted bool
	RedAllowIngest            bool
	RedAllowCommand           bool
	RedAllowSignEvidence      bool
	RedAllowForward           bool
	RedQuarantine             bool
}

func DefaultAttestationPolicy() AttestationPolicy {
	return AttestationPolicy{
		GreenAllowIngest:           true,
		GreenAllowCommand:          true,
		GreenAllowSignEvidence:     true,
		GreenAllowForward:          true,
		GreenAllowFusionFull:       true,
		AmberAllowIngest:           true,
		AmberAllowCommand:          false,
		AmberAllowSignEvidence:     true,
		AmberAllowForward:          true,
		AmberAllowFusionFull:       false,
		AmberAllowFusionRestricted: true,
		RedAllowIngest:             false,
		RedAllowCommand:            false,
		RedAllowSignEvidence:       false,
		RedAllowForward:            false,
		RedQuarantine:              true,
	}
}

func (p AttestationPolicy) Allows(v api.AttestationVerdict, d Decision) bool {
	switch v {
	case api.AttestationVerdictGreen:
		switch d {
		case DecisionIngest:
			return p.GreenAllowIngest
		case DecisionCommand:
			return p.GreenAllowCommand
		case DecisionSignEvidence:
			return p.GreenAllowSignEvidence
		case DecisionForward:
			return p.GreenAllowForward
		case DecisionFusionFull:
			return p.GreenAllowFusionFull
		case DecisionFusionRestricted:
			return true
		}
	case api.AttestationVerdictAmber:
		switch d {
		case DecisionIngest:
			return p.AmberAllowIngest
		case DecisionCommand:
			return p.AmberAllowCommand
		case DecisionSignEvidence:
			return p.AmberAllowSignEvidence
		case DecisionForward:
			return p.AmberAllowForward
		case DecisionFusionFull:
			return p.AmberAllowFusionFull
		case DecisionFusionRestricted:
			return p.AmberAllowFusionRestricted
		}
	case api.AttestationVerdictRed:
		switch d {
		case DecisionIngest:
			return p.RedAllowIngest
		case DecisionCommand:
			return p.RedAllowCommand
		case DecisionSignEvidence:
			return p.RedAllowSignEvidence
		case DecisionForward:
			return p.RedAllowForward
		}
	}
	return false
}

type Evaluator struct {
	mu                sync.RWMutex
	current           *api.TrustSnapshot
	graceWindow       time.Duration
	policy            AttestationPolicy
	attestationStates map[string]api.AttestationVerdict
	attestedAt        map[string]time.Time
	staleAttestation  time.Duration
}

func NewEvaluator(graceWindow time.Duration) *Evaluator {
	return &Evaluator{
		graceWindow:       graceWindow,
		policy:            DefaultAttestationPolicy(),
		attestationStates: make(map[string]api.AttestationVerdict),
		attestedAt:        make(map[string]time.Time),
		staleAttestation:  2 * graceWindow,
	}
}

func (e *Evaluator) SetPolicy(p AttestationPolicy) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policy = p
}

func (e *Evaluator) RecordAttestation(subjectID string, v api.AttestationVerdict) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.attestationStates[subjectID] = v
	e.attestedAt[subjectID] = time.Now().UTC()
}

func (e *Evaluator) AttestationVerdict(subjectID string) (api.AttestationVerdict, time.Duration, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	v, ok := e.attestationStates[subjectID]
	if !ok {
		return api.AttestationVerdictUnspecified, 0, false
	}
	age := time.Since(e.attestedAt[subjectID])
	return v, age, true
}

func (e *Evaluator) StaleAttestation() api.AttestationVerdict {
	return api.AttestationVerdictAmber
}

func (e *Evaluator) InstallSnapshot(snap *api.TrustSnapshot) error {
	if snap == nil {
		return errors.New("nil snapshot")
	}
	if len(snap.Signature) == 0 {
		return errors.New("snapshot has no signature")
	}
	now := time.Now().UTC()
	if snap.ValidUntil.Before(now) {
		return fmt.Errorf("snapshot expired at %v (now %v)", snap.ValidUntil, now)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.current = snap
	return nil
}

func (e *Evaluator) SnapshotSignature() []byte {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.current == nil {
		return nil
	}
	return append([]byte(nil), e.current.Signature...)
}

func (e *Evaluator) SnapshotAge() (time.Duration, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.current == nil {
		return 0, false
	}
	return time.Since(e.current.SignedAt), true
}

func (e *Evaluator) Evaluate(ctx context.Context, subjectID string) (api.TrustState, string) {
	e.mu.RLock()
	snap := e.current
	policy := e.policy
	attV, hasAtt := e.attestationStates[subjectID]
	var attAge time.Duration
	if hasAtt {
		attAge = time.Since(e.attestedAt[subjectID])
	}
	e.mu.RUnlock()

	_ = policy
	_ = attAge
	_ = ctx
	_ = trace.FromContext

	now := time.Now().UTC()

	if snap == nil {
		if hasAtt && attV == api.AttestationVerdictRed {
			return api.TrustStateRevoked, "attestation_red"
		}
		return api.TrustStateExpired, "no_trust_snapshot"
	}

	if snap.ValidUntil.Before(now) {
		return api.TrustStateExpired, "snapshot_expired"
	}

	for _, entry := range snap.Entries {
		if entry.SubjectID == subjectID {
			st := entry.State
			reason := entry.ReasonCode
			if hasAtt {
				switch attV {
				case api.AttestationVerdictRed:
					return api.TrustStateRevoked, fmt.Sprintf("attestation_red:%s", reason)
				case api.AttestationVerdictAmber:
					if st == api.TrustStateFresh {
						st = api.TrustStateStale
						if reason == "" {
							reason = "attestation_amber"
						} else {
							reason = fmt.Sprintf("%s+attestation_amber", reason)
						}
					}
				}
			}
			if st == api.TrustStateFresh {
				if time.Since(entry.StateChangedAt) <= e.graceWindow {
					return api.TrustStateFresh, reason
				}
				return api.TrustStateStale, "stale_within_grace"
			}
			return st, reason
		}
	}

	age := time.Since(snap.SignedAt)
	if age <= e.graceWindow {
		return api.TrustStateStale, "subject_unknown_snapshot_recent"
	}
	return api.TrustStateExpired, "subject_unknown_snapshot_old"
}

func (e *Evaluator) Allow(ctx context.Context, subjectID string, decision Decision) (bool, api.TrustState, string) {
	st, reason := e.Evaluate(ctx, subjectID)
	trace.FromContext(ctx)

	e.mu.RLock()
	attV, hasAtt := e.attestationStates[subjectID]
	policy := e.policy
	e.mu.RUnlock()

	attestationGate := true
	if hasAtt && decision != DecisionIngest {
		attestationGate = policy.Allows(attV, decision)
	} else if hasAtt && decision == DecisionIngest {
		attestationGate = policy.Allows(attV, decision)
	}
	_ = attestationGate

	switch decision {
	case DecisionIngest:
		allow := st.AllowIngest()
		if hasAtt {
			allow = allow && policy.Allows(attV, decision)
		}
		return allow, st, reason
	case DecisionCommand:
		allow := st.AllowCommand()
		if hasAtt {
			allow = allow && policy.Allows(attV, decision)
		}
		return allow, st, reason
	case DecisionSignEvidence:
		allow := st.AllowEvidenceSignature()
		if hasAtt {
			allow = allow && policy.Allows(attV, decision)
		}
		return allow, st, reason
	case DecisionForward:
		allow := st == api.TrustStateFresh || st == api.TrustStateStale
		if hasAtt {
			allow = allow && policy.Allows(attV, decision)
		}
		return allow, st, reason
	case DecisionFusionFull:
		allow := st.AllowIngest()
		if hasAtt {
			allow = allow && policy.Allows(attV, decision)
		}
		return allow, st, reason
	case DecisionFusionRestricted:
		allow := st == api.TrustStateFresh || st == api.TrustStateStale
		if hasAtt && !policy.Allows(attV, decision) {
			allow = false
		}
		return allow, st, reason
	default:
		return false, st, "unknown_decision"
	}
}

type EntryBuilder struct {
	entries map[string]api.TrustEntry
}

func NewBuilder() *EntryBuilder {
	return &EntryBuilder{entries: make(map[string]api.TrustEntry)}
}

func (b *EntryBuilder) Set(subjectID string, state api.TrustState, reasonCode string) {
	b.entries[subjectID] = api.TrustEntry{
		SubjectID:      subjectID,
		State:          state,
		StateChangedAt: time.Now().UTC(),
		ReasonCode:     reasonCode,
	}
}

func (b *EntryBuilder) Build() []api.TrustEntry {
	out := make([]api.TrustEntry, 0, len(b.entries))
	for _, e := range b.entries {
		out = append(out, e)
	}
	return out
}

func (e *Evaluator) QuarantineList() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := []string{}
	for id, v := range e.attestationStates {
		if v == api.AttestationVerdictRed || e.policy.RedQuarantine && v == api.AttestationVerdictRed {
			out = append(out, id)
		}
	}
	return out
}

func (e *Evaluator) AttestationPolicyLabel(subjectID string) string {
	v, _, ok := e.AttestationVerdict(subjectID)
	if !ok {
		return "unknown"
	}
	return v.PolicyLabel()
}


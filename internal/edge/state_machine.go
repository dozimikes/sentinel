package edgefsm

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/trace"
)

type State int

const (
	StateConnected State = iota
	StateDegraded
	StateDisconnected
)

func (s State) String() string {
	switch s {
	case StateConnected:
		return "CONNECTED"
	case StateDegraded:
		return "DEGRADED"
	case StateDisconnected:
		return "DISCONNECTED"
	default:
		return "UNKNOWN"
	}
}

type Trigger int

const (
	TriggerHeartbeatOK Trigger = iota
	TriggerHeartbeatLate
	TriggerHeartbeatMissed
	TriggerTransportUp
	TriggerTransportDown
	TriggerQueueHigh
	TriggerQueueOK
	TriggerAttestationDegraded
	TriggerAttestationHealthy
)

type Action int

const (
	ActionNone Action = iota
	ActionStartStoreForward
	ActionStopStoreForward
	ActionDropLowPriority
	ActionAlertDegraded
	ActionAlertDisconnected
	ActionRequestFlush
	ActionDowngradeLocalOnly
	ActionUpgradeNormal
	ActionBlockConsequential
	ActionAllowConsequential
	ActionHighPriorityTxOnly
)

type AutonomyScope struct {
	Detect              bool
	Classify            bool
	Correlate           bool
	Record              bool
	Prioritize          bool
	PreserveEvidence    bool
	TriggerClassA       bool
	TriggerClassB       bool
	TriggerClassC       bool
	Reason              string
}

type StateMachine struct {
	mu             sync.RWMutex
	state          State
	trustEvaluator trustFn
	attester       attesterFn
	onAction       func(Action)

	lastHeartbeat time.Time
	heartbeatTol  time.Duration
	degradedAfter int
	missCount     int

	maxDisconnectedDays int
	disconnectedSince   time.Time
	preAuthorizedLocal  map[string]bool
}

type trustFn func(context.Context, string) (api.TrustState, string)
type attesterFn func() api.AttestationVerdict

type Config struct {
	InitialState        State
	HeartbeatTol        time.Duration
	DegradedAfter       int
	OnAction            func(Action)
	MaxDisconnectedDays int
}

func New(cfg Config, trust trustFn, att attesterFn) *StateMachine {
	if cfg.HeartbeatTol == 0 {
		cfg.HeartbeatTol = 30 * time.Second
	}
	if cfg.DegradedAfter <= 0 {
		cfg.DegradedAfter = 3
	}
	if cfg.MaxDisconnectedDays <= 0 {
		cfg.MaxDisconnectedDays = 30
	}
	return &StateMachine{
		state:               cfg.InitialState,
		trustEvaluator:      trust,
		attester:            att,
		onAction:            cfg.OnAction,
		heartbeatTol:        cfg.HeartbeatTol,
		degradedAfter:       cfg.DegradedAfter,
		lastHeartbeat:       time.Now().UTC(),
		maxDisconnectedDays: cfg.MaxDisconnectedDays,
		preAuthorizedLocal:  make(map[string]bool),
	}
}

func (s *StateMachine) PreAuthorizeLocalPolicy(policyID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.preAuthorizedLocal[policyID] = true
}

func (s *StateMachine) RevokeLocalPolicy(policyID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.preAuthorizedLocal, policyID)
}

func (s *StateMachine) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

func (s *StateMachine) Fire(ctx context.Context, t Trigger) []Action {
	s.mu.Lock()
	defer s.mu.Unlock()
	tid := trace.FromContext(ctx)
	_ = tid

	prev := s.state
	actions := []Action{}
	emit := func(a Action) {
		if a != ActionNone {
			actions = append(actions, a)
		}
	}

	switch t {
	case TriggerHeartbeatOK:
		s.lastHeartbeat = time.Now().UTC()
		s.missCount = 0
		if s.state != StateConnected {
			s.state = StateConnected
			emit(ActionStopStoreForward)
			emit(ActionUpgradeNormal)
			emit(ActionAllowConsequential)
		}
	case TriggerHeartbeatLate:
		s.missCount++
		if s.missCount >= s.degradedAfter && s.state == StateConnected {
			s.state = StateDegraded
			emit(ActionStartStoreForward)
			emit(ActionAlertDegraded)
			emit(ActionHighPriorityTxOnly)
		}
	case TriggerHeartbeatMissed:
		s.missCount++
		if s.state != StateDisconnected {
			s.state = StateDisconnected
			s.disconnectedSince = time.Now().UTC()
			emit(ActionStartStoreForward)
			emit(ActionDowngradeLocalOnly)
			emit(ActionAlertDisconnected)
			emit(ActionBlockConsequential)
		}
	case TriggerTransportUp:
		if s.state != StateConnected {
			s.state = StateConnected
			s.disconnectedSince = time.Time{}
			emit(ActionStopStoreForward)
			emit(ActionRequestFlush)
			emit(ActionUpgradeNormal)
			emit(ActionAllowConsequential)
		}
	case TriggerTransportDown:
		if s.state == StateConnected {
			s.state = StateDegraded
			emit(ActionHighPriorityTxOnly)
		} else {
			s.state = StateDisconnected
			s.disconnectedSince = time.Now().UTC()
			emit(ActionBlockConsequential)
		}
		emit(ActionStartStoreForward)
		emit(ActionAlertDegraded)
	case TriggerQueueHigh:
		emit(ActionDropLowPriority)
		emit(ActionRequestFlush)
	case TriggerQueueOK:
	case TriggerAttestationDegraded:
		emit(ActionAlertDegraded)
	case TriggerAttestationHealthy:
	}

	_ = prev
	if s.onAction != nil {
		for _, a := range actions {
			s.onAction(a)
		}
	}
	return actions
}

func (s *StateMachine) AllowIngest(ctx context.Context, subjectID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.trustEvaluator == nil {
		return s.state != StateDisconnected
	}
	st, _ := s.trustEvaluator(ctx, subjectID)
	switch s.state {
	case StateConnected:
		return st.AllowIngest()
	case StateDegraded:
		return st == api.TrustStateFresh || st == api.TrustStateStale
	case StateDisconnected:
		return true
	}
	return false
}

func (s *StateMachine) AutonomyScope() AutonomyScope {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.autonomyScopeLocked()
}

func (s *StateMachine) autonomyScopeLocked() AutonomyScope {
	switch s.state {
	case StateConnected:
		return AutonomyScope{
			Detect:           true,
			Classify:         true,
			Correlate:        true,
			Record:           true,
			Prioritize:       true,
			PreserveEvidence: true,
			TriggerClassA:    true,
			TriggerClassB:    true,
			TriggerClassC:    true,
			Reason:           "connected: full autonomy scope",
		}
	case StateDegraded:
		return AutonomyScope{
			Detect:           true,
			Classify:         true,
			Correlate:        true,
			Record:           true,
			Prioritize:       true,
			PreserveEvidence: true,
			TriggerClassA:    true,
			TriggerClassB:    true,
			TriggerClassC:    false,
			Reason:           "degraded: local inference continues, Class C pending",
		}
	case StateDisconnected:
		days := 0
		if !s.disconnectedSince.IsZero() {
			days = int(time.Since(s.disconnectedSince).Hours() / 24)
		}
		if days > s.maxDisconnectedDays {
			return AutonomyScope{
				Detect:           true,
				Classify:         false,
				Correlate:        false,
				Record:           true,
				Prioritize:       false,
				PreserveEvidence: true,
				TriggerClassA:    true,
				TriggerClassB:    false,
				TriggerClassC:    false,
				Reason:           fmt.Sprintf("disconnected %d days > max %d: bounded autonomy expired, record-only mode", days, s.maxDisconnectedDays),
			}
		}
		return AutonomyScope{
			Detect:           true,
			Classify:         true,
			Correlate:        true,
			Record:           true,
			Prioritize:       true,
			PreserveEvidence: true,
			TriggerClassA:    true,
			TriggerClassB:    true,
			TriggerClassC:    false,
			Reason:           fmt.Sprintf("disconnected %d days: Class A/B outputs allowed, Class C blocked (bounded autonomy)", days),
		}
	}
	return AutonomyScope{Reason: "unknown state"}
}

func (s *StateMachine) AllowEventClass(class api.OutputAutonomyClass, preAuthorizedPolicyID string) (bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if class == api.ClassD {
		return false, "Class D permanently out of scope"
	}
	scope := s.autonomyScopeLocked()
	switch class {
	case api.ClassA:
		return scope.TriggerClassA, scope.Reason
	case api.ClassB:
		return scope.TriggerClassB, scope.Reason
	case api.ClassC:
		if s.state == StateConnected {
			return scope.TriggerClassC, scope.Reason
		}
		if preAuthorizedPolicyID != "" {
			if _, ok := s.preAuthorizedLocal[preAuthorizedPolicyID]; ok {
				return true, fmt.Sprintf("Class C via pre-authorized local policy %s (state=%s)", preAuthorizedPolicyID, s.state)
			}
			return false, fmt.Sprintf("Class C rejected: pre-authorized policy %s not configured (state=%s)", preAuthorizedPolicyID, s.state)
		}
		return false, fmt.Sprintf("Class C rejected: %s", scope.Reason)
	}
	return false, "unspecified class"
}

func (s *StateMachine) AllowTransmission(confidence float64, severity int32, priority api.ProvenanceGrade) (bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch s.state {
	case StateConnected:
		return true, "connected: all traffic permitted"
	case StateDegraded:
		hp := confidence >= 0.85 || severity >= 3 || priority == api.ProvenanceGradeP0 || priority == api.ProvenanceGradeP1
		if hp {
			return true, "degraded: high-priority/high-confidence event allowed"
		}
		return false, "degraded: low-priority event queued only, transmission deferred"
	case StateDisconnected:
		return false, "disconnected: no transmission, store-and-forward only"
	}
	return false, "unknown state"
}

func (s *StateMachine) CheckAutonomyBounds() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state != StateDisconnected {
		return nil
	}
	if s.disconnectedSince.IsZero() {
		return nil
	}
	days := time.Since(s.disconnectedSince).Hours() / 24
	if days > float64(s.maxDisconnectedDays) {
		return errors.New("bounded autonomy exceeded: max " + fmt.Sprintf("%d", s.maxDisconnectedDays) + " days disconnected, consequential logic disarmed")
	}
	return nil
}

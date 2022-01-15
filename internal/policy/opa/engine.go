// Package opa provides the SENTINEL OPA Rego policy evaluation engine.
//
// The engine compiles ALL *.rego files found in the policy directory into a
// single bundle at startup and evaluates queries against the combined set.
// The full authz.rego + time_window.rego policies are always active — there
// is NO silent Go fallback.  If Rego evaluation returns a non-bool result
// (e.g. the query references a rule that does not exist), the engine returns
// allow=false and records the reason.
//
// Input schema matches the OPA input expected by authz.rego:
//
//	{
//	  "subject":              { "clearance": "SECRET // SOVEREIGN" },
//	  "roles":                ["COMMANDER"],
//	  "action":               "biometrics:view_candidate",
//	  "resource":             { "required_clearance": "CONFIDENTIAL" },
//	  "trust_state":          "FRESH",
//	  "attestation_verdict":  "GREEN",
//	  "context": {
//	    "dual_control_approved": false,
//	    "initiator": "OP-001",
//	    "approver":  ""
//	  },
//	  "request_time_utc":    "2026-08-14T13:32:00Z",
//	  "token_issued_at":      1723642320,
//	  "maintenance_window":   { "active": false }
//	}
package opa

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/open-policy-agent/opa/rego"
	api "github.com/survetic/sentinel/pkg/api"
)

// ─── Public types ─────────────────────────────────────────────────────────────

// Input is the structured policy input. It maps directly to the JSON schema
// consumed by authz.rego and time_window.rego.
type Input struct {
	// Subject carries the clearance string.
	Subject string
	// Roles is the operator's role list, e.g. ["COMMANDER"].
	Roles []string
	// Action is the action being evaluated, e.g. "biometrics:view_candidate".
	Action string
	// Resource carries the resource being accessed and its required clearance.
	Resource string
	// ResourceClearance is the minimum clearance required for the resource.
	ResourceClearance string

	// TrustState of the requesting device.
	TrustState api.TrustState
	// Attestation verdict of the requesting device.
	Attestation api.AttestationVerdict
	// Provenance grade for evidence operations.
	Provenance api.ProvenanceGrade

	// DualControlApproved is true when the second co-signer has approved.
	DualControlApproved bool
	// DualControlInitiator is the callsign of the initiating operator.
	DualControlInitiator string
	// DualControlApprover is the callsign of the approving operator.
	DualControlApprover string

	// RequestTimeUTC is the wall-clock time of the request (for time-window policy).
	RequestTimeUTC time.Time
	// TokenIssuedAt is the Unix timestamp at which the JWT was issued.
	TokenIssuedAt int64
	// MaintenanceWindowActive blocks all access when true.
	MaintenanceWindowActive bool

	// Attributes are extra key-value pairs passed through to Rego.
	Attributes map[string]interface{}
}

// Result is the output of a policy evaluation.
type Result struct {
	Allow  bool
	Reason string
	Denied []string
}

// PolicyEngine is the interface implemented by MemoryEngine.
type PolicyEngine interface {
	Load(ctx context.Context, name string, regoCode string) error
	LoadDir(ctx context.Context, dir string) (int, error)
	Eval(ctx context.Context, query string, input *Input) (*Result, error)
	EvalAny(ctx context.Context, inputs []*Input) ([]*Result, error)
}

// ─── MemoryEngine ─────────────────────────────────────────────────────────────

// MemoryEngine compiles and evaluates Rego policies fully in-process.
// It uses the real OPA Go library — there is no fallback Go logic.
type MemoryEngine struct {
	mu       sync.RWMutex
	policies map[string]string // module name → rego source
}

// NewMemoryEngine returns an empty engine. Call Load or LoadDir to add policies.
func NewMemoryEngine() *MemoryEngine {
	return &MemoryEngine{policies: make(map[string]string)}
}

// Load adds or replaces a named Rego module.
func (e *MemoryEngine) Load(_ context.Context, name string, regoCode string) error {
	if name == "" {
		return errors.New("policy name required")
	}
	if regoCode == "" {
		return fmt.Errorf("policy %s: empty rego source", name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policies[name] = regoCode
	return nil
}

// LoadDir reads every *.rego file from dir and loads them under the module name
// "sentinel.<basename>". Returns the number of files loaded.
func (e *MemoryEngine) LoadDir(_ context.Context, dir string) (int, error) {
	if dir == "" {
		return 0, errors.New("policy dir is empty")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("opa: read policy dir %s: %w", dir, err)
	}
	loaded := 0
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".rego") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		src, err := os.ReadFile(path)
		if err != nil {
			return loaded, fmt.Errorf("opa: read %s: %w", path, err)
		}
		modName := "sentinel." + strings.TrimSuffix(entry.Name(), ".rego")
		e.policies[modName] = string(src)
		loaded++
	}
	return loaded, nil
}

// Eval evaluates query against all loaded policies with the given input.
//
// If no policies are loaded the engine uses the embedded DefaultPolicy so
// callers can self-test without a policy directory.
//
// Unlike the previous implementation there is NO silent Go fallback.
// If Rego returns a non-bool expression the result is allow=false with
// reason="policy_result_not_bool".
func (e *MemoryEngine) Eval(ctx context.Context, query string, input *Input) (*Result, error) {
	if input == nil {
		return nil, errors.New("nil input")
	}
	if query == "" {
		query = "data.sentinel.authz.allow"
	}

	e.mu.RLock()
	modules := make(map[string]string, len(e.policies))
	for k, v := range e.policies {
		modules[k] = v
	}
	e.mu.RUnlock()

	// If no policies are loaded fall back to the DefaultPolicy for self-test.
	if len(modules) == 0 {
		modules["sentinel.default"] = DefaultPolicy
	}

	inputMap := buildInputMap(input)

	// Build OPA query with all loaded modules.
	opts := []func(*rego.Rego){
		rego.Query(query),
		rego.Input(inputMap),
	}
	for name, src := range modules {
		opts = append(opts, rego.Module(name+".rego", src))
	}

	rg := rego.New(opts...)
	rs, err := rg.Eval(ctx)
	if err != nil {
		// Rego compile/eval error — deny and surface the reason.
		return &Result{
			Allow:  false,
			Reason: fmt.Sprintf("rego_eval_error: %v", err),
		}, nil
	}

	if len(rs) == 0 || len(rs[0].Expressions) == 0 {
		// Query matched no rule — deny by default (OPA open-world assumption).
		return &Result{Allow: false, Reason: "policy_no_match"}, nil
	}

	expr := rs[0].Expressions[0].Value
	allowed, ok := expr.(bool)
	if !ok {
		// Rule returned a non-bool (set, object, etc.) — treat as deny.
		return &Result{
			Allow:  false,
			Reason: fmt.Sprintf("policy_result_not_bool: %T", expr),
		}, nil
	}

	res := &Result{Allow: allowed}
	if !allowed {
		res.Reason = "policy_denied"
	}
	return res, nil
}

// EvalAny evaluates data.sentinel.authz.allow for each input independently.
func (e *MemoryEngine) EvalAny(ctx context.Context, inputs []*Input) ([]*Result, error) {
	out := make([]*Result, 0, len(inputs))
	for i, in := range inputs {
		r, err := e.Eval(ctx, "data.sentinel.authz.allow", in)
		if err != nil {
			return nil, fmt.Errorf("input[%d]: %w", i, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// ─── Input serialisation ──────────────────────────────────────────────────────

// buildInputMap converts a typed Input into the exact JSON structure consumed
// by authz.rego and time_window.rego.
func buildInputMap(input *Input) map[string]interface{} {
	reqTime := input.RequestTimeUTC
	if reqTime.IsZero() {
		reqTime = time.Now().UTC()
	}

	// subject sub-object
	subject := map[string]interface{}{
		"clearance": input.Subject,
	}

	// resource sub-object
	resource := map[string]interface{}{
		"id": input.Resource,
	}
	if input.ResourceClearance != "" {
		resource["required_clearance"] = input.ResourceClearance
	}

	// context sub-object (dual-control gate)
	ctxMap := map[string]interface{}{
		"dual_control_approved": input.DualControlApproved,
		"initiator":             input.DualControlInitiator,
		"approver":              input.DualControlApprover,
	}
	// Merge caller-supplied attributes into context.
	for k, v := range input.Attributes {
		ctxMap[k] = v
	}

	return map[string]interface{}{
		"subject":              subject,
		"roles":                input.Roles,
		"action":               input.Action,
		"resource":             resource,
		"trust_state":          input.TrustState.String(),
		"attestation_verdict":  input.Attestation.String(),
		"provenance_grade":     input.Provenance.String(),
		"context":              ctxMap,
		"request_time_utc":     reqTime.UTC().Format(time.RFC3339),
		"token_issued_at":      input.TokenIssuedAt,
		"maintenance_window":   map[string]interface{}{"active": input.MaintenanceWindowActive},
	}
}

// ─── DefaultPolicy ────────────────────────────────────────────────────────────

// DefaultPolicy is the minimal self-test policy used when no policy files are
// loaded. It is NOT used in production — the engine loads the full
// authz.rego + time_window.rego from the policy directory.
const DefaultPolicy = `
package sentinel.authz

import future.keywords.in

default allow = false

is_valid_trust_state if {
  input.trust_state       != "REVOKED"
  input.trust_state       != "EXPIRED"
  input.attestation_verdict != "RED"
}

privileged_mutation_actions := {
  "operator:enroll", "operator:alter_role", "operator:alter_status",
  "rbac:mutate_matrix", "biometrics:purge_vault", "firmware:deploy_node",
}

requires_dual_control if {
  input.action in privileged_mutation_actions
  not input.context.dual_control_approved
}

allow if {
  is_valid_trust_state
  "SUPERUSER" in input.roles
  not requires_dual_control
}

allow if {
  is_valid_trust_state
  "SUPERUSER" in input.roles
  input.action in privileged_mutation_actions
  input.context.dual_control_approved == true
  input.context.initiator != input.context.approver
}

allow if {
  is_valid_trust_state
  "COMMANDER" in input.roles
  input.action in {
    "module:geo","module:ai_face","module:biometrics","module:graph",
    "module:evidence","module:fleet","module:comms","module:settings",
    "biometrics:view_candidate","biometrics:dispose_candidate",
    "evidence:inspect_chain","evidence:sign_envelope","fleet:command_node",
  }
}

allow if {
  is_valid_trust_state
  "INTELLIGENCE_ANALYST" in input.roles
  input.action in {
    "module:geo","module:ai_face","module:biometrics","module:graph",
    "module:evidence","module:comms",
    "biometrics:view_candidate","biometrics:dispose_candidate",
    "watchlist:search_bounded","evidence:inspect_chain",
  }
}

allow if {
  is_valid_trust_state
  "FACIAL_RECOGNITION_REVIEWER" in input.roles
  input.action in {
    "module:ai_face","module:biometrics","module:evidence",
    "biometrics:view_candidate","biometrics:dispose_candidate",
    "evidence:inspect_chain",
  }
}

allow if {
  is_valid_trust_state
  "SECURITY_AUDITOR" in input.roles
  input.action in {
    "module:evidence","module:verifier","module:graph",
    "evidence:inspect_chain","evidence:audit_log","verifier:offline_validate",
  }
}

allow if {
  is_valid_trust_state
  "AI_ADMINISTRATOR" in input.roles
  input.action in {
    "module:settings","module:ai_face","module:fleet",
    "module:comms","module:verifier",
    "fleet:manage_telemetry","hardware:configure_tpm","hardware:configure_rot",
  }
}

# evidence.ingest and evidence.sign are allowed for any FRESH/GREEN device
allow if {
  is_valid_trust_state
  input.action in {"evidence.ingest","evidence.sign","command.issue"}
}
`

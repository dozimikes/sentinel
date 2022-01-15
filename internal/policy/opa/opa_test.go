package opa_test

import (
	"context"
	"testing"

	"github.com/survetic/sentinel/internal/policy/opa"
	api "github.com/survetic/sentinel/pkg/api"
)

func TestOPAEngine_DefaultPolicyEval(t *testing.T) {
	eng := opa.NewMemoryEngine()
	ctx := context.Background()

	inputAllowed := &opa.Input{
		Subject:     "operator-01",
		Action:      "evidence.sign",
		TrustState:  api.TrustStateFresh,
		Attestation: api.AttestationVerdictGreen,
		Roles:       []string{"evidence.sign"},
	}

	res, err := eng.Eval(ctx, "data.sentinel.allow", inputAllowed)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	if !res.Allow {
		t.Errorf("expected allowed for valid input, got reason=%s", res.Reason)
	}

	inputRevoked := &opa.Input{
		Subject:     "operator-02",
		Action:      "evidence.sign",
		TrustState:  api.TrustStateRevoked,
		Attestation: api.AttestationVerdictGreen,
		Roles:       []string{"evidence.sign"},
	}

	res2, err := eng.Eval(ctx, "data.sentinel.allow", inputRevoked)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	if res2.Allow {
		t.Errorf("expected deny for REVOKED trust state")
	}
}

func TestOPAEngine_CustomRegoPolicy(t *testing.T) {
	eng := opa.NewMemoryEngine()
	ctx := context.Background()

	customRego := `
package sentinel

default allow = false

allow {
	input.subject == "admin"
}
`
	err := eng.Load(ctx, "default", customRego)
	if err != nil {
		t.Fatalf("Load custom rego failed: %v", err)
	}

	res, err := eng.Eval(ctx, "data.sentinel.allow", &opa.Input{Subject: "admin"})
	if err != nil || !res.Allow {
		t.Errorf("expected custom rego to allow admin: err=%v allow=%v", err, res.Allow)
	}

	resUser, err := eng.Eval(ctx, "data.sentinel.allow", &opa.Input{Subject: "guest"})
	if err != nil || resUser.Allow {
		t.Errorf("expected custom rego to deny guest: err=%v allow=%v", err, resUser.Allow)
	}
}

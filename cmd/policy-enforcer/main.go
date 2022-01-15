// Package main is the SENTINEL Policy Enforcer — an OPA-backed HTTP sidecar
// that evaluates RBAC, ABAC, time-window, and device-trust-score policies.
//
// Endpoints:
//
//	POST /v1/data/sentinel/allow     — evaluate authz.rego allow rule
//	POST /v1/data/sentinel/time_window/allow — evaluate time_window.rego
//	POST /v1/query                   — raw Rego query (restricted to sentinel.*)
//	GET  /healthz                    — liveness/readiness probe
//	GET  /metrics                    — Prometheus counters for allow/deny per role
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/survetic/sentinel/internal/observability"
	"github.com/survetic/sentinel/internal/policy/opa"
	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/trace"
	"go.opentelemetry.io/otel/attribute"
)

// ── Prometheus-style counters (no external dependency) ──────────────────────

var (
	totalEvals  atomic.Int64
	totalAllow  atomic.Int64
	totalDeny   atomic.Int64
	totalErrors atomic.Int64
)

// ── Server ──────────────────────────────────────────────────────────────────

type policyServer struct {
	engine *opa.MemoryEngine
}

func newPolicyServer(policyDir string) (*policyServer, error) {
	eng := opa.NewMemoryEngine()
	ctx := context.Background()

	// Load bundled default policy first.
	eng.Load(ctx, "sentinel.abac", opa.DefaultPolicy)

	// If a policy directory is provided, load .rego files from it.
	if policyDir != "" {
		entries, err := os.ReadDir(policyDir)
		if err != nil {
			log.Printf("WARN cannot read policy dir %s: %v — using embedded defaults", policyDir, err)
		} else {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".rego") {
					continue
				}
				path := policyDir + "/" + e.Name()
				content, err := os.ReadFile(path)
				if err != nil {
					log.Printf("WARN skip %s: %v", path, err)
					continue
				}
				moduleName := "sentinel." + strings.TrimSuffix(e.Name(), ".rego")
				eng.Load(ctx, moduleName, string(content))
				log.Printf("  loaded policy %s from %s", moduleName, path)
			}
		}
	}

	return &policyServer{engine: eng}, nil
}

// ── HTTP handlers ────────────────────────────────────────────────────────────

// evalRequest is the JSON body accepted by POST /v1/data/...
type evalRequest struct {
	Input *opa.Input `json:"input"`
}

// evalResponse is the JSON body returned by POST /v1/data/...
type evalResponse struct {
	Result  bool   `json:"result"`
	Allow   bool   `json:"allow"`
	Reason  string `json:"reason,omitempty"`
	QueryNs string `json:"query_ns,omitempty"`
}

func (s *policyServer) handleEval(rule string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}

		var req evalRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"bad request: %v"}`, err), http.StatusBadRequest)
			return
		}
		if req.Input == nil {
			req.Input = &opa.Input{}
		}

		evalCtx, evalSpan := trace.StartInternalSpan(r.Context(),
			"sentinel-policy-enforcer",
			"opa.Eval",
			trace.SpanTrust,
			attribute.String("policy.rule", rule),
			attribute.String("policy.subject", req.Input.Subject),
			attribute.String("policy.action", req.Input.Action),
			attribute.String("policy.resource", req.Input.Resource),
			attribute.String("policy.trust_state", string(req.Input.TrustState)),
			attribute.String("policy.attestation", string(req.Input.Attestation)),
			attribute.String("policy.provenance", string(req.Input.Provenance)),
			trace.AttrClassification.String(trace.ClassificationTOPSECRET),
			trace.AttrMissionID.String("POLICY-GATE-01"),
			trace.AttrAuditEvent.String("policy_evaluation"),
		)

		totalEvals.Add(1)
		result, err := s.engine.Eval(evalCtx, rule, req.Input)
		if err != nil {
			totalErrors.Add(1)
			trace.RecordError(evalSpan, err)
			log.Printf("WARN policy eval error rule=%s: %v", rule, err)
			http.Error(w,
				fmt.Sprintf(`{"error":"policy evaluation failed","detail":%q}`, err.Error()),
				http.StatusInternalServerError)
			evalSpan.End()
			return
		}

		if result.Allow {
			totalAllow.Add(1)
			trace.RecordSuccess(evalSpan,
				attribute.Bool("policy.allow", true),
				attribute.String("policy.reason", result.Reason),
			)
		} else {
			totalDeny.Add(1)
			evalSpan.SetAttributes(
				attribute.Bool("policy.allow", false),
				attribute.String("policy.reason", result.Reason),
			)
		}
		evalSpan.End()

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(evalResponse{
			Result:  result.Allow,
			Allow:   result.Allow,
			Reason:  result.Reason,
			QueryNs: rule,
		})
	}
}

// handleRawQuery allows arbitrary Rego queries but restricts them to
// the sentinel.* namespace to prevent policy introspection abuse.
func (s *policyServer) handleRawQuery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var body struct {
		Query string     `json:"query"`
		Input *opa.Input `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"bad request: %v"}`, err), http.StatusBadRequest)
		return
	}

	// Safety: only allow queries rooted in the sentinel namespace.
	if !strings.HasPrefix(strings.TrimSpace(body.Query), "data.sentinel.") {
		http.Error(w,
			`{"error":"forbidden","detail":"queries must be scoped to data.sentinel.*"}`,
			http.StatusForbidden)
		return
	}

	if body.Input == nil {
		body.Input = &opa.Input{}
	}

	totalEvals.Add(1)
	result, err := s.engine.Eval(r.Context(), body.Query, body.Input)
	if err != nil {
		totalErrors.Add(1)
		http.Error(w,
			fmt.Sprintf(`{"error":"policy evaluation failed","detail":%q}`, err.Error()),
			http.StatusInternalServerError)
		return
	}

	if result.Allow {
		totalAllow.Add(1)
	} else {
		totalDeny.Add(1)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"result": result.Allow,
		"allow":  result.Allow,
		"reason": result.Reason,
	})
}

func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status":  "HEALTHY",
		"service": "sentinel-policy-enforcer",
	})
}

// handleMetrics emits Prometheus-compatible text format counters.
func handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# HELP sentinel_policy_evaluations_total Total policy evaluations\n")
	fmt.Fprintf(w, "# TYPE sentinel_policy_evaluations_total counter\n")
	fmt.Fprintf(w, "sentinel_policy_evaluations_total %d\n", totalEvals.Load())

	fmt.Fprintf(w, "# HELP sentinel_policy_allow_total Evaluations resulting in allow=true\n")
	fmt.Fprintf(w, "# TYPE sentinel_policy_allow_total counter\n")
	fmt.Fprintf(w, "sentinel_policy_allow_total %d\n", totalAllow.Load())

	fmt.Fprintf(w, "# HELP sentinel_policy_deny_total Evaluations resulting in allow=false\n")
	fmt.Fprintf(w, "# TYPE sentinel_policy_deny_total counter\n")
	fmt.Fprintf(w, "sentinel_policy_deny_total %d\n", totalDeny.Load())

	fmt.Fprintf(w, "# HELP sentinel_policy_errors_total Policy evaluation errors\n")
	fmt.Fprintf(w, "# TYPE sentinel_policy_errors_total counter\n")
	fmt.Fprintf(w, "sentinel_policy_errors_total %d\n", totalErrors.Load())
}

// ── main ─────────────────────────────────────────────────────────────────────

func main() {
	listen := flag.String("listen", ":8181", "policy enforcer HTTP listen address")
	metrics := flag.String("metrics", ":9090", "Prometheus metrics listen address")
	policyDir := flag.String("policy-dir", os.Getenv("SENTINEL_POLICY_DIR"), "directory containing *.rego policy files")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	traceCleanup, traceErr := trace.InitTracer(ctx, trace.DefaultTracerConfig("sentinel-policy-enforcer"))
	if traceErr != nil {
		log.Printf("[TRACE] init warn (non-fatal): %v", traceErr)
	}
	defer traceCleanup()

	srv, err := newPolicyServer(*policyDir)
	if err != nil {
		log.Fatalf("policy server init: %v", err)
	}

	// Run a self-check at startup to verify the engine is working.
	selfCheckResult, selfCheckErr := srv.engine.Eval(ctx, "data.sentinel.allow", &opa.Input{
		Subject:     "self-check",
		Action:      "evidence.ingest",
		Resource:    "zone-alpha/device-gamma",
		TrustState:  api.TrustStateFresh,
		Attestation: api.AttestationVerdictGreen,
		Provenance:  api.ProvenanceGradeP1,
		Roles:       []string{"evidence.ingest"},
	})
	if selfCheckErr != nil {
		log.Printf("policy self-check error: %v", selfCheckErr)
	} else {
		log.Printf("policy self-check: allow=%v reason=%q", selfCheckResult.Allow, selfCheckResult.Reason)
	}

	// ── Policy API mux ──────────────────────────────────────────────────────
	mux := http.NewServeMux()

	// OPA-compatible data API paths.
	mux.HandleFunc("/v1/data/sentinel/allow",
		srv.handleEval("data.sentinel.allow"))
	mux.HandleFunc("/v1/data/sentinel/authz/allow",
		srv.handleEval("data.sentinel.authz.allow"))
	mux.HandleFunc("/v1/data/sentinel/time_window/allow",
		srv.handleEval("data.sentinel.time_window.allow"))

	// Raw query endpoint (restricted to sentinel.* namespace).
	mux.HandleFunc("/v1/query", srv.handleRawQuery)

	// Infra endpoints.
	mux.HandleFunc("/healthz", handleHealthz)

	tracingMiddleware := observability.NewHTTPTracingMiddleware("sentinel-policy-enforcer", trace.SpanTrust)

	apiSrv := &http.Server{
		Addr:         *listen,
		Handler:      tracingMiddleware.Middleware(mux),
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
	}

	// ── Metrics mux (separate port) ─────────────────────────────────────────
	metricsMux := http.NewServeMux()
	metricsMux.HandleFunc("/metrics", handleMetrics)
	metricsMux.HandleFunc("/healthz", handleHealthz)

	metricsSrv := &http.Server{
		Addr:         *metrics,
		Handler:      metricsMux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("SENTINEL policy-enforcer API listening on %s (OPA-compatible)", *listen)
		if err := apiSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("policy API: %v", err)
		}
	}()

	go func() {
		log.Printf("SENTINEL policy-enforcer metrics listening on %s", *metrics)
		if err := metricsSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("policy metrics: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("SENTINEL policy-enforcer shutting down...")
	shutCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	_ = apiSrv.Shutdown(shutCtx)
	_ = metricsSrv.Shutdown(shutCtx)
	log.Println("SENTINEL policy-enforcer shutdown complete")
}

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"

	"github.com/golang-jwt/jwt/v5"
	"github.com/survetic/sentinel/internal/command/auth"
	"github.com/survetic/sentinel/internal/command/cases"
	"github.com/survetic/sentinel/internal/command/gis"
	"github.com/survetic/sentinel/internal/comms/circuitbreaker"
	"github.com/survetic/sentinel/internal/edge/sensor"
	"github.com/survetic/sentinel/internal/intelligence/identity"
	mx "github.com/survetic/sentinel/internal/maxar"
	"github.com/survetic/sentinel/internal/observability"
	"github.com/survetic/sentinel/pkg/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

func loadEnv() {
	searchPaths := []string{
		".env",
		"../../.env",
		"../.env",
	}

	for _, path := range searchPaths {
		absPath, err := filepath.Abs(path)
		if err != nil {
			continue
		}
		file, err := os.Open(absPath)
		if err != nil {
			continue
		}
		defer file.Close()

		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				key := strings.TrimSpace(parts[0])
				val := strings.TrimSpace(parts[1])
				if os.Getenv(key) == "" {
					os.Setenv(key, val)
				}
			}
		}
		log.Printf("[SENTINEL] Loaded configuration from %s", absPath)
		break
	}
}

type statusResponse struct {
	Service         string   `json:"service"`
	Version         string   `json:"version"`
	Planes          []string `json:"planes"`
	PythonEngineURL string   `json:"python_engine_url"`
	Database        string   `json:"database"`
	Status          string   `json:"status"`
	Timestamp       string   `json:"timestamp"`
}

const (
	jwtSecretEnv      = "JWT_SECRET_KEY"
	webhookSecretEnv  = "MAXAR_WEBHOOK_SECRET"
	defaultWebhookSig = "sentinel-maxar-dev-webhook-secret"
)

// ─── JWT Claims ───────────────────────────────────────────────────────────────

// sentinelClaims is the structured payload of the SENTINEL JWT.
// It is compatible with tokens issued by both the Python FastAPI service
// (python-jose HS256) and any service using golang-jwt/v5 HS256.
type sentinelClaims struct {
	Sub            string      `json:"sub"`
	Roles          []auth.Role `json:"roles"`
	ClearanceLevel string      `json:"clearance"`
	Zone           string      `json:"zone"`
	jwt.RegisteredClaims
}

// jwtSigningSecret returns the HMAC-SHA256 key for token verification.
// The service will refuse to start if the secret is the known-insecure default
// and SENTINEL_ENV is not "dev" — this is validated at startup in main().
func jwtSigningSecret() []byte {
	if s := os.Getenv(jwtSecretEnv); s != "" {
		return []byte(s)
	}
	// Return a recognisably-weak sentinel so startup validation can reject it.
	return []byte("sentinel-dev-jwt-secret-INSECURE-default")
}

// parseJWT verifies the token's HS256 signature, expiry, and kind using the
// golang-jwt/v5 library.  The previous implementation used hex.DecodeString
// as the base64 decoder which made it incompatible with every real JWT issuer.
func parseJWT(tokenStr string) (*sentinelClaims, error) {
	secret := jwtSigningSecret()
	claims := &sentinelClaims{}
	token, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, fmt.Errorf("invalid token: %w", err)
	}
	if !token.Valid {
		return nil, errors.New("token validation failed")
	}
	return claims, nil
}

// ─── ABAC Context Injector Middleware ─────────────────────────────────────────

type abacContextKey string

const claimsContextKey abacContextKey = "sentinel-abac-claims"

func abacFromContext(ctx context.Context) (*sentinelClaims, bool) {
	c, ok := ctx.Value(claimsContextKey).(*sentinelClaims)
	return c, ok
}

func jwtMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHdr := r.Header.Get("Authorization")
		if authHdr == "" {
			q := r.URL.Query()
			if t := q.Get("token"); t != "" {
				authHdr = "Bearer " + t
			}
		}
		if authHdr == "" {
			writeJSONError(w, http.StatusUnauthorized, "missing_authorization", "Authorization header or ?token= required")
			return
		}
		const prefix = "Bearer "
		if !strings.HasPrefix(authHdr, prefix) {
			writeJSONError(w, http.StatusUnauthorized, "invalid_scheme", "Authorization scheme must be Bearer")
			return
		}
		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHdr, prefix))
		claims, err := parseJWT(tokenStr)
		if err != nil {
			writeJSONError(w, http.StatusUnauthorized, "invalid_token", err.Error())
			return
		}
		ctx := context.WithValue(r.Context(), claimsContextKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requireRole wraps a handler and rejects requests whose JWT lacks ALL of the
// given roles. If roles is empty the handler only requires a valid token (any
// authenticated user).
func requireRole(roles ...auth.Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, ok := abacFromContext(r.Context())
			if !ok {
				writeJSONError(w, http.StatusUnauthorized, "missing_context", "ABAC context missing")
				return
			}
			if len(roles) == 0 {
				next.ServeHTTP(w, r)
				return
			}
			roleSet := make(map[auth.Role]struct{}, len(claims.Roles))
			for _, r := range claims.Roles {
				roleSet[r] = struct{}{}
			}
			for _, required := range roles {
				if _, ok := roleSet[required]; ok {
					next.ServeHTTP(w, r)
					return
				}
			}
			have := make([]string, 0, len(claims.Roles))
			for _, r := range claims.Roles {
				have = append(have, string(r))
			}
			want := make([]string, 0, len(roles))
			for _, r := range roles {
				want = append(want, string(r))
			}
			writeJSONError(w, http.StatusForbidden, "insufficient_role",
				fmt.Sprintf("requires one of %v; has %v", want, have))
		})
	}
}

func writeJSONError(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"error":     code,
		"detail":    detail,
		"status":    status,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

// chainMiddleware applies a sequence of middleware wrappers (outermost first).
func chainMiddleware(h http.Handler, wrappers ...func(http.Handler) http.Handler) http.Handler {
	for i := len(wrappers) - 1; i >= 0; i-- {
		h = wrappers[i](h)
	}
	return h
}

func militaryContextMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, ok := abacFromContext(r.Context())
			if ok {
				ctx := r.Context()
				milAttrs := trace.MilitaryAttrs(
					claims.Sub,
					"",
					claims.ClearanceLevel,
					trace.ClassificationSECRET,
					"analyst-gateway",
					claims.Sub,
					rolesToString(claims.Roles),
					"Defense HQ / SENTINEL SOF",
				)
				if claims.Zone != "" {
					milAttrs = append(milAttrs, trace.AttrZone.String(claims.Zone))
				}
				span := oteltrace.SpanFromContext(ctx)
				if span.SpanContext().IsValid() {
					span.SetAttributes(milAttrs...)
				}
				w.Header().Set("X-SENTINEL-Trace-ID", trace.OTelTraceID(ctx))
			}
			next.ServeHTTP(w, r)
		})
	}
}

func rolesToString(roles []auth.Role) string {
	parts := make([]string, len(roles))
	for i, r := range roles {
		parts[i] = string(r)
	}
	return strings.Join(parts, ",")
}

// jwtHandleFunc is a convenience wrapper that builds a HandlerFunc wrapped
// with JWT auth + role checks.
func jwtHandleFunc(reg *circuitbreaker.Registry, upstream string,
	roles []auth.Role, fn http.HandlerFunc) http.Handler {
	inner := guardedHandler(reg, upstream, fn)
	return chainMiddleware(inner, jwtMiddleware, requireRole(roles...))
}

// corsMiddleware enforces a per-origin allowlist loaded from ALLOWED_ORIGINS
// (comma-separated list).  Falls back to the API's own origin for production
// safety.  Set ALLOWED_ORIGINS=* only in local development.
func corsMiddleware(next http.Handler) http.Handler {
	rawOrigins := os.Getenv("ALLOWED_ORIGINS")
	var allowedSet map[string]struct{}
	wildcard := false

	if rawOrigins == "" || strings.TrimSpace(rawOrigins) == "*" {
		// Wildcard only if explicitly requested; emit a warning so it's visible.
		wildcard = true
		if rawOrigins == "" {
			log.Println("[CORS] ALLOWED_ORIGINS not set — defaulting to same-origin only (set ALLOWED_ORIGINS=* for local dev)")
			wildcard = false
		} else {
			log.Println("[CORS] WARNING: ALLOWED_ORIGINS=* — wildcard CORS enabled (dev only)")
		}
	} else {
		allowedSet = make(map[string]struct{})
		for _, o := range strings.Split(rawOrigins, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				allowedSet[trimmed] = struct{}{}
			}
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if wildcard {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		} else if origin != "" {
			if _, ok := allowedSet[origin]; ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
			}
			// If origin not in allowlist, do not set ACAO header — browser blocks it.
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With, X-Maxar-Signature")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func proxyToPython(targetURL string) http.HandlerFunc {
	u, err := url.Parse(targetURL)
	if err != nil {
		log.Fatalf("Invalid target URL: %v", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	return func(w http.ResponseWriter, r *http.Request) {
		r.Host = u.Host
		proxy.ServeHTTP(w, r)
	}
}

// ─── Maxar Webhook Signature Verification ────────────────────────────────────

func maxarWebhookSecret() string {
	if s := os.Getenv(webhookSecretEnv); s != "" {
		return s
	}
	return defaultWebhookSig
}

func verifyMaxarWebhook(r *http.Request, body []byte) bool {
	sigHdr := r.Header.Get("X-Maxar-Signature")
	if sigHdr == "" {
		sigHdr = r.URL.Query().Get("sig")
	}
	if sigHdr == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(maxarWebhookSecret()))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(sigHdr))
}

// ─── Query helpers ────────────────────────────────────────────────────────────

func queryInt(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil && v > 0 {
		return v
	}
	return def
}

func queryBBox(r *http.Request) *mx.BBox {
	q := r.URL.Query()
	bbox := q.Get("bbox")
	if bbox != "" {
		parts := strings.Split(bbox, ",")
		if len(parts) == 4 {
			var b mx.BBox
			if f, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil {
				b.MinLon = f
			}
			if f, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil {
				b.MinLat = f
			}
			if f, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil {
				b.MaxLon = f
			}
			if f, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64); err == nil {
				b.MaxLat = f
			}
			if b.Valid() {
				return &b
			}
		}
		return nil
	}
	var b mx.BBox
	set := 0
	if lon, err := strconv.ParseFloat(q.Get("minlon"), 64); err == nil {
		b.MinLon = lon
		set++
	}
	if lat, err := strconv.ParseFloat(q.Get("minlat"), 64); err == nil {
		b.MinLat = lat
		set++
	}
	if lon, err := strconv.ParseFloat(q.Get("maxlon"), 64); err == nil {
		b.MaxLon = lon
		set++
	}
	if lat, err := strconv.ParseFloat(q.Get("maxlat"), 64); err == nil {
		b.MaxLat = lat
		set++
	}
	if set == 4 && b.Valid() {
		return &b
	}
	return nil
}

func main() {
	loadEnv()

	defaultPort := os.Getenv("ANALYST_API_PORT")
	if defaultPort == "" {
		defaultPort = "8080"
	}
	defaultPyURL := os.Getenv("PYTHON_AI_URL")
	if defaultPyURL == "" {
		defaultPyURL = "http://127.0.0.1:8000"
	}

	listen := flag.String("listen", ":"+defaultPort, "analyst API listen addr")
	pyAddr := flag.String("python-ai", defaultPyURL, "Python Facial Recognition microservice URL")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	traceCleanup, traceErr := trace.InitTracer(ctx, trace.DefaultTracerConfig("sentinel-analyst-api"))
	if traceErr != nil {
		log.Printf("[TRACE] init warn (non-fatal): %v", traceErr)
	}
	defer traceCleanup()

	cm := cases.NewManager()
	idResolver := identity.NewResolver(identity.ModeHumanInLoop, "NG-ABJ-01", 0.70, nil, nil)
	_ = idResolver

	// NOTE: Watchlist entries are loaded from the authoritative Python AI service
	// at runtime via the /api/v1/watchlist endpoint.  Direct in-process seeding
	// via UpsertWatchlist is intentionally removed — it bypassed dual-control and
	// left no audit trail.  See internal/intelligence/identity/resolver.go for
	// the UpsertWatchlistRequest / AuthorizeWatchlistChange dual-auth path.

	// Validate JWT secret at startup — refuse to run with the insecure default
	// outside of local development.
	{
		secret := jwtSigningSecret()
		insecureMarker := "INSECURE-default"
		if strings.Contains(string(secret), insecureMarker) {
			env := os.Getenv("SENTINEL_ENV")
			if env != "dev" && env != "development" && env != "local" {
				log.Fatalf(
					"[FATAL] JWT_SECRET_KEY is unset or uses the insecure default. "+
						"Set a cryptographically-random secret (min 32 bytes) before starting. "+
						"To suppress this check in local dev only, set SENTINEL_ENV=dev. "+
						"Current SENTINEL_ENV=%q", env,
				)
			}
			log.Printf("[WARN] JWT_SECRET_KEY is using the insecure default — SENTINEL_ENV=%q (dev mode only)", env)
		}
		if len(secret) < 32 {
			log.Fatalf("[FATAL] JWT_SECRET_KEY must be at least 32 bytes; got %d bytes", len(secret))
		}
	}

	breakerReg := newBreakerRegistry()
	_ = proxyHTTPClient(breakerReg, upstreamPythonAI)

	gisSvc := gis.NewService()

	var maxarClient *mx.Client
	var maxarCfg mx.ResolvedConfig
	if mx.IsConfigured() {
		c, err := mx.NewClientFromEnv()
		if err != nil {
			log.Printf("[SENTINEL][MAXAR] configuration invalid: %v (routes disabled)", err)
		} else {
			maxarClient = c
			log.Printf("[SENTINEL][MAXAR] client configured from env; base_url=%s", c.BaseURL())
		}
	} else {
		log.Printf("[SENTINEL][MAXAR] credentials not set in env; routes respond 503 with config hint")
	}

	startBreakerProbes(ctx, breakerReg, *pyAddr, maxarClient)

	mux := http.NewServeMux()

	// 1. Health & Unified System Status (public, no auth)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		overallStatus := "HEALTHY"
		if !breakerReg.AllHealthy() {
			overallStatus = "DEGRADED"
		}
		json.NewEncoder(w).Encode(statusResponse{
			Service:         "sentinel-analyst-api",
			Version:         "1.1.0-sovereign",
			Planes:          []string{"command", "intelligence", "data", "edge", "comms", "trust", "mlops"},
			PythonEngineURL: *pyAddr,
			Database:        "PostgreSQL + pgvector (Sovereign Core)",
			Status:          overallStatus,
			Timestamp:       time.Now().UTC().Format(time.RFC3339),
		})
	})
	mux.Handle("/healthz/circuit-breakers", breakerReg.StatusHandler())

	// 2. Operators Authentication & RBAC Proxy (JWT-protected)
	authPythonWrapper := func(h http.Handler) http.Handler {
		return chainMiddleware(h, jwtMiddleware, requireRole(auth.RoleIntelligenceAnalyst, auth.RoleSystemAdmin, auth.RoleCommander))
	}
	mux.Handle("/api/v1/operators", authPythonWrapper(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr))))
	mux.Handle("/api/v1/operators/", authPythonWrapper(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr))))
	mux.Handle("/api/v1/rbac", authPythonWrapper(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr))))
	mux.Handle("/api/v1/rbac/", authPythonWrapper(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr))))

	// 3. Watchlist Vector Store Proxy
	mux.Handle("/api/v1/watchlist", authPythonWrapper(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr))))
	mux.Handle("/api/v1/watchlist/", authPythonWrapper(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr))))

	// 4. Cases Management
	caseRoles := []auth.Role{auth.RoleIntelligenceAnalyst, auth.RoleCommander, auth.RoleSystemAdmin}
	mux.Handle("/api/v1/cases", chainMiddleware(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				var c cases.Case
				if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
				if err := cm.Create(r.Context(), &c); err != nil {
					writeJSONError(w, http.StatusConflict, "create_case", err.Error())
					return
				}
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(c)
				return
			}
			list := cm.ListBySeverity(r.Context(), cases.SevInfo)
			json.NewEncoder(w).Encode(list)
		}),
		jwtMiddleware, requireRole(caseRoles...),
	))

	// 5. Biometric Candidates & Human-in-the-Loop Disposition
	bioRoles := []auth.Role{auth.RoleFacialRecognitionReviewer, auth.RoleIntelligenceAnalyst, auth.RoleCommander}
	mux.Handle("/api/v1/biometrics/candidates", chainMiddleware(
		guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr)),
		jwtMiddleware, requireRole(bioRoles...),
	))
	mux.Handle("/api/v1/biometrics/candidates/", chainMiddleware(
		guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr)),
		jwtMiddleware, requireRole(bioRoles...),
	))
	mux.Handle("/api/v1/biometrics/disposition", chainMiddleware(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
				return
			}
			bodyBytes, err := io.ReadAll(r.Body)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, "read_body", err.Error())
				return
			}
			// Forward to Python AI service — the authoritative disposition handler.
			pyReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, *pyAddr+"/api/v1/biometrics/disposition", bytes.NewReader(bodyBytes))
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "proxy_build", err.Error())
				return
			}
			// Forward the original Authorization header so the Python service can
			// verify the operator identity from the JWT.
			if ah := r.Header.Get("Authorization"); ah != "" {
				pyReq.Header.Set("Authorization", ah)
			}
			pyReq.Header.Set("Content-Type", "application/json")
			client := &http.Client{Timeout: 5 * time.Second}
			pyResp, err := client.Do(pyReq)
			if err != nil {
				// Python service is unreachable.  Return 503 — do NOT fabricate a
				// success response.  Biometric dispositions require the authoritative
				// chain-of-custody audit log which only the Python service maintains.
				writeJSONError(w, http.StatusServiceUnavailable, "ai_service_unavailable",
					"biometric disposition service is temporarily unreachable; retry in a moment")
				return
			}
			defer pyResp.Body.Close()
			w.WriteHeader(pyResp.StatusCode)
			io.Copy(w, pyResp.Body)
		}),
		jwtMiddleware, requireRole(bioRoles...),
	))

	// 6. Facial Recognition AI Gateway
	aiRoles := []auth.Role{auth.RoleFacialRecognitionReviewer, auth.RoleIntelligenceAnalyst, auth.RoleCommander}
	mux.Handle("/api/v1/recognize/base64", chainMiddleware(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr)), jwtMiddleware, requireRole(aiRoles...)))
	mux.Handle("/api/v1/recognize", chainMiddleware(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr)), jwtMiddleware, requireRole(aiRoles...)))
	mux.Handle("/api/v1/ai/recognize", chainMiddleware(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr)), jwtMiddleware, requireRole(aiRoles...)))

	// 7. Real-time Telemetry SSE Stream
	mux.Handle("/api/v1/stream", chainMiddleware(guardedProxy(breakerReg, upstreamPythonAI, proxyToPython(*pyAddr)),
		jwtMiddleware, requireRole(auth.RoleIntelligenceAnalyst, auth.RoleCommander, auth.RoleSecurityAuditor)))

	// ═══════════════════════════════════════════════════════════════════════════
	// 8. Maxar Vantor Hub Geospatial Intelligence Plane — JWT PROTECTED routes
	// ═══════════════════════════════════════════════════════════════════════════

	geoReadRoles := []auth.Role{auth.RoleIntelligenceAnalyst, auth.RoleCommander, auth.RoleSecurityAuditor, auth.RoleSensorOperator}
	geoWriteRoles := []auth.Role{auth.RoleCommander, auth.RoleSystemAdmin}
	geoTaskingRoles := []auth.Role{auth.RoleCommander, auth.RoleIntelligenceAnalyst} // tasking = high impact

	// ─── Maxar status (public read, no secrets exposed) ───────────────────────
	mux.HandleFunc("/api/v1/geo/maxar/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		configured := maxarClient != nil
		status := "STANDBY"
		if configured {
			status = "OPERATIONAL"
		}
		source := maxarCfg.Source.String()
		json.NewEncoder(w).Encode(map[string]interface{}{
			"service":     "maxar_vantor_hub",
			"status":      status,
			"configured":  configured,
			"base_url":    mx.DefaultBaseURL,
			"auth_source": source,
			"vault_path":  maxarCfg.VaultPath,
			"collections": []string{mx.CollectionArchiveImagery, mx.CollectionVividBasemap, mx.CollectionChangeMonitor},
			"provenance": map[string]interface{}{
				"constellation": string(sensor.ConstellationMAXAR),
				"grade":         "P1",
				"weight":        0.90,
			},
			"raster_functions": mx.SupportedRasterFunctions,
			"surfaces": []map[string]interface{}{
				{"id": mx.SurfaceImagery, "name": "Archive Imagery", "layer": mx.LayerArchiveImagery},
				{"id": mx.SurfaceBasemap, "name": "Vivid Basemap", "layer": mx.LayerVividBasemap},
				{"id": mx.Surface3D, "name": "3D Surface Mesh", "layer": "Terrain3D"},
			},
			"env_vars": []string{
				mx.EnvMaxarUsername, mx.EnvMaxarPassword,
				mx.EnvMaxarAPIKey, mx.EnvMaxarBaseURL, mx.EnvMaxarTokenURL,
			},
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	})

	// ─── Discovery (JWT) ──────────────────────────────────────────────────────
	mux.Handle("/api/v1/geo/maxar/discover", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured; set MAXAR_API_KEY or MAXAR_USERNAME+MAXAR_PASSWORD", http.StatusServiceUnavailable)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or POST only")
				return
			}
			req := &mx.DiscoveryRequest{Limit: 25}
			if r.Method == http.MethodPost {
				if err := json.NewDecoder(r.Body).Decode(req); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
			} else {
				q := r.URL.Query()
				req.BBox = queryBBox(r)
				if dt := q.Get("datetime"); dt != "" {
					req.DateTime = dt
				}
				if coll := q.Get("collections"); coll != "" {
					req.Collections = strings.Split(coll, ",")
				}
				req.Limit = queryInt(r, "limit", req.Limit)
			}
			result, err := maxarClient.Search(r.Context(), req)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_discovery", err.Error())
				return
			}
			json.NewEncoder(w).Encode(result)
		}))

	// ─── Raster Analytics (JWT) ───────────────────────────────────────────────
	for _, spec := range []struct {
		suffix   string
		function string
	}{
		{"/analytics/ndvi/", mx.FunctionNDVI},
		{"/analytics/ndwi/", mx.FunctionNDWI},
		{"/analytics/evi/", mx.FunctionEVI},
		{"/analytics/nbr/", mx.FunctionNBR},
	} {
		suffix := spec.suffix
		function := spec.function
		mux.Handle("/api/v1/geo/maxar"+suffix, jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
			func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if maxarClient == nil {
					http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
					return
				}
				catalogID := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar"+suffix)
				if catalogID == "" {
					writeJSONError(w, http.StatusBadRequest, "catalog_id_required",
						fmt.Sprintf("catalog_id required in path: /api/v1/geo/maxar/analytics/%s/{catalog_id}", strings.Trim(function, "/")))
					return
				}
				res, err := maxarClient.RasterInfer(r.Context(), catalogID, function, nil)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_analytics", err.Error())
					return
				}
				json.NewEncoder(w).Encode(res)
			}))
	}

	mux.Handle("/api/v1/geo/maxar/analytics/infer", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
				return
			}
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			var body mx.RasterAnalyticsRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
			res, err := maxarClient.RasterInfer(r.Context(), body.CatalogID, body.Function, body.Parameters)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_infer", err.Error())
				return
			}
			json.NewEncoder(w).Encode(res)
		}))

	mux.Handle("/api/v1/geo/maxar/change", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
				return
			}
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			var q mx.ChangeMonitoringQuery
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
			alerts, err := maxarClient.ChangeMonitoring(r.Context(), &q)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_change", err.Error())
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"query":        q,
				"alerts":       alerts,
				"count":        len(alerts),
				"generated_at": time.Now().UTC().Format(time.RFC3339),
			})
		}))

	// ─── API Key Lifecycle (JWT + WRITE roles) ────────────────────────────────
	mux.Handle("/api/v1/geo/maxar/keys", jwtHandleFunc(breakerReg, upstreamMaxar, geoWriteRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			switch r.Method {
			case http.MethodGet:
				keys, err := maxarClient.ListAPIKeys(r.Context())
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_list_keys", err.Error())
					return
				}
				json.NewEncoder(w).Encode(keys)
			case http.MethodPost:
				var req mx.CreateAPIKeyRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
				k, err := maxarClient.CreateAPIKey(r.Context(), &req)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_create_key", err.Error())
					return
				}
				w.WriteHeader(http.StatusAccepted)
				json.NewEncoder(w).Encode(k)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or POST only")
			}
		}))

	mux.Handle("/api/v1/geo/maxar/keys/", jwtHandleFunc(breakerReg, upstreamMaxar, geoWriteRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != http.MethodDelete {
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "DELETE only")
				return
			}
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			keyID := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/keys/")
			if keyID == "" {
				writeJSONError(w, http.StatusBadRequest, "key_id_required", "key id required in path")
				return
			}
			if err := maxarClient.RevokeAPIKey(r.Context(), keyID); err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_revoke_key", err.Error())
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))

	// ═══════════════════════════════════════════════════════════════════════════
	// NEW: Streaming routes (tile, WMTS, WMS, 3D, Leaflet template)
	// ═══════════════════════════════════════════════════════════════════════════

	// Tile proxy: /api/v1/geo/maxar/stream/tile/{surface}/{layer}/{z}/{x}/{y}
	mux.Handle("/api/v1/geo/maxar/stream/tile/", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			prefix := "/api/v1/geo/maxar/stream/tile/"
			rest := strings.TrimPrefix(r.URL.Path, prefix)
			parts := strings.Split(rest, "/")
			if len(parts) < 5 {
				writeJSONError(w, http.StatusBadRequest, "tile_path",
					"expected /stream/tile/{surface}/{layer}/{z}/{x}/{y}")
				return
			}
			surface := parts[0]
			layer := parts[1]
			z, _ := strconv.Atoi(parts[2])
			x, _ := strconv.Atoi(parts[3])
			y, _ := strconv.Atoi(parts[4])
			format := r.URL.Query().Get("format")
			data, ct, err := maxarClient.GetTile(r.Context(), surface, layer, z, x, y, format)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_tile", err.Error())
				return
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Write(data)
		}))

	// WMTS GetCapabilities XML
	mux.Handle("/api/v1/geo/maxar/stream/wmts/{surface}", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			surface := r.PathValue("surface")
			if surface == "" {
				parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/stream/wmts/"), "/")
				if len(parts) > 0 {
					surface = parts[0]
				}
			}
			xml, err := maxarClient.GetWMTSCapabilitiesXML(r.Context(), surface)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_wmts", err.Error())
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			w.Write([]byte(xml))
		}))

	// WMS GetMap proxy
	mux.Handle("/api/v1/geo/maxar/stream/wms", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			q := r.URL.Query()
			surface := q.Get("surface")
			layers := q.Get("layers")
			crs := q.Get("crs")
			wmsBBox := q.Get("bbox")
			width, _ := strconv.Atoi(q.Get("width"))
			height, _ := strconv.Atoi(q.Get("height"))
			style := q.Get("styles")
			var b mx.BBox
			if wmsBBox != "" {
				parts := strings.Split(wmsBBox, ",")
				if len(parts) == 4 {
					fmt.Sscanf(parts[0], "%f", &b.MinLon)
					fmt.Sscanf(parts[1], "%f", &b.MinLat)
					fmt.Sscanf(parts[2], "%f", &b.MaxLon)
					fmt.Sscanf(parts[3], "%f", &b.MaxLat)
				}
			} else {
				b = *queryBBox(r)
			}
			data, ct, err := maxarClient.GetWMSImage(r.Context(), surface, layers, crs, b, width, height, style)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_wms", err.Error())
				return
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "public, max-age=1800")
			w.Write(data)
		}))

	// 3D Tileset JSON
	mux.Handle("/api/v1/geo/maxar/stream/3d/tileset.json", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			ts, err := maxarClient.Get3DSTileset(r.Context())
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_3d_tileset", err.Error())
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(ts)
		}))

	// 3D terrain tile proxy
	mux.Handle("/api/v1/geo/maxar/stream/3d/tile/", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			relPath := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/stream/3d/tile/")
			data, ct, err := maxarClient.Get3DSTileBytes(r.Context(), relPath)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_3d_tile", err.Error())
				return
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.Write(data)
		}))

	// Leaflet tile URL template (returns JSON with url_template + auth info)
	mux.Handle("/api/v1/geo/maxar/stream/tile-template", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			q := r.URL.Query()
			surface := q.Get("surface")
			layer := q.Get("layer")
			format := q.Get("format")
			tmpl := maxarClient.TileURLForLeaflet(surface, layer, format)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"url_template":               tmpl,
				"surface":                    mx.SurfaceBasemap,
				"layer":                      layer,
				"format":                     format,
				"auth_mode":                  maxarClient.AuthModeLabel(),
				"requires_proxy_auth_header": maxarClient.AuthModeLabel() == "bearer",
			})
		}))

	// ═══════════════════════════════════════════════════════════════════════════
	// NEW: Ordering routes
	// ═══════════════════════════════════════════════════════════════════════════

	mux.Handle("/api/v1/geo/maxar/orders", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			if r.Method == http.MethodPost {
				var req mx.CreateOrderRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
				o, err := maxarClient.CreateOrder(r.Context(), &req)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_create_order", err.Error())
					return
				}
				w.WriteHeader(http.StatusAccepted)
				json.NewEncoder(w).Encode(o)
				return
			}
			q := r.URL.Query()
			status := q.Get("status")
			since := q.Get("since")
			until := q.Get("until")
			limit := queryInt(r, "limit", 50)
			offset := queryInt(r, "offset", 0)
			items, total, err := maxarClient.ListOrders(r.Context(), status, since, until, limit, offset)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_list_orders", err.Error())
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"items":  items,
				"total":  total,
				"limit":  limit,
				"offset": offset,
			})
		}))

	mux.Handle("/api/v1/geo/maxar/orders/", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			pathPart := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/orders/")
			parts := strings.SplitN(pathPart, "/", 2)
			orderID := parts[0]
			if orderID == "" {
				writeJSONError(w, http.StatusBadRequest, "order_id_required", "order id required")
				return
			}
			action := ""
			if len(parts) > 1 {
				action = parts[1]
			}
			switch r.Method {
			case http.MethodGet:
				o, err := maxarClient.GetOrder(r.Context(), orderID)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_get_order", err.Error())
					return
				}
				json.NewEncoder(w).Encode(o)
			case http.MethodDelete:
				o, err := maxarClient.CancelOrder(r.Context(), orderID)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_cancel_order", err.Error())
					return
				}
				json.NewEncoder(w).Encode(o)
			case http.MethodPost:
				if action == "deliver" {
					o, err := maxarClient.DeliverNow(r.Context(), orderID)
					if err != nil {
						writeJSONError(w, http.StatusBadGateway, "maxar_deliver", err.Error())
						return
					}
					json.NewEncoder(w).Encode(o)
					return
				}
				writeJSONError(w, http.StatusBadRequest, "unknown_action",
					"POST /orders/{id}/deliver supported for action")
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET, DELETE, or POST /deliver")
			}
		}))

	// Order pipeline helper: build default pipelines
	mux.Handle("/api/v1/geo/maxar/orders/pipelines/default", jwtHandleFunc(breakerReg, upstreamMaxar, geoWriteRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			q := r.URL.Query()
			bbox := queryBBox(r)
			download := q.Get("download") != "false"
			s3bucket := q.Get("s3_bucket")
			s3prefix := q.Get("s3_prefix")
			pipes := mx.BuildDefaultOrderPipelines(bbox, download, s3bucket, s3prefix)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"pipelines": pipes,
				"count":     len(pipes),
			})
		}))

	// ═══════════════════════════════════════════════════════════════════════════
	// NEW: Tasking routes
	// ═══════════════════════════════════════════════════════════════════════════

	mux.Handle("/api/v1/geo/maxar/tasks", jwtHandleFunc(breakerReg, upstreamMaxar, geoTaskingRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			if r.Method == http.MethodPost {
				var req mx.CreateTaskingRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
				t, err := maxarClient.CreateTask(r.Context(), &req)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_create_task", err.Error())
					return
				}
				w.WriteHeader(http.StatusAccepted)
				json.NewEncoder(w).Encode(t)
				return
			}
			q := r.URL.Query()
			status := q.Get("status")
			tier := q.Get("tier")
			since := q.Get("since")
			until := q.Get("until")
			limit := queryInt(r, "limit", 50)
			offset := queryInt(r, "offset", 0)
			items, total, err := maxarClient.ListTasks(r.Context(), status, tier, since, until, limit, offset)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_list_tasks", err.Error())
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"items":  items,
				"total":  total,
				"limit":  limit,
				"offset": offset,
			})
		}))

	mux.Handle("/api/v1/geo/maxar/tasks/", jwtHandleFunc(breakerReg, upstreamMaxar, geoTaskingRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			taskID := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/tasks/")
			if taskID == "" {
				writeJSONError(w, http.StatusBadRequest, "task_id_required", "task id required")
				return
			}
			switch r.Method {
			case http.MethodGet:
				t, err := maxarClient.GetTask(r.Context(), taskID)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_get_task", err.Error())
					return
				}
				json.NewEncoder(w).Encode(t)
			case http.MethodDelete:
				reason := r.URL.Query().Get("reason")
				body, _ := io.ReadAll(r.Body)
				if len(body) > 0 {
					var pl struct {
						Reason string `json:"reason"`
					}
					if json.Unmarshal(body, &pl) == nil && pl.Reason != "" {
						reason = pl.Reason
					}
				}
				t, err := maxarClient.CancelTask(r.Context(), taskID, reason)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_cancel_task", err.Error())
					return
				}
				json.NewEncoder(w).Encode(t)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or DELETE only")
			}
		}))

	// ═══════════════════════════════════════════════════════════════════════════
	// NEW: Monitoring routes (AOIs + Alerts + Webhook)
	// ═══════════════════════════════════════════════════════════════════════════

	mux.Handle("/api/v1/geo/maxar/monitoring/aois", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			if r.Method == http.MethodPost {
				var req mx.CreateMonitoringAOI
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
				a, err := maxarClient.CreateAOI(r.Context(), &req)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_create_aoi", err.Error())
					return
				}
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(a)
				return
			}
			q := r.URL.Query()
			status := q.Get("status")
			limit := queryInt(r, "limit", 50)
			offset := queryInt(r, "offset", 0)
			items, total, err := maxarClient.ListAOIs(r.Context(), status, limit, offset)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_list_aois", err.Error())
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"items":  items,
				"total":  total,
				"limit":  limit,
				"offset": offset,
			})
		}))

	mux.Handle("/api/v1/geo/maxar/monitoring/aois/", jwtHandleFunc(breakerReg, upstreamMaxar, geoWriteRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			pathPart := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/monitoring/aois/")
			aoiID := strings.SplitN(pathPart, "/", 2)[0]
			if aoiID == "" {
				writeJSONError(w, http.StatusBadRequest, "aoi_id_required", "aoi id required")
				return
			}
			switch r.Method {
			case http.MethodGet:
				a, err := maxarClient.GetAOI(r.Context(), aoiID)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_get_aoi", err.Error())
					return
				}
				json.NewEncoder(w).Encode(a)
			case http.MethodPatch:
				var pl struct {
					Status string `json:"status"`
				}
				if err := json.NewDecoder(r.Body).Decode(&pl); err != nil {
					writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
					return
				}
				a, err := maxarClient.UpdateAOIStatus(r.Context(), aoiID, pl.Status)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_update_aoi", err.Error())
					return
				}
				json.NewEncoder(w).Encode(a)
			case http.MethodDelete:
				if err := maxarClient.DeleteAOI(r.Context(), aoiID); err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_delete_aoi", err.Error())
					return
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET, PATCH, or DELETE only")
			}
		}))

	mux.Handle("/api/v1/geo/maxar/monitoring/alerts", jwtHandleFunc(breakerReg, upstreamMaxar, geoReadRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			q := r.URL.Query()
			aoiID := q.Get("aoi_id")
			severity := q.Get("severity")
			since := q.Get("since")
			ackOnly := q.Get("acknowledged") == "true"
			unackOnly := q.Get("unacknowledged") == "true"
			limit := queryInt(r, "limit", 50)
			offset := queryInt(r, "offset", 0)
			items, total, err := maxarClient.ListAlerts(r.Context(), aoiID, severity, since, ackOnly, unackOnly, limit, offset)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "maxar_list_alerts", err.Error())
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"items":  items,
				"total":  total,
				"limit":  limit,
				"offset": offset,
			})
		}))

	mux.Handle("/api/v1/geo/maxar/monitoring/alerts/", jwtHandleFunc(breakerReg, upstreamMaxar, geoWriteRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if maxarClient == nil {
				http.Error(w, "maxar not configured", http.StatusServiceUnavailable)
				return
			}
			pathPart := strings.TrimPrefix(r.URL.Path, "/api/v1/geo/maxar/monitoring/alerts/")
			alertID := strings.SplitN(pathPart, "/", 2)[0]
			if alertID == "" {
				writeJSONError(w, http.StatusBadRequest, "alert_id_required", "alert id required")
				return
			}
			suffix := strings.TrimPrefix(pathPart, alertID+"/")
			if r.Method == http.MethodPost && suffix == "acknowledge" {
				a, err := maxarClient.AcknowledgeAlert(r.Context(), alertID)
				if err != nil {
					writeJSONError(w, http.StatusBadGateway, "maxar_ack_alert", err.Error())
					return
				}
				json.NewEncoder(w).Encode(a)
				return
			}
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST /alerts/{id}/acknowledge only")
		}))

	// Maxar monitoring webhook (public — Maxar hits this; signed with webhook secret)
	mux.HandleFunc(mx.APIPathMonitoringWebhook, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "read_body", err.Error())
			return
		}
		if !verifyMaxarWebhook(r, body) {
			log.Printf("[SENTINEL][MAXAR][WEBHOOK] invalid signature from %s", r.RemoteAddr)
			writeJSONError(w, http.StatusUnauthorized, "invalid_signature", "X-Maxar-Signature verification failed")
			return
		}
		var payload mx.MonitoringWebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
		log.Printf("[SENTINEL][MAXAR][WEBHOOK] received event=%s aoi=%v alert=%v order=%v task=%v",
			payload.Event,
			payload.AOI != nil, payload.Alert != nil,
			payload.Order != nil, payload.Tasking != nil)
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"received":  true,
			"event":     payload.Event,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	})

	// ─── Ingest (JWT + WRITE roles) ───────────────────────────────────────────
	mux.Handle("/api/v1/geo/maxar/ingest", jwtHandleFunc(breakerReg, upstreamMaxar, geoWriteRoles,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
				return
			}
			var body struct {
				CatalogID string  `json:"catalog_id"`
				Lat       float64 `json:"lat"`
				Lon       float64 `json:"lon"`
				SensorID  string  `json:"sensor_id"`
				DeviceID  string  `json:"device_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
			if body.CatalogID == "" {
				writeJSONError(w, http.StatusBadRequest, "catalog_id_required", "catalog_id required")
				return
			}
			sid := body.SensorID
			if sid == "" {
				sid = "maxar-vantor-hub-01"
			}
			did := body.DeviceID
			if did == "" {
				did = "maxar-ground-downlink"
			}
			meta := sensor.SatellitePassMetadata{
				SatelliteID:       "MAXAR-" + body.CatalogID,
				Constellation:     sensor.ConstellationMAXAR,
				OrbitType:         "LEO",
				SensorModality:    "Commercial High-Res EO",
				GroundResolutionM: 0.30,
				SwathWidthKM:      15.0,
				OrbitalPassTime:   time.Now().UTC(),
			}
			adapter := sensor.NewSatelliteAdapter(sid, did, meta)
			payload := []byte("MAXAR_CATALOG_" + body.CatalogID)
			env, err := adapter.RecordOrbitalPass(r.Context(), payload, body.Lat, body.Lon)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "ingest_fail", err.Error())
				return
			}
			if body.Lat != 0 && body.Lon != 0 {
				gisSvc.RegisterSensorFOV(r.Context(), &gis.SensorFOV{
					SensorID:  sid,
					CenterLat: body.Lat,
					CenterLon: body.Lon,
					RadiusKm:  meta.SwathWidthKM / 2,
					FOVDeg:    360,
				})
			}
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"ingested":       true,
				"envelope":       env,
				"passes_count":   adapter.PassesCount(),
				"last_hash_sha2": fmt.Sprintf("%x", adapter.LastPassHash()),
				"timestamp":      time.Now().UTC().Format(time.RFC3339),
			})
		}))

	handler := corsMiddleware(mux)

	tracingMiddleware := observability.NewHTTPTracingMiddleware("sentinel-analyst-api", trace.SpanIntel)
	milCtxMiddleware := militaryContextMiddleware()
	handler = chainMiddleware(handler, tracingMiddleware.Middleware, milCtxMiddleware)

	srv := &http.Server{
		Addr:         *listen,
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	go func() {
		log.Printf("SENTINEL Unified Analyst API (Go Gateway) running on %s (bridging Python AI on %s)", *listen, *pyAddr)
		log.Printf("[SENTINEL][MAXAR] routes: streaming tile/WMTS/WMS/3D + ordering + tasking + monitoring AOI/alerts (JWT RBAC)")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	_ = srv.Shutdown(shutdownCtx)
	log.Println("SENTINEL analyst-api shutdown complete")
}

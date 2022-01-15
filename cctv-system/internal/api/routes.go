package api

import (
	"net/http"

	"github.com/survetic/sentinel/cctv-system/internal/auth"
	ws "github.com/survetic/sentinel/cctv-system/internal/websocket"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// NewRouter builds and returns the application ServeMux.
// Uses Go 1.22 enhanced ServeMux with method+path patterns.
func NewRouter(
	h *Handlers,
	hub *ws.Hub,
	jwtSvc *auth.JWTService,
	metrics *utils.Metrics,
	corsOrigins []string,
) http.Handler {
	mux := http.NewServeMux()

	// ── Public ────────────────────────────────────────────────────────────────
	mux.HandleFunc("GET /health", h.HealthCheck)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.RefreshToken)

	// ── Metrics ───────────────────────────────────────────────────────────────
	// Correct middleware order: JWT validation first, then permission check.
	// Previously requirePermission ran before jwtMiddleware, so Claims were
	// always nil and the endpoint always returned 403.
	mux.Handle("GET /metrics",
		jwtMiddleware(jwtSvc,
			requirePermission(auth.PermMetrics,
				metrics.Handler(),
			),
		),
	)

	// ── WebSocket ─────────────────────────────────────────────────────────────
	mux.HandleFunc("GET /ws", hub.ServeWS)

	// ── Camera management ─────────────────────────────────────────────────────
	// Helper to compose: JWT → permission → handler (always in this order).
	authedPerm := func(perm auth.Permission, handler http.Handler) http.Handler {
		return jwtMiddleware(jwtSvc, requirePermission(perm, handler))
	}

	mux.Handle("GET /api/v1/cameras",
		authedPerm(auth.PermCameraList, http.HandlerFunc(h.ListCameras)))

	mux.Handle("POST /api/v1/cameras",
		authedPerm(auth.PermCameraCreate, http.HandlerFunc(h.AddCamera)))

	mux.Handle("DELETE /api/v1/cameras/{id}",
		authedPerm(auth.PermCameraDelete, http.HandlerFunc(h.DeleteCamera)))

	mux.Handle("POST /api/v1/cameras/{id}/enable",
		authedPerm(auth.PermCameraEnable, http.HandlerFunc(h.EnableCamera)))

	mux.Handle("POST /api/v1/cameras/{id}/disable",
		authedPerm(auth.PermCameraEnable, http.HandlerFunc(h.DisableCamera)))

	// ── Stream status ─────────────────────────────────────────────────────────
	mux.Handle("GET /api/v1/streams/status",
		authedPerm(auth.PermStreamView, http.HandlerFunc(h.GetStreamStatus)))

	// ── Events ────────────────────────────────────────────────────────────────
	mux.Handle("GET /api/v1/cameras/{id}/events",
		authedPerm(auth.PermEventList, http.HandlerFunc(h.ListEvents)))

	// ── Global middleware stack ───────────────────────────────────────────────
	// Applied outermost-last so execution order is: CORS → logging → metrics → mux.
	var handler http.Handler = mux
	handler = metricsMiddleware(metrics, handler)
	handler = loggingMiddleware(utils.Named("api.router"), handler)
	handler = corsMiddleware(corsOrigins, handler)
	return handler
}

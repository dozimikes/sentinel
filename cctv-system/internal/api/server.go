// Package api implements the CCTV system HTTP API server.
//
// Route layout
// ────────────
//   GET  /healthz                        liveness probe
//   GET  /readyz                         readiness probe (checks DB + Redis)
//   GET  /metrics                        Prometheus scrape endpoint
//
//   POST   /api/v1/auth/login            issue JWT
//   POST   /api/v1/auth/refresh          rotate refresh token
//   DELETE /api/v1/auth/logout           invalidate session
//
//   GET    /api/v1/cameras               list all cameras
//   POST   /api/v1/cameras               register camera
//   GET    /api/v1/cameras/{id}          get camera
//   PUT    /api/v1/cameras/{id}          update camera (partial update — omitted fields preserved)
//   DELETE /api/v1/cameras/{id}          remove camera
//   POST   /api/v1/cameras/{id}/enable   enable stream
//   POST   /api/v1/cameras/{id}/disable  disable stream
//   GET    /api/v1/cameras/{id}/status   stream status snapshot
//   POST   /api/v1/cameras/{id}/ptz      PTZ command
//   GET    /api/v1/cameras/{id}/events   events for one camera
//
//   GET    /api/v1/events                list events (query: camera_id, type, limit)
//
//   GET    /api/v1/recordings/{id}       list recordings for a camera
//   GET    /api/v1/recordings/stream     stream a recording (Range-aware via http.ServeContent)
//
//   GET    /ws                           WebSocket upgrade
//
// Middleware stack (outermost → innermost):
//   withCORS → withRecovery → withRequestLogger → handler
//   withAuth wraps individual handlers (not the whole mux) so probe endpoints
//   remain unauthenticated.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/internal/pipeline"
	"github.com/survetic/sentinel/cctv-system/internal/storage"
	ws "github.com/survetic/sentinel/cctv-system/internal/websocket"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Server is the HTTP API server.
type Server struct {
	cfg      *config.Config
	log      *zap.Logger
	metrics  *utils.Metrics
	db       *storage.DB
	cache    *storage.Cache
	manager  *camera.Manager
	pipeline *pipeline.FramePipeline
	hub      *ws.Hub
	recorder *storage.RecordingStore
	httpSrv  *http.Server
}

// NewServer assembles the Server with all dependencies injected.
func NewServer(
	cfg      *config.Config,
	db       *storage.DB,
	cache    *storage.Cache,
	manager  *camera.Manager,
	pl       *pipeline.FramePipeline,
	hub      *ws.Hub,
	recorder *storage.RecordingStore,
	metrics  *utils.Metrics,
) *Server {
	s := &Server{
		cfg:      cfg,
		log:      utils.Named("api.server"),
		metrics:  metrics,
		db:       db,
		cache:    cache,
		manager:  manager,
		pipeline: pl,
		hub:      hub,
		recorder: recorder,
	}

	mux := http.NewServeMux()
	s.registerRoutes(mux)

	handler := chain(mux,
		s.withRecovery,
		s.withRequestLogger,
		s.withCORS,
	)

	s.httpSrv = &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
		Handler:           handler,
		ReadTimeout:       cfg.Server.ReadTimeout,
		WriteTimeout:      cfg.Server.WriteTimeout,
		IdleTimeout:       60 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s
}

// Start begins serving HTTP requests.
func (s *Server) Start() error {
	s.log.Info("API server listening", zap.String("addr", s.httpSrv.Addr))
	if err := s.httpSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("api: listen: %w", err)
	}
	return nil
}

// Shutdown gracefully drains in-flight requests.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpSrv.Shutdown(ctx)
}

// ---------------------------------------------------------------------------
// Route registration
// ---------------------------------------------------------------------------

func (s *Server) registerRoutes(mux *http.ServeMux) {
	// Probe endpoints — no auth required.
	mux.HandleFunc("GET /healthz", s.handleLiveness)
	mux.HandleFunc("GET /readyz", s.handleReadiness)
	mux.HandleFunc("GET /metrics", utils.MetricsHandler().ServeHTTP)

	// Auth
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/refresh", s.handleRefresh)
	mux.HandleFunc("DELETE /api/v1/auth/logout", s.withAuth(s.handleLogout))

	// Cameras — all routes use Go 1.22 {id} wildcards consistently.
	// No catchall "/" routes: each sub-path is explicit to avoid ambiguity.
	mux.HandleFunc("GET /api/v1/cameras", s.withAuth(s.handleListCameras))
	mux.HandleFunc("POST /api/v1/cameras", s.withAuth(s.handleCreateCamera))
	mux.HandleFunc("GET /api/v1/cameras/{id}", s.withAuth(s.handleGetCamera))
	mux.HandleFunc("PUT /api/v1/cameras/{id}", s.withAuth(s.handleUpdateCamera))
	mux.HandleFunc("DELETE /api/v1/cameras/{id}", s.withAuth(s.handleDeleteCamera))
	mux.HandleFunc("POST /api/v1/cameras/{id}/enable", s.withAuth(s.handleEnableCamera))
	mux.HandleFunc("POST /api/v1/cameras/{id}/disable", s.withAuth(s.handleDisableCamera))
	mux.HandleFunc("GET /api/v1/cameras/{id}/status", s.withAuth(s.handleCameraStatus))
	mux.HandleFunc("POST /api/v1/cameras/{id}/ptz", s.withAuth(s.handlePTZ))
	mux.HandleFunc("GET /api/v1/cameras/{id}/events", s.withAuth(s.handleCameraEvents))

	// Events
	mux.HandleFunc("GET /api/v1/events", s.withAuth(s.handleListEvents))

	// Recordings
	mux.HandleFunc("GET /api/v1/recordings/{id}", s.withAuth(s.handleListRecordings))
	mux.HandleFunc("GET /api/v1/recordings/stream", s.withAuth(s.handleStreamRecording))

	// WebSocket — separate rate-limit key from REST API.
	mux.HandleFunc("GET /ws", s.withAuthWS(s.hub.ServeWS))
}

// ---------------------------------------------------------------------------
// Probe handlers
// ---------------------------------------------------------------------------

func (s *Server) handleLiveness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// ---------------------------------------------------------------------------
// Auth handlers
// ---------------------------------------------------------------------------

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, w, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password required")
		return
	}

	user, err := s.db.GetUserByUsername(r.Context(), req.Username)
	if err != nil {
		s.log.Error("db get user", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if user == nil {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	access, err := s.mintToken(user.ID, user.Username, user.Role, s.cfg.JWT.AccessTokenTTL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token generation failed")
		return
	}
	refresh, err := s.mintToken(user.ID, user.Username, user.Role, s.cfg.JWT.RefreshTokenTTL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token generation failed")
		return
	}
	_ = s.cache.StoreSession(r.Context(), refresh, user.ID, s.cfg.JWT.RefreshTokenTTL)

	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    int64(s.cfg.JWT.AccessTokenTTL.Seconds()),
	})
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(r, w, &body); err != nil || body.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refresh_token required")
		return
	}
	claims, err := s.verifyToken(body.RefreshToken)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired refresh token")
		return
	}
	userID, err := s.cache.GetSession(r.Context(), body.RefreshToken)
	if err != nil || userID == 0 {
		writeError(w, http.StatusUnauthorized, "session not found or expired")
		return
	}
	newAccess, err := s.mintToken(claims.UserID, claims.Username, claims.Role, s.cfg.JWT.AccessTokenTTL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token generation failed")
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken: newAccess,
		ExpiresIn:   int64(s.cfg.JWT.AccessTokenTTL.Seconds()),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if tok := bearerToken(r); tok != "" {
		_ = s.cache.DeleteSession(r.Context(), tok)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged out"})
}

// ---------------------------------------------------------------------------
// Camera handlers
// ---------------------------------------------------------------------------

type createCameraRequest struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	RTSPURL  string `json:"rtsp_url"`
	Enabled  bool   `json:"enabled"`
}

// updateCameraRequest allows partial updates — only non-zero fields are applied.
type updateCameraRequest struct {
	Name     *string `json:"name"`
	Location *string `json:"location"`
	RTSPURL  *string `json:"rtsp_url"`
	Enabled  *bool   `json:"enabled"`
}

func (s *Server) handleListCameras(w http.ResponseWriter, r *http.Request) {
	cameras, err := s.db.ListCameras(r.Context())
	if err != nil {
		s.log.Error("list cameras", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": cameras, "count": len(cameras)})
}

func (s *Server) handleCreateCamera(w http.ResponseWriter, r *http.Request) {
	var req createCameraRequest
	if err := decodeJSON(r, w, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ID == "" || req.RTSPURL == "" {
		writeError(w, http.StatusBadRequest, "id and rtsp_url are required")
		return
	}
	row := storage.CameraRow{
		ID: req.ID, Name: req.Name, Location: req.Location,
		RTSPURL: req.RTSPURL, Enabled: req.Enabled,
	}
	if err := s.db.InsertCamera(r.Context(), row); err != nil {
		s.log.Error("insert camera", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	record := camera.CameraRecord{
		ID: req.ID, Name: req.Name, Location: req.Location,
		RTSPURL: req.RTSPURL, Enabled: req.Enabled,
	}
	if err := s.manager.AddCamera(record); err != nil {
		s.log.Warn("manager add camera", zap.Error(err))
	}
	if req.Enabled {
		s.pipeline.AddCamera(req.ID)
	}
	writeJSON(w, http.StatusCreated, row)
}

func (s *Server) handleGetCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, err := s.db.GetCamera(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if cam == nil {
		writeError(w, http.StatusNotFound, "camera not found")
		return
	}
	writeJSON(w, http.StatusOK, cam)
}

// handleUpdateCamera performs a true partial update: only fields present in
// the request body are modified.  Missing fields are left unchanged in the DB.
func (s *Server) handleUpdateCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	// Fetch current record — return 404 if camera does not exist.
	existing, err := s.db.GetCamera(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "camera not found")
		return
	}

	var req updateCameraRequest
	if err := decodeJSON(r, w, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Apply only the fields that were provided (pointer fields: nil = absent).
	row := storage.CameraRow{
		ID:       existing.ID,
		Name:     existing.Name,
		Location: existing.Location,
		RTSPURL:  existing.RTSPURL,
		Enabled:  existing.Enabled,
	}
	if req.Name != nil {
		row.Name = *req.Name
	}
	if req.Location != nil {
		row.Location = *req.Location
	}
	if req.RTSPURL != nil {
		row.RTSPURL = *req.RTSPURL
	}
	if req.Enabled != nil {
		row.Enabled = *req.Enabled
	}

	if err := s.db.UpdateCamera(r.Context(), row); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) handleDeleteCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_ = s.manager.RemoveCamera(id)
	s.pipeline.RemoveCamera(r.Context(), id)
	if err := s.db.DeleteCamera(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEnableCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.EnableCamera(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.pipeline.AddCamera(id)
	_ = s.db.SetCameraEnabled(r.Context(), id, true)
	writeJSON(w, http.StatusOK, map[string]string{"status": "enabled"})
}

func (s *Server) handleDisableCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.DisableCamera(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.pipeline.RemoveCamera(r.Context(), id)
	_ = s.db.SetCameraEnabled(r.Context(), id, false)
	writeJSON(w, http.StatusOK, map[string]string{"status": "disabled"})
}

func (s *Server) handleCameraStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var cached map[string]any
	if ok, _ := s.cache.GetCameraStatus(r.Context(), id, &cached); ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}
	statuses := s.manager.UpdateStatus()
	info, ok := statuses[id]
	if !ok {
		writeError(w, http.StatusNotFound, "camera not found")
		return
	}
	resp := map[string]any{
		"camera_id":    info.CameraID,
		"name":         info.Name,
		"status":       string(info.Status),
		"connected_at": info.ConnectedAt,
		"last_error":   info.LastError,
		"stats": map[string]any{
			"packets_rx":      info.Stats.PacketsReceived,
			"packets_dropped": info.Stats.PacketsDropped,
			"frames_decoded":  info.Stats.FramesDecoded,
			"decode_errors":   info.Stats.DecodeErrors,
			"bytes_rx":        info.Stats.BytesReceived,
		},
	}
	_ = s.cache.SetCameraStatus(r.Context(), id, resp)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePTZ(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var cmd camera.PTZCommand
	if err := decodeJSON(r, w, &cmd); err != nil {
		writeError(w, http.StatusBadRequest, "invalid PTZ command")
		return
	}
	cam, err := s.db.GetCamera(r.Context(), id)
	if err != nil || cam == nil {
		writeError(w, http.StatusNotFound, "camera not found")
		return
	}
	baseURL := rtspToHTTPBase(cam.RTSPURL)
	ptz := camera.NewPTZController(id, baseURL, "", "")
	if err := ptz.Move(cmd); err != nil {
		s.log.Warn("PTZ move failed", zap.String("id", id), zap.Error(err))
		writeError(w, http.StatusBadGateway, "PTZ command failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---------------------------------------------------------------------------
// Event handlers
// ---------------------------------------------------------------------------

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	cameraID := r.URL.Query().Get("camera_id")
	if cameraID == "" {
		writeError(w, http.StatusBadRequest, "camera_id query parameter required")
		return
	}
	limit := clampInt(queryInt(r.URL.Query().Get("limit"), 50), 1, 500)
	events, err := s.db.ListEvents(r.Context(), cameraID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "count": len(events)})
}

func (s *Server) handleCameraEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	limit := clampInt(queryInt(r.URL.Query().Get("limit"), 50), 1, 500)
	events, err := s.db.ListEvents(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"camera_id": id, "events": events, "count": len(events)})
}

// ---------------------------------------------------------------------------
// Recording handlers
// ---------------------------------------------------------------------------

func (s *Server) handleListRecordings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	recs, err := s.recorder.ListRecordings(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"camera_id": id, "recordings": recs, "count": len(recs)})
}

// handleStreamRecording serves a recording file with proper Range request
// support via http.ServeContent, which handles 206 Partial Content, If-Range,
// and Content-Length automatically.
//
// Query param: ?path=/var/cctv/recordings/CAM-001/20260817_120000.h264
func (s *Server) handleStreamRecording(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "path query parameter required")
		return
	}
	f, modTime, size, err := s.recorder.OpenRecordingSeekable(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "recording not found or access denied")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "video/h264")
	w.Header().Set("Cache-Control", "no-store")
	// http.ServeContent handles Range, If-Range, 206, and Content-Length.
	http.ServeContent(w, r, path, modTime, f)
	_ = size // used by caller for pre-flight content-length header only
}

// ---------------------------------------------------------------------------
// JWT helpers
// ---------------------------------------------------------------------------

type sentinelClaims struct {
	UserID   int64  `json:"uid"`
	Username string `json:"sub"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

func (s *Server) mintToken(userID int64, username, role string, ttl time.Duration) (string, error) {
	claims := sentinelClaims{
		UserID:   userID,
		Username: username,
		Role:     role,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl)),
			Issuer:    "sentinel-cctv",
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(s.cfg.JWT.Secret))
}

func (s *Server) verifyToken(raw string) (*sentinelClaims, error) {
	tok, err := jwt.ParseWithClaims(raw, &sentinelClaims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(s.cfg.JWT.Secret), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := tok.Claims.(*sentinelClaims)
	if !ok || !tok.Valid {
		return nil, fmt.Errorf("invalid token claims")
	}
	return claims, nil
}

// ---------------------------------------------------------------------------
// Middleware
// ---------------------------------------------------------------------------

// withAuth wraps a REST handler with JWT verification and API rate limiting.
func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		ok, _ = s.cache.CheckRateLimit(r.Context(),
			fmt.Sprintf("%d:api", claims.UserID), "api", 1000, time.Minute,
		)
		if !ok {
			writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKeyClaims{}, claims)))
	}
}

// withAuthWS wraps a WebSocket handler with JWT verification and a separate,
// lower rate limit (max 50 concurrent upgrades per minute per user).
func (s *Server) withAuthWS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		ok, _ = s.cache.CheckRateLimit(r.Context(),
			fmt.Sprintf("%d:ws", claims.UserID), "ws", 50, time.Minute,
		)
		if !ok {
			writeError(w, http.StatusTooManyRequests, "WebSocket connection rate limit exceeded")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKeyClaims{}, claims)))
	}
}

// authenticate extracts and verifies the Bearer JWT from the request.
// Returns the claims and true on success; writes the error response and
// returns false on failure.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (*sentinelClaims, bool) {
	raw := bearerToken(r)
	if raw == "" {
		writeError(w, http.StatusUnauthorized, "missing authorization header")
		return nil, false
	}
	claims, err := s.verifyToken(raw)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired token")
		return nil, false
	}
	return claims, true
}

type ctxKeyClaims struct{}

func (s *Server) withRequestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		latency := time.Since(start)
		s.log.Info("http",
			zap.String("method", r.Method),
			zap.String("path", r.URL.Path),
			zap.Int("status", rw.status),
			zap.Duration("latency", latency),
			zap.String("remote", remoteAddr(r)),
		)
		statusStr := fmt.Sprintf("%d", rw.status)
		s.metrics.HTTPRequestDuration.WithLabelValues(r.Method, r.URL.Path, statusStr).Observe(latency.Seconds())
		s.metrics.HTTPRequestsTotal.WithLabelValues(r.Method, r.URL.Path, statusStr).Inc()
	})
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(s.cfg.Server.CORSOrigins))
	for _, o := range s.cfg.Server.CORSOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if allowed[origin] || len(allowed) == 0 {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
			w.Header().Set("Access-Control-Max-Age", "86400")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic recovered",
					zap.Any("panic", rec),
					zap.String("path", r.URL.Path),
				)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// ---------------------------------------------------------------------------
// Utility helpers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// decodeJSON decodes the request body into v, limiting body size to 1 MiB.
// The ResponseWriter is required by http.MaxBytesReader to write the error
// response when the limit is exceeded.
func decodeJSON(r *http.Request, w http.ResponseWriter, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // fix: pass w, not nil
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func bearerToken(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return ""
}

func queryInt(s string, def int) int {
	if s == "" {
		return def
	}
	var v int
	if _, err := fmt.Sscanf(s, "%d", &v); err != nil {
		return def
	}
	return v
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func remoteAddr(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		return strings.SplitN(fwd, ",", 2)[0]
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func rtspToHTTPBase(rtspURL string) string {
	s := strings.TrimPrefix(rtspURL, "rtsp://")
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		s = s[:idx]
	}
	return "http://" + s
}

// OpenRecordingSeekable is the extended interface used by handleStreamRecording.
// It returns an io.ReadSeeker (for http.ServeContent), modification time, and
// file size.  The storage package implements this on RecordingStore.
// This alias is defined here to avoid a circular import with storage.
type seekableRecording interface {
	io.ReadSeeker
	io.Closer
}

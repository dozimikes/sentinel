package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/survetic/sentinel/cctv-system/internal/auth"
	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/storage"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

const maxRequestBodyBytes = 1 << 20 // 1 MiB

// dummyHash is a pre-computed bcrypt hash used to equalise response time when
// a user is not found, preventing user-enumeration via timing side-channel.
// Cost 12 matches the hash stored in the database.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("sentinel-dummy-password-for-timing"), 12)

// Handlers holds all HTTP handler dependencies.
type Handlers struct {
	mgr     *camera.Manager
	db      *storage.DB
	cache   *storage.Cache
	jwtSvc  *auth.JWTService
	metrics *utils.Metrics
	log     *zap.Logger
}

// NewHandlers constructs a Handlers instance.
func NewHandlers(
	mgr *camera.Manager,
	db *storage.DB,
	cache *storage.Cache,
	jwtSvc *auth.JWTService,
	metrics *utils.Metrics,
) *Handlers {
	return &Handlers{
		mgr:     mgr,
		db:      db,
		cache:   cache,
		jwtSvc:  jwtSvc,
		metrics: metrics,
		log:     utils.Named("api.handlers"),
	}
}

// ---------------------------------------------------------------------------
// Auth handlers
// ---------------------------------------------------------------------------

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Login authenticates a user and returns a JWT token pair.
//
// Timing-safe: when the user is not found we still run bcrypt against a dummy
// hash so the response time is indistinguishable from a wrong-password case,
// preventing user-enumeration.
func (h *Handlers) Login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errResp("invalid request body"))
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, errResp("username and password required"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	user, err := h.db.GetUserByUsername(ctx, req.Username)
	if err != nil {
		h.log.Error("login db error", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("internal error"))
		return
	}

	// Always run bcrypt — use dummy hash if user not found to equalise timing.
	hashToCheck := dummyHash
	if user != nil {
		hashToCheck = []byte(user.PasswordHash)
	}
	bcryptErr := bcrypt.CompareHashAndPassword(hashToCheck, []byte(req.Password))

	if user == nil || bcryptErr != nil {
		writeJSON(w, http.StatusUnauthorized, errResp("invalid credentials"))
		return
	}

	pair, err := h.jwtSvc.IssueTokenPair(user.ID, user.Username, user.Role)
	if err != nil {
		h.log.Error("token issue error", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("internal error"))
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

// RefreshToken exchanges a valid refresh token for a new token pair.
func (h *Handlers) RefreshToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errResp("invalid request body"))
		return
	}
	pair, err := h.jwtSvc.RefreshAccessToken(req.RefreshToken)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errResp("invalid or expired refresh token"))
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

// ---------------------------------------------------------------------------
// Camera handlers
// ---------------------------------------------------------------------------

type addCameraRequest struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	RTSPURL  string `json:"rtsp_url"`
	Enabled  bool   `json:"enabled"`
}

// ListCameras returns all registered cameras.
func (h *Handlers) ListCameras(w http.ResponseWriter, r *http.Request) {
	cameras := h.mgr.ListCameras()
	writeJSON(w, http.StatusOK, map[string]any{"cameras": cameras, "count": len(cameras)})
}

// AddCamera registers and optionally starts a new camera.
//
// Ordering: we check the manager for duplicate in-memory first (fast),
// then write to DB, then register with the manager. If the manager add fails
// after the DB write (shouldn't happen — we just checked), we delete the DB
// row to keep the two stores consistent.
func (h *Handlers) AddCamera(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	var req addCameraRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errResp("invalid request body"))
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	req.RTSPURL = strings.TrimSpace(req.RTSPURL)
	if req.ID == "" || req.RTSPURL == "" {
		writeJSON(w, http.StatusBadRequest, errResp("id and rtsp_url are required"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	// Check DB for an existing camera first to avoid a partial-write window.
	existing, err := h.db.GetCamera(ctx, req.ID)
	if err != nil {
		h.log.Error("add camera: db lookup", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("internal error"))
		return
	}
	if existing != nil {
		writeJSON(w, http.StatusConflict, errResp("camera id already exists"))
		return
	}

	if err := h.db.InsertCamera(ctx, storage.CameraRow{
		ID:       req.ID,
		Name:     req.Name,
		Location: req.Location,
		RTSPURL:  req.RTSPURL,
		Enabled:  req.Enabled,
	}); err != nil {
		h.log.Error("add camera: db insert", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("internal error"))
		return
	}

	if err := h.mgr.AddCamera(camera.CameraRecord{
		ID:       req.ID,
		Name:     req.Name,
		Location: req.Location,
		RTSPURL:  req.RTSPURL,
		Enabled:  req.Enabled,
	}); err != nil {
		// Compensate: remove the DB row so both stores remain consistent.
		_ = h.db.DeleteCamera(ctx, req.ID)
		h.log.Error("add camera: manager add failed (db row removed)", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("failed to register camera"))
		return
	}

	writeJSON(w, http.StatusCreated, map[string]string{"id": req.ID, "status": "created"})
}

// DeleteCamera removes and stops a camera.
//
// Ordering: delete from DB first (transactional, reversible by the DB engine),
// then remove from the manager. A crash after DB delete but before manager
// remove means the camera simply won't be in memory on next restart — that is
// the correct end state and is safe.
func (h *Handlers) DeleteCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, errResp("missing camera id"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	// Delete from DB first.
	if err := h.db.DeleteCamera(ctx, id); err != nil {
		h.log.Error("delete camera: db error", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("internal error"))
		return
	}

	// Then stop and remove from manager (non-fatal if not found).
	if err := h.mgr.RemoveCamera(id); err != nil {
		h.log.Warn("delete camera: manager remove", zap.String("id", id), zap.Error(err))
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// EnableCamera starts the stream for a camera.
func (h *Handlers) EnableCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.mgr.EnableCamera(id); err != nil {
		writeJSON(w, http.StatusBadRequest, errResp(err.Error()))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	_ = h.db.SetCameraEnabled(ctx, id, true)
	writeJSON(w, http.StatusOK, map[string]string{"status": "enabled"})
}

// DisableCamera stops the stream for a camera.
func (h *Handlers) DisableCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.mgr.DisableCamera(id); err != nil {
		writeJSON(w, http.StatusBadRequest, errResp(err.Error()))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	_ = h.db.SetCameraEnabled(ctx, id, false)
	writeJSON(w, http.StatusOK, map[string]string{"status": "disabled"})
}

// GetStreamStatus returns live status for all cameras.
func (h *Handlers) GetStreamStatus(w http.ResponseWriter, r *http.Request) {
	statuses := h.mgr.UpdateStatus()
	writeJSON(w, http.StatusOK, map[string]any{"statuses": statuses})
}

// ---------------------------------------------------------------------------
// Event handlers
// ---------------------------------------------------------------------------

// ListEvents returns recent events for a camera.
func (h *Handlers) ListEvents(w http.ResponseWriter, r *http.Request) {
	cameraID := r.PathValue("id")
	limit := 50
	if s := r.URL.Query().Get("limit"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	events, err := h.db.ListEvents(ctx, cameraID, limit)
	if err != nil {
		h.log.Error("list events: db error", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, errResp("internal error"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "count": len(events)})
}

// ---------------------------------------------------------------------------
// Health handler
// ---------------------------------------------------------------------------

// HealthCheck returns 200 with system health summary.
func (h *Handlers) HealthCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	dbOK := h.db.Ping(ctx) == nil
	resp := map[string]any{
		"status": "ok",
		"db":     dbOK,
		"time":   time.Now().UTC().Format(time.RFC3339),
	}
	if !dbOK {
		resp["status"] = "degraded"
		writeJSON(w, http.StatusServiceUnavailable, resp)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func errResp(msg string) map[string]string {
	return map[string]string{"error": msg}
}

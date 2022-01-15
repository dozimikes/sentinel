package analytics

import (
	"context"
	"encoding/json"
	"time"

	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/internal/storage"
	ws "github.com/survetic/sentinel/cctv-system/internal/websocket"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// EventRouter receives analytics results, persists them to the database and
// broadcasts them to connected WebSocket clients.
type EventRouter struct {
	db      *storage.DB
	hub     *ws.Hub
	metrics *utils.Metrics
	log     *zap.Logger
}

// NewEventRouter creates an EventRouter.
func NewEventRouter(db *storage.DB, hub *ws.Hub, metrics *utils.Metrics) *EventRouter {
	return &EventRouter{
		db:      db,
		hub:     hub,
		metrics: metrics,
		log:     utils.Named("analytics.events"),
	}
}

// HandleMotion persists a MotionEvent and broadcasts it to WebSocket clients.
func (r *EventRouter) HandleMotion(ctx context.Context, evt *MotionEvent) {
	if evt == nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"confidence": evt.Confidence,
		"zone":       evt.Zone,
		"region":     evt.Region,
	})
	if r.db != nil {
		if _, err := r.db.InsertEvent(ctx, storage.EventRow{
			CameraID:   evt.CameraID,
			EventType:  "motion",
			Severity:   motionSeverity(evt.Confidence),
			Payload:    payload,
			OccurredAt: evt.OccurredAt,
		}); err != nil {
			r.log.Warn("motion event db insert failed",
				zap.String("camera_id", evt.CameraID), zap.Error(err))
		}
	}
	r.hub.BroadcastEvent(ws.MsgTypeMotionEvent, evt.CameraID, ws.MotionEventPayload{
		Zone: evt.Zone, Confidence: evt.Confidence,
		RegionX: evt.Region.X, RegionY: evt.Region.Y,
		RegionW: evt.Region.W, RegionH: evt.Region.H,
	})
}

// HandleAIResult persists all detections in a single batched transaction and
// broadcasts each one to WebSocket clients.
func (r *EventRouter) HandleAIResult(ctx context.Context, result *AIResult) {
	if result == nil || len(result.Detections) == 0 {
		return
	}
	if r.db != nil {
		rows := make([]storage.EventRow, 0, len(result.Detections))
		for _, det := range result.Detections {
			payload, _ := json.Marshal(map[string]any{
				"label": det.Label, "confidence": det.Confidence, "bbox": det.BBox,
			})
			rows = append(rows, storage.EventRow{
				CameraID:   result.CameraID,
				EventType:  "ai_detection",
				Severity:   aiSeverity(det.Label, det.Confidence),
				Payload:    payload,
				OccurredAt: result.OccurredAt,
			})
		}
		if err := r.db.InsertEventsBatch(ctx, rows); err != nil {
			r.log.Warn("ai events batch insert failed",
				zap.String("camera_id", result.CameraID), zap.Error(err))
		}
	}
	for _, det := range result.Detections {
		r.hub.BroadcastEvent(ws.MsgTypeAIDetection, result.CameraID, ws.AIDetectionPayload{
			Label: det.Label, Confidence: det.Confidence,
			BBoxX: det.BBox.X, BBoxY: det.BBox.Y,
			BBoxW: det.BBox.W, BBoxH: det.BBox.H,
		})
	}
}

// HandleStreamStatus broadcasts a stream status change to WebSocket clients.
// Accepts typed camera.StreamStats to avoid the marshal/unmarshal round-trip
// that left the stats payload always zeroed in the original implementation.
func (r *EventRouter) HandleStreamStatus(
	cameraID, status, lastError string,
	connectedAt time.Time,
	stats camera.StreamStats,
) {
	var connectedAtUnix int64
	if !connectedAt.IsZero() {
		connectedAtUnix = connectedAt.Unix()
	}
	r.hub.BroadcastEvent(ws.MsgTypeStreamStatus, cameraID, ws.StreamStatusPayload{
		Status:      status,
		ConnectedAt: connectedAtUnix,
		LastError:   lastError,
		PacketsRx:   stats.PacketsReceived,
		FramesDec:   stats.FramesDecoded,
	})
}

// ---------------------------------------------------------------------------
// Severity helpers
// ---------------------------------------------------------------------------

func motionSeverity(confidence float64) string {
	switch {
	case confidence >= 0.8:
		return "high"
	case confidence >= 0.5:
		return "medium"
	default:
		return "low"
	}
}

func aiSeverity(label string, confidence float64) string {
	highPriority := map[string]bool{
		"weapon": true, "fire": true, "smoke": true, "person": true,
	}
	if highPriority[label] && confidence >= 0.7 {
		return "high"
	}
	if confidence >= 0.5 {
		return "medium"
	}
	return "low"
}

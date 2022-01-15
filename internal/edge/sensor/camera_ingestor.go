package sensor

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

// CameraStreamProtocol defines the transport protocol for video ingestion.
type CameraStreamProtocol string

const (
	ProtocolRTSP   CameraStreamProtocol = "RTSP"
	ProtocolWebRTC CameraStreamProtocol = "WebRTC"
	ProtocolHLS    CameraStreamProtocol = "HLS"
	ProtocolMAVLink CameraStreamProtocol = "MAVLink_Gimbal"
)

// CameraFeedMetadata holds telemetry and configuration for an edge video source.
type CameraFeedMetadata struct {
	DeviceID       string               `json:"device_id"`
	CameraName     string               `json:"camera_name"`
	SensorType     ev.SensorType        `json:"sensor_type"` // DroneUAV, FixedCCTV, MobileCamera
	Protocol       CameraStreamProtocol `json:"protocol"`
	StreamURI      string               `json:"stream_uri"`
	Latitude       float64              `json:"latitude"`
	Longitude      float64              `json:"longitude"`
	AltitudeM      float64              `json:"altitude_m,omitempty"`
	HeadingDeg     float64              `json:"heading_deg,omitempty"`
	FieldOfViewDeg float64              `json:"field_of_view_deg,omitempty"`
	OpticalZoom    float64              `json:"optical_zoom,omitempty"`
	Resolution     string               `json:"resolution"` // e.g. "4K_3840x2160", "1080p_1920x1080"
	BatteryPct     int                  `json:"battery_pct,omitempty"`
	OccupantsCount int                  `json:"occupants_count,omitempty"`
}

// CameraAdapter manages live ingestion from Drones, Fixed CCTVs, and Mobile Phone Cameras.
type CameraAdapter struct {
	mu           sync.RWMutex
	base         *BaseAdapter
	meta         CameraFeedMetadata
	framesCount  uint64
	lastHash     []byte
	activeStream bool
}

// NewCameraAdapter initializes an edge video sensor adapter.
func NewCameraAdapter(id string, meta CameraFeedMetadata) *CameraAdapter {
	base := NewBase(id, meta.DeviceID, meta.SensorType)
	return &CameraAdapter{
		base:         base,
		meta:         meta,
		activeStream: true,
	}
}

// RecordVideoFrame ingests an encoded video frame (H.264/H.265 keyframe or JPEG snapshot)
// with GPS & orientation telemetry, producing a cryptographically-bound evidence.Envelope.
func (c *CameraAdapter) RecordVideoFrame(_ context.Context, frameBytes []byte, lat, lng, alt float64, heading float64) (*ev.Envelope, error) {
	if len(frameBytes) == 0 {
		return nil, errors.New("camera: empty video frame payload")
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.framesCount++
	now := time.Now().UTC()

	// Update live telemetry
	c.meta.Latitude = lat
	c.meta.Longitude = lng
	c.meta.AltitudeM = alt
	c.meta.HeadingDeg = heading

	// Compute deterministic SHA-256 payload digest
	h := sha256.Sum256(frameBytes)

	// Determine provenance grade based on sensor modality & accuracy
	grade := GradeProvenance(c.meta.SensorType, true, 2.5)

	provenance := api.Provenance{
		Grade:      grade,
		SensorID:   c.base.ID(),
		DeviceID:   c.meta.DeviceID,
		CapturedAt: now,
		TraceID:    fmt.Sprintf("cam-%s-%d", c.meta.DeviceID, c.framesCount),
		GeographicWKT: fmt.Sprintf("POINT(%.6f %.6f)", lng, lat),
		Metadata: map[string]string{
			"sensor_type":    c.meta.SensorType.String(),
			"camera_name":    c.meta.CameraName,
			"protocol":       string(c.meta.Protocol),
			"resolution":     c.meta.Resolution,
			"altitude_m":     fmt.Sprintf("%.1f", alt),
			"heading_deg":    fmt.Sprintf("%.1f", heading),
			"fov_deg":        fmt.Sprintf("%.1f", c.meta.FieldOfViewDeg),
			"optical_zoom":   fmt.Sprintf("%.1fx", c.meta.OpticalZoom),
		},
	}

	lineage := ev.LineageRecord{
		Class:             ev.LineageOriginal,
		ModelVersion:      "cv-edge-ingest-v2.1",
		RuntimeVersion:    "sentinel-stream-rtsp-v1.0",
		ProcessedAt:       now,
		ProcessorIdentity: fmt.Sprintf("edge-node-%s", c.meta.DeviceID),
	}

	env := &ev.Envelope{
		EvidenceID:         fmt.Sprintf("ev_cam_%s_%d", c.meta.DeviceID, c.framesCount),
		ContentAddressedID: fmt.Sprintf("cam_evt_%s_%d", c.meta.DeviceID, c.framesCount),
		Sequence:           c.framesCount,
		CapturedAt:         now,
		SignedAt:           now,
		DeviceID:           c.meta.DeviceID,
		Provenance:         provenance,
		PayloadType:        fmt.Sprintf("video_frame_%s", c.meta.SensorType.String()),
		Payload:            frameBytes,
		PayloadHash:        api.HashRef{Algorithm: "sha-256", Digest: append([]byte(nil), h[:]...)},
		Tier:               ev.DataTierRawMedia,
		Lineage:            lineage,
		Confidence:         grade.NumericWeight(),
	}

	// Update base adapter frame statistics
	c.mu.Unlock()
	c.base.RecordFrame(Frame{
		SensorID:    c.base.ID(),
		DeviceID:    c.meta.DeviceID,
		CapturedAt:  now,
		Geo:         api.GeoPoint{Latitude: lat, Longitude: lng},
		SensorType:  c.meta.SensorType,
		PayloadType: env.PayloadType,
		Payload:     frameBytes,
		Metadata:    provenance.Metadata,
	})
	c.mu.Lock()

	c.lastHash = h[:]
	return env, nil
}

// Metadata returns the camera telemetry and configuration.
func (c *CameraAdapter) Metadata() CameraFeedMetadata {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.meta
}

// FramesCount returns total frames ingested.
func (c *CameraAdapter) FramesCount() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.framesCount
}

// LastHash returns the SHA-256 digest of the latest frame.
func (c *CameraAdapter) LastHash() []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]byte, len(c.lastHash))
	copy(out, c.lastHash)
	return out
}

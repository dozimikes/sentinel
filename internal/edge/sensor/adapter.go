package sensor

import (
	"context"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

type Frame struct {
	SensorID    string
	DeviceID    string
	CapturedAt  time.Time
	Geo         api.GeoPoint
	SensorType  ev.SensorType
	PayloadType string
	Payload     []byte
	Metadata    map[string]string
	Synthetic   bool
}

type Adapter interface {
	ID() string
	DeviceID() string
	SensorType() ev.SensorType
	Start(ctx context.Context) error
	Stop() error
	Status() AdapterStatus
	OnFrame(func(Frame))
}

type AdapterStatus struct {
	ID         string
	Healthy    bool
	LastFrame  time.Time
	FrameCount uint64
	LastError  string
}

type BaseAdapter struct {
	mu         sync.RWMutex
	id         string
	deviceID   string
	sensorType ev.SensorType
	onFrame    func(Frame)
	status     AdapterStatus
}

func NewBase(id, deviceID string, st ev.SensorType) *BaseAdapter {
	return &BaseAdapter{
		id:         id,
		deviceID:   deviceID,
		sensorType: st,
		status:     AdapterStatus{ID: id, Healthy: true},
	}
}

func (b *BaseAdapter) ID() string                { return b.id }
func (b *BaseAdapter) DeviceID() string          { return b.deviceID }
func (b *BaseAdapter) SensorType() ev.SensorType { return b.sensorType }
func (b *BaseAdapter) Status() AdapterStatus {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.status
}
func (b *BaseAdapter) OnFrame(fn func(Frame)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onFrame = fn
}

func (b *BaseAdapter) RecordFrame(f Frame) {
	b.mu.Lock()
	b.status.LastFrame = f.CapturedAt
	b.status.FrameCount++
	b.status.Healthy = true
	cb := b.onFrame
	b.mu.Unlock()

	if cb != nil {
		cb(f)
	}
}

func (b *BaseAdapter) RecordError(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status.Healthy = false
	if err != nil {
		b.status.LastError = err.Error()
	}
}

func GradeProvenance(sensorType ev.SensorType, healthy bool, hpeMeters float64) api.ProvenanceGrade {
	if !healthy {
		return api.ProvenanceGradeP4
	}
	switch sensorType {
	case ev.SensorTypeRadar:
		if hpeMeters < 2 {
			return api.ProvenanceGradeP0
		} else if hpeMeters < 10 {
			return api.ProvenanceGradeP1
		}
		return api.ProvenanceGradeP2
	case ev.SensorTypeEOIR:
		if hpeMeters < 5 {
			return api.ProvenanceGradeP1
		} else if hpeMeters < 25 {
			return api.ProvenanceGradeP2
		}
		return api.ProvenanceGradeP3
	case ev.SensorTypeSatellite:
		// Sovereign ground station = P0; commercial = P1; open = P2
		if hpeMeters < 5 {
			return api.ProvenanceGradeP0
		} else if hpeMeters < 30 {
			return api.ProvenanceGradeP1
		}
		return api.ProvenanceGradeP2
	case ev.SensorTypeDroneUAV:
		// Tactical UAV telemetry & gimbal payload
		if hpeMeters < 3 {
			return api.ProvenanceGradeP0
		} else if hpeMeters < 15 {
			return api.ProvenanceGradeP1
		}
		return api.ProvenanceGradeP2
	case ev.SensorTypeFixedCCTV:
		// Fixed area surveillance CCTV / PTZ cameras
		if hpeMeters < 10 {
			return api.ProvenanceGradeP2
		}
		return api.ProvenanceGradeP3
	case ev.SensorTypeMobileCamera:
		// Mobile phone cameras / Field smartphone surveillance nodes
		if hpeMeters < 8 {
			return api.ProvenanceGradeP2
		}
		return api.ProvenanceGradeP3
	case ev.SensorTypeAcoustic, ev.SensorTypeSeismic:
		return api.ProvenanceGradeP3
	case ev.SensorTypeEnvironmental:
		return api.ProvenanceGradeP4
	default:
		return api.ProvenanceGradeP4
	}
}

func ProvenanceFromFrame(f Frame, grade api.ProvenanceGrade, traceID string) api.Provenance {
	return api.Provenance{
		Grade:         grade,
		SensorID:      f.SensorID,
		DeviceID:      f.DeviceID,
		CapturedAt:    f.CapturedAt,
		TraceID:       traceID,
		Synthetic:     f.Synthetic,
		GeographicWKT: geoToWKT(f.Geo),
		Metadata:      f.Metadata,
	}
}

func geoToWKT(g api.GeoPoint) string {
	if g.Latitude == 0 && g.Longitude == 0 {
		return ""
	}
	return fmt.Sprintf("POINT(%.6f %.6f)", g.Longitude, g.Latitude)
}

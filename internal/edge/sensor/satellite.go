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

// SatelliteConstellation identifies the satellite operator/owner.
type SatelliteConstellation string

const (
	// ConstellationNASRDA is the Nigerian National Space Research and Development Agency constellation.
	ConstellationNASRDA SatelliteConstellation = "NASRDA_NIGERIASAT"
	// ConstellationSentinel2 is the ESA Copernicus open Sentinel-2 constellation.
	ConstellationSentinel2 SatelliteConstellation = "ESA_SENTINEL_2"
	// ConstellationSAR is a commercial Synthetic Aperture Radar constellation.
	ConstellationSAR SatelliteConstellation = "COMMERCIAL_SAR_CONST"
	// ConstellationMAXAR is the Maxar Vantor Hub commercial high-resolution optical/SAR constellation.
	ConstellationMAXAR SatelliteConstellation = "MAXAR_VANTOR_HUB"
)

// SatellitePassMetadata holds orbital and sensor parameters for a single satellite overpass.
type SatellitePassMetadata struct {
	SatelliteID        string                 `json:"satellite_id"`
	Constellation      SatelliteConstellation `json:"constellation"`
	NoradID            uint32                 `json:"norad_id"`
	OrbitType          string                 `json:"orbit_type"`          // LEO / MEO / GEO
	SensorModality     string                 `json:"sensor_modality"`     // Optical / SAR / Thermal / Multispectral
	GroundResolutionM  float64                `json:"ground_resolution_m"` // GSD in metres
	SwathWidthKM       float64                `json:"swath_width_km"`
	BoundingBoxGeoJSON string                 `json:"bounding_box_geojson,omitempty"` // RFC 7946 Polygon
	OrbitalPassTime    time.Time              `json:"orbital_pass_time"`
}

// SatelliteAdapter bridges satellite ground-station downlinks into SENTINEL's
// sensor/evidence pipeline.  Each call to RecordOrbitalPass returns a signed
// Envelope whose lineage is tagged ORIGINAL and whose provenance grade reflects
// the constellation tier (sovereign P0, commercial P1, open P2).
type SatelliteAdapter struct {
	mu          sync.RWMutex
	base        *BaseAdapter
	meta        SatellitePassMetadata
	passesCount uint64
	lastPassHash []byte
}

// NewSatelliteAdapter creates a SatelliteAdapter for a given satellite ground
// station device ID and constellation metadata.
func NewSatelliteAdapter(id string, deviceID string, meta SatellitePassMetadata) *SatelliteAdapter {
	base := NewBase(id, deviceID, ev.SensorTypeSatellite)
	return &SatelliteAdapter{base: base, meta: meta}
}

// RecordOrbitalPass ingests a raw satellite payload (GeoTIFF bytes, SAR CPHD,
// etc.) at the supplied nadir point (centerLat, centerLng) and returns an
// evidence.Envelope ready for hash-chain appending.
func (s *SatelliteAdapter) RecordOrbitalPass(_ context.Context, passData []byte, centerLat, centerLng float64) (*ev.Envelope, error) {
	if len(passData) == 0 {
		return nil, errors.New("satellite: empty pass payload")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.passesCount++
	now := time.Now().UTC()

	// Deterministic SHA-256 digest of raw payload.
	h := sha256.Sum256(passData)

	// Provenance grade by constellation tier.
	grade := s.constellationGrade()

	provenance := api.Provenance{
		Grade:    grade,
		SensorID: s.base.ID(),
		DeviceID: s.base.DeviceID(),
		CapturedAt: s.meta.OrbitalPassTime,
		TraceID:  fmt.Sprintf("sat-pass-%s-%d", s.meta.SatelliteID, s.passesCount),
		GeographicWKT: fmt.Sprintf("POINT(%.6f %.6f)", centerLng, centerLat),
		Metadata: map[string]string{
			"constellation":       string(s.meta.Constellation),
			"norad_id":            fmt.Sprintf("%d", s.meta.NoradID),
			"orbit_type":          s.meta.OrbitType,
			"sensor_modality":     s.meta.SensorModality,
			"ground_resolution_m": fmt.Sprintf("%.2f", s.meta.GroundResolutionM),
			"swath_width_km":      fmt.Sprintf("%.1f", s.meta.SwathWidthKM),
			"bounding_box":        s.meta.BoundingBoxGeoJSON,
		},
	}

	lineage := ev.LineageRecord{
		Class:             ev.LineageOriginal,
		ModelVersion:      "satellite-stac-v1.0",
		RuntimeVersion:    "sentinel-sat-ingest-v0.4",
		ProcessedAt:       now,
		ProcessorIdentity: fmt.Sprintf("ground-station-%s", s.meta.Constellation),
	}

	env := &ev.Envelope{
		EvidenceID:         fmt.Sprintf("ev_sat_%s_%d", s.meta.SatelliteID, s.passesCount),
		ContentAddressedID: fmt.Sprintf("sat_evt_%s_%d", s.meta.SatelliteID, s.passesCount),
		Sequence:           s.passesCount,
		CapturedAt:         s.meta.OrbitalPassTime,
		SignedAt:           now,
		DeviceID:           s.base.DeviceID(),
		Provenance:         provenance,
		PayloadType:        "satellite_orbital_swath",
		Payload:            passData,
		PayloadHash:        api.HashRef{Algorithm: "sha-256", Digest: append([]byte(nil), h[:]...)},
		Tier:               ev.DataTierRawMedia,
		Lineage:            lineage,
		Confidence:         grade.NumericWeight(),
	}

	// Record into BaseAdapter frame accounting (unlocked call).
	s.mu.Unlock()
	s.base.RecordFrame(Frame{
		SensorID:    s.base.ID(),
		DeviceID:    s.base.DeviceID(),
		CapturedAt:  s.meta.OrbitalPassTime,
		Geo:         api.GeoPoint{Latitude: centerLat, Longitude: centerLng},
		SensorType:  ev.SensorTypeSatellite,
		PayloadType: "satellite_orbital_swath",
		Payload:     passData,
		Metadata:    provenance.Metadata,
	})
	s.mu.Lock() // re-acquire for deferred unlock

	s.lastPassHash = h[:]
	return env, nil
}

// constellationGrade maps the constellation to an api.ProvenanceGrade.
//   - NASRDA sovereign        = P0 (100% weight)
//   - Commercial SAR / MAXAR  = P1 (90% weight)
//   - ESA open feed           = P2 (70% weight)
func (s *SatelliteAdapter) constellationGrade() api.ProvenanceGrade {
	switch s.meta.Constellation {
	case ConstellationNASRDA:
		return api.ProvenanceGradeP0
	case ConstellationSAR, ConstellationMAXAR:
		return api.ProvenanceGradeP1
	default:
		return api.ProvenanceGradeP2
	}
}

// Metadata returns a copy of the satellite pass metadata (safe for concurrent use).
func (s *SatelliteAdapter) Metadata() SatellitePassMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.meta
}

// PassesCount returns how many orbital passes have been ingested.
func (s *SatelliteAdapter) PassesCount() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.passesCount
}

// LastPassHash returns the SHA-256 digest of the most recent pass payload.
func (s *SatelliteAdapter) LastPassHash() []byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]byte, len(s.lastPassHash))
	copy(out, s.lastPassHash)
	return out
}

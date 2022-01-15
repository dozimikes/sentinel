// Package gis provides the SENTINEL Geospatial Intelligence Service.
//
// This package bridges between the internal evidence/track domain and
// geospatial operations required by the analyst workbench:
//
//   - WKT / GeoJSON serialisation for evidence envelopes and tracks
//   - Zone management: defining operational sectors with polygon boundaries
//   - Containment queries: which zone contains a point
//   - Track-to-zone attribution: which zone was an entity in at each timestamp
//   - Sensor coverage footprint computation (circular FOV approximation)
//   - GPS spoofing detection: flags implausible velocity between consecutive fixes
package gis

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

// ─── Zone / sector types ──────────────────────────────────────────────────────

// BoundingBox is an axis-aligned rectangle in WGS-84 coordinates.
type BoundingBox struct {
	MinLat float64
	MaxLat float64
	MinLon float64
	MaxLon float64
}

// ZonePolygon is a closed polygon defining an operational sector.
// Vertices must be in order (CW or CCW).
type ZonePolygon struct {
	ZoneID      string
	Name        string
	Description string
	// Vertices is the ordered boundary; the polygon is automatically closed.
	Vertices    []api.GeoPoint
	// Classification of the zone (e.g. "perimeter", "exclusion", "watch")
	Kind        string
	CreatedAt   time.Time
	Metadata    map[string]string
}

// ContainmentResult is returned by ContainsPoint.
type ContainmentResult struct {
	ZoneID string
	Name   string
	Kind   string
}

// ─── SensorFOV ────────────────────────────────────────────────────────────────

// SensorFOV describes a sensor's circular coverage footprint.
type SensorFOV struct {
	SensorID   string
	CenterLat  float64
	CenterLon  float64
	RadiusKm   float64
	HeadingDeg float64 // 0 = North; used for directed (non-omnidirectional) sensors
	FOVDeg     float64 // 360 = omnidirectional
}

// ─── SpoofCheck ───────────────────────────────────────────────────────────────

// SpoofCheckResult is the output of CheckGPSSpoofing.
type SpoofCheckResult struct {
	Flagged       bool
	SpeedKPH      float64
	MaxPlausibleKPH float64
	Details       string
}

// ─── Service ──────────────────────────────────────────────────────────────────

// Service is the GIS service providing geospatial operations to the SENTINEL
// intelligence pipeline.
type Service struct {
	mu      sync.RWMutex
	zones   map[string]*ZonePolygon
	sensors map[string]*SensorFOV
}

// NewService creates an empty GIS service.
func NewService() *Service {
	return &Service{
		zones:   make(map[string]*ZonePolygon),
		sensors: make(map[string]*SensorFOV),
	}
}

// ─── Zone management ──────────────────────────────────────────────────────────

// RegisterZone adds or replaces a zone definition.
func (s *Service) RegisterZone(ctx context.Context, z *ZonePolygon) error {
	if z == nil || z.ZoneID == "" {
		return errors.New("invalid zone: id required")
	}
	if len(z.Vertices) < 3 {
		return errors.New("invalid zone: polygon requires at least 3 vertices")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if z.CreatedAt.IsZero() {
		z.CreatedAt = time.Now().UTC()
	}
	cp := *z
	cp.Vertices = append([]api.GeoPoint(nil), z.Vertices...)
	s.zones[z.ZoneID] = &cp
	return nil
}

// RemoveZone removes a zone by ID.
func (s *Service) RemoveZone(ctx context.Context, zoneID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.zones, zoneID)
}

// GetZone returns a zone by ID.
func (s *Service) GetZone(ctx context.Context, zoneID string) (*ZonePolygon, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	z, ok := s.zones[zoneID]
	if !ok {
		return nil, fmt.Errorf("zone %s not found", zoneID)
	}
	cp := *z
	cp.Vertices = append([]api.GeoPoint(nil), z.Vertices...)
	return &cp, nil
}

// ListZones returns all registered zones sorted by ZoneID.
func (s *Service) ListZones(ctx context.Context) []*ZonePolygon {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*ZonePolygon, 0, len(s.zones))
	for _, z := range s.zones {
		cp := *z
		cp.Vertices = append([]api.GeoPoint(nil), z.Vertices...)
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ZoneID < out[j].ZoneID })
	return out
}

// ContainsPoint returns all zones that contain the given WGS-84 point.
// Uses the ray-casting algorithm (O(n·v) where n=zones, v=vertices/zone).
func (s *Service) ContainsPoint(ctx context.Context, lat, lon float64) []ContainmentResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var results []ContainmentResult
	for _, z := range s.zones {
		if pointInPolygon(lat, lon, z.Vertices) {
			results = append(results, ContainmentResult{
				ZoneID: z.ZoneID,
				Name:   z.Name,
				Kind:   z.Kind,
			})
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].ZoneID < results[j].ZoneID })
	return results
}

// ZoneForTrack attributes each position in a track to its containing zone(s).
// Returns a map of position-index → []ContainmentResult.
func (s *Service) ZoneForTrack(ctx context.Context, positions []api.GeoPoint) map[int][]ContainmentResult {
	out := make(map[int][]ContainmentResult, len(positions))
	for i, p := range positions {
		r := s.ContainsPoint(ctx, p.Latitude, p.Longitude)
		if len(r) > 0 {
			out[i] = r
		}
	}
	return out
}

// ─── Sensor FOV management ────────────────────────────────────────────────────

// RegisterSensorFOV registers or updates a sensor's coverage footprint.
func (s *Service) RegisterSensorFOV(ctx context.Context, fov *SensorFOV) error {
	if fov == nil || fov.SensorID == "" {
		return errors.New("sensor id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *fov
	s.sensors[fov.SensorID] = &cp
	return nil
}

// SensorsOverlapPoint returns all sensors whose FOV covers the given point.
func (s *Service) SensorsOverlapPoint(ctx context.Context, lat, lon float64) []*SensorFOV {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*SensorFOV
	for _, fov := range s.sensors {
		distKm := haversineKm(lat, lon, fov.CenterLat, fov.CenterLon)
		if distKm <= fov.RadiusKm {
			if fov.FOVDeg >= 360 {
				cp := *fov
				out = append(out, &cp)
			} else {
				bearing := bearingDeg(fov.CenterLat, fov.CenterLon, lat, lon)
				halfFOV := fov.FOVDeg / 2
				diff := angleDiff(bearing, fov.HeadingDeg)
				if diff <= halfFOV {
					cp := *fov
					out = append(out, &cp)
				}
			}
		}
	}
	return out
}

// ─── GPS spoofing detection ───────────────────────────────────────────────────

// CheckGPSSpoofing flags implausible velocities between consecutive GPS fixes.
// maxPlausibleKPH is the upper bound for the entity class (e.g. 150 for vehicles).
func (s *Service) CheckGPSSpoofing(prev, next api.GeoPoint, prevAt, nextAt time.Time, maxPlausibleKPH float64) SpoofCheckResult {
	dt := nextAt.Sub(prevAt).Hours()
	if dt <= 0 {
		return SpoofCheckResult{Flagged: false}
	}
	distKm := haversineKm(prev.Latitude, prev.Longitude, next.Latitude, next.Longitude)
	speedKPH := distKm / dt
	flagged := speedKPH > maxPlausibleKPH
	details := fmt.Sprintf("distance=%.2f km, duration=%.1f min, speed=%.1f km/h, limit=%.0f km/h",
		distKm, dt*60, speedKPH, maxPlausibleKPH)
	return SpoofCheckResult{
		Flagged:         flagged,
		SpeedKPH:        speedKPH,
		MaxPlausibleKPH: maxPlausibleKPH,
		Details:         details,
	}
}

// ─── GeoJSON helpers ──────────────────────────────────────────────────────────

// PointToGeoJSON serialises a GeoPoint to a GeoJSON Point geometry string.
func PointToGeoJSON(p api.GeoPoint) string {
	return fmt.Sprintf(`{"type":"Point","coordinates":[%f,%f]}`, p.Longitude, p.Latitude)
}

// PolygonToGeoJSON serialises a ZonePolygon to a GeoJSON Polygon geometry string.
func PolygonToGeoJSON(z *ZonePolygon) string {
	if z == nil || len(z.Vertices) < 3 {
		return `{"type":"Polygon","coordinates":[[]]}`
	}
	coords := "["
	for i, v := range z.Vertices {
		if i > 0 {
			coords += ","
		}
		coords += fmt.Sprintf("[%f,%f]", v.Longitude, v.Latitude)
	}
	// Close the ring
	first := z.Vertices[0]
	coords += fmt.Sprintf(",[%f,%f]", first.Longitude, first.Latitude)
	coords += "]"
	return fmt.Sprintf(`{"type":"Polygon","coordinates":[%s]}`, coords)
}

// ─── Geometric helpers ────────────────────────────────────────────────────────

// pointInPolygon uses the ray-casting algorithm to test if (lat, lon) is inside
// the polygon defined by vertices.
func pointInPolygon(lat, lon float64, vertices []api.GeoPoint) bool {
	n := len(vertices)
	inside := false
	j := n - 1
	for i := 0; i < n; i++ {
		xi, yi := vertices[i].Longitude, vertices[i].Latitude
		xj, yj := vertices[j].Longitude, vertices[j].Latitude
		if ((yi > lat) != (yj > lat)) && (lon < (xj-xi)*(lat-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

// haversineKm computes the great-circle distance in kilometres.
func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	return R * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// bearingDeg computes the initial bearing from (lat1,lon1) to (lat2,lon2).
func bearingDeg(lat1, lon1, lat2, lon2 float64) float64 {
	lat1R := lat1 * math.Pi / 180
	lat2R := lat2 * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	y := math.Sin(dLon) * math.Cos(lat2R)
	x := math.Cos(lat1R)*math.Sin(lat2R) - math.Sin(lat1R)*math.Cos(lat2R)*math.Cos(dLon)
	b := math.Atan2(y, x) * 180 / math.Pi
	return math.Mod(b+360, 360)
}

// angleDiff returns the absolute angular difference between two bearings [0, 180].
func angleDiff(a, b float64) float64 {
	diff := math.Abs(a - b)
	if diff > 180 {
		diff = 360 - diff
	}
	return diff
}

package topology

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/twpayne/go-geom"
	"github.com/twpayne/go-geom/encoding/geojson"

	_ "github.com/lib/pq"
	"go.uber.org/zap"
)

type SecurityLevel string

const (
	LevelUnclassified SecurityLevel = "UNCLASSIFIED"
	LevelRestricted   SecurityLevel = "RESTRICTED"
	LevelConfidential SecurityLevel = "CONFIDENTIAL"
	LevelSecret       SecurityLevel = "SECRET"
	LevelTopSecret    SecurityLevel = "TOP_SECRET"
)

type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

type BuildingUse string

type ZoneType string

type GeoPoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type GeoPolygon struct {
	Rings [][]GeoPoint `json:"rings"`
}

type Campus struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	CountryCode     string                 `json:"country_code"`
	Timezone        string                 `json:"timezone"`
	OperatingHours  map[string]interface{} `json:"operating_hours,omitempty"`
	PerimeterGeo    *GeoPolygon            `json:"perimeter_geo,omitempty"`
	CentroidGeo     *GeoPoint              `json:"centroid_geo,omitempty"`
	Address         string                 `json:"address,omitempty"`
	SecurityLevel   SecurityLevel          `json:"security_level"`
	Metadata        map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
}

type Building struct {
	ID              string                 `json:"id"`
	CampusID        string                 `json:"campus_id"`
	Name            string                 `json:"name"`
	BuildingCode    string                 `json:"building_code"`
	FloorsCount     int                    `json:"floors_count"`
	BasementLevels  int                    `json:"basement_levels"`
	FootprintGeo    *GeoPolygon            `json:"footprint_geo,omitempty"`
	CentroidGeo     *GeoPoint              `json:"centroid_geo,omitempty"`
	ElevationMeters float64                `json:"elevation_meters"`
	PrimaryUse      BuildingUse            `json:"primary_use"`
	AccessClearance SecurityLevel          `json:"access_clearance"`
	ContactInfo     map[string]interface{} `json:"contact_info,omitempty"`
	EmergencyPlan   map[string]interface{} `json:"emergency_plan,omitempty"`
	Notes           string                 `json:"notes,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
}

type Floor struct {
	ID              string      `json:"id"`
	BuildingID      string      `json:"building_id"`
	FloorNumber     int         `json:"floor_number"`
	Name            string      `json:"name"`
	IsBasement      bool        `json:"is_basement"`
	CeilingHeightM  float64     `json:"ceiling_height_m"`
	LayoutSvgURL    string      `json:"layout_svg_url,omitempty"`
	PerimeterGeo    *GeoPolygon `json:"perimeter_geo,omitempty"`
	CentroidGeo     *GeoPoint   `json:"centroid_geo,omitempty"`
	AccessClearance SecurityLevel `json:"access_clearance"`
	ZonesCount      int         `json:"zones_count"`
	CamerasCount    int         `json:"cameras_count"`
	Notes           string      `json:"notes,omitempty"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

type Zone struct {
	ID               string                 `json:"id"`
	FloorID          string                 `json:"floor_id"`
	ZoneCode         string                 `json:"zone_code"`
	Name             string                 `json:"name"`
	ZoneType         ZoneType               `json:"zone_type"`
	PolygonGeo       *GeoPolygon            `json:"polygon_geo,omitempty"`
	CentroidGeo      *GeoPoint              `json:"centroid_geo,omitempty"`
	AreaSqMeters     float64                `json:"area_sq_meters,omitempty"`
	CapacityPeople   int                    `json:"capacity_people,omitempty"`
	RiskLevel        RiskLevel              `json:"risk_level"`
	AccessClearance  SecurityLevel          `json:"access_clearance"`
	EntryPoints      []interface{}          `json:"entry_points,omitempty"`
	AlarmBeacons     []interface{}          `json:"alarm_beacons,omitempty"`
	Notes            string                 `json:"notes,omitempty"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

type CameraTopology struct {
	ID                  string                 `json:"id"`
	Name                string                 `json:"name"`
	Location            string                 `json:"location"`
	RTSPURL             string                 `json:"rtsp_url"`
	Enabled             bool                   `json:"enabled"`
	CampusID            *string                `json:"campus_id,omitempty"`
	BuildingID          *string                `json:"building_id,omitempty"`
	FloorID             *string                `json:"floor_id,omitempty"`
	ZoneID              *string                `json:"zone_id,omitempty"`
	MountType           string                 `json:"mount_type"`
	PositionGeo         *GeoPoint              `json:"position_geo,omitempty"`
	ViewPolygonGeo      *GeoPolygon            `json:"view_polygon_geo,omitempty"`
	FieldOfViewDeg      int                    `json:"field_of_view_deg"`
	AzimuthDeg          int                    `json:"azimuth_deg"`
	AltitudeMeters      float64                `json:"altitude_meters"`
	CameraModel         string                 `json:"camera_model,omitempty"`
	FirmwareVersion     string                 `json:"firmware_version,omitempty"`
	IPAddress           string                 `json:"ip_address,omitempty"`
	MACAddress          string                 `json:"mac_address,omitempty"`
	Capabilities        map[string]interface{} `json:"capabilities,omitempty"`
	MaintenanceSchedule map[string]interface{} `json:"maintenance_schedule,omitempty"`
	CreatedAt           time.Time              `json:"created_at"`
	UpdatedAt           time.Time              `json:"updated_at"`
}

type Store struct {
	db  *sql.DB
	log *zap.Logger
}

func NewStore(db *sql.DB, log *zap.Logger) *Store {
	if log == nil {
		log = zap.NewNop()
	}
	return &Store{db: db, log: log}
}

func jsonbToMap(raw interface{}) map[string]interface{} {
	if raw == nil {
		return map[string]interface{}{}
	}
	switch v := raw.(type) {
	case []byte:
		var m map[string]interface{}
		_ = json.Unmarshal(v, &m)
		return m
	case string:
		var m map[string]interface{}
		_ = json.Unmarshal([]byte(v), &m)
		return m
	}
	return map[string]interface{}{}
}

func jsonbToArray(raw interface{}) []interface{} {
	if raw == nil {
		return []interface{}{}
	}
	switch v := raw.(type) {
	case []byte:
		var a []interface{}
		_ = json.Unmarshal(v, &a)
		return a
	case string:
		var a []interface{}
		_ = json.Unmarshal([]byte(v), &a)
		return a
	}
	return []interface{}{}
}

func geoPointFromBytes(raw []byte) *GeoPoint {
	if len(raw) == 0 {
		return nil
	}
	var g geom.T
	if err := geojson.Unmarshal(raw, &g); err == nil {
		if p, ok := g.(*geom.Point); ok {
			return &GeoPoint{Lat: p.Y(), Lon: p.X()}
		}
	}
	return nil
}

func geoPolygonFromBytes(raw []byte) *GeoPolygon {
	if len(raw) == 0 {
		return nil
	}
	var g geom.T
	if err := geojson.Unmarshal(raw, &g); err == nil {
		if poly, ok := g.(*geom.Polygon); ok {
			gp := &GeoPolygon{}
			for i := 0; i < poly.NumLinearRings(); i++ {
				ring := poly.LinearRing(i)
				pts := make([]GeoPoint, 0, ring.NumCoords())
				for j := 0; j < ring.NumCoords(); j++ {
					c := ring.Coord(j)
					pts = append(pts, GeoPoint{Lat: c.Y(), Lon: c.X()})
				}
				gp.Rings = append(gp.Rings, pts)
			}
			return gp
		}
	}
	return nil
}

// geoPointToSQL and geoPolygonToSQL are intentionally removed.
// The SQL templates use ST_SetSRID(ST_GeomFromGeoJSON($N),4326)::GEOGRAPHY
// and callers pass mustGeoJSON(...) as the plain parameter value — the database
// driver sends the GeoJSON bytes and PostgreSQL's ST_GeomFromGeoJSON parses
// them server-side.  String interpolation of SQL expressions as parameter
// values was a bug: it stored the literal string "ST_SetSRID(...)" rather than
// a geometry.  Do NOT re-introduce these helpers.

// ---------------------------------------------------------------------------
// Campus CRUD
// ---------------------------------------------------------------------------
func (s *Store) UpsertCampus(ctx context.Context, c Campus) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO campuses (id, name, country_code, timezone, operating_hours, perimeter_geo, centroid_geo,
			address, security_level, metadata, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5::jsonb, ST_SetSRID(ST_GeomFromGeoJSON($6),4326)::GEOGRAPHY,
		        ST_SetSRID(ST_GeomFromGeoJSON($7),4326)::GEOGRAPHY, $8, $9, $10::jsonb, NOW(), NOW())
		ON CONFLICT (id) DO UPDATE SET
			name=$2, country_code=$3, timezone=$4, operating_hours=$5::jsonb,
			perimeter_geo=ST_SetSRID(ST_GeomFromGeoJSON($6),4326)::GEOGRAPHY,
			centroid_geo=ST_SetSRID(ST_GeomFromGeoJSON($7),4326)::GEOGRAPHY,
			address=$8, security_level=$9, metadata=$10::jsonb, updated_at=NOW()`,
		c.ID, c.Name, c.CountryCode, c.Timezone, mustJSON(c.OperatingHours),
		mustGeoJSON(c.PerimeterGeo), mustGeoJSON(c.CentroidGeo),
		c.Address, string(c.SecurityLevel), mustJSON(c.Metadata),
	)
	return err
}

func (s *Store) ListCampuses(ctx context.Context) ([]Campus, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, country_code, timezone, operating_hours,
		       ST_AsGeoJSON(perimeter_geo), ST_AsGeoJSON(centroid_geo),
		       address, security_level, metadata, created_at, updated_at
		FROM campuses ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Campus
	for rows.Next() {
		var c Campus
		var opHours, meta, perimeter, centroid, address sql.NullString
		if err := rows.Scan(&c.ID, &c.Name, &c.CountryCode, &c.Timezone, &opHours,
			&perimeter, &centroid, &address, &c.SecurityLevel, &meta,
			&c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.OperatingHours = jsonbToMap(opHours.String)
		c.Metadata = jsonbToMap(meta.String)
		if perimeter.Valid { c.PerimeterGeo = geoPolygonFromBytes([]byte(perimeter.String)) }
		if centroid.Valid  { c.CentroidGeo = geoPointFromBytes([]byte(centroid.String)) }
		if address.Valid   { c.Address = address.String }
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCampus(ctx context.Context, id string) (*Campus, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, country_code, timezone, operating_hours,
		       ST_AsGeoJSON(perimeter_geo), ST_AsGeoJSON(centroid_geo),
		       address, security_level, metadata, created_at, updated_at
		FROM campuses WHERE id = $1`, id)
	var c Campus
	var opHours, meta, perimeter, centroid, address sql.NullString
	if err := row.Scan(&c.ID, &c.Name, &c.CountryCode, &c.Timezone, &opHours,
		&perimeter, &centroid, &address, &c.SecurityLevel, &meta,
		&c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) { return nil, nil }
		return nil, err
	}
	c.OperatingHours = jsonbToMap(opHours.String)
	c.Metadata = jsonbToMap(meta.String)
	if perimeter.Valid { c.PerimeterGeo = geoPolygonFromBytes([]byte(perimeter.String)) }
	if centroid.Valid  { c.CentroidGeo = geoPointFromBytes([]byte(centroid.String)) }
	if address.Valid   { c.Address = address.String }
	return &c, nil
}

// ---------------------------------------------------------------------------
// Building CRUD
// ---------------------------------------------------------------------------
func (s *Store) UpsertBuilding(ctx context.Context, b Building) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO buildings (id, campus_id, name, building_code, floors_count, basement_levels,
			footprint_geo, centroid_geo, elevation_meters, primary_use, access_clearance,
			contact_info, emergency_plan, notes, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,
			ST_SetSRID(ST_GeomFromGeoJSON($7),4326)::GEOGRAPHY,
			ST_SetSRID(ST_GeomFromGeoJSON($8),4326)::GEOGRAPHY,
			$9,$10,$11,$12::jsonb,$13::jsonb,$14,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			campus_id=$2, name=$3, building_code=$4, floors_count=$5, basement_levels=$6,
			footprint_geo=ST_SetSRID(ST_GeomFromGeoJSON($7),4326)::GEOGRAPHY,
			centroid_geo=ST_SetSRID(ST_GeomFromGeoJSON($8),4326)::GEOGRAPHY,
			elevation_meters=$9, primary_use=$10, access_clearance=$11,
			contact_info=$12::jsonb, emergency_plan=$13::jsonb, notes=$14, updated_at=NOW()`,
		b.ID, b.CampusID, b.Name, b.BuildingCode, b.FloorsCount, b.BasementLevels,
		mustGeoJSON(b.FootprintGeo), mustGeoJSON(b.CentroidGeo),
		b.ElevationMeters, string(b.PrimaryUse), string(b.AccessClearance),
		mustJSON(b.ContactInfo), mustJSON(b.EmergencyPlan), b.Notes,
	)
	return err
}

func (s *Store) ListBuildings(ctx context.Context, campusID string) ([]Building, error) {
	q := `SELECT id, campus_id, name, building_code, floors_count, basement_levels,
	       ST_AsGeoJSON(footprint_geo), ST_AsGeoJSON(centroid_geo), elevation_meters,
	       primary_use, access_clearance, contact_info, emergency_plan, notes,
	       created_at, updated_at FROM buildings`
	args := []interface{}{}
	if campusID != "" {
		q += " WHERE campus_id = $1 ORDER BY name"
		args = append(args, campusID)
	} else {
		q += " ORDER BY campus_id, name"
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []Building
	for rows.Next() {
		var b Building
		var fp, cent, contact, emergency, notes sql.NullString
		if err := rows.Scan(&b.ID, &b.CampusID, &b.Name, &b.BuildingCode, &b.FloorsCount, &b.BasementLevels,
			&fp, &cent, &b.ElevationMeters, &b.PrimaryUse, &b.AccessClearance,
			&contact, &emergency, &notes, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		b.ContactInfo = jsonbToMap(contact.String)
		b.EmergencyPlan = jsonbToMap(emergency.String)
		if fp.Valid   { b.FootprintGeo = geoPolygonFromBytes([]byte(fp.String)) }
		if cent.Valid { b.CentroidGeo = geoPointFromBytes([]byte(cent.String)) }
		if notes.Valid { b.Notes = notes.String }
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Floor CRUD
// ---------------------------------------------------------------------------
func (s *Store) UpsertFloor(ctx context.Context, f Floor) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO floors (id, building_id, floor_number, name, is_basement, ceiling_height_m,
			layout_svg_url, perimeter_geo, centroid_geo, access_clearance, notes, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,
			ST_SetSRID(ST_GeomFromGeoJSON($8),4326)::GEOGRAPHY,
			ST_SetSRID(ST_GeomFromGeoJSON($9),4326)::GEOGRAPHY,
			$10,$11,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			building_id=$2, floor_number=$3, name=$4, is_basement=$5, ceiling_height_m=$6,
			layout_svg_url=$7,
			perimeter_geo=ST_SetSRID(ST_GeomFromGeoJSON($8),4326)::GEOGRAPHY,
			centroid_geo=ST_SetSRID(ST_GeomFromGeoJSON($9),4326)::GEOGRAPHY,
			access_clearance=$10, notes=$11, updated_at=NOW()`,
		f.ID, f.BuildingID, f.FloorNumber, f.Name, f.IsBasement, f.CeilingHeightM, f.LayoutSvgURL,
		mustGeoJSON(f.PerimeterGeo), mustGeoJSON(f.CentroidGeo),
		string(f.AccessClearance), f.Notes,
	)
	return err
}

func (s *Store) ListFloors(ctx context.Context, buildingID string) ([]Floor, error) {
	q := `SELECT id, building_id, floor_number, name, is_basement, ceiling_height_m, layout_svg_url,
	       ST_AsGeoJSON(perimeter_geo), ST_AsGeoJSON(centroid_geo),
	       access_clearance, zones_count, cameras_count, notes, created_at, updated_at
	      FROM floors`
	var args []interface{}
	if buildingID != "" {
		q += " WHERE building_id = $1 ORDER BY is_basement DESC, floor_number"
		args = append(args, buildingID)
	} else {
		q += " ORDER BY building_id, is_basement DESC, floor_number"
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []Floor
	for rows.Next() {
		var f Floor
		var perim, cent, notes sql.NullString
		if err := rows.Scan(&f.ID, &f.BuildingID, &f.FloorNumber, &f.Name, &f.IsBasement,
			&f.CeilingHeightM, &f.LayoutSvgURL, &perim, &cent, &f.AccessClearance,
			&f.ZonesCount, &f.CamerasCount, &notes, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		if perim.Valid { f.PerimeterGeo = geoPolygonFromBytes([]byte(perim.String)) }
		if cent.Valid  { f.CentroidGeo = geoPointFromBytes([]byte(cent.String)) }
		if notes.Valid { f.Notes = notes.String }
		out = append(out, f)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Zone CRUD
// ---------------------------------------------------------------------------
func (s *Store) UpsertZone(ctx context.Context, z Zone) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO zones (id, floor_id, zone_code, name, zone_type,
			polygon_geo, centroid_geo, area_sq_meters, capacity_people, risk_level,
			access_clearance, entry_points, alarm_beacons, notes, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,
			ST_SetSRID(ST_GeomFromGeoJSON($6),4326)::GEOGRAPHY,
			ST_SetSRID(ST_GeomFromGeoJSON($7),4326)::GEOGRAPHY,
			$8,$9,$10,$11,$12::jsonb,$13::jsonb,$14,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			floor_id=$2, zone_code=$3, name=$4, zone_type=$5,
			polygon_geo=ST_SetSRID(ST_GeomFromGeoJSON($6),4326)::GEOGRAPHY,
			centroid_geo=ST_SetSRID(ST_GeomFromGeoJSON($7),4326)::GEOGRAPHY,
			area_sq_meters=$8, capacity_people=$9, risk_level=$10, access_clearance=$11,
			entry_points=$12::jsonb, alarm_beacons=$13::jsonb, notes=$14, updated_at=NOW()`,
		z.ID, z.FloorID, z.ZoneCode, z.Name, string(z.ZoneType),
		mustGeoJSON(z.PolygonGeo), mustGeoJSON(z.CentroidGeo),
		z.AreaSqMeters, z.CapacityPeople, string(z.RiskLevel), string(z.AccessClearance),
		mustJSON(z.EntryPoints), mustJSON(z.AlarmBeacons), z.Notes,
	)
	return err
}

func (s *Store) ListZones(ctx context.Context, floorID string) ([]Zone, error) {
	q := `SELECT id, floor_id, zone_code, name, zone_type,
	       ST_AsGeoJSON(polygon_geo), ST_AsGeoJSON(centroid_geo),
	       area_sq_meters, capacity_people, risk_level, access_clearance,
	       entry_points, alarm_beacons, notes, created_at, updated_at
	      FROM zones`
	var args []interface{}
	if floorID != "" {
		q += " WHERE floor_id = $1 ORDER BY zone_code"
		args = append(args, floorID)
	} else {
		q += " ORDER BY floor_id, zone_code"
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []Zone
	for rows.Next() {
		var z Zone
		var poly, cent, entries, beacons, notes sql.NullString
		if err := rows.Scan(&z.ID, &z.FloorID, &z.ZoneCode, &z.Name, &z.ZoneType,
			&poly, &cent, &z.AreaSqMeters, &z.CapacityPeople, &z.RiskLevel, &z.AccessClearance,
			&entries, &beacons, &notes, &z.CreatedAt, &z.UpdatedAt); err != nil {
			return nil, err
		}
		if poly.Valid  { z.PolygonGeo = geoPolygonFromBytes([]byte(poly.String)) }
		if cent.Valid  { z.CentroidGeo = geoPointFromBytes([]byte(cent.String)) }
		if notes.Valid { z.Notes = notes.String }
		z.EntryPoints = jsonbToArray(entries.String)
		z.AlarmBeacons = jsonbToArray(beacons.String)
		out = append(out, z)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Camera Topology (extended cameras CRUD)
// ---------------------------------------------------------------------------
func (s *Store) UpsertCameraTopology(ctx context.Context, c CameraTopology) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cameras (id, name, location, rtsp_url, enabled,
			campus_id, building_id, floor_id, zone_id, mount_type,
			position_geo, view_polygon_geo, field_of_view_deg, azimuth_deg, altitude_meters,
			camera_model, firmware_version, ip_address, mac_address, capabilities, maintenance_schedule,
			created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,
			ST_SetSRID(ST_GeomFromGeoJSON($11),4326)::GEOGRAPHY,
			ST_SetSRID(ST_GeomFromGeoJSON($12),4326)::GEOGRAPHY,
			$13,$14,$15,$16,$17,$18::inet,$19::macaddr,$20::jsonb,$21::jsonb,
			NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			name=$2, location=$3, rtsp_url=$4, enabled=$5,
			campus_id=$6, building_id=$7, floor_id=$8, zone_id=$9, mount_type=$10,
			position_geo=ST_SetSRID(ST_GeomFromGeoJSON($11),4326)::GEOGRAPHY,
			view_polygon_geo=ST_SetSRID(ST_GeomFromGeoJSON($12),4326)::GEOGRAPHY,
			field_of_view_deg=$13, azimuth_deg=$14, altitude_meters=$15,
			camera_model=$16, firmware_version=$17, ip_address=$18::inet,
			mac_address=$19::macaddr, capabilities=$20::jsonb,
			maintenance_schedule=$21::jsonb, updated_at=NOW()`,
		c.ID, c.Name, c.Location, c.RTSPURL, c.Enabled,
		c.CampusID, c.BuildingID, c.FloorID, c.ZoneID, c.MountType,
		mustGeoJSON(c.PositionGeo), mustGeoJSON(c.ViewPolygonGeo),
		c.FieldOfViewDeg, c.AzimuthDeg, c.AltitudeMeters,
		c.CameraModel, c.FirmwareVersion, c.IPAddress, c.MACAddress,
		mustJSON(c.Capabilities), mustJSON(c.MaintenanceSchedule),
	)
	return err
}

func (s *Store) GetCameraTopology(ctx context.Context, id string) (*CameraTopology, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, location, rtsp_url, enabled,
		       campus_id, building_id, floor_id, zone_id, mount_type,
		       ST_AsGeoJSON(position_geo), ST_AsGeoJSON(view_polygon_geo),
		       field_of_view_deg, azimuth_deg, altitude_meters,
		       camera_model, firmware_version, ip_address::text, mac_address::text,
		       capabilities, maintenance_schedule, created_at, updated_at
		FROM cameras WHERE id = $1`, id)
	var c CameraTopology
	var pos, view, caps, msched, ip, mac sql.NullString
	if err := row.Scan(&c.ID, &c.Name, &c.Location, &c.RTSPURL, &c.Enabled,
		&c.CampusID, &c.BuildingID, &c.FloorID, &c.ZoneID, &c.MountType,
		&pos, &view, &c.FieldOfViewDeg, &c.AzimuthDeg, &c.AltitudeMeters,
		&c.CameraModel, &c.FirmwareVersion, &ip, &mac,
		&caps, &msched, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) { return nil, nil }
		return nil, err
	}
	c.Capabilities = jsonbToMap(caps.String)
	c.MaintenanceSchedule = jsonbToMap(msched.String)
	if pos.Valid  { c.PositionGeo = geoPointFromBytes([]byte(pos.String)) }
	if view.Valid { c.ViewPolygonGeo = geoPolygonFromBytes([]byte(view.String)) }
	if ip.Valid   { c.IPAddress = ip.String }
	if mac.Valid  { c.MACAddress = mac.String }
	return &c, nil
}

func (s *Store) CamerasNearby(ctx context.Context, lat, lon float64, radiusMeters int) ([]CameraTopology, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.name, c.location, c.rtsp_url, c.enabled,
		       c.campus_id, c.building_id, c.floor_id, c.zone_id, c.mount_type,
		       ST_AsGeoJSON(c.position_geo), ST_AsGeoJSON(c.view_polygon_geo),
		       c.field_of_view_deg, c.azimuth_deg, c.altitude_meters,
		       c.camera_model, c.firmware_version, c.ip_address::text, c.mac_address::text,
		       c.capabilities, c.maintenance_schedule, c.created_at, c.updated_at
		FROM cameras c
		WHERE c.enabled
		  AND ST_DWithin(c.position_geo, ST_SetSRID(ST_MakePoint($1,$2),4326)::GEOGRAPHY, $3)
		ORDER BY ST_Distance(c.position_geo, ST_SetSRID(ST_MakePoint($1,$2),4326)::GEOGRAPHY) ASC`,
		lon, lat, radiusMeters,
	)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []CameraTopology
	for rows.Next() {
		var c CameraTopology
		var pos, view, caps, msched, ip, mac sql.NullString
		if err := rows.Scan(&c.ID, &c.Name, &c.Location, &c.RTSPURL, &c.Enabled,
			&c.CampusID, &c.BuildingID, &c.FloorID, &c.ZoneID, &c.MountType,
			&pos, &view, &c.FieldOfViewDeg, &c.AzimuthDeg, &c.AltitudeMeters,
			&c.CameraModel, &c.FirmwareVersion, &ip, &mac,
			&caps, &msched, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Capabilities = jsonbToMap(caps.String)
		c.MaintenanceSchedule = jsonbToMap(msched.String)
		if pos.Valid  { c.PositionGeo = geoPointFromBytes([]byte(pos.String)) }
		if view.Valid { c.ViewPolygonGeo = geoPolygonFromBytes([]byte(view.String)) }
		if ip.Valid   { c.IPAddress = ip.String }
		if mac.Valid  { c.MACAddress = mac.String }
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ZoneCoverage(ctx context.Context) ([]map[string]interface{}, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT z.id, z.zone_code, z.name, z.zone_type, z.risk_level, z.access_clearance,
		       z.area_sq_meters, fl.name AS floor_name, fl.floor_number,
		       bld.name AS building_name, camp.name AS campus_name,
		       (SELECT COUNT(*) FROM cameras cam WHERE cam.zone_id = z.id AND cam.enabled) AS active_cameras,
		       (SELECT COUNT(*) FROM cameras cam WHERE cam.zone_id = z.id) AS total_cameras,
		       ST_AsGeoJSON(z.polygon_geo) AS polygon_geojson,
		       ST_AsGeoJSON(z.centroid_geo) AS centroid_geojson
		FROM zones z
		JOIN floors    fl   ON fl.id   = z.floor_id
		JOIN buildings bld  ON bld.id  = fl.building_id
		JOIN campuses  camp ON camp.id = bld.campus_id
		ORDER BY camp.name, bld.name, fl.floor_number, z.zone_code`)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []map[string]interface{}
	for rows.Next() {
		cols, _ := rows.Columns()
		ptrs := make([]interface{}, len(cols))
		for i := range ptrs { ptrs[i] = new(interface{}) }
		if err := rows.Scan(ptrs...); err != nil { return nil, err }
		row := map[string]interface{}{}
		for i, c := range cols { row[c] = *(ptrs[i]).(*interface{}) }
		out = append(out, row)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------
func mustJSON(v interface{}) []byte {
	if v == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func mustGeoJSON(v interface{}) []byte {
	switch t := v.(type) {
	case *GeoPoint:
		if t == nil { return nil }
		p := geom.NewPointFlat(geom.XY, []float64{t.Lon, t.Lat}).SetSRID(4326)
		b, _ := geojson.Marshal(p)
		return b
	case *GeoPolygon:
		if t == nil { return nil }
		coords := make([][]geom.Coord, 0, len(t.Rings))
		for _, ring := range t.Rings {
			cr := make([]geom.Coord, 0, len(ring))
			for _, p := range ring {
				cr = append(cr, geom.Coord{p.Lon, p.Lat})
			}
			coords = append(coords, cr)
		}
		poly := geom.NewPolygon(geom.XY).MustSetCoords(coords).SetSRID(4326)
		b, _ := geojson.Marshal(poly)
		return b
	}
	return nil
}

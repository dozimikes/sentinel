BEGIN;

CREATE EXTENSION IF NOT EXISTS "postgis";
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- =========================================================================
-- CAMPUS TOPOLOGY: Building → Floor → Zone → Camera
-- =========================================================================

CREATE TABLE IF NOT EXISTS campuses (
    id               TEXT PRIMARY KEY,
    name             TEXT        NOT NULL,
    country_code     TEXT        NOT NULL DEFAULT 'NG',
    timezone         TEXT        NOT NULL DEFAULT 'Africa/Lagos',
    operating_hours  JSONB       NOT NULL DEFAULT '{}'::jsonb,
    perimeter_geo    GEOGRAPHY(MultiPolygon, 4326),
    centroid_geo     GEOGRAPHY(Point, 4326),
    address          TEXT,
    security_level   TEXT        NOT NULL DEFAULT 'RESTRICTED'
                              CHECK (security_level IN ('UNCLASSIFIED','RESTRICTED','CONFIDENTIAL','SECRET','TOP_SECRET')),
    metadata         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_campuses_perimeter_spatial ON campuses USING GIST (perimeter_geo);
CREATE INDEX IF NOT EXISTS idx_campuses_centroid_spatial ON campuses USING GIST (centroid_geo);
CREATE INDEX IF NOT EXISTS idx_campuses_security ON campuses (security_level);

-- -------------------------------------------------------------------------
-- BUILDINGS
-- -------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS buildings (
    id               TEXT PRIMARY KEY,
    campus_id        TEXT        NOT NULL REFERENCES campuses(id) ON DELETE CASCADE,
    name             TEXT        NOT NULL,
    building_code    TEXT        NOT NULL UNIQUE,
    floors_count     INTEGER     NOT NULL DEFAULT 1 CHECK (floors_count > 0),
    basement_levels  INTEGER     NOT NULL DEFAULT 0 CHECK (basement_levels >= 0),
    footprint_geo    GEOGRAPHY(Polygon, 4326),
    centroid_geo     GEOGRAPHY(Point, 4326),
    elevation_meters NUMERIC(8,2) DEFAULT 0,
    primary_use      TEXT        NOT NULL DEFAULT 'general'
                              CHECK (primary_use IN ('administration','barracks','command','dormitory','general','hangar','laboratory','mess','medical','storage','training','warehouse')),
    access_clearance TEXT        NOT NULL DEFAULT 'UNCLASSIFIED'
                              CHECK (access_clearance IN ('UNCLASSIFIED','RESTRICTED','CONFIDENTIAL','SECRET','TOP_SECRET')),
    contact_info     JSONB       NOT NULL DEFAULT '{}'::jsonb,
    emergency_plan   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    notes            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_buildings_campus ON buildings (campus_id);
CREATE INDEX IF NOT EXISTS idx_buildings_footprint_spatial ON buildings USING GIST (footprint_geo);
CREATE INDEX IF NOT EXISTS idx_buildings_centroid_spatial ON buildings USING GIST (centroid_geo);
CREATE INDEX IF NOT EXISTS idx_buildings_clearance ON buildings (access_clearance);

-- -------------------------------------------------------------------------
-- FLOORS
-- -------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS floors (
    id               TEXT PRIMARY KEY,
    building_id      TEXT        NOT NULL REFERENCES buildings(id) ON DELETE CASCADE,
    floor_number     INTEGER     NOT NULL,
    name             TEXT        NOT NULL,
    is_basement      BOOLEAN     NOT NULL DEFAULT FALSE,
    ceiling_height_m NUMERIC(5,2),
    layout_svg_url   TEXT,
    perimeter_geo    GEOGRAPHY(Polygon, 4326),
    centroid_geo     GEOGRAPHY(Point, 4326),
    access_clearance TEXT        NOT NULL DEFAULT 'UNCLASSIFIED'
                              CHECK (access_clearance IN ('UNCLASSIFIED','RESTRICTED','CONFIDENTIAL','SECRET','TOP_SECRET')),
    zones_count      INTEGER     NOT NULL DEFAULT 0,
    cameras_count    INTEGER     NOT NULL DEFAULT 0,
    notes            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (building_id, floor_number)
);

CREATE INDEX IF NOT EXISTS idx_floors_building ON floors (building_id);
CREATE INDEX IF NOT EXISTS idx_floors_perimeter_spatial ON floors USING GIST (perimeter_geo);
CREATE INDEX IF NOT EXISTS idx_floors_centroid_spatial ON floors USING GIST (centroid_geo);
CREATE INDEX IF NOT EXISTS idx_floors_clearance ON floors (access_clearance);

-- -------------------------------------------------------------------------
-- ZONES (sub-divisions of a floor — rooms, corridors, perimeter strips)
-- -------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS zones (
    id               TEXT PRIMARY KEY,
    floor_id         TEXT        NOT NULL REFERENCES floors(id) ON DELETE CASCADE,
    zone_code        TEXT        NOT NULL,
    name             TEXT        NOT NULL,
    zone_type        TEXT        NOT NULL DEFAULT 'room'
                              CHECK (zone_type IN ('room','corridor','stairwell','elevator','perimeter','entrance','exit','rooftop','parking','loading_dock','secure_vault','server_room','armory','lab','general')),
    polygon_geo      GEOGRAPHY(Polygon, 4326),
    centroid_geo     GEOGRAPHY(Point, 4326),
    area_sq_meters   NUMERIC(10,2),
    capacity_people  INTEGER,
    risk_level       TEXT        NOT NULL DEFAULT 'low'
                              CHECK (risk_level IN ('low','medium','high','critical')),
    access_clearance TEXT        NOT NULL DEFAULT 'UNCLASSIFIED'
                              CHECK (access_clearance IN ('UNCLASSIFIED','RESTRICTED','CONFIDENTIAL','SECRET','TOP_SECRET')),
    entry_points     JSONB       NOT NULL DEFAULT '[]'::jsonb,
    alarm_beacons    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    notes            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (floor_id, zone_code)
);

CREATE INDEX IF NOT EXISTS idx_zones_floor ON zones (floor_id);
CREATE INDEX IF NOT EXISTS idx_zones_polygon_spatial ON zones USING GIST (polygon_geo);
CREATE INDEX IF NOT EXISTS idx_zones_centroid_spatial ON zones USING GIST (centroid_geo);
CREATE INDEX IF NOT EXISTS idx_zones_risk ON zones (risk_level);
CREATE INDEX IF NOT EXISTS idx_zones_clearance ON zones (access_clearance);

-- =========================================================================
-- CAMERAS — extended with topology foreign keys + spatial location
-- =========================================================================
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS campus_id   TEXT REFERENCES campuses(id) ON DELETE SET NULL;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS building_id TEXT REFERENCES buildings(id) ON DELETE SET NULL;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS floor_id    TEXT REFERENCES floors(id) ON DELETE SET NULL;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS zone_id     TEXT REFERENCES zones(id) ON DELETE SET NULL;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS mount_type  TEXT DEFAULT 'fixed'
                          CHECK (mount_type IN ('fixed','ptz','dome','bullet','c_mount','fisheye','thermal','multisensor'));
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS position_geo GEOGRAPHY(Point, 4326);
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS view_polygon_geo GEOGRAPHY(Polygon, 4326);
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS field_of_view_deg INTEGER DEFAULT 90 CHECK (field_of_view_deg > 0 AND field_of_view_deg <= 360);
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS azimuth_deg       INTEGER DEFAULT 0 CHECK (azimuth_deg >= 0 AND azimuth_deg < 360);
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS altitude_meters   NUMERIC(6,2) DEFAULT 0;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS camera_model      TEXT;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS firmware_version  TEXT;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS ip_address        INET;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS mac_address       MACADDR;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS capabilities      JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE cameras
    ADD COLUMN IF NOT EXISTS maintenance_schedule JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS idx_cameras_campus   ON cameras (campus_id);
CREATE INDEX IF NOT EXISTS idx_cameras_building ON cameras (building_id);
CREATE INDEX IF NOT EXISTS idx_cameras_floor    ON cameras (floor_id);
CREATE INDEX IF NOT EXISTS idx_cameras_zone     ON cameras (zone_id);
CREATE INDEX IF NOT EXISTS idx_cameras_position_spatial ON cameras USING GIST (position_geo);
CREATE INDEX IF NOT EXISTS idx_cameras_view_spatial     ON cameras USING GIST (view_polygon_geo);

-- =========================================================================
-- TOPOLOGY TRIGGERS — maintain denormalized counts in floors
-- =========================================================================
CREATE OR REPLACE FUNCTION tg_update_floor_counters() RETURNS TRIGGER AS $$
BEGIN
    IF TG_OP = 'INSERT' OR (TG_OP = 'UPDATE' AND NEW.floor_id IS DISTINCT FROM OLD.floor_id) THEN
        IF TG_OP = 'UPDATE' AND OLD.floor_id IS NOT NULL THEN
            UPDATE floors SET cameras_count = GREATEST(cameras_count - 1, 0) WHERE id = OLD.floor_id;
        END IF;
        IF NEW.floor_id IS NOT NULL THEN
            UPDATE floors SET cameras_count = cameras_count + 1 WHERE id = NEW.floor_id;
        END IF;
    ELSIF TG_OP = 'DELETE' AND OLD.floor_id IS NOT NULL THEN
        UPDATE floors SET cameras_count = GREATEST(cameras_count - 1, 0) WHERE id = OLD.floor_id;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_floor_camera_counter ON cameras;
CREATE TRIGGER trg_floor_camera_counter
AFTER INSERT OR UPDATE OR DELETE ON cameras
FOR EACH ROW EXECUTE FUNCTION tg_update_floor_counters();

CREATE OR REPLACE FUNCTION tg_update_floor_zone_counter() RETURNS TRIGGER AS $$
BEGIN
    IF TG_OP = 'INSERT' OR (TG_OP = 'UPDATE' AND NEW.floor_id IS DISTINCT FROM OLD.floor_id) THEN
        IF TG_OP = 'UPDATE' AND OLD.floor_id IS NOT NULL THEN
            UPDATE floors SET zones_count = GREATEST(zones_count - 1, 0) WHERE id = OLD.floor_id;
        END IF;
        IF NEW.floor_id IS NOT NULL THEN
            UPDATE floors SET zones_count = zones_count + 1 WHERE id = NEW.floor_id;
        END IF;
    ELSIF TG_OP = 'DELETE' AND OLD.floor_id IS NOT NULL THEN
        UPDATE floors SET zones_count = GREATEST(zones_count - 1, 0) WHERE id = OLD.floor_id;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_floor_zone_counter ON zones;
CREATE TRIGGER trg_floor_zone_counter
AFTER INSERT OR UPDATE OR DELETE ON zones
FOR EACH ROW EXECUTE FUNCTION tg_update_floor_zone_counter();

-- =========================================================================
-- ANALYTICAL VIEWS
-- =========================================================================
CREATE OR REPLACE VIEW v_camera_topology AS
SELECT
    cam.id          AS camera_id,
    cam.name        AS camera_name,
    cam.mount_type,
    cam.rtsp_url,
    cam.enabled,
    cam.field_of_view_deg,
    cam.azimuth_deg,
    camp.id         AS campus_id,
    camp.name       AS campus_name,
    camp.security_level AS campus_security,
    bld.id          AS building_id,
    bld.name        AS building_name,
    bld.building_code,
    bld.primary_use AS building_usage,
    bld.access_clearance AS building_clearance,
    fl.id           AS floor_id,
    fl.name         AS floor_name,
    fl.floor_number,
    fl.is_basement,
    fl.access_clearance AS floor_clearance,
    z.id            AS zone_id,
    z.name          AS zone_name,
    z.zone_type,
    z.risk_level    AS zone_risk,
    z.access_clearance AS zone_clearance,
    ST_Y(cam.position_geo::geometry) AS camera_latitude,
    ST_X(cam.position_geo::geometry) AS camera_longitude,
    cam.altitude_meters
FROM cameras cam
LEFT JOIN campuses  camp ON camp.id = cam.campus_id
LEFT JOIN buildings bld  ON bld.id  = cam.building_id
LEFT JOIN floors    fl   ON fl.id   = cam.floor_id
LEFT JOIN zones     z    ON z.id    = cam.zone_id;

CREATE OR REPLACE VIEW v_zone_coverage AS
SELECT
    z.id            AS zone_id,
    z.zone_code,
    z.name          AS zone_name,
    z.zone_type,
    z.risk_level,
    z.access_clearance,
    z.area_sq_meters,
    fl.name         AS floor_name,
    fl.floor_number,
    bld.name        AS building_name,
    camp.name       AS campus_name,
    (SELECT COUNT(*) FROM cameras cam WHERE cam.zone_id = z.id AND cam.enabled) AS active_cameras,
    (SELECT COUNT(*) FROM cameras cam WHERE cam.zone_id = z.id) AS total_cameras,
    ST_AsGeoJSON(z.polygon_geo) AS polygon_geojson,
    ST_AsGeoJSON(z.centroid_geo) AS centroid_geojson
FROM zones z
JOIN floors    fl   ON fl.id   = z.floor_id
JOIN buildings bld  ON bld.id  = fl.building_id
JOIN campuses  camp ON camp.id = bld.campus_id;

CREATE OR REPLACE VIEW v_cameras_in_zone AS
SELECT
    z.id AS zone_id,
    ST_AsGeoJSON(z.polygon_geo) AS zone_polygon,
    jsonb_agg(jsonb_build_object(
        'id', cam.id,
        'name', cam.name,
        'position', ST_AsGeoJSON(cam.position_geo),
        'view_polygon', ST_AsGeoJSON(cam.view_polygon_geo),
        'fov', cam.field_of_view_deg,
        'azimuth', cam.azimuth_deg,
        'enabled', cam.enabled,
        'mount_type', cam.mount_type
    ) ORDER BY cam.name) AS cameras
FROM zones z
JOIN cameras cam
  ON ST_Intersects(z.polygon_geo, cam.position_geo)
  OR cam.zone_id = z.id
GROUP BY z.id, z.polygon_geo;

-- =========================================================================
-- SPATIAL UTILITY: find cameras within R meters of a geo point
-- =========================================================================
CREATE OR REPLACE FUNCTION cameras_nearby(
    lat DOUBLE PRECISION,
    lon DOUBLE PRECISION,
    radius_meters INTEGER
) RETURNS TABLE (
    camera_id TEXT,
    camera_name TEXT,
    distance_meters DOUBLE PRECISION,
    geojson TEXT
) AS $$
BEGIN
    RETURN QUERY
    SELECT
        cam.id,
        cam.name,
        ST_Distance(cam.position_geo, ST_SetSRID(ST_MakePoint(lon, lat), 4326)::GEOGRAPHY),
        ST_AsGeoJSON(cam.position_geo)
    FROM cameras cam
    WHERE cam.enabled
      AND ST_DWithin(
            cam.position_geo,
            ST_SetSRID(ST_MakePoint(lon, lat), 4326)::GEOGRAPHY,
            radius_meters
          )
    ORDER BY ST_Distance(
        cam.position_geo,
        ST_SetSRID(ST_MakePoint(lon, lat), 4326)::GEOGRAPHY
    ) ASC;
END;
$$ LANGUAGE plpgsql STABLE;

COMMIT;

-- PostGIS Spatial Schema & Analytics Initialization for Nigeria Tactical Grid
CREATE EXTENSION IF NOT EXISTS postgis;

-- 1. Tactical Breach Audit Logs
CREATE TABLE IF NOT EXISTS tactical_breach_logs (
    id SERIAL PRIMARY KEY,
    asset_id VARCHAR(50) NOT NULL,
    detected_entity VARCHAR(50) NOT NULL,
    confidence_score NUMERIC(5,2) NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- PostGIS geography column storing exact WGS84 coordinates (Lat/Lon)
    coordinates GEOGRAPHY(Point, 4326) NOT NULL,
    metadata JSONB DEFAULT '{}'::jsonb
);

-- Generate a high-performance spatial GiST index
CREATE INDEX IF NOT EXISTS idx_tactical_breach_spatial 
ON tactical_breach_logs USING GIST(coordinates);

-- Index for temporal queries
CREATE INDEX IF NOT EXISTS idx_tactical_breach_time 
ON tactical_breach_logs (captured_at DESC);

-- 2. Macro Anomaly History (Satellite/SAR alerts)
CREATE TABLE IF NOT EXISTS satellite_anomaly_logs (
    id SERIAL PRIMARY KEY,
    source_id VARCHAR(100) NOT NULL,
    sensor_type VARCHAR(50) NOT NULL DEFAULT 'SAR',
    radius_km NUMERIC(6,2) NOT NULL,
    detected_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    center_point GEOGRAPHY(Point, 4326) NOT NULL,
    dispatched_assets JSONB DEFAULT '[]'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_satellite_anomaly_spatial 
ON satellite_anomaly_logs USING GIST(center_point);

-- =========================================================================
-- Analytical Spatial Queries & Views
-- =========================================================================

-- View: Incidents in last 24h with Extracted Coordinates
CREATE OR REPLACE VIEW v_recent_tactical_breaches AS
SELECT 
    id,
    asset_id,
    detected_entity,
    confidence_score,
    captured_at,
    ST_Y(coordinates::geometry) AS latitude,
    ST_X(coordinates::geometry) AS longitude
FROM tactical_breach_logs
WHERE captured_at >= NOW() - INTERVAL '24 hours'
ORDER BY captured_at DESC;

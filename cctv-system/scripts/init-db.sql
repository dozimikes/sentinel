-- SENTINEL CCTV – Database Initialisation
-- Run once against an empty database:
--   psql "$DATABASE_DSN" -f scripts/init-db.sql
-- Idempotent: uses CREATE TABLE IF NOT EXISTS throughout.

BEGIN;

-- ── Extensions ───────────────────────────────────────────────────────────────
CREATE EXTENSION IF NOT EXISTS "pgcrypto"; -- gen_random_uuid()

-- ── Users ─────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL    PRIMARY KEY,
    username      TEXT         NOT NULL UNIQUE,
    password_hash TEXT         NOT NULL,          -- bcrypt hash
    role          TEXT         NOT NULL DEFAULT 'viewer'
                               CHECK (role IN ('admin','operator','viewer')),
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_users_username ON users (username);

-- ── Cameras ───────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS cameras (
    id         TEXT         PRIMARY KEY,          -- operator-assigned slug
    name       TEXT         NOT NULL,
    location   TEXT         NOT NULL DEFAULT '',
    rtsp_url   TEXT         NOT NULL,
    enabled    BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_cameras_enabled ON cameras (enabled);

-- ── Events ────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS events (
    id          BIGSERIAL    PRIMARY KEY,
    camera_id   TEXT         NOT NULL REFERENCES cameras (id) ON DELETE CASCADE,
    event_type  TEXT         NOT NULL,            -- 'motion' | 'ai_detection' | ...
    severity    TEXT         NOT NULL DEFAULT 'low'
                             CHECK (severity IN ('low','medium','high','critical')),
    payload     JSONB        NOT NULL DEFAULT '{}',
    occurred_at TIMESTAMPTZ  NOT NULL,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_events_camera_occurred
    ON events (camera_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_type
    ON events (event_type);

-- ── Recordings ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS recordings (
    id          BIGSERIAL    PRIMARY KEY,
    camera_id   TEXT         NOT NULL REFERENCES cameras (id) ON DELETE CASCADE,
    file_path   TEXT         NOT NULL UNIQUE,
    started_at  TIMESTAMPTZ  NOT NULL,
    ended_at    TIMESTAMPTZ,
    size_bytes  BIGINT       NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_recordings_camera_started
    ON recordings (camera_id, started_at DESC);

-- ── Audit log ─────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS audit_log (
    id          BIGSERIAL    PRIMARY KEY,
    user_id     BIGINT       REFERENCES users (id) ON DELETE SET NULL,
    action      TEXT         NOT NULL,
    resource    TEXT         NOT NULL,
    detail      JSONB        NOT NULL DEFAULT '{}',
    ip_address  INET,
    occurred_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_user      ON audit_log (user_id);
CREATE INDEX IF NOT EXISTS idx_audit_occurred  ON audit_log (occurred_at DESC);

-- ── Default admin user ────────────────────────────────────────────────────────
-- Password: "changeme" (bcrypt cost 12). Change immediately after first login.
-- Generate a new hash with: htpasswd -bnBC 12 "" newpassword | tr -d ':\n'
INSERT INTO users (username, password_hash, role)
VALUES (
    'admin',
    '$2a$12$KiKFvH5X4gK6k.1FfVNAeuTXBNiXhx3sUpCUXb7VF4Bh8LKBSgaK.',
    'admin'
)
ON CONFLICT (username) DO NOTHING;

COMMIT;

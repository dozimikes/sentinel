-- ============================================================================
-- SENTINEL Defense Platform — Sovereign PostgreSQL Database Schema
-- Multi-Zone Isolated Biometrics Vault, Dual-Control RBAC & Model Provenance
-- ============================================================================

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS vector;

-- ─── 0. DEDICATED BIOMETRIC DATA ISOLATION ZONE ──────────────────────────────
-- Isolated schema to restrict vector embedding blast radius from general app data
CREATE SCHEMA IF NOT EXISTS biometrics_vault;

-- ─── 1. OPERATORS (Personnel, Credentials, Clearance & RBAC) ─────────────────
CREATE TABLE IF NOT EXISTS operators (
    id VARCHAR(64) PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    callsign VARCHAR(64) UNIQUE NOT NULL,
    department VARCHAR(255) NOT NULL,
    role VARCHAR(64) NOT NULL,
    clearance VARCHAR(128) NOT NULL,
    cac_id VARCHAR(64) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    is_superuser BOOLEAN DEFAULT FALSE,
    status VARCHAR(32) DEFAULT 'ACTIVE',
    last_active TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 2. DUAL-CONTROL PRIVILEGED ACTION REQUESTS (Two-Man Rule) ───────────────
-- Enforces multi-signature requirement for high-privilege mutations
CREATE TABLE IF NOT EXISTS dual_control_requests (
    id VARCHAR(64) PRIMARY KEY,
    action_type VARCHAR(64) NOT NULL, -- ENROLL_OPERATOR, ALTER_ROLE, ALTER_STATUS, ALTER_RBAC, MUTATE_WATCHLIST
    payload JSONB NOT NULL,
    initiator_callsign VARCHAR(64) NOT NULL,
    initiator_role VARCHAR(64) NOT NULL,
    approver_callsign VARCHAR(64),
    approver_role VARCHAR(64),
    status VARCHAR(32) DEFAULT 'PENDING_APPROVAL', -- PENDING_APPROVAL, APPROVED_EXECUTED, REJECTED, EXPIRED
    reasoning TEXT,
    initiator_signature VARCHAR(255),
    approver_signature VARCHAR(255),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    resolved_at TIMESTAMP WITH TIME ZONE
);

-- ─── 3. ROLE PERMISSIONS MATRIX (Customizable module access rules) ───────────
-- Drop boolean capability columns from the old schema if they exist
-- (the policy engine now handles capabilities in code, not the DB)
DO $$ BEGIN
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_dispose;
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_view_evidence;
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_quarantine;
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_view_raw;
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_manage_users;
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_manage_roles;
    ALTER TABLE role_permissions_matrix DROP COLUMN IF EXISTS can_manage_config;
EXCEPTION WHEN OTHERS THEN NULL;
END $$;

CREATE TABLE IF NOT EXISTS role_permissions_matrix (
    role_id         VARCHAR(64) PRIMARY KEY,
    allowed_modules JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at      TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 4. ISOLATED BIOMETRICS VAULT: WATCHLIST EMBEDDINGS ──────────────────────
CREATE TABLE IF NOT EXISTS biometrics_vault.watchlist_embeddings (
    id VARCHAR(64) PRIMARY KEY,
    target_id VARCHAR(64) NOT NULL,
    callsign VARCHAR(128) NOT NULL,
    threat_level VARCHAR(64) NOT NULL,
    category VARCHAR(128) NOT NULL,
    sector VARCHAR(255) NOT NULL,
    notes TEXT,
    aliases JSONB DEFAULT '[]'::jsonb,
    embedding vector(512) NOT NULL,
    model_version VARCHAR(64) NOT NULL DEFAULT 'arcface-r100-v2.4.0',
    model_weights_digest VARCHAR(128) DEFAULT 'sha256:7fa1e90d8a4c5e3f2b1a',
    enrolled_by VARCHAR(64) NOT NULL,
    enrolled_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    dual_control_request_id VARCHAR(64)
);

CREATE INDEX IF NOT EXISTS idx_biometrics_vault_embedding 
ON biometrics_vault.watchlist_embeddings USING ivfflat (embedding vector_cosine_ops) WITH (lists = 10);

-- Public mirror table for sanitized non-embedding metadata queries
CREATE TABLE IF NOT EXISTS watchlist_targets (
    id VARCHAR(64) PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    threat_level VARCHAR(64) NOT NULL,
    category VARCHAR(128) NOT NULL,
    sector VARCHAR(255) NOT NULL,
    notes TEXT,
    aliases JSONB DEFAULT '[]'::jsonb,
    photo_b64 TEXT,
    status VARCHAR(64) DEFAULT 'ACTIVE_WARRANT',
    model_version VARCHAR(64) DEFAULT 'arcface-r100-v2.4.0',
    enrolled_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 5. BIOMETRIC CANDIDATE QUEUE (With Model & Quality Provenance) ──────────
CREATE TABLE IF NOT EXISTS biometric_candidates (
    id VARCHAR(64) PRIMARY KEY,
    watchlist_id VARCHAR(64),
    alias VARCHAR(255),
    real_name VARCHAR(255),
    photo TEXT,
    score REAL DEFAULT 0.0,
    arcface_score REAL DEFAULT 0.0,
    quality_score REAL DEFAULT 0.85,
    embedding_dims INTEGER DEFAULT 512,
    model_version VARCHAR(64) DEFAULT 'arcface-r100-v2.4.0',
    model_weights_digest VARCHAR(128) DEFAULT 'sha256:7fa1e90d8a4c5e3f2b1a',
    calibration_mode VARCHAR(64) DEFAULT 'TRIAGE_BALANCED',
    liveness_score REAL DEFAULT 0.0,
    liveness_passed BOOLEAN DEFAULT TRUE,
    quality_tier VARCHAR(64) DEFAULT 'TIER_1_OPTIMAL',
    demographic_group VARCHAR(128),
    zone VARCHAR(255),
    last_seen TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    last_seen_camera VARCHAR(255),
    phone VARCHAR(64),
    corroborating_signals JSONB DEFAULT '[]'::jsonb,
    disposition VARCHAR(64) DEFAULT 'PENDING_REVIEW',
    autonomy_class VARCHAR(128) DEFAULT 'Class B — Investigative (§4.5a)',
    wanted_for VARCHAR(255),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 6. TAMPER-EVIDENT CHAINED DISPOSITION AUDIT LOG ─────────────────────────
CREATE TABLE IF NOT EXISTS disposition_audit_log (
    id SERIAL PRIMARY KEY,
    candidate_id VARCHAR(64) NOT NULL,
    action VARCHAR(64) NOT NULL,
    operator_id VARCHAR(64) NOT NULL,
    model_version VARCHAR(64) DEFAULT 'arcface-r100-v2.4.0',
    reasoning TEXT,
    prev_event_hash VARCHAR(64) DEFAULT '0000000000000000000000000000000000000000000000000000000000000000',
    event_hash VARCHAR(64) NOT NULL,
    signature_kid VARCHAR(64) DEFAULT 'ed25519_rot_kid_7fa1',
    timestamp TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 7. TACTICAL CASES ────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS cases (
    id VARCHAR(64) PRIMARY KEY,
    title VARCHAR(255) NOT NULL,
    severity VARCHAR(32) NOT NULL,
    status VARCHAR(32) NOT NULL,
    zone VARCHAR(255) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 8. IPSEC ESP SECURITY ASSOCIATIONS (Red/Black Gateway) ──────────────────
CREATE TABLE IF NOT EXISTS ipsec_security_associations (
    spi VARCHAR(32) PRIMARY KEY, -- Hex string SPI (32-bit identifier)
    tunnel_name VARCHAR(128) NOT NULL,
    src_endpoint VARCHAR(128) NOT NULL,
    dst_endpoint VARCHAR(128) NOT NULL,
    cipher_suite VARCHAR(64) DEFAULT 'AES-GCM-256',
    seq_number BIGINT DEFAULT 1,
    status VARCHAR(32) DEFAULT 'ACTIVE', -- ACTIVE, RENEWING, EXPIRED, TERMINATED
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 9. ETSI TS 102 232-1 LAWFUL INTERCEPT WARRANTS (HI1 Interface) ─────────
CREATE TABLE IF NOT EXISTS lawful_intercept_warrants (
    liid VARCHAR(64) PRIMARY KEY, -- Lawful Interception ID
    target_id VARCHAR(64) NOT NULL,
    target_name VARCHAR(255) NOT NULL,
    phone VARCHAR(64) NOT NULL,
    imsi VARCHAR(64),
    imei VARCHAR(64),
    warrant_ref VARCHAR(128) NOT NULL, -- Court warrant / reference ID
    court_jurisdiction VARCHAR(255) NOT NULL,
    issuing_authority VARCHAR(255) NOT NULL,
    authorized_by VARCHAR(64) NOT NULL,
    lawful_basis VARCHAR(128) DEFAULT 'NATIONAL_SECURITY_DEFENSE',
    intercept_type VARCHAR(64) DEFAULT 'ALL', -- ALL, IRI_ONLY, CC_ONLY
    status VARCHAR(32) DEFAULT 'ACTIVE', -- ACTIVE, EXPIRED, REVOKED, COMPLETED
    issued_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 10. ETSI TS 102 232-2 INTERCEPT RELATED INFORMATION (HI2 IRI Metadata) ──
CREATE TABLE IF NOT EXISTS lawful_intercept_iri_records (
    id VARCHAR(64) PRIMARY KEY,
    liid VARCHAR(64) NOT NULL REFERENCES lawful_intercept_warrants(liid) ON DELETE CASCADE,
    correlation_id VARCHAR(64) NOT NULL,
    event_type VARCHAR(64) NOT NULL, -- CALL_ATTEMPT, CALL_ESTABLISHED, CALL_DISCONNECTED, LOCATION_UPDATE, SMS
    source_msisdn VARCHAR(64) NOT NULL,
    dest_msisdn VARCHAR(64) NOT NULL,
    imsi VARCHAR(64),
    imei VARCHAR(64),
    cell_cgi VARCHAR(128),
    duration_seconds INT DEFAULT 0,
    asn1_der_hex TEXT,
    delivery_status VARCHAR(32) DEFAULT 'DELIVERED_LEMF_HI2',
    timestamp TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 11. ETSI TS 102 232-1 CONTENT OF COMMUNICATION (HI3 CC Payloads) ────────
CREATE TABLE IF NOT EXISTS lawful_intercept_cc_records (
    id VARCHAR(64) PRIMARY KEY,
    liid VARCHAR(64) NOT NULL REFERENCES lawful_intercept_warrants(liid) ON DELETE CASCADE,
    correlation_id VARCHAR(64) NOT NULL,
    payload_direction VARCHAR(16) NOT NULL, -- MO (Mobile Originated) / MT (Mobile Terminated)
    media_type VARCHAR(32) DEFAULT 'VOICE_PCM_G711',
    duration_seconds INT DEFAULT 0,
    encrypted_payload_b64 TEXT,
    icv_tag VARCHAR(64),
    transcript_decrypted TEXT,
    delivery_status VARCHAR(32) DEFAULT 'STREAMED_LEMF_HI3',
    timestamp TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 12. NDPA 2023 RETENTION & CRYPTOGRAPHIC SHREDDING LEDGER ────────────────
CREATE TABLE IF NOT EXISTS ndpa_retention_ledger (
    data_id VARCHAR(64) PRIMARY KEY,
    data_type VARCHAR(64) NOT NULL, -- BIOMETRIC_PROBE, WATCHLIST_PROFILE, INTERCEPT_RECORD, EVIDENCE_ENVELOPE
    lawful_basis VARCHAR(128) NOT NULL,
    geofence_zone VARCHAR(128) NOT NULL,
    geofence_compliant BOOLEAN DEFAULT TRUE,
    minimization_applied BOOLEAN DEFAULT TRUE,
    retention_period_days INT NOT NULL,
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    status VARCHAR(32) DEFAULT 'ACTIVE_SECURED', -- ACTIVE_SECURED, PENDING_SHRED, SHREDDED_COMPLIANT, ARCHIVED_LEGAL_HOLD
    shredded_at TIMESTAMP WITH TIME ZONE,
    shred_proof VARCHAR(255),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- ─── 13. NDPA 2023 DATA SUBJECT ACCESS & ERASURE REQUESTS (Section 34) ──────
CREATE TABLE IF NOT EXISTS ndpa_sar_requests (
    request_id VARCHAR(64) PRIMARY KEY,
    subject_identifier VARCHAR(128) NOT NULL,
    request_type VARCHAR(32) NOT NULL, -- ACCESS_REQUEST, ERASURE_REQUEST, RECTIFICATION
    status VARCHAR(32) DEFAULT 'SUBMITTED', -- SUBMITTED, UNDER_REVIEW, APPROVED_EXECUTED, REJECTED_EXEMPTION
    exemption_reason VARCHAR(255),
    initiated_by VARCHAR(64) NOT NULL,
    reviewed_by VARCHAR(64),
    audit_hash VARCHAR(255),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    resolved_at TIMESTAMP WITH TIME ZONE
);

-- ============================================================================
-- SEED INITIAL DATA (Nigerian Sovereign Structure & Defense Roles)
-- ============================================================================

-- Seed Default RBAC Matrix (allowed_modules only — capabilities handled in policy_engine.py)
INSERT INTO role_permissions_matrix (role_id, allowed_modules) VALUES
    ('SUPERUSER',                   '["geo", "ai_face", "biometrics", "graph", "evidence", "fleet", "comms", "verifier", "local_match", "alerts", "settings"]'::jsonb),
    ('COMMANDER',                   '["geo", "ai_face", "biometrics", "graph", "evidence", "fleet", "comms", "verifier", "local_match", "alerts", "settings"]'::jsonb),
    ('INTELLIGENCE_ANALYST',        '["geo", "ai_face", "biometrics", "graph", "evidence", "comms", "verifier", "local_match", "alerts"]'::jsonb),
    ('FACIAL_RECOGNITION_REVIEWER', '["ai_face", "biometrics", "evidence", "local_match"]'::jsonb),
    ('AI_ADMINISTRATOR',            '["settings", "ai_face", "fleet", "comms", "evidence", "verifier"]'::jsonb),
    ('SECURITY_AUDITOR',            '["evidence", "verifier", "graph"]'::jsonb)
ON CONFLICT (role_id) DO UPDATE SET
    allowed_modules = EXCLUDED.allowed_modules,
    updated_at      = CURRENT_TIMESTAMP;

-- Seed Initial Superuser (Nigerian Sovereign Command Authority)
INSERT INTO operators (id, name, callsign, department, role, clearance, cac_id, password_hash, is_superuser, status)
VALUES (
    'OP-ROOT-001',
    'Sovereign Defense Administrator',
    'SUPERUSER',
    'Defense Headquarters — Joint Intelligence Operations',
    'SUPERUSER',
    'TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY',
    'MOD-CAC-ROOT-001',
    '$2b$12$4Z1z8eZ7P6U1E7sP/8CqMeT4s6LgI6b4O2Q7s7F1Y5H9J3K1L3M4N',
    TRUE,
    'ACTIVE'
) ON CONFLICT (callsign) DO NOTHING;

-- Seed Default Active Lawful Intercept Warrant (National Security Defense Authority)
INSERT INTO lawful_intercept_warrants (
    liid, target_id, target_name, phone, imsi, imei, warrant_ref, court_jurisdiction,
    issuing_authority, authorized_by, lawful_basis, intercept_type, status, expires_at
) VALUES (
    'LIID-NG-FCT-2026-0814-01',
    'TGT-9042',
    'POI-ALPHA-7 (Bello Turji)',
    '+234-803-914-8821',
    '621200948192841',
    '864920049281920',
    'FHC/ABJ/CR/2026/891',
    'Federal High Court of Nigeria — Abuja Judicial Division',
    'Office of the National Security Adviser (ONSA)',
    'COMMANDER-ALPHA',
    'LEGAL_WARRANT_INTERCEPT_REG_2019',
    'ALL',
    'ACTIVE',
    CURRENT_TIMESTAMP + INTERVAL '90 days'
) ON CONFLICT (liid) DO NOTHING;

-- Seed Default Red/Black IPsec Tunnel SA
INSERT INTO ipsec_security_associations (
    spi, tunnel_name, src_endpoint, dst_endpoint, cipher_suite, seq_number, status
) VALUES (
    '0xA9F42B10',
    'UAV-WINGLOONG-01 -> SOVEREIGN-CORE-GATEWAY',
    '10.200.1.45 (Red Edge Sensor)',
    '197.210.88.12 (Black WAN Ingress)',
    'AES-GCM-256 (RFC 4303 Tunnel Mode)',
    14892,
    'ACTIVE'
) ON CONFLICT (spi) DO NOTHING;


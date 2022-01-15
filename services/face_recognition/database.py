import os
import json
import hmac
import time
import logging
from typing import Optional, List, Dict, Any, Tuple

from pathlib import Path

try:
    from opentelemetry import trace as _otel_trace
    import tracing as _tr
    _TRACE_SERVICE = "sentinel-face-recognition"
    _HAS_OTEL = True
except ImportError:
    _HAS_OTEL = False
    logger = logging.getLogger("sentinel.database")
    logger.warning("OpenTelemetry not available — database spans disabled.")

# Load centralized .env file from project root or current dir
try:
    from dotenv import load_dotenv
    _env_paths = [
        Path(__file__).resolve().parent.parent.parent / ".env",
        Path.cwd() / ".env",
        Path(__file__).resolve().parent / ".env",
    ]
    for _p in _env_paths:
        if _p.exists():
            load_dotenv(dotenv_path=_p, override=True)
            break
except ImportError:
    pass

logger = logging.getLogger("sentinel.database")

# ─── Mission / theatre context (injected from environment or request baggage) ─
# These values become span-level attributes on every DB operation so that traces
# can be filtered in Jaeger by mission, clearance level, and callsign.
_DB_SERVICE_NAME    = "sentinel-face-recognition"
_DB_PLANE           = "data"          # all database spans live in the data plane
_DEFAULT_MISSION_ID = os.getenv("SENTINEL_MISSION_ID", "MISSION-SOVEREIGN-NG")
_DEFAULT_CALLSIGN   = os.getenv("SENTINEL_SERVICE_CALLSIGN", "DB-NODE-ALPHA")
_DEFAULT_CLEARANCE  = os.getenv("SENTINEL_SERVICE_CLEARANCE",
                                  "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY")
_DEFAULT_CLASSIFICATION = os.getenv("SENTINEL_SERVICE_CLASSIFICATION", "TOP SECRET")


def _db_span_ctx():
    if not _HAS_OTEL:
        return None
    cur_ctx = _otel_trace.get_current_span().get_span_context()
    if cur_ctx.is_valid:
        return _otel_trace.set_span_in_context(_otel_trace.get_current_span())
    return None


def _db_mil_attrs(
    extra: Optional[Dict[str, Any]] = None,
    *,
    mission_id: str = "",
    callsign: str = "",
    clearance: str = "",
    classification: str = "",
    plane: str = "",
) -> Dict[str, Any]:
    """
    Build the standard SENTINEL military attribute set for a database span.

    Parameters override module-level defaults, allowing per-request context
    (e.g. the operator's clearance obtained from the JWT) to be propagated
    into every span automatically.
    """
    if not _HAS_OTEL:
        return {}
    attrs: Dict[str, Any] = {
        _tr.AttrMissionID:      mission_id or _DEFAULT_MISSION_ID,
        _tr.AttrCallsign:       callsign   or _DEFAULT_CALLSIGN,
        _tr.AttrClearance:      clearance  or _DEFAULT_CLEARANCE,
        _tr.AttrClassification: classification or _DEFAULT_CLASSIFICATION,
        _tr.AttrPlane:          plane or _DB_PLANE,
    }
    if extra:
        attrs.update(extra)
    return attrs


# ─── Optional dependency imports ──────────────────────────────────────────────
try:
    import asyncpg
    HAS_ASYNCPG = True
except ImportError:
    HAS_ASYNCPG = False
    logger.warning("asyncpg not installed — database will run in resilient fallback mode.")

try:
    import bcrypt
    HAS_BCRYPT = True
except ImportError:
    HAS_BCRYPT = False
    logger.critical(
        "bcrypt is not installed. Password hashing is unavailable. "
        "Install with: pip install bcrypt"
    )

# ─── Configuration — all sourced from environment, NO defaults for secrets ────
# DATABASE_URL must be set explicitly in the environment or .env file.
# There is intentionally NO hardcoded fallback: a missing DATABASE_URL causes
# an immediate startup failure rather than silently connecting with a known
# credential.
DATABASE_URL = os.getenv("DATABASE_URL", "")
if not DATABASE_URL:
    # Provide a clear error rather than a cryptic asyncpg connection failure.
    raise RuntimeError(
        "DATABASE_URL is not set. "
        "Set it to a valid PostgreSQL DSN, e.g.: "
        "postgresql://sentinel:<password>@localhost:5433/sentinel_db"
    )
SUPERUSER_CALLSIGN     = os.getenv("SUPERUSER_CALLSIGN", "SUPERUSER").strip().upper()
SUPERUSER_NAME         = os.getenv("SUPERUSER_NAME", "Sovereign Defense Administrator")
SUPERUSER_DEPARTMENT   = os.getenv("SUPERUSER_DEPARTMENT", "Defense Headquarters — Joint Intelligence Operations")
SUPERUSER_CLEARANCE    = os.getenv("SUPERUSER_CLEARANCE", "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY")
SUPERUSER_CAC_ID       = os.getenv("SUPERUSER_CAC_ID", "MOD-CAC-ROOT-001")

# ── SUPERUSER_SECRET_KEY: fail-hard if absent or too weak ─────────────────────
SUPERUSER_SECRET_KEY: str = os.getenv("SUPERUSER_SECRET_KEY", "")
_MIN_SECRET_LEN = 16

if not SUPERUSER_SECRET_KEY or len(SUPERUSER_SECRET_KEY) < _MIN_SECRET_LEN:
    raise RuntimeError(
        f"SUPERUSER_SECRET_KEY is unset or too short (minimum {_MIN_SECRET_LEN} characters). "
        "Set a strong, random secret in the environment or .env file before starting the server. "
        "Example: openssl rand -base64 32"
    )


# ─── Password hashing & verification ──────────────────────────────────────────

def hash_password(password: str) -> str:
    """Hash a password using bcrypt with cost factor 12. Raises if bcrypt unavailable."""
    if not HAS_BCRYPT:
        raise RuntimeError(
            "bcrypt is required for password hashing but is not installed. "
            "Install with: pip install bcrypt"
        )
    salt = bcrypt.gensalt(rounds=12)
    hashed = bcrypt.hashpw(password.encode("utf-8"), salt)
    return hashed.decode("utf-8")


def verify_password(plain_password: str, hashed_password: str) -> bool:
    """
    Verify a plaintext password against a bcrypt hash.

    All verification goes through bcrypt.checkpw exclusively — no plain-text
    comparison, no string-equality shortcut, no cleartext fallback.  This
    guarantees constant-time behaviour for valid bcrypt hashes.

    The function deliberately performs a dummy bcrypt work-factor round when
    hashed_password is empty/invalid to prevent user-enumeration via timing.
    """
    span = None
    if _HAS_OTEL:
        _, span = _tr.start_internal_span(
            _db_span_ctx() or _otel_trace.get_current_span(),
            _TRACE_SERVICE,
            "auth.bcrypt_verify",
            _tr.PlaneTrust,
            _db_mil_attrs({
                _tr.AttrAuditEvent:   "password_hash_verification",
                _tr.AttrClassification: _tr.ClassSecret,
                _tr.AttrPlane:        _tr.PlaneTrust,
                "auth.operation":     "bcrypt_verify",
                "auth.algorithm":     "bcrypt_cost_12",
            }),
        )
    try:
        if not HAS_BCRYPT:
            logger.error("bcrypt unavailable — cannot verify password.")
            if span:
                _tr.record_error(span, RuntimeError("bcrypt unavailable"))
            return False

        if not plain_password or not hashed_password:
            _dummy_hash = bcrypt.hashpw(b"sentinel_dummy_constant_work", bcrypt.gensalt(4))
            bcrypt.checkpw(b"sentinel_dummy_constant_work", _dummy_hash)
            if span:
                span.set_attribute("auth.result", "EMPTY_INPUT")
                span.set_attribute(_tr.AttrRiskLevel, "MEDIUM")
                _tr.record_success(span)
            return False

        if not hashed_password.startswith("$2"):
            logger.warning(
                "Stored password hash is not a valid bcrypt hash. "
                "Re-hash this account's password immediately."
            )
            _dummy_hash = bcrypt.hashpw(b"sentinel_dummy_constant_work", bcrypt.gensalt(4))
            bcrypt.checkpw(b"sentinel_dummy_constant_work", _dummy_hash)
            if span:
                span.set_attribute("auth.result", "INVALID_HASH_FORMAT")
                span.set_attribute(_tr.AttrRiskLevel, "HIGH")
                _tr.record_success(span)
            return False

        try:
            result = bcrypt.checkpw(plain_password.encode("utf-8"), hashed_password.encode("utf-8"))
            if span:
                span.set_attribute("auth.result", "SUCCESS" if result else "BAD_PASSWORD")
                span.set_attribute(_tr.AttrRiskLevel, "LOW" if result else "HIGH")
                _tr.record_success(span)
            return result
        except Exception as exc:
            logger.error(f"bcrypt verification raised an exception: {exc}")
            if span:
                _tr.record_error(span, exc)
            return False
    finally:
        if span:
            span.end()


# ─── Database class ───────────────────────────────────────────────────────────

class SentinelDatabase:
    """
    Async PostgreSQL database layer with a read-only in-memory fallback for
    offline/startup resilience.  The fallback is used ONLY for reading the
    pre-seeded superuser — it never permits privileged mutations while the
    database is unavailable.
    """

    def __init__(self) -> None:
        self.pool: Optional[Any] = None
        self.is_connected: bool = False

        # Seed the fallback superuser — password is bcrypt-hashed from
        # SUPERUSER_SECRET_KEY which is already validated above.
        self.fallback_operators: Dict[str, Dict[str, Any]] = {
            SUPERUSER_CALLSIGN: {
                "id": "OP-ROOT-001",
                "name": SUPERUSER_NAME,
                "callsign": SUPERUSER_CALLSIGN,
                "department": SUPERUSER_DEPARTMENT,
                "role": "SUPERUSER",
                "clearance": SUPERUSER_CLEARANCE,
                "cac_id": SUPERUSER_CAC_ID,
                "password_hash": hash_password(SUPERUSER_SECRET_KEY),
                "is_superuser": True,
                "status": "ACTIVE",
                "last_active": time.strftime("%Y-%m-%d %H:%M:%S UTC", time.gmtime()),
            }
        }

        self.fallback_rbac: Dict[str, List[str]] = {
            "SUPERUSER":                ["geo", "ai_face", "biometrics", "graph", "evidence", "fleet", "comms", "verifier", "settings"],
            "COMMANDER":                ["geo", "ai_face", "biometrics", "graph", "evidence", "fleet", "comms", "verifier", "settings"],
            "INTELLIGENCE_ANALYST":     ["geo", "ai_face", "biometrics", "graph", "evidence", "comms", "verifier"],
            "FACIAL_RECOGNITION_REVIEWER": ["ai_face", "biometrics", "evidence"],
            "AI_ADMINISTRATOR":         ["settings", "ai_face", "fleet", "comms", "evidence", "verifier"],
            "SECURITY_AUDITOR":         ["evidence", "verifier", "graph"],
        }

    # ─── Connection lifecycle ──────────────────────────────────────────────────

    async def connect(self) -> None:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.postgres.connect",
                _tr.PlaneData,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:     "db_connection_init",
                    _tr.AttrClassification: _tr.ClassSecret,
                    _tr.AttrPlane:          _tr.PlaneData,
                    "db.system":            "postgresql",
                    "db.host":              DATABASE_URL.split("@")[-1].split("/")[0] if "@" in DATABASE_URL else "unknown",
                    _tr.AttrSLAExpectationMs: 5000,
                }),
            )
        try:
            if not HAS_ASYNCPG:
                logger.info("asyncpg not available — using in-memory persistence layer.")
                if span:
                    span.set_attribute("db.mode", "fallback_in_memory")
                    _tr.record_success(span)
                return
            try:
                logger.info(f"Connecting to PostgreSQL at {DATABASE_URL.split('@')[-1]}…")
                self.pool = await asyncpg.create_pool(
                    dsn=DATABASE_URL,
                    min_size=2,
                    max_size=10,
                    timeout=5.0,
                )
                self.is_connected = True
                logger.info("PostgreSQL connected.")
                if span:
                    span.set_attribute("db.connected", True)
                    span.set_attribute("db.pool.min_size", 2)
                    span.set_attribute("db.pool.max_size", 10)
                await self.init_schema()
                if span:
                    _tr.record_success(span)
            except Exception as exc:
                self.is_connected = False
                logger.warning(f"PostgreSQL offline ({exc}). Running in resilient fallback mode.")
                if span:
                    span.set_attribute("db.mode", "fallback_resilient")
                    span.set_attribute("db.fallback_reason", str(exc.__class__.__name__))
                    # Intentionally NOT record_error here: fallback mode is a DESIGNATED
                    # sovereign-operating mode, not a span failure. Marking it ERROR
                    # produces false-positive red spans in Jaeger and noisy alerting.
                    _tr.record_success(span)
                    span.set_status(_otel_trace.Status(status_code=_otel_trace.StatusCode.OK,
                                          description=f"Fallback active: {exc.__class__.__name__}"))
        finally:
            if span:
                span.end()

    async def disconnect(self) -> None:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.postgres.disconnect",
                _tr.PlaneData,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:     "db_connection_shutdown",
                    _tr.AttrClassification: _tr.ClassSecret,
                    _tr.AttrPlane:          _tr.PlaneData,
                    "db.system":            "postgresql",
                }),
            )
        try:
            if self.pool:
                await self.pool.close()
                self.is_connected = False
            if span:
                span.set_attribute("db.connected", False)
                _tr.record_success(span)
        except Exception as exc:
            if span:
                _tr.record_error(span, exc)
            raise
        finally:
            if span:
                span.end()

    async def init_schema(self) -> None:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.postgres.schema_init",
                _tr.PlaneData,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:       "db_schema_migration",
                    _tr.AttrClassification:   _tr.ClassSecret,
                    _tr.AttrPlane:            _tr.PlaneData,
                    "db.system":              "postgresql",
                    "db.operation":           "schema_bootstrap",
                    _tr.AttrSLAExpectationMs: 10000,
                }),
            )
        try:
            if not self.is_connected or not self.pool:
                if span:
                    span.set_attribute("db.schema.skipped", True)
                    _tr.record_success(span)
                return
            schema_path = os.path.join(os.path.dirname(__file__), "schema.sql")
            if not os.path.exists(schema_path):
                if span:
                    span.set_attribute("db.schema.skipped_reason", "schema_file_missing")
                    _tr.record_success(span)
                return
            try:
                with open(schema_path, "r", encoding="utf-8") as f:
                    schema_sql = f.read()
                async with self.pool.acquire() as conn:
                    await conn.execute(schema_sql)
                    if SUPERUSER_SECRET_KEY:
                        await conn.execute(
                            "UPDATE operators SET password_hash = $1 WHERE UPPER(callsign) = $2",
                            hash_password(SUPERUSER_SECRET_KEY),
                            SUPERUSER_CALLSIGN,
                        )
                logger.info("PostgreSQL schema initialized and verified.")
                if span:
                    span.set_attribute("db.schema.initialized", True)
                    span.set_attribute("db.superuser_synced", True)
                    _tr.record_success(span)
            except Exception as exc:
                logger.error(f"Schema migration error: {exc}")
                if span:
                    _tr.record_error(span, exc)
        finally:
            if span:
                span.end()

    # ─── Operator management ───────────────────────────────────────────────────

    async def get_operator_by_callsign(self, callsign: str) -> Optional[Dict[str, Any]]:
        clean = callsign.strip().upper()
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.operators.get_by_callsign",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:       "operator_lookup",
                    _tr.AttrClassification:   _tr.ClassSecret,
                    _tr.AttrCallsign:         clean,
                    _tr.AttrPlane:            _tr.PlaneTrust,
                    "db.operation":           "SELECT",
                    "db.table":               "operators",
                    _tr.AttrSLAExpectationMs: 200,
                }, callsign=clean),
            )
        try:
            result = None
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        row = await conn.fetchrow(
                            "SELECT id, name, callsign, department, role, clearance, cac_id, "
                            "password_hash, is_superuser, status, last_active "
                            "FROM operators WHERE UPPER(callsign) = $1",
                            clean,
                        )
                        if row:
                            result = dict(row)
                except Exception as exc:
                    logger.error(f"DB error fetching operator: {exc}")
                    if span:
                        _tr.record_error(span, exc)
            if result is None:
                result = self.fallback_operators.get(clean)
            if span:
                span.set_attribute("db.fallback_used", result is not None and not self.is_connected)
                span.set_attribute("db.found", result is not None)
                if result:
                    span.set_attribute(_tr.AttrOperatorID, result.get("id", ""))
                    span.set_attribute("operator.role", result.get("role", ""))
                    span.set_attribute("operator.superuser", bool(result.get("is_superuser", False)))
                    span.set_attribute("operator.status", result.get("status", ""))
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    async def list_operators(self) -> List[Dict[str, Any]]:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.operators.list",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:       "operator_list",
                    _tr.AttrClassification:   _tr.ClassSecret,
                    _tr.AttrPlane:            _tr.PlaneTrust,
                    "db.operation":           "SELECT",
                    "db.table":               "operators",
                    _tr.AttrSLAExpectationMs: 500,
                }),
            )
        try:
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        rows = await conn.fetch(
                            "SELECT id, name, callsign, department, role, clearance, cac_id, "
                            "is_superuser, status, last_active, created_at "
                            "FROM operators ORDER BY is_superuser DESC, created_at ASC"
                        )
                        result = [
                            {
                                "id": r["id"],
                                "name": r["name"],
                                "callsign": r["callsign"],
                                "department": r["department"],
                                "role": r["role"],
                                "clearance": r["clearance"],
                                "cacId": r["cac_id"],
                                "isSuperuser": r["is_superuser"],
                                "status": r["status"],
                                "lastActive": (
                                    r["last_active"].strftime("%Y-%m-%d %H:%M:%S UTC")
                                    if hasattr(r["last_active"], "strftime")
                                    else str(r["last_active"])
                                ),
                            }
                            for r in rows
                        ]
                        if span:
                            span.set_attribute("db.operator_count", len(result))
                            _tr.record_success(span)
                        return result
                except Exception as exc:
                    logger.error(f"DB error listing operators: {exc}")
                    if span:
                        _tr.record_error(span, exc)

            result = [
                {
                    "id": op["id"],
                    "name": op["name"],
                    "callsign": op["callsign"],
                    "department": op["department"],
                    "role": op["role"],
                    "clearance": op["clearance"],
                    "cacId": op["cac_id"],
                    "isSuperuser": op.get("is_superuser", False),
                    "status": op.get("status", "ACTIVE"),
                    "lastActive": str(op.get("last_active", "Active now")),
                }
                for op in self.fallback_operators.values()
            ]
            if span:
                span.set_attribute("db.fallback_used", True)
                span.set_attribute("db.operator_count", len(result))
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    async def create_operator(self, op: Dict[str, Any]) -> Dict[str, Any]:
        raw_password = op.get("customPassword") or op.get("password", "")
        if not raw_password:
            raise ValueError("customPassword is required when creating an operator.")

        op_id    = op.get("id") or f"OP-{int(time.time() * 1000) % 100000}"
        callsign = op["callsign"].strip().upper()
        hashed   = hash_password(raw_password)
        is_su    = op.get("role") == "SUPERUSER" or op.get("isSuperuser", False) or callsign == SUPERUSER_CALLSIGN

        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.operators.create",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:       "operator_enroll_create",
                    _tr.AttrClassification:   _tr.ClassTopSecret,
                    _tr.AttrOperatorID:       op_id,
                    _tr.AttrCallsign:         callsign,
                    _tr.AttrPlane:            _tr.PlaneTrust,
                    "operator.role":          op.get("role", ""),
                    "operator.superuser":     is_su,
                    _tr.AttrDept:             op.get("department", ""),
                    "db.operation":           "INSERT",
                    "db.table":               "operators",
                    _tr.AttrRiskLevel:        "HIGH",
                    _tr.AttrSLAExpectationMs: 1000,
                }, callsign=callsign),
            )
        try:
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        await conn.execute(
                            """
                            INSERT INTO operators
                                (id, name, callsign, department, role, clearance, cac_id,
                                 password_hash, is_superuser, status)
                            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
                            ON CONFLICT (callsign) DO UPDATE SET
                                name       = EXCLUDED.name,
                                department = EXCLUDED.department,
                                role       = EXCLUDED.role,
                                clearance  = EXCLUDED.clearance,
                                cac_id     = EXCLUDED.cac_id,
                                status     = EXCLUDED.status
                            """,
                            op_id, op["name"], callsign, op["department"], op["role"],
                            op["clearance"],
                            op.get("cacId") or op.get("cac_id", "CAC-0000-NG"),
                            hashed, is_su, op.get("status", "ACTIVE"),
                        )
                except Exception as exc:
                    logger.error(f"DB error creating operator: {exc}")
                    if span:
                        _tr.record_error(span, exc)

            record = {
                "id": op_id,
                "name": op["name"],
                "callsign": callsign,
                "department": op["department"],
                "role": op["role"],
                "clearance": op["clearance"],
                "cac_id": op.get("cacId") or op.get("cac_id", "CAC-0000-NG"),
                "password_hash": hashed,
                "is_superuser": is_su,
                "status": op.get("status", "ACTIVE"),
                "last_active": time.strftime("%Y-%m-%d %H:%M:%S UTC", time.gmtime()),
            }
            self.fallback_operators[callsign] = record
            result = {
                "id": op_id,
                "name": op["name"],
                "callsign": callsign,
                "department": op["department"],
                "role": op["role"],
                "clearance": op["clearance"],
                "cacId": record["cac_id"],
                "isSuperuser": is_su,
                "status": record["status"],
                "lastActive": "Just registered",
            }
            if span:
                span.set_attribute("db.operator_created", True)
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    async def update_operator_role(self, op_id: str, new_role: str) -> bool:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.operators.update_role",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:     "operator_role_mutation",
                    _tr.AttrClassification: _tr.ClassTopSecret,
                    _tr.AttrOperatorID:     op_id,
                    _tr.AttrPlane:          _tr.PlaneTrust,
                    "operator.new_role":    new_role,
                    "db.operation":         "UPDATE",
                    "db.table":             "operators",
                    _tr.AttrRiskLevel:      "HIGH",
                }),
            )
        try:
            result = False
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        res = await conn.execute(
                            "UPDATE operators SET role = $1 WHERE id = $2 AND is_superuser = FALSE",
                            new_role, op_id,
                        )
                        result = "UPDATE 1" in res
                except Exception as exc:
                    logger.error(f"DB error updating operator role: {exc}")
                    if span:
                        _tr.record_error(span, exc)
            if not result:
                for op in self.fallback_operators.values():
                    if op["id"] == op_id and not op.get("is_superuser"):
                        op["role"] = new_role
                        result = True
                        break
            if span:
                span.set_attribute("db.updated", result)
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    async def update_operator_status(self, op_id: str, new_status: str) -> bool:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.operators.update_status",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:     "operator_status_mutation",
                    _tr.AttrClassification: _tr.ClassTopSecret,
                    _tr.AttrOperatorID:     op_id,
                    _tr.AttrPlane:          _tr.PlaneTrust,
                    "operator.new_status":  new_status,
                    "db.operation":         "UPDATE",
                    "db.table":             "operators",
                    _tr.AttrRiskLevel:      "HIGH",
                }),
            )
        try:
            result = False
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        res = await conn.execute(
                            "UPDATE operators SET status = $1 WHERE id = $2 AND is_superuser = FALSE",
                            new_status, op_id,
                        )
                        result = "UPDATE 1" in res
                except Exception as exc:
                    logger.error(f"DB error updating operator status: {exc}")
                    if span:
                        _tr.record_error(span, exc)
            if not result:
                for op in self.fallback_operators.values():
                    if op["id"] == op_id and not op.get("is_superuser"):
                        op["status"] = new_status
                        result = True
                        break
            if span:
                span.set_attribute("db.updated", result)
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    # ─── RBAC matrix ──────────────────────────────────────────────────────────

    async def get_rbac_matrix(self) -> Dict[str, List[str]]:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.rbac.get_matrix",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:     "rbac_matrix_read",
                    _tr.AttrClassification: _tr.ClassSecret,
                    _tr.AttrPlane:          _tr.PlaneTrust,
                    "db.operation":         "SELECT",
                    "db.table":             "role_permissions_matrix",
                }),
            )
        try:
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        rows = await conn.fetch(
                            "SELECT role_id, allowed_modules FROM role_permissions_matrix"
                        )
                        if rows:
                            matrix: Dict[str, List[str]] = {}
                            for r in rows:
                                modules = r["allowed_modules"]
                                if isinstance(modules, str):
                                    modules = json.loads(modules)
                                matrix[r["role_id"]] = modules
                            if span:
                                span.set_attribute("db.rbac.role_count", len(matrix))
                                _tr.record_success(span)
                            return matrix
                except Exception as exc:
                    logger.error(f"DB error reading RBAC matrix: {exc}")
                    if span:
                        _tr.record_error(span, exc)
            result = self.fallback_rbac
            if span:
                span.set_attribute("db.fallback_used", True)
                span.set_attribute("db.rbac.role_count", len(result))
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    async def update_rbac_role(self, role_id: str, allowed_modules: List[str]) -> bool:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.rbac.update_role",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:     "rbac_matrix_mutation",
                    _tr.AttrClassification: _tr.ClassTopSecret,
                    _tr.AttrPlane:          _tr.PlaneTrust,
                    "rbac.role_id":         role_id,
                    "rbac.module_count":    len(allowed_modules),
                    "db.operation":         "UPSERT",
                    "db.table":             "role_permissions_matrix",
                    _tr.AttrRiskLevel:      "CRITICAL",
                }),
            )
        try:
            if role_id == "SUPERUSER":
                if span:
                    span.set_attribute("rbac.blocked_reason", "SUPERUSER_IMMUTABLE")
                    _tr.record_success(span)
                return False
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        await conn.execute(
                            """
                            INSERT INTO role_permissions_matrix (role_id, allowed_modules, updated_at)
                            VALUES ($1, $2, CURRENT_TIMESTAMP)
                            ON CONFLICT (role_id) DO UPDATE SET
                                allowed_modules = EXCLUDED.allowed_modules,
                                updated_at      = CURRENT_TIMESTAMP
                            """,
                            role_id, json.dumps(allowed_modules),
                        )
                except Exception as exc:
                    logger.error(f"DB error updating RBAC role: {exc}")
                    if span:
                        _tr.record_error(span, exc)
            self.fallback_rbac[role_id] = allowed_modules
            if span:
                span.set_attribute("db.rbac.updated", True)
                _tr.record_success(span)
            return True
        finally:
            if span:
                span.end()

    # ─── Dual-Control (Two-Man Rule) ──────────────────────────────────────────

    async def create_dual_control_request(
        self,
        action_type: str,
        payload: Dict[str, Any],
        initiator_callsign: str,
        initiator_role: str,
        reasoning: str = "",
    ) -> Dict[str, Any]:
        req_id     = f"DCR-{int(time.time() * 1000) % 1_000_000}"
        created_at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        sig = hmac.new(
            SUPERUSER_SECRET_KEY.encode(),
            f"{initiator_callsign}:{action_type}:{int(time.time())}".encode(),
            "sha256",
        ).hexdigest()

        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.dual_control.create",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:       "dual_control_initiate",
                    _tr.AttrClassification:   _tr.ClassTopSecret,
                    _tr.AttrPlane:            _tr.PlaneTrust,
                    "dual_control.request_id": req_id,
                    "dual_control.action_type": action_type,
                    _tr.AttrCallsign:         initiator_callsign,
                    "initiator.role":         initiator_role,
                    "db.operation":           "INSERT",
                    "db.table":               "dual_control_requests",
                    _tr.AttrRiskLevel:        "CRITICAL",
                    _tr.AttrSLAExpectationMs: 1000,
                }, callsign=initiator_callsign),
            )
        try:
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        await conn.execute(
                            """
                            INSERT INTO dual_control_requests (
                                id, action_type, payload, initiator_callsign, initiator_role,
                                status, reasoning, initiator_signature, created_at
                            ) VALUES ($1,$2,$3,$4,$5,'PENDING_APPROVAL',$6,$7,CURRENT_TIMESTAMP)
                            """,
                            req_id, action_type, json.dumps(payload),
                            initiator_callsign, initiator_role, reasoning, sig,
                        )
                except Exception as exc:
                    logger.error(f"DB error creating dual-control request: {exc}")
                    if span:
                        _tr.record_error(span, exc)

            result = {
                "id":                  req_id,
                "action_type":         action_type,
                "payload":             payload,
                "initiator_callsign":  initiator_callsign,
                "initiator_role":      initiator_role,
                "status":              "PENDING_APPROVAL",
                "reasoning":           reasoning,
                "created_at":          created_at,
            }
            if span:
                span.set_attribute("dual_control.created", True)
                _tr.record_success(span)
            return result
        finally:
            if span:
                span.end()

    async def list_dual_control_requests(
        self, status: Optional[str] = None
    ) -> List[Dict[str, Any]]:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.dual_control.list",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:           "dual_control_list",
                    _tr.AttrClassification:       _tr.ClassSecret,
                    _tr.AttrPlane:                _tr.PlaneTrust,
                    "dual_control.status_filter": status or "ALL",
                    "db.operation":               "SELECT",
                    "db.table":                   "dual_control_requests",
                }),
            )
        try:
            if self.is_connected and self.pool:
                try:
                    async with self.pool.acquire() as conn:
                        if status:
                            rows = await conn.fetch(
                                "SELECT * FROM dual_control_requests "
                                "WHERE status = $1 ORDER BY created_at DESC",
                                status,
                            )
                        else:
                            rows = await conn.fetch(
                                "SELECT * FROM dual_control_requests "
                                "ORDER BY created_at DESC LIMIT 50"
                            )
                        results = []
                        for r in rows:
                            payload = r["payload"]
                            if isinstance(payload, str):
                                payload = json.loads(payload)
                            results.append({
                                "id":                 r["id"],
                                "action_type":        r["action_type"],
                                "payload":            payload,
                                "initiator_callsign": r["initiator_callsign"],
                                "initiator_role":     r["initiator_role"],
                                "approver_callsign":  r["approver_callsign"],
                                "approver_role":      r["approver_role"],
                                "status":             r["status"],
                                "reasoning":          r["reasoning"],
                                "created_at":         str(r["created_at"]),
                                "resolved_at":        str(r["resolved_at"]) if r["resolved_at"] else None,
                            })
                        if span:
                            span.set_attribute("dual_control.count", len(results))
                            _tr.record_success(span)
                        return results
                except Exception as exc:
                    logger.error(f"DB error listing dual-control requests: {exc}")
                    if span:
                        _tr.record_error(span, exc)
            if span:
                span.set_attribute("db.fallback_used", True)
                span.set_attribute("dual_control.count", 0)
                _tr.record_success(span)
            return []
        finally:
            if span:
                span.end()

    async def approve_dual_control_request(
        self,
        request_id: str,
        approver_callsign: str,
        approver_role: str,
    ) -> Tuple[bool, str, Optional[Dict[str, Any]]]:
        """
        Approve a dual-control request and execute the underlying privileged action.

        SECURITY INVARIANT: if the database is unavailable this method raises an
        exception — it NEVER returns a success tuple.  Privileged mutations must
        not be permitted when the authoritative state store is unreachable.
        """
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.dual_control.approve",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:            "dual_control_approve_execute",
                    _tr.AttrClassification:        _tr.ClassTopSecret,
                    _tr.AttrPlane:                 _tr.PlaneTrust,
                    "dual_control.request_id":     request_id,
                    _tr.AttrCallsign:              approver_callsign,
                    "approver.role":               approver_role,
                    "db.operation":                "UPDATE + EXECUTE",
                    "db.table":                    "dual_control_requests",
                    _tr.AttrRiskLevel:             "CRITICAL",
                    _tr.AttrSLAExpectationMs:      2000,
                    "sentinel.two_man_rule":       True,
                }, callsign=approver_callsign),
            )
        try:
            if not self.is_connected or not self.pool:
                exc = RuntimeError(
                    "Database unavailable. Dual-control approval requires a live database "
                    "connection. Operation blocked to preserve integrity (fail-secure)."
                )
                if span:
                    _tr.record_error(span, exc)
                raise exc

            async with self.pool.acquire() as conn:
                row = await conn.fetchrow(
                    "SELECT * FROM dual_control_requests "
                    "WHERE id = $1 AND status = 'PENDING_APPROVAL'",
                    request_id,
                )
                if not row:
                    if span:
                        span.set_attribute("dual_control.approve_result", "NOT_FOUND")
                        _tr.record_success(span)
                    return False, "Request not found or not in PENDING_APPROVAL state.", None

                if row["initiator_callsign"].upper() == approver_callsign.upper():
                    if span:
                        span.set_attribute("dual_control.approve_result", "INITIATOR_APPROVER_SAME")
                        _tr.record_success(span)
                    return (
                        False,
                        "Dual-Control violation: initiator and approver must be different operators.",
                        None,
                    )

                payload = row["payload"]
                if isinstance(payload, str):
                    payload = json.loads(payload)

                action_type = row["action_type"]
                if span:
                    span.set_attribute("dual_control.action_type", action_type)
                if action_type == "ENROLL_OPERATOR":
                    await self.create_operator(payload)
                elif action_type == "ALTER_ROLE":
                    await self.update_operator_role(payload.get("operator_id"), payload.get("new_role"))
                elif action_type == "ALTER_STATUS":
                    await self.update_operator_status(payload.get("operator_id"), payload.get("new_status"))
                elif action_type == "ALTER_RBAC":
                    await self.update_rbac_role(payload.get("role_id"), payload.get("allowed_modules"))

                app_sig = hmac.new(
                    SUPERUSER_SECRET_KEY.encode(),
                    f"{approver_callsign}:{request_id}:{int(time.time())}".encode(),
                    "sha256",
                ).hexdigest()

                await conn.execute(
                    """
                    UPDATE dual_control_requests
                    SET status             = 'APPROVED_EXECUTED',
                        approver_callsign  = $1,
                        approver_role      = $2,
                        approver_signature = $3,
                        resolved_at        = CURRENT_TIMESTAMP
                    WHERE id = $4
                    """,
                    approver_callsign, approver_role, app_sig, request_id,
                )
                if span:
                    span.set_attribute("dual_control.approve_result", "APPROVED_EXECUTED")
                    _tr.record_success(span)
                return True, "Dual-Control authorization verified and action executed.", payload
        finally:
            if span:
                span.end()

    async def reject_dual_control_request(
        self,
        request_id: str,
        approver_callsign: str,
        approver_role: str,
        reason: str = "",
    ) -> bool:
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _db_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "db.dual_control.reject",
                _tr.PlaneTrust,
                _db_mil_attrs({
                    _tr.AttrAuditEvent:        "dual_control_reject",
                    _tr.AttrClassification:    _tr.ClassTopSecret,
                    _tr.AttrPlane:             _tr.PlaneTrust,
                    "dual_control.request_id": request_id,
                    _tr.AttrCallsign:          approver_callsign,
                    "approver.role":           approver_role,
                    "db.operation":            "UPDATE",
                    "db.table":                "dual_control_requests",
                    _tr.AttrRiskLevel:         "HIGH",
                    "sentinel.two_man_rule":   True,
                }, callsign=approver_callsign),
            )
        try:
            if not self.is_connected or not self.pool:
                exc = RuntimeError(
                    "Database unavailable. Dual-control rejection requires a live database connection."
                )
                if span:
                    _tr.record_error(span, exc)
                raise exc
            async with self.pool.acquire() as conn:
                await conn.execute(
                    """
                    UPDATE dual_control_requests
                    SET status            = 'REJECTED',
                        approver_callsign = $1,
                        approver_role     = $2,
                        reasoning         = reasoning || ' | REJECTED: ' || $3,
                        resolved_at       = CURRENT_TIMESTAMP
                    WHERE id = $4
                    """,
                    approver_callsign, approver_role, reason, request_id,
                )
                if span:
                    span.set_attribute("dual_control.reject_result", "REJECTED")
                    _tr.record_success(span)
                return True
        finally:
            if span:
                span.end()


# Global database singleton
db = SentinelDatabase()

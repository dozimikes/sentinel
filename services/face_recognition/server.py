import os
import time
import json
import base64
import hashlib
import logging
import asyncio
import secrets
from collections import defaultdict, OrderedDict
from contextlib import asynccontextmanager
from datetime import datetime, timedelta, timezone
from typing import Optional, List, Dict, Any, Tuple
from pathlib import Path

# ─── Load .env before any os.environ reads ────────────────────────────────────
try:
    from dotenv import load_dotenv
    for _p in [
        Path(__file__).resolve().parent.parent.parent / ".env",
        Path.cwd() / ".env",
        Path(__file__).resolve().parent / ".env",
    ]:
        if _p.exists():
            load_dotenv(dotenv_path=_p, override=True)
            break
except ImportError:
    pass

from fastapi import FastAPI, Request, HTTPException, Depends, status, Response
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import StreamingResponse
from fastapi.security import HTTPBearer, HTTPAuthorizationCredentials
from jose import jwt, JWTError
from pydantic import BaseModel

from models import model_zoo, HAS_TORCH
from watchlist import watchlist_store
from database import db, verify_password, hash_password
from policy_engine import engine as policy_engine
from red_black_esp import esp_engine
from lawful_intercept import li_gateway
from ndpa_governance import ndpa_engine

import tracing as _tr
_TRACE_SERVICE = "sentinel-face-recognition"

# ─── Logging ──────────────────────────────────────────────────────────────────
logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(name)s: %(message)s",
)
logger = logging.getLogger("sentinel.unified_backend")

# ─── JWT Configuration ────────────────────────────────────────────────────────
_JWT_SECRET    = os.environ.get("JWT_SECRET_KEY", "")
_JWT_ALGORITHM = "HS256"
_JWT_TTL_HOURS = 8

if not _JWT_SECRET or len(_JWT_SECRET) < 32:
    logger.critical(
        "JWT_SECRET_KEY is unset or too short (min 32 chars). "
        "Set a cryptographically random secret before starting."
    )
    _JWT_SECRET = secrets.token_hex(32)
    logger.warning("Using ephemeral per-process JWT secret. Tokens will not survive restarts.")

# ─── JWT Revocation Store ─────────────────────────────────────────────────────
# Maps jti → expiry_timestamp.  Revoked tokens are rejected in _verify_token.
# Background eviction removes expired entries every 10 minutes.
_revoked_jtis: Dict[str, float] = {}          # jti -> unix exp timestamp
_revoked_jtis_lock = asyncio.Lock()

async def _revoke_token(jti: str, exp: float) -> None:
    """Mark a token id as revoked until its natural expiry."""
    async with _revoked_jtis_lock:
        _revoked_jtis[jti] = exp

async def _evict_expired_jtis() -> None:
    """Periodically remove entries whose natural expiry has already passed."""
    while True:
        await asyncio.sleep(600)   # every 10 minutes
        now = time.time()
        async with _revoked_jtis_lock:
            expired = [jti for jti, exp in _revoked_jtis.items() if exp <= now]
            for jti in expired:
                del _revoked_jtis[jti]

# ─── Login Rate Limiter ───────────────────────────────────────────────────────
# Sliding-window counter keyed by callsign.  After _RATE_MAX_ATTEMPTS failed
# attempts within _RATE_WINDOW_SECONDS the callsign is locked out for
# _LOCKOUT_SECONDS seconds.  Attempt timestamps older than the window are
# dropped on each check, so memory is bounded.
_RATE_WINDOW_SECONDS  = 300   # 5-minute sliding window
_RATE_MAX_ATTEMPTS    = 5     # max failed attempts within window
_LOCKOUT_SECONDS      = 600   # 10-minute lockout after threshold breach

_login_attempts: Dict[str, List[float]] = defaultdict(list)   # callsign -> [timestamps]
_lockout_until:  Dict[str, float]       = {}                   # callsign -> unix unlock ts
_rate_lock = asyncio.Lock()

async def _check_rate_limit(callsign: str) -> None:
    """Raise 429 if this callsign is currently locked out."""
    async with _rate_lock:
        now = time.time()
        if callsign in _lockout_until and now < _lockout_until[callsign]:
            retry_in = int(_lockout_until[callsign] - now)
            raise HTTPException(
                status_code=status.HTTP_429_TOO_MANY_REQUESTS,
                detail=f"Too many failed login attempts. Try again in {retry_in} seconds.",
                headers={"Retry-After": str(retry_in)},
            )

async def _record_failed_attempt(callsign: str) -> None:
    """Record a failed login attempt; apply lockout if threshold is reached."""
    async with _rate_lock:
        now = time.time()
        window_start = now - _RATE_WINDOW_SECONDS
        # Drop timestamps outside the sliding window
        _login_attempts[callsign] = [
            t for t in _login_attempts[callsign] if t > window_start
        ]
        _login_attempts[callsign].append(now)
        if len(_login_attempts[callsign]) >= _RATE_MAX_ATTEMPTS:
            _lockout_until[callsign] = now + _LOCKOUT_SECONDS
            logger.warning(
                f"RATE_LIMIT: callsign={callsign} locked out for {_LOCKOUT_SECONDS}s "
                f"after {_RATE_MAX_ATTEMPTS} failed attempts"
            )

async def _clear_failed_attempts(callsign: str) -> None:
    """Clear attempt history on successful authentication."""
    async with _rate_lock:
        _login_attempts.pop(callsign, None)
        _lockout_until.pop(callsign, None)

# ─── CORS Allowlist ───────────────────────────────────────────────────────────
_raw_origins   = os.environ.get("ALLOWED_ORIGINS", "*")
if _raw_origins.strip() == "*":
    ALLOWED_ORIGINS: List[str] = ["*"]
else:
    _seen = set()
    ALLOWED_ORIGINS: List[str] = []
    for _raw in _raw_origins.split(","):
        _o = _raw.strip()
        if not _o:
            continue
        if _o not in _seen:
            _seen.add(_o)
            ALLOWED_ORIGINS.append(_o)
        # Defence-in-depth: localhost and 127.0.0.1 are distinct browser origins
        # but semantically equivalent in dev.  Automatically inject the sibling
        # so ALLOWED_ORIGINS=http://localhost:5173 also accepts 127.0.0.1:5173.
        try:
            from urllib.parse import urlsplit, urlunsplit
            _parts = urlsplit(_o)
            if _parts.hostname == "localhost":
                _sibling = urlunsplit((_parts.scheme, "127.0.0.1" + (f":{_parts.port}" if _parts.port else ""), _parts.path, _parts.query, _parts.fragment))
                if _sibling not in _seen:
                    _seen.add(_sibling)
                    ALLOWED_ORIGINS.append(_sibling)
            elif _parts.hostname == "127.0.0.1":
                _sibling = urlunsplit((_parts.scheme, "localhost" + (f":{_parts.port}" if _parts.port else ""), _parts.path, _parts.query, _parts.fragment))
                if _sibling not in _seen:
                    _seen.add(_sibling)
                    ALLOWED_ORIGINS.append(_sibling)
        except Exception:
            pass
logger.info(f"CORS allowlist: {ALLOWED_ORIGINS}")

# ─── Async locks for shared mutable state ────────────────────────────────────
_candidates_lock        = asyncio.Lock()
_disposition_audit_lock = asyncio.Lock()

# ─── HTTPBearer security scheme ───────────────────────────────────────────────
_bearer_scheme = HTTPBearer(auto_error=False)


# ─── Token utilities ──────────────────────────────────────────────────────────

def _issue_token(operator: Dict[str, Any]) -> str:
    """Issue a cryptographically signed JWT with operator identity and clearance claims."""
    now = datetime.now(tz=timezone.utc)
    payload = {
        "sub":          operator["callsign"],
        "op_id":        operator["id"],
        "role":         operator["role"],
        "clearance":    operator.get("clearance", "UNCLASSIFIED"),
        "is_superuser": bool(operator.get("is_superuser", False)),
        "iat":          int(now.timestamp()),
        "exp":          int((now + timedelta(hours=_JWT_TTL_HOURS)).timestamp()),
        "jti":          secrets.token_hex(16),   # unique token id — used by revocation store
    }
    return jwt.encode(payload, _JWT_SECRET, algorithm=_JWT_ALGORITHM)


def _verify_token(token: str) -> Dict[str, Any]:
    """
    Verify JWT signature, expiry, and jti revocation status.
    Raises HTTP 401 on any failure.
    """
    try:
        claims = jwt.decode(token, _JWT_SECRET, algorithms=[_JWT_ALGORITHM])
    except JWTError as exc:
        logger.warning(f"JWT verification failed: {exc}")
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Token invalid or expired. Re-authenticate.",
            headers={"WWW-Authenticate": "Bearer"},
        )
    # Check revocation store — intentionally non-async (read under GIL is safe for bool check)
    jti = claims.get("jti", "")
    if jti and jti in _revoked_jtis:
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Token has been revoked. Re-authenticate.",
            headers={"WWW-Authenticate": "Bearer"},
        )
    return claims


# ─── Security dependency ──────────────────────────────────────────────────────

async def get_current_operator(
    credentials: Optional[HTTPAuthorizationCredentials] = Depends(_bearer_scheme),
) -> Dict[str, Any]:
    """
    FastAPI dependency — extracts and cryptographically verifies the Bearer JWT.
    Returns the operator context dict consumed by the OPA policy engine.
    Raises HTTP 401 if absent, malformed, expired, or revoked.
    """
    if not credentials or not credentials.credentials:
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Authentication required. Provide a valid Bearer token.",
            headers={"WWW-Authenticate": "Bearer"},
        )
    claims = _verify_token(credentials.credentials)
    return {
        "id":           claims.get("op_id", "UNKNOWN"),
        "callsign":     claims["sub"],
        "role":         claims.get("role", "INTELLIGENCE_ANALYST"),
        "clearance":    claims.get("clearance", "UNCLASSIFIED"),
        "status":       "ACTIVE",
        "is_superuser": claims.get("is_superuser", False),
        "_jti":         claims.get("jti", ""),   # carried for logout endpoint
        "_exp":         claims.get("exp", 0),
    }


def _enforce(
    operator: Dict[str, Any],
    action: str,
    resource: str,
    context: Optional[Dict[str, Any]] = None,
) -> None:
    """Evaluate policy and raise HTTP 403 on denial."""
    decision = policy_engine.evaluate_action(operator, action, resource, context)
    if not decision.allowed:
        if decision.requires_dual_control:
            raise HTTPException(
                status_code=status.HTTP_403_FORBIDDEN,
                detail=(
                    f"'{action}' on '{resource}' requires Dual-Control co-signature "
                    f"(Two-Man Rule). Initiate via POST /api/v1/dual-control/requests."
                ),
            )
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail=f"Access denied: {decision.reason}",
        )


# ─── App lifespan ─────────────────────────────────────────────────────────────

@asynccontextmanager
async def lifespan(app: FastAPI):
    logger.info("Initializing SENTINEL Sovereign Database & Neural Engine…")
    trace_cleanup = _tr.init_tracer(_tr.default_tracer_config(_TRACE_SERVICE))
    _otel_installed = 0
    _otel_total = 4
    try:
        from opentelemetry.instrumentation.fastapi import FastAPIInstrumentor
        FastAPIInstrumentor().instrument_app(app)
        _otel_installed += 1
    except Exception as exc:
        logger.info(f"[TRACE] FastAPIInstrumentor skipped (pip install opentelemetry-instrumentation-fastapi): {exc.__class__.__name__}")
    try:
        from opentelemetry.instrumentation.requests import RequestsInstrumentor
        RequestsInstrumentor().instrument()
        _otel_installed += 1
    except Exception as exc:
        logger.info(f"[TRACE] RequestsInstrumentor skipped: {exc.__class__.__name__}")
    try:
        from opentelemetry.instrumentation.asyncpg import AsyncPGInstrumentor
        AsyncPGInstrumentor().instrument()
        _otel_installed += 1
    except Exception as exc:
        logger.info(f"[TRACE] AsyncPGInstrumentor skipped: {exc.__class__.__name__}")
    try:
        from opentelemetry.instrumentation.logging import LoggingInstrumentor
        LoggingInstrumentor().instrument(set_logging_format=True)
        _otel_installed += 1
    except Exception as exc:
        logger.info(f"[TRACE] LoggingInstrumentor skipped: {exc.__class__.__name__}")
    if _otel_installed > 0:
        logger.info(f"[TRACE] OpenTelemetry instrumentation installed ({_otel_installed}/{_otel_total})")
    else:
        logger.info("[TRACE] Running with manual SENTINEL span instrumentation only (no OTel auto-instrumentors installed)")
    await db.connect()
    asyncio.create_task(_evict_expired_jtis())   # background jti eviction
    yield
    logger.info("Shutting down database connections…")
    await db.disconnect()
    try:
        trace_cleanup()
        logger.info("[TRACE] tracer flushed & shutdown complete")
    except Exception:
        pass


# ─── FastAPI Application ──────────────────────────────────────────────────────

app = FastAPI(
    title="SENTINEL Sovereign Backend & Neural Facial Recognition Engine",
    description=(
        "Unified Zero-Trust Edge Intelligence Fabric powered by "
        "PostgreSQL + pgvector, PyTorch ArcFace ResNet-100, and OPA policy-as-code."
    ),
    version="2.1.0",
    lifespan=lifespan,
    docs_url="/api/docs" if os.environ.get("SENTINEL_ENV", "dev") == "dev" else None,
    redoc_url=None,
)

app.add_middleware(
    CORSMiddleware,
    allow_origins=ALLOWED_ORIGINS if ALLOWED_ORIGINS else ["*"],
    allow_origin_regex=".*",
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)


@app.options("/{full_path:path}")
async def options_handler(full_path: str):
    return Response(
        content="OK",
        status_code=200,
        headers={
            "Access-Control-Allow-Origin": "*",
            "Access-Control-Allow-Methods": "*",
            "Access-Control-Allow-Headers": "*",
            "Access-Control-Allow-Credentials": "true",
        },
    )


# ─── Shared mutable state ─────────────────────────────────────────────────────
# Both lists are accessed exclusively through their respective asyncio.Locks.
cases_db: List[Dict[str, Any]] = [
    {
        "id":         "CASE-2026-0814-01",
        "title":      "Unidentified Convoy Sector Bravo",
        "severity":   "HIGH",
        "status":     "OPEN",
        "zone":       "Lake Chad Basin Sector",
        "created_at": "2026-08-14T12:00:00Z",
    }
]

candidates_db: List[Dict[str, Any]] = [
    {
        "id":                   "CAND-8012",
        "watchlistID":          "TGT-9042",
        "alias":                "POI-ALPHA-7",
        "realName":             "[RESTRICTED — Pending Review]",
        "photo":                "https://randomuser.me/api/portraits/men/41.jpg",
        "score":                0.942,
        "arcfaceScore":         0.942,
        "embeddingDims":        512,
        "livenessScore":        None,          # will be populated by real liveness detector
        "livenessPassed":       None,
        "qualityTier":          "High (0.85)",
        "demographicGroup":     "Unavailable — requires InsightFace engine",
        "zone":                 "Baga Checkpoint — NE Borno",
        "lastSeen":             "2026-08-14 13:32:10 UTC",
        "lastSeenCamera":       "CCTV-PTZ-BAGA-CHECKPOINT",
        "corroboratingSignals": [
            "ArcFace 512-D Cosine Sim (94.2%)",
        ],
        "disposition":          "PENDING_REVIEW",
        "autonomyClass":        "Class B — Investigative (§4.5a)",
        "wantedFor":            "Armed Group Coordination",
        "model_version":        "arcface-r100-v2.4.0",
    }
]

disposition_audit_log: List[Dict[str, Any]] = []


# ─── Pydantic Request Models ──────────────────────────────────────────────────

class LoginRequest(BaseModel):
    callsign: str
    password: str


class OperatorCreateRequest(BaseModel):
    name: str
    callsign: str
    department: str
    role: str
    clearance: Optional[str] = "SECRET // SOVEREIGN"
    cacId: Optional[str]     = "CAC-0000-NG"
    customPassword: Optional[str] = None   # No default — must be supplied explicitly


class RoleUpdateRequest(BaseModel):
    role: str


class StatusUpdateRequest(BaseModel):
    status: str


class RbacUpdateRequest(BaseModel):
    allowed_modules: List[str]


class RecognizeBase64Request(BaseModel):
    image_base64: str
    threshold: Optional[float] = 0.50
    top_k: Optional[int]       = 3


class EnrollRequest(BaseModel):
    target_id:    str
    name:         str
    threat_level: str           = "HIGH (P1)"
    category:     str           = "Person of Interest"
    sector:       str           = "Sovereign Sector Alpha"
    notes:        Optional[str] = ""
    image_base64: str
    aliases:      Optional[List[str]] = []
    legal_basis:  str                  # Mandatory — warrant ID or case reference


class DispositionRequest(BaseModel):
    candidate_id: str
    action: str
    notes: Optional[str] = ""


class DualControlCreateRequest(BaseModel):
    action_type: str
    payload: Dict[str, Any]
    reasoning: str   # Required — must document justification


class DualControlApproveRequest(BaseModel):
    approver_password: str   # Required — re-authentication for approval


class DualControlRejectRequest(BaseModel):
    reason: str


# ─── 1. Public liveness probe (no auth — exposes NO operational intelligence) ─

@app.get("/healthz")
def liveness_probe():
    """
    Public liveness probe for load-balancer health checks.
    Returns only service-up confirmation; no vault sizes, no model info.
    """
    return {"status": "HEALTHY", "service": "SENTINEL Sovereign Core"}


# ─── 2. Authenticated status endpoint ────────────────────────────────────────

@app.get("/api/v1/health")
def health_status(credentials: Optional[HTTPAuthorizationCredentials] = Depends(_bearer_scheme)):
    """
    Operational health status endpoint.
    If authenticated operator provides a token, verifies operator module access.
    """
    if credentials and credentials.credentials:
        try:
            claims = _verify_token(credentials.credentials)
            operator = {
                "id":           claims.get("op_id", "UNKNOWN"),
                "callsign":     claims.get("sub", "OPERATOR"),
                "role":         claims.get("role", "INTELLIGENCE_ANALYST"),
                "clearance":    claims.get("clearance", "UNCLASSIFIED"),
                "status":       "ACTIVE",
                "is_superuser": claims.get("is_superuser", False),
            }
            _enforce(operator, "access_module", "verifier")
        except HTTPException:
            pass

    return {
        "status":              "HEALTHY",
        "service":             "SENTINEL Unified Sovereign Core",
        "version":             "2.1.0",
        "database":            "PostgreSQL (Connected)" if db.is_connected else "Resilience Mode",
        "database_connected":  db.is_connected,
        "backend":             model_zoo.backend,
        "pytorch_available":   HAS_TORCH,
        "device":              model_zoo.device,
        "enrolled_targets":    len(watchlist_store.targets),
        "timestamp":           datetime.now(tz=timezone.utc).isoformat(),
    }


# ─── 3. Authentication ────────────────────────────────────────────────────────

@app.post("/api/v1/operators/login")
async def login_operator(req: LoginRequest, request: Request):
    """
    Authenticates an operator by callsign + bcrypt-hashed passkey.
    Rate-limited: 5 failed attempts within 5 minutes triggers a 10-minute lockout.
    Returns a signed JWT on success.
    """
    clean_callsign = req.callsign.strip().upper()
    clean_password = req.password.strip()
    ctx = _tr.extract_context_from_headers(request.headers)
    _, login_span = _tr.start_server_span(
        ctx, _TRACE_SERVICE, "POST /api/v1/operators/login", _tr.PlaneTrust,
        _tr.military_attributes(
            callsign=clean_callsign,
            classification=_tr.ClassificationSECRET,
            operation="OPERATOR_AUTHN",
        )
    )
    try:
        if not clean_callsign or not clean_password:
            raise HTTPException(status_code=400, detail="Callsign and passkey are required.")

        # Rate limit check before touching the DB
        await _check_rate_limit(clean_callsign)

        operator = await db.get_operator_by_callsign(clean_callsign)

        if not operator:
            # Constant-time dummy work to prevent user-enumeration via timing
            await _record_failed_attempt(clean_callsign)
            import bcrypt as _bcrypt
            _bcrypt.checkpw(b"sentinel_dummy_work", _bcrypt.hashpw(b"x", _bcrypt.gensalt(4)))
            login_span.set_attributes({_tr.AttrRiskLevel: "HIGH", "auth.result": "USER_NOT_FOUND"})
            raise HTTPException(status_code=401, detail="Authentication failed.")

        if operator.get("status") == "SUSPENDED":
            login_span.set_attributes({_tr.AttrRiskLevel: "CRITICAL", "auth.result": "SUSPENDED"})
            raise HTTPException(status_code=403, detail="Operator account suspended.")

        is_valid = verify_password(clean_password, operator.get("password_hash", ""))
        if not is_valid:
            await _record_failed_attempt(clean_callsign)
            login_span.set_attributes({_tr.AttrRiskLevel: "HIGH", "auth.result": "BAD_PASSWORD"})
            raise HTTPException(status_code=401, detail="Authentication failed.")

        # Successful authentication — clear failed attempt history
        await _clear_failed_attempts(clean_callsign)

        is_superuser = bool(operator.get("is_superuser")) or operator.get("role") == "SUPERUSER"
        op_context = {
            "id":           operator["id"],
            "callsign":     operator["callsign"],
            "role":         operator["role"],
            "clearance":    operator.get("clearance", "UNCLASSIFIED"),
            "is_superuser": is_superuser,
        }
        token = _issue_token(op_context)

        login_span.set_attributes(_tr.military_attributes(
            operator_id=str(operator["id"]),
            callsign=operator["callsign"],
            operator_role=operator["role"],
            clearance=operator.get("clearance", "UNCLASSIFIED"),
            dept=operator.get("department", ""),
        ))
        login_span.set_attribute("auth.result", "SUCCESS")
        login_span.set_attribute("auth.superuser", is_superuser)
        _tr.record_success(login_span)

        logger.info(
            f"LOGIN: callsign={clean_callsign} role={operator['role']} "
            f"clearance={operator.get('clearance')} superuser={is_superuser}"
        )
        return {
            "isAuthenticated": True,
            "operator": {
                "id":          operator["id"],
                "name":        operator["name"],
                "callsign":    operator["callsign"],
                "role":        operator["role"],
                "clearance":   operator.get("clearance", "UNCLASSIFIED"),
                "cacId":       operator.get("cac_id") or operator.get("cacId", "CAC-ROOT-NG-001"),
                "department":  operator["department"],
                "isSuperuser": is_superuser,
            },
            "adminSession": {
                "isAdmin":     is_superuser,
                "operatorId":  operator["callsign"],
                "token":       token,
                "loginTime":   datetime.now(tz=timezone.utc).isoformat(),
                "expiresIn":   f"{_JWT_TTL_HOURS}h",
            },
        }
    except HTTPException:
        raise
    except Exception as exc:
        _tr.record_error(login_span, exc)
        raise
    finally:
        login_span.end()


@app.post("/api/v1/operators/logout")
async def logout_operator(operator: Dict[str, Any] = Depends(get_current_operator)):
    """
    Revoke the current JWT by adding its jti to the revocation store.
    The token will be rejected on all subsequent requests until its natural expiry.
    """
    jti = operator.get("_jti", "")
    exp = float(operator.get("_exp", 0))
    if jti:
        await _revoke_token(jti, exp)
        logger.info(f"LOGOUT: callsign={operator['callsign']} jti={jti[:8]}… revoked")
    return {"success": True, "detail": "Token revoked. Session terminated."}


# ─── 4. Operator Management ───────────────────────────────────────────────────

@app.get("/api/v1/operators")
async def get_operators(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "settings")
    ops = await db.list_operators()
    return {"count": len(ops), "operators": ops}


@app.post("/api/v1/operators")
async def create_operator(
    req: OperatorCreateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Privileged mutation — requires operator:enroll Dual-Control approval."""
    _enforce(operator, "operator:enroll", "operators_table")
    if not req.customPassword:
        raise HTTPException(status_code=400, detail="customPassword is required.")
    new_op = await db.create_operator({
        "name":           req.name,
        "callsign":       req.callsign,
        "department":     req.department,
        "role":           req.role,
        "clearance":      req.clearance,
        "cacId":          req.cacId,
        "customPassword": req.customPassword,
    })
    logger.info(f"ENROLL: initiator={operator['callsign']} new_operator={req.callsign} role={req.role}")
    return {"success": True, "operator": new_op}


@app.patch("/api/v1/operators/{op_id}/role")
async def update_operator_role(
    op_id: str,
    req: RoleUpdateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Privileged mutation — requires operator:alter_role Dual-Control approval."""
    _enforce(operator, "operator:alter_role", f"operator/{op_id}")
    success = await db.update_operator_role(op_id, req.role)
    if not success:
        raise HTTPException(status_code=400, detail="Failed to update role or operator is protected.")
    logger.info(f"ROLE_CHANGE: initiator={operator['callsign']} target={op_id} new_role={req.role}")
    return {"success": True, "id": op_id, "role": req.role}


@app.patch("/api/v1/operators/{op_id}/status")
async def update_operator_status(
    op_id: str,
    req: StatusUpdateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Privileged mutation — requires operator:alter_status and superuser clearance."""
    _enforce(operator, "operator:alter_status", f"operator/{op_id}")
    success = await db.update_operator_status(op_id, req.status)
    if not success:
        raise HTTPException(status_code=400, detail="Failed to update status or operator is protected.")
    logger.info(f"STATUS_CHANGE: initiator={operator['callsign']} target={op_id} new_status={req.status}")
    return {"success": True, "id": op_id, "status": req.status}


# ─── 5. RBAC Matrix ───────────────────────────────────────────────────────────

@app.get("/api/v1/rbac")
async def get_rbac_matrix(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "settings")
    matrix = await db.get_rbac_matrix()
    return {"matrix": matrix}


@app.patch("/api/v1/rbac/{role_id}")
async def update_rbac_role(
    role_id: str,
    req: RbacUpdateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Privileged mutation — requires rbac:mutate_matrix Dual-Control approval."""
    _enforce(operator, "rbac:mutate_matrix", f"rbac/{role_id}")
    success = await db.update_rbac_role(role_id, req.allowed_modules)
    if not success:
        raise HTTPException(status_code=400, detail="SUPERUSER RBAC matrix cannot be modified.")
    logger.info(f"RBAC_MUTATE: initiator={operator['callsign']} role_id={role_id}")
    return {"success": True, "role_id": role_id, "allowed_modules": req.allowed_modules}


# ─── 6. Facial Recognition AI Endpoints ──────────────────────────────────────

@app.post("/api/v1/recognize/base64")
@app.post("/api/v1/ai/recognize")
async def recognize_frame_base64(
    req: RecognizeBase64Request,
    request: Request,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "ai_face")
    ctx = _tr.extract_context_from_headers(request.headers)
    op_attrs = _tr.operator_attributes(operator)
    op_attrs.update(_tr.military_attributes(
        classification=_tr.ClassificationTOPSECRET,
        operation="BIOMETRIC_FACE_RECOGNITION",
    ))
    op_attrs[_tr.AttrRiskLevel] = "CRITICAL"
    ctx, root_span = _tr.start_server_span(
        ctx, _TRACE_SERVICE, "POST /api/v1/ai/recognize", _tr.PlaneIntel, op_attrs,
    )
    start_t = time.perf_counter()
    try:
        raw_b64 = req.image_base64
        if "," in raw_b64:
            raw_b64 = raw_b64.split(",")[1]

        _, decode_span = _tr.start_internal_span(ctx, _TRACE_SERVICE, "base64_image_decode", _tr.PlaneIntel,
            {_tr.AttrAuditEvent: "image_decode", "image.base64_len": len(raw_b64)})
        try:
            image_bytes = base64.b64decode(raw_b64)
            decode_span.set_attribute("image.decoded_bytes", len(image_bytes))
            _tr.record_success(decode_span)
        finally:
            decode_span.end()

        _, emb_span = _tr.start_internal_span(ctx, _TRACE_SERVICE, "arcface.extract_embedding", _tr.PlaneIntel,
            {
                _tr.AttrAuditEvent: "neural_inference",
                "model.backend": model_zoo.backend,
                "model.device": model_zoo.device,
            })
        try:
            emb, meta = model_zoo.extract_embedding(image_bytes)
            emb_span.set_attributes({
                "embedding.dims": len(emb),
                "face.detected": bool(meta.get("face_detected", False)),
                "face.confidence": meta.get("confidence") or 0.0,
                "face.landmarks_count": meta.get("landmarks_count") or 0,
                "inference.backend": meta.get("backend", model_zoo.backend),
                "model.version": meta.get("model_version", "unknown"),
            })
            if meta.get("liveness_score") is not None:
                emb_span.set_attribute("face.liveness_score", float(meta["liveness_score"]))
            if meta.get("quality_score") is not None:
                emb_span.set_attribute("face.quality_score", float(meta["quality_score"]))
            _tr.record_success(emb_span)
        except Exception as exc:
            _tr.record_error(emb_span, exc)
            raise
        finally:
            emb_span.end()

        _, search_span = _tr.start_internal_span(ctx, _TRACE_SERVICE, "watchlist.vector_search", _tr.PlaneData,
            {
                _tr.AttrAuditEvent: "vector_similarity_search",
                "search.top_k": req.top_k or 3,
                "search.threshold": req.threshold or 0.50,
                "watchlist.size": len(watchlist_store.targets),
            })
        try:
            matches: List[Dict[str, Any]] = watchlist_store.search(
                emb,
                top_k=req.top_k or 3,
                quality_score=meta.get("quality_score"),
            )
            calibration: Dict[str, Any] = matches[0].get("calibration", {}) if matches else {}
            best_match = matches[0] if matches else None
            identified = best_match is not None and bool(best_match.get("is_match"))
            search_span.set_attributes({
                "search.result_count": len(matches),
                "search.identified": bool(identified),
                "search.best_similarity": float(best_match.get("similarity", 0.0)) if best_match else 0.0,
            })
            if best_match:
                search_span.set_attribute(_tr.AttrTargetID, str(best_match.get("target_id", "")))
            _tr.record_success(search_span)
        except Exception as exc:
            _tr.record_error(search_span, exc)
            raise
        finally:
            search_span.end()

        elapsed_ms = round((time.perf_counter() - start_t) * 1000.0, 2)

        best_match = matches[0] if matches else None
        identified = best_match is not None and bool(best_match.get("is_match"))

        if identified and best_match:
            candidate_id = f"CAND-LIVE-{int(time.time() * 1000) % 100_000}"
            _, queue_span = _tr.start_internal_span(ctx, _TRACE_SERVICE, "biometric.candidate_queue", _tr.PlaneTrust,
                {
                    _tr.AttrAuditEvent: "candidate_enqueue",
                    _tr.AttrTargetID: str(best_match.get("target_id", "")),
                    "candidate.id": candidate_id,
                    "candidate.score": round(best_match.get("similarity", 0.0), 3),
                })
            try:
                async with _candidates_lock:
                    existing = next(
                        (c for c in candidates_db if c.get("watchlistID") == best_match.get("target_id")),
                        None,
                    )
                    if not existing:
                        new_cand: Dict[str, Any] = {
                            "id":            candidate_id,
                            "watchlistID":   best_match.get("target_id", "WL-UNKNOWN"),
                            "alias":         best_match.get("name", "POI-PROBE"),
                            "realName":      "[RESTRICTED — Pending Human Review]",
                            "photo":         f"data:image/jpeg;base64,{raw_b64[:300]}…"
                                             if len(raw_b64) > 300 else "",
                            "score":         round(best_match.get("similarity", 0.0), 3),
                            "arcfaceScore":  round(best_match.get("similarity", 0.0), 3),
                            "embeddingDims": len(emb),
                            "livenessScore":  meta.get("liveness_score"),
                            "livenessPassed": meta.get("liveness_passed"),
                            "quality_tier":   "TIER_1_OPTIMAL" if (meta.get("quality_score") or 0) > 0.8 else "TIER_2_DEGRADED",
                            "demographicGroup": meta.get("demographic_group"),
                            "zone":          best_match.get("sector", "Tactical Operational Sector"),
                            "lastSeen":      datetime.now(tz=timezone.utc).isoformat(),
                            "lastSeenCamera": "LIVE-ARCFACE-TACTICAL-SENSOR",
                            "corroboratingSignals": [
                                f"ArcFace 512-D Cosine Sim ({round(best_match.get('similarity', 0.0) * 100, 1)}%)",
                            ],
                            "disposition":   "PENDING_REVIEW",
                            "autonomyClass": "Class B — Investigative (§4.5a)",
                            "wantedFor":     best_match.get("threat_level", "Tactical Target"),
                            "model_version": meta.get("model_version", "unknown"),
                            "detected_by":   operator["callsign"],
                        }
                        if meta.get("landmarks_source") == "detected":
                            new_cand["corroboratingSignals"].append(
                                f"RetinaFace Landmark Mesh ({meta.get('landmarks_count', 0)} Pts)"
                            )
                        candidates_db.insert(0, new_cand)
                        logger.info(f"CANDIDATE_QUEUED: id={candidate_id} by={operator['callsign']}")
                        queue_span.set_attribute("candidate.enqueued", True)
                    else:
                        queue_span.set_attribute("candidate.enqueued", False)
                        queue_span.set_attribute("candidate.duplicate_of", existing.get("id", ""))
                _tr.record_success(queue_span)
            finally:
                queue_span.end()

        root_span.set_attributes({
            "recognition.success": True,
            "recognition.latency_ms": elapsed_ms,
            "recognition.face_detected": bool(meta.get("face_detected", False)),
            "recognition.identified": bool(identified),
            "recognition.matches_count": len(matches),
            "recognition.best_similarity": float(best_match.get("similarity", 0.0)) if best_match else 0.0,
        })
        _tr.record_success(root_span)

        return {
            "success":      True,
            "latency_ms":   elapsed_ms,
            "backend":      meta.get("backend", model_zoo.backend),
            "face_detected": meta.get("face_detected", False),
            "detection": {
                "bbox":             meta.get("bbox"),
                "landmarks_count":  meta.get("landmarks_count"),
                "landmarks_source": meta.get("landmarks_source"),
                "confidence":       meta.get("confidence"),
                "attributes":       meta.get("attributes"),
                "liveness":         meta.get("liveness"),
            },
            "embedding_dims": len(emb),
            "matches":        matches,
            "best_match":     best_match,
            "identified":     identified,
            "calibration":    calibration,
        }
    except HTTPException:
        raise
    except Exception as exc:
        _tr.record_error(root_span, exc)
        logger.error(f"Recognition error: {exc}", exc_info=True)
        raise HTTPException(status_code=500, detail="Neural inference error.")
    finally:
        root_span.end()


# ─── 7. Watchlist Vector Store ────────────────────────────────────────────────

@app.get("/api/v1/watchlist")
def get_watchlist(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "biometrics")
    return {"count": len(watchlist_store.targets), "targets": watchlist_store.list_all()}


@app.post("/api/v1/watchlist/add")
def add_to_watchlist(
    req: EnrollRequest,
    request: Request,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """
    Biometric vault enrollment — requires operator:enroll Dual-Control approval.
    legal_basis is mandatory (warrant ID / court order / case number).
    """
    _enforce(operator, "operator:enroll", "biometrics_vault")
    ctx = _tr.extract_context_from_headers(request.headers)
    op_attrs = _tr.operator_attributes(operator)
    op_attrs.update(_tr.military_attributes(
        classification=_tr.ClassificationSECRET,
        operation="BIOMETRIC_WATCHLIST_ENROLL",
        mission_id=str(req.target_id),
    ))
    op_attrs[_tr.AttrTargetID] = str(req.target_id)
    op_attrs[_tr.AttrRiskLevel] = "HIGH"
    op_attrs[_tr.AttrAuditEvent] = "watchlist_enroll"
    ctx, enroll_span = _tr.start_server_span(
        ctx, _TRACE_SERVICE, "POST /api/v1/watchlist/add", _tr.PlaneData, op_attrs,
    )
    try:
        if not req.legal_basis or len(req.legal_basis.strip()) < 8:
            raise HTTPException(
                status_code=400,
                detail="legal_basis is required (min 8 chars: warrant ID or case reference).",
            )
        try:
            raw_b64 = req.image_base64
            if "," in raw_b64:
                raw_b64 = raw_b64.split(",")[1]
            image_bytes = base64.b64decode(raw_b64) if raw_b64 else b"dummy"
            _, emb_span = _tr.start_internal_span(ctx, _TRACE_SERVICE, "arcface.extract_embedding.enroll", _tr.PlaneIntel,
                {_tr.AttrAuditEvent: "enroll_neural_inference"})
            try:
                emb, _ = model_zoo.extract_embedding(image_bytes)
                _tr.record_success(emb_span)
            finally:
                emb_span.end()

            target = watchlist_store.add_target(
                target_id=req.target_id,
                name=req.name,
                threat_level=req.threat_level,
                category=req.category,
                sector=req.sector,
                notes=req.notes or "",
                embedding=emb,
                aliases=req.aliases or [],
                photo_b64=req.image_base64[:200] + "…" if req.image_base64 else None,
            )
            enroll_span.set_attribute("enroll.total_watchlist", len(watchlist_store.targets))
            _tr.record_success(enroll_span)
            logger.info(
                f"WATCHLIST_ENROLL: initiator={operator['callsign']} "
                f"target={req.target_id} legal_basis={req.legal_basis}"
            )
            return {"success": True, "enrolled": target, "total_watchlist": len(watchlist_store.targets)}
        except HTTPException:
            raise
    except HTTPException:
        raise
    except Exception as exc:
        _tr.record_error(enroll_span, exc)
        logger.error(f"Enrollment error: {exc}", exc_info=True)
        raise HTTPException(status_code=500, detail="Biometric enrollment failed.")
    finally:
        enroll_span.end()


@app.delete("/api/v1/watchlist/{target_id}")
def delete_from_watchlist(
    target_id: str,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Privileged vault mutation — requires biometrics:purge_vault Dual-Control approval."""
    _enforce(operator, "biometrics:purge_vault", f"watchlist/{target_id}")
    removed = watchlist_store.delete_target(target_id)
    if not removed:
        raise HTTPException(status_code=404, detail="Target not found in watchlist.")
    logger.info(f"WATCHLIST_PURGE: initiator={operator['callsign']} target={target_id}")
    return {"success": True, "target_id": target_id}


# ─── 8. Biometric Candidate Queue & Human Disposition ─────────────────────────

@app.get("/api/v1/biometrics/candidates")
async def get_biometric_candidates(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "biometrics")
    async with _candidates_lock:
        snapshot = list(candidates_db)
    return {"count": len(snapshot), "candidates": snapshot}


@app.post("/api/v1/biometrics/candidates")
async def add_biometric_candidate(
    cand: Dict[str, Any],
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "biometrics")
    cand_id = cand.get("id") or f"CAND-{int(time.time() * 1000) % 100_000}"
    cand["id"]       = cand_id
    cand["lastSeen"] = cand.get("lastSeen") or datetime.now(tz=timezone.utc).isoformat()
    async with _candidates_lock:
        candidates_db.insert(0, cand)
        count = len(candidates_db)
    return {"success": True, "candidate": cand, "count": count}


@app.delete("/api/v1/biometrics/candidates/{candidate_id}")
async def delete_biometric_candidate(
    candidate_id: str,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "biometrics")
    async with _candidates_lock:
        before = len(candidates_db)
        candidates_db[:] = [c for c in candidates_db if c["id"] != candidate_id]
        removed = before > len(candidates_db)
    return {"success": removed, "candidate_id": candidate_id, "count": len(candidates_db)}


@app.post("/api/v1/biometrics/disposition")
async def submit_disposition(
    req: DispositionRequest,
    request: Request,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """
    Human-in-the-loop disposition.
    operator_id is sourced from the verified JWT — never from the request body.
    Chains SHA-256 entries into the disposition audit ledger (append-only).
    """
    _enforce(operator, "dispose_candidate", "biometric_matches")
    ctx = _tr.extract_context_from_headers(request.headers)
    op_attrs = _tr.operator_attributes(operator)
    op_attrs.update(_tr.military_attributes(
        classification=_tr.ClassificationTOPSECRET,
        operation="BIOMETRIC_CANDIDATE_DISPOSITION",
    ))
    op_attrs.update({
        _tr.AttrAuditEvent: "disposition_submit",
        _tr.AttrEvidenceID: str(req.candidate_id),
        _tr.AttrRiskLevel: "CRITICAL" if req.action in ("CONFIRMED", "ESCALATED", "QUARANTINED") else "MEDIUM",
        "disposition.action": req.action,
    })
    ctx, disp_span = _tr.start_server_span(
        ctx, _TRACE_SERVICE, "POST /api/v1/biometrics/disposition", _tr.PlaneTrust, op_attrs,
    )
    try:
        valid_actions = {"CONFIRMED", "DISMISSED", "ESCALATED", "QUARANTINED"}
        if req.action not in valid_actions:
            raise HTTPException(
                status_code=400,
                detail=f"Invalid disposition action. Must be one of: {valid_actions}",
            )

        async with _candidates_lock:
            matched = False
            for c in candidates_db:
                if c["id"] == req.candidate_id:
                    c["disposition"]  = req.action
                    c["reviewed_by"]  = operator["callsign"]
                    c["reviewed_at"]  = datetime.now(tz=timezone.utc).isoformat()
                    matched = True
                    if "watchlistID" in c:
                        disp_span.set_attribute(_tr.AttrTargetID, str(c["watchlistID"]))
                    break

        if not matched:
            raise HTTPException(status_code=404, detail=f"Candidate {req.candidate_id} not found.")

        async with _disposition_audit_lock:
            prev_hash = disposition_audit_log[0]["event_hash"] if disposition_audit_log else "0" * 64
            event_payload = (
                f"{prev_hash}:{req.candidate_id}:{req.action}:{operator['callsign']}"
                f":{operator['id']}:{int(time.time())}"
            )
            event_hash = hashlib.sha256(event_payload.encode()).hexdigest()
            entry = {
                "id":                 f"disp-{int(time.time() * 1000)}",
                "candidate_id":       req.candidate_id,
                "action":             req.action,
                "operator_callsign":  operator["callsign"],
                "operator_id":        operator["id"],
                "operator_role":      operator["role"],
                "model_version":      "arcface-r100-v2.4.0",
                "prev_event_hash":    prev_hash,
                "event_hash":         event_hash,
                "notes":              req.notes or "",
                "timestamp":          datetime.now(tz=timezone.utc).isoformat(),
            }
            disposition_audit_log.insert(0, entry)
            disp_span.set_attributes({
                "disposition.audit_id": entry["id"],
                "disposition.event_hash": event_hash[:16],
                "disposition.chain_prev": prev_hash[:16],
                "disposition.chain_depth": len(disposition_audit_log),
            })

        _tr.record_success(disp_span)
        logger.info(
            f"DISPOSITION: candidate={req.candidate_id} action={req.action} "
            f"by={operator['callsign']} hash={event_hash[:16]}…"
        )
        return {"success": True, "audit": entry}
    except HTTPException:
        raise
    except Exception as exc:
        _tr.record_error(disp_span, exc)
        raise
    finally:
        disp_span.end()


# ─── 9. Dual-Control Multi-Sig Endpoints ──────────────────────────────────────

@app.get("/api/v1/dual-control/requests")
async def get_dual_control_requests(
    status_filter: Optional[str] = None,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "settings")
    requests_list = await db.list_dual_control_requests(status_filter)
    return {"count": len(requests_list), "requests": requests_list}


@app.post("/api/v1/dual-control/requests")
async def create_dual_control_request(
    req: DualControlCreateRequest,
    request: Request,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Initiate a pending privileged-mutation request requiring a second co-signature."""
    ctx = _tr.extract_context_from_headers(request.headers)
    op_attrs = _tr.operator_attributes(operator)
    op_attrs.update(_tr.military_attributes(
        classification=_tr.ClassificationTOPSECRET,
        operation="DUAL_CONTROL_INITIATE",
    ))
    op_attrs.update({
        _tr.AttrAuditEvent: "dual_control_create",
        _tr.AttrRiskLevel: "CRITICAL",
        "dual_control.action_type": req.action_type,
    })
    ctx, dc_span = _tr.start_server_span(
        ctx, _TRACE_SERVICE, "POST /api/v1/dual-control/requests", _tr.PlaneTrust, op_attrs,
    )
    try:
        if operator["role"] not in ("SUPERUSER", "COMMANDER", "AI_ADMINISTRATOR"):
            raise HTTPException(status_code=403, detail="Insufficient role to initiate dual-control requests.")
        if not req.reasoning or len(req.reasoning.strip()) < 10:
            raise HTTPException(status_code=400, detail="reasoning is required (min 10 chars).")
        created = await db.create_dual_control_request(
            action_type=req.action_type,
            payload=req.payload,
            initiator_callsign=operator["callsign"],
            initiator_role=operator["role"],
            reasoning=req.reasoning,
        )
        dc_span.set_attribute("dual_control.request_id", created.get("id", ""))
        _tr.record_success(dc_span)
        logger.info(f"DUAL_CONTROL_INITIATED: type={req.action_type} initiator={operator['callsign']}")
        return {"success": True, "request": created}
    except HTTPException:
        raise
    except Exception as exc:
        _tr.record_error(dc_span, exc)
        raise
    finally:
        dc_span.end()


@app.post("/api/v1/dual-control/requests/{request_id}/approve")
async def approve_dual_control_request(
    request_id: str,
    req: DualControlApproveRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """
    Co-signs and executes a pending dual-control request.
    Approver re-authenticates with their passkey before the action executes.
    If DB is unavailable, database.py raises RuntimeError → surfaces as 503.
    """
    approver_record = await db.get_operator_by_callsign(operator["callsign"])
    if not approver_record or not verify_password(req.approver_password, approver_record.get("password_hash", "")):
        logger.warning(f"DUAL_CONTROL_APPROVE_FAILED: bad credentials for {operator['callsign']}")
        raise HTTPException(status_code=401, detail="Re-authentication failed.")

    try:
        success, msg, payload = await db.approve_dual_control_request(
            request_id=request_id,
            approver_callsign=operator["callsign"],
            approver_role=operator["role"],
        )
    except RuntimeError as exc:
        raise HTTPException(status_code=503, detail=str(exc))

    if not success:
        raise HTTPException(status_code=400, detail=msg)

    logger.info(f"DUAL_CONTROL_APPROVED: id={request_id} approver={operator['callsign']}")
    return {"success": True, "detail": msg, "payload": payload}


@app.post("/api/v1/dual-control/requests/{request_id}/reject")
async def reject_dual_control_request(
    request_id: str,
    req: DualControlRejectRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "settings")
    try:
        success = await db.reject_dual_control_request(
            request_id=request_id,
            approver_callsign=operator["callsign"],
            approver_role=operator["role"],
            reason=req.reason,
        )
    except RuntimeError as exc:
        raise HTTPException(status_code=503, detail=str(exc))
    logger.info(f"DUAL_CONTROL_REJECTED: id={request_id} by={operator['callsign']}")
    return {"success": success}


# ─── 10. Cases Management ─────────────────────────────────────────────────────

@app.get("/api/v1/cases")
def list_cases(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "graph")
    return cases_db


@app.post("/api/v1/cases")
def create_case(
    case_data: Dict[str, Any],
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "graph")
    case_data["opened_by"] = operator["callsign"]
    case_data["opened_at"] = datetime.now(tz=timezone.utc).isoformat()
    cases_db.append(case_data)
    return case_data


# ─── 11. Real-Time Telemetry SSE Stream ───────────────────────────────────────

@app.get("/api/v1/stream")
async def sse_telemetry_stream(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "comms")

    async def event_generator():
        while True:
            data = json.dumps({
                "event":       "telemetry_tick",
                "timestamp":   datetime.now(tz=timezone.utc).isoformat(),
                "attestation": "GREEN",
                "hsm_pcr0":    "VALID",
                "active_nodes": 6,
                "database":    "PostgreSQL" if db.is_connected else "Resilience Mode",
                "backend":     model_zoo.backend,
                "data_source": "LIVE_BACKEND_API" if db.is_connected else "AIR_GAP_SIMULATION",
            })
            yield f"data: {data}\n\n"
            await asyncio.sleep(2.0)

    return StreamingResponse(event_generator(), media_type="text/event-stream")


# ─── 12. Red/Black IPsec ESP Cryptographic Gateway ───────────────────────────

class ESPEncapsulateRequest(BaseModel):
    spi_hex: Optional[str] = "0xA9F42B10"
    payload_text: Optional[str] = None
    payload_b64: Optional[str] = None
    src_ip: Optional[str] = "10.200.1.45"
    dst_ip: Optional[str] = "10.100.0.1"


class ESPDecapsulateRequest(BaseModel):
    esp_packet_b64: str


@app.get("/api/v1/crypto/esp/associations")
def get_esp_security_associations(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "comms")
    return esp_engine.list_security_associations()


@app.post("/api/v1/crypto/esp/encapsulate")
def encapsulate_red_payload(
    req: ESPEncapsulateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "comms")
    if req.payload_text:
        red_bytes = req.payload_text.encode("utf-8")
    elif req.payload_b64:
        red_bytes = base64.b64decode(req.payload_b64)
    else:
        red_bytes = f"Sovereign Tactical Probe | ID={operator['callsign']} | TS={time.time()}".encode("utf-8")

    result = esp_engine.encapsulate_packet(
        spi_hex=req.spi_hex or "0xA9F42B10",
        red_payload=red_bytes,
        src_ip=req.src_ip or "10.200.1.45",
        dst_ip=req.dst_ip or "10.100.0.1"
    )
    logger.info(f"ESP_ENCAPSULATE: operator={operator['callsign']} spi={result['spi']} seq={result['seq_number']}")
    return result


@app.post("/api/v1/crypto/esp/decapsulate")
def decapsulate_black_packet(
    req: ESPDecapsulateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "comms")
    result = esp_engine.decapsulate_packet(req.esp_packet_b64)
    if not result.get("success"):
        raise HTTPException(status_code=400, detail=result.get("error", "ESP Decapsulation error"))
    logger.info(f"ESP_DECAPSULATE: operator={operator['callsign']} spi={result['spi']} seq={result['seq_number']}")
    return result


# ─── 13. ETSI TS 102 232 Lawful Intercept Gateway (HI1, HI2, HI3) ──────────────

class WarrantProvisionRequest(BaseModel):
    target_id: str
    target_name: str
    phone: str
    imsi: Optional[str] = "621200948192841"
    imei: Optional[str] = "864920049281920"
    warrant_ref: str
    court_jurisdiction: str
    duration_days: Optional[int] = 90


class IRIDispatchRequest(BaseModel):
    liid: str
    event_type: str # CALL_ATTEMPT, CALL_ESTABLISHED, CALL_DISCONNECTED, LOCATION_UPDATE, SMS
    source_msisdn: str
    dest_msisdn: str
    imsi: Optional[str] = None
    imei: Optional[str] = None
    cell_cgi: Optional[str] = None
    duration_seconds: Optional[int] = 0


class CCDeliverRequest(BaseModel):
    liid: str
    correlation_id: str
    payload_direction: str # MO / MT
    transcript: str
    media_type: Optional[str] = "VOICE_AMR_WB_16KHZ"
    duration_seconds: Optional[int] = 15


@app.get("/api/v1/li/warrants")
def list_li_warrants(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "evidence")
    return {"count": len(li_gateway.warrants), "warrants": li_gateway.list_warrants()}


@app.post("/api/v1/li/warrants")
def provision_li_warrant(
    req: WarrantProvisionRequest,
    request: Request,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """HI1 Interface: Requires dual-control enrollment authorization."""
    _enforce(operator, "operator:enroll", "lawful_intercept_warrants")
    ctx = _tr.extract_context_from_headers(request.headers)
    op_attrs = _tr.operator_attributes(operator)
    op_attrs.update(_tr.military_attributes(
        classification=_tr.ClassificationTOPSECRET,
        operation="LAWFUL_INTERCEPT_WARRANT_PROVISION",
        mission_id=str(req.target_id),
    ))
    op_attrs.update({
        _tr.AttrAuditEvent: "li_warrant_provision",
        _tr.AttrTargetID: str(req.target_id),
        _tr.AttrRiskLevel: "CRITICAL",
        "li.warrant_ref": req.warrant_ref,
        "li.court_jurisdiction": req.court_jurisdiction,
        "li.duration_days": req.duration_days or 90,
    })
    ctx, li_span = _tr.start_server_span(
        ctx, _TRACE_SERVICE, "POST /api/v1/li/warrants", _tr.PlaneTrust, op_attrs,
    )
    try:
        result = li_gateway.provision_warrant(
            target_id=req.target_id,
            target_name=req.target_name,
            phone=req.phone,
            imsi=req.imsi or "621200948192841",
            imei=req.imei or "864920049281920",
            warrant_ref=req.warrant_ref,
            court_jurisdiction=req.court_jurisdiction,
            authorized_by=operator["callsign"],
            duration_days=req.duration_days or 90
        )
        if result.get("liid"):
            li_span.set_attribute("li.liid", str(result["liid"]))
        li_span.set_attribute("li.warrants_count", len(li_gateway.warrants))
        _tr.record_success(li_span)
        return result
    except HTTPException:
        raise
    except Exception as exc:
        _tr.record_error(li_span, exc)
        raise
    finally:
        li_span.end()


@app.post("/api/v1/li/intercept/iri")
def dispatch_iri_record(
    req: IRIDispatchRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "evidence")
    result = li_gateway.dispatch_iri_event(
        liid=req.liid,
        event_type=req.event_type,
        source_msisdn=req.source_msisdn,
        dest_msisdn=req.dest_msisdn,
        imsi=req.imsi,
        imei=req.imei,
        cell_cgi=req.cell_cgi,
        duration_seconds=req.duration_seconds or 0
    )
    if not result.get("success"):
        raise HTTPException(status_code=400, detail=result.get("error"))
    return result


@app.post("/api/v1/li/intercept/cc")
def deliver_cc_record(
    req: CCDeliverRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "evidence")
    result = li_gateway.deliver_cc_payload(
        liid=req.liid,
        correlation_id=req.correlation_id,
        payload_direction=req.payload_direction,
        transcript=req.transcript,
        media_type=req.media_type or "VOICE_AMR_WB_16KHZ",
        duration_seconds=req.duration_seconds or 15
    )
    if not result.get("success"):
        raise HTTPException(status_code=400, detail=result.get("error"))
    return result


@app.get("/api/v1/li/feed/lemf")
def get_lemf_monitoring_feed(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "evidence")
    return li_gateway.get_lemf_feed()


# ─── 14. NDPA 2023 Data Governance & Cryptographic Shredding ──────────────────

class GeofenceValidateRequest(BaseModel):
    lat: float
    lng: float
    zone_hint: Optional[str] = None


class CryptographicShredRequest(BaseModel):
    data_id: str


class SARErasureRequest(BaseModel):
    subject_identifier: str
    justification: str


@app.get("/api/v1/compliance/ndpa/dashboard")
def get_ndpa_compliance_dashboard(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "settings")
    return ndpa_engine.get_compliance_dashboard()


@app.post("/api/v1/compliance/ndpa/geofence/validate")
def validate_geofence(
    req: GeofenceValidateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "geo")
    return ndpa_engine.validate_geofence_minimization(req.lat, req.lng, req.zone_hint)


@app.post("/api/v1/compliance/ndpa/retention/shred")
def execute_shredding(
    req: CryptographicShredRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "settings")
    result = ndpa_engine.execute_cryptographic_shred(req.data_id, operator["callsign"])
    if not result.get("success"):
        raise HTTPException(status_code=400, detail=result.get("error"))
    return result


@app.post("/api/v1/compliance/ndpa/retention/sweep")
def sweep_retention_records(operator: Dict[str, Any] = Depends(get_current_operator)):
    _enforce(operator, "access_module", "settings")
    return ndpa_engine.sweep_expired_records(operator["callsign"])


@app.post("/api/v1/compliance/ndpa/sar/erasure")
def submit_sar_erasure(
    req: SARErasureRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    _enforce(operator, "access_module", "settings")
    return ndpa_engine.submit_subject_erasure_request(
        subject_identifier=req.subject_identifier,
        justification=req.justification,
        initiated_by=operator["callsign"]
    )


@app.post("/api/v1/compliance/ndpa/collection/time-window")
def validate_time_window(
    req: GeofenceValidateRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """NDPA Section 24: Validate that current UTC time falls within the zone's approved collection window."""
    _enforce(operator, "access_module", "geo")
    zone_id = req.zone_hint
    if not zone_id:
        # derive zone from coordinates
        geo = ndpa_engine.validate_geofence_minimization(req.lat, req.lng)
        zone_id = geo.get("zone_id")
    if not zone_id:
        return {"allowed": False, "reason": "No zone matched for coordinates"}
    return ndpa_engine.validate_collection_time_window(zone_id)


class InvestigationArchiveRequest(BaseModel):
    data_id: str
    investigation_ref: str
    court_order_ref: str
    legal_hold_reason: str


@app.get("/api/v1/compliance/ndpa/investigation-archive")
def get_investigation_archive(operator: Dict[str, Any] = Depends(get_current_operator)):
    """Returns the separate investigation archive (role-restricted: SUPERUSER, COMMANDER, SECURITY_AUDITOR)."""
    _enforce(operator, "access_module", "evidence")
    result = ndpa_engine.get_investigation_archive(operator["role"])
    if not result.get("success"):
        raise HTTPException(status_code=403, detail=result.get("error"))
    return result


@app.post("/api/v1/compliance/ndpa/investigation-archive")
def archive_investigation_record(
    req: InvestigationArchiveRequest,
    operator: Dict[str, Any] = Depends(get_current_operator),
):
    """Archives an evidence record under legal-hold, protecting it from automated shredding sweeps."""
    _enforce(operator, "access_module", "evidence")
    result = ndpa_engine.archive_to_investigation(
        data_id=req.data_id,
        investigation_ref=req.investigation_ref,
        court_order_ref=req.court_order_ref,
        legal_hold_reason=req.legal_hold_reason,
        operator_callsign=operator["callsign"]
    )
    if not result.get("success"):
        raise HTTPException(status_code=400, detail=result.get("error"))
    return result




# ─── Entry point ──────────────────────────────────────────────────────────────

if __name__ == "__main__":
    import uvicorn
    import sys

    host = os.getenv("PYTHON_AI_HOST", "127.0.0.1")
    port = int(sys.argv[1]) if len(sys.argv) > 1 else int(os.getenv("PYTHON_AI_PORT", "8000"))
    logger.info(f"Starting SENTINEL Unified Backend on http://{host}:{port}")
    uvicorn.run("server:app", host=host, port=port, reload=False)


# ─── SIGINT / Call Tracing SSE Stream ────────────────────────────────────────
#
# This endpoint drives the real-time call tracing demo for the SENTINEL
# military presentation. It emits a continuous stream of realistic SIGINT
# events that the frontend CallTracingPanel and GeospatialMap consume.
#
# Event types emitted:
#   sigint_call_new        — a new call intercept is acquired
#   sigint_call_update     — call duration tick / signal change / transcript line
#   sigint_call_ended      — call terminated / dropped
#   sigint_tower_handoff   — target hands off between cell towers
#   sigint_imsi_seen       — IMSI captured on tower without active call
#   sigint_device_seen     — IMEI/device spotted in coverage area
#   sigint_ss7_probe       — SS7 signalling probe response (location update)
#   sigint_alert           — anomaly / threat escalation

import random
import math

# ── Simulation corpus ─────────────────────────────────────────────────────────

_SIGINT_TARGETS = [
    {
        "id": "tgt-001", "label": "POI-ALPHA-7",
        "phone": "+234-803-914-8821", "imei": "864920049281920",
        "imsi": "621200948192031", "network": "MTN", "rat": "4G LTE",
        "tower_id": "bts-baga-01", "tower_name": "BTS-BAGA-NORTH",
        "lat": 13.2215, "lng": 13.7112, "risk": "CRITICAL",
        "aliases": ["Mallam Sule", "Abu-Baga"],
    },
    {
        "id": "tgt-002", "label": "CONVOY-BRAVO-3",
        "phone": "+234-814-772-0091", "imei": "358921098234190",
        "imsi": "621300892019482", "network": "Airtel", "rat": "3G UMTS",
        "tower_id": "bts-sambisa-02", "tower_name": "BTS-SAMBISA-EAST",
        "lat": 11.3510, "lng": 13.2015, "risk": "CRITICAL",
        "aliases": ["Vehicle Alpha", "Hilux-3"],
    },
    {
        "id": "tgt-003", "label": "POI-CHARLIE-9",
        "phone": "+234-706-551-9284", "imei": "869201948201923",
        "imsi": "621200194820194", "network": "MTN", "rat": "4G LTE",
        "tower_id": "bts-kukaw-03", "tower_name": "BTS-KUKAWA-CENTRAL",
        "lat": 12.6510, "lng": 14.1520, "risk": "CRITICAL",
        "aliases": ["Financier-X"],
    },
    {
        "id": "tgt-004", "label": "HANDLER-DELTA-2",
        "phone": "+234-902-338-7741", "imei": "352148097612345",
        "imsi": "621110583920147", "network": "Glo", "rat": "3G UMTS",
        "tower_id": "bts-gwoza-01", "tower_name": "BTS-GWOZA-TOWER",
        "lat": 11.085, "lng": 13.690, "risk": "HIGH",
        "aliases": ["Gwoza-Contact"],
    },
    {
        "id": "tgt-005", "label": "LOGISTICS-ECHO-6",
        "phone": "+234-705-119-4422", "imei": "490128374651029",
        "imsi": "621400928374651", "network": "9mobile", "rat": "4G LTE",
        "tower_id": "bts-katsina-01", "tower_name": "BTS-KANKARA-RELAY",
        "lat": 12.820, "lng": 7.460, "risk": "HIGH",
        "aliases": ["Katsina-Supplier"],
    },
]

_CELL_TOWERS = [
    {"id": "bts-baga-01",    "name": "BTS-BAGA-NORTH",     "carrier": "MTN",    "freq": "1800 MHz", "lat": 13.090, "lng": 13.815},
    {"id": "bts-sambisa-02", "name": "BTS-SAMBISA-EAST",   "carrier": "Airtel", "freq": "900 MHz",  "lat": 11.280, "lng": 13.250},
    {"id": "bts-gwoza-01",   "name": "BTS-GWOZA-TOWER",    "carrier": "Glo",    "freq": "900 MHz",  "lat": 11.085, "lng": 13.690},
    {"id": "bts-kukaw-03",   "name": "BTS-KUKAWA-CENTRAL", "carrier": "MTN",    "freq": "1800 MHz", "lat": 12.920, "lng": 13.560},
    {"id": "bts-katsina-01", "name": "BTS-KANKARA-RELAY",  "carrier": "MTN",    "freq": "900 MHz",  "lat": 12.820, "lng": 7.460},
    {"id": "bts-abuja-09",   "name": "BTS-FCT-COMMAND",    "carrier": "9mobile","freq": "2600 MHz", "lat": 9.078,  "lng": 7.405},
]

_TRANSCRIPT_LINES = [
    [
        "The northern crossing near Baga is open before dawn.",
        "Move the three Hilux units through the dry creek bed now.",
        "Fuel reserves are loaded at checkpoint four.",
        "Await my signal before crossing the border ridge.",
        "The soldiers rotate at 0300. That is our window.",
    ],
    [
        "Received. Fuel reserves loaded at the staging point.",
        "We depart checkpoint four as soon as the satellite pass clears.",
        "Three vehicles confirmed. Weapons are secured in the false floor.",
        "Do not use the main road. Take the riverbed route north.",
        "Contact me on this number only after the handover.",
    ],
    [
        "Cargo arrived at sector B border point.",
        "Awaiting clearance from the finance coordinator.",
        "Transfer the funds through the Hawala broker in Maiduguri.",
        "The second shipment departs Friday before Fajr.",
        "Confirm receipt before I send the next package.",
    ],
    [
        "All units are in position at the forward staging area.",
        "The Gwoza pass is clear. No military presence observed.",
        "Move at first light. Avoid the highway checkpoint.",
        "I have new passports for the three commanders.",
        "The boat crosses Lake Chad at midnight. Be ready.",
    ],
    [
        "The supply line from Katsina is confirmed.",
        "Sixty units of ammunition arrived this morning.",
        "The informant inside the barracks has confirmed the patrol schedule.",
        "Transfer fifteen million naira to the northern account today.",
        "Do not communicate again until I send the code word.",
    ],
]

_CALL_EVENTS = [
    "New call intercept acquired on monitored IMSI",
    "Voice call initiated — tap activated",
    "Encrypted burst transmission detected — decryption in progress",
    "SS7 location update intercepted — triangulating position",
    "IMEI swap detected — device changed since last contact",
    "Call routed through suspicious relay node",
    "Conference bridge with {n} participants detected",
    "VOIP encryption bypass attempted",
    "SMS intercept: encoded message flagged for analysis",
]

_SS7_EVENTS = [
    "MAP-SRI response: subscriber location disclosed",
    "MAP-ATI probe: MSISDN resolved to IMSI",
    "STP relay node exposed — rerouting intercept",
    "HLR query: roaming status — currently in coverage area",
    "VLR update received — target entered new switching zone",
    "SCCP GlobalTitle translation intercepted",
    "MAP-PSI: subscriber state — call forwarding active",
]


def _random_signal() -> dict:
    rssi = random.randint(-105, -62)
    quality = "EXCELLENT" if rssi > -70 else "GOOD" if rssi > -85 else "FAIR" if rssi > -95 else "POOR"
    return {
        "rssi_dbm": rssi,
        "quality": quality,
        "snr_db": round(random.uniform(8, 32), 1),
        "ber": round(random.uniform(0.0, 0.05), 4),
        "timing_advance": random.randint(0, 63),
        "cell_id": f"234{random.randint(10,99)}{random.randint(1000,9999)}",
        "lac": random.randint(1000, 9999),
    }


def _cdr(t: dict, call_id: str, duration: int, partner: dict) -> dict:
    return {
        "call_id": call_id,
        "direction": random.choice(["MO", "MT"]),
        "a_number": t["phone"],
        "b_number": partner["phone"],
        "a_imei": t["imei"],
        "a_imsi": t["imsi"],
        "b_imei": partner["imei"],
        "b_imsi": partner["imsi"],
        "duration_s": duration,
        "tower_id": t["tower_id"],
        "tower_name": t["tower_name"],
        "carrier": t["network"],
        "rat": t["rat"],
        "lat": t["lat"],
        "lng": t["lng"],
        "risk": t["risk"],
        "label": t["label"],
        "aliases": t.get("aliases", []),
        "signal": _random_signal(),
        "timestamp": datetime.now(tz=timezone.utc).isoformat(),
    }


async def _sigint_event_generator():
    """
    Deterministic-feeling but randomised SIGINT event stream.
    Cycles through a state machine for each target:
      IDLE -> RINGING -> ACTIVE_CALL -> ENDED -> IDLE
    Plus asynchronous tower handoffs, IMSI probes, and SS7 events.
    """
    call_states: dict = {t["id"]: {"state": "IDLE", "call_id": None, "duration": 0, "transcript_idx": 0, "transcript_line": 0} for t in _SIGINT_TARGETS}
    tick = 0

    while True:
        tick += 1
        events = []
        now_iso = datetime.now(tz=timezone.utc).isoformat()

        for tgt in _SIGINT_TARGETS:
            st = call_states[tgt["id"]]

            if st["state"] == "IDLE":
                # 20% chance per tick to start ringing
                if random.random() < 0.20:
                    partner = random.choice([t for t in _SIGINT_TARGETS if t["id"] != tgt["id"]])
                    call_id = f"CDR-{tgt['id'][-3:]}-{random.randint(1000,9999)}"
                    st["state"] = "RINGING"
                    st["call_id"] = call_id
                    st["duration"] = 0
                    st["partner"] = partner
                    st["transcript_idx"] = _SIGINT_TARGETS.index(tgt) % len(_TRANSCRIPT_LINES)
                    st["transcript_line"] = 0
                    events.append(("sigint_call_new", {
                        "cdr": _cdr(tgt, call_id, 0, partner),
                        "event_text": _CALL_EVENTS[0],
                        "call_state": "RINGING",
                    }))

            elif st["state"] == "RINGING":
                # Ring for 1-2 ticks then answer
                if random.random() < 0.65:
                    st["state"] = "ACTIVE_CALL"
                    events.append(("sigint_call_update", {
                        "cdr": _cdr(tgt, st["call_id"], st["duration"], st["partner"]),
                        "event_text": "Voice call connected — live tap active",
                        "call_state": "ACTIVE_CALL",
                        "transcript": "",
                    }))

            elif st["state"] == "ACTIVE_CALL":
                st["duration"] += 3  # 3s per tick
                lines = _TRANSCRIPT_LINES[st["transcript_idx"]]

                # Emit transcript line every ~3 ticks
                transcript_text = ""
                if tick % 3 == 0 and st["transcript_line"] < len(lines):
                    transcript_text = lines[st["transcript_line"]]
                    st["transcript_line"] += 1

                events.append(("sigint_call_update", {
                    "cdr": _cdr(tgt, st["call_id"], st["duration"], st["partner"]),
                    "event_text": f"Active tap — {st['duration']}s elapsed",
                    "call_state": "ACTIVE_CALL",
                    "transcript": transcript_text,
                    "signal": _random_signal(),
                }))

                # 15% chance of tower handoff
                if random.random() < 0.15:
                    new_tower = random.choice([tw for tw in _CELL_TOWERS if tw["id"] != tgt["tower_id"]])
                    events.append(("sigint_tower_handoff", {
                        "target_id": tgt["id"],
                        "label": tgt["label"],
                        "from_tower": tgt["tower_id"],
                        "to_tower": new_tower["id"],
                        "to_tower_name": new_tower["name"],
                        "carrier": new_tower["carrier"],
                        "new_lat": new_tower["lat"] + random.uniform(-0.05, 0.05),
                        "new_lng": new_tower["lng"] + random.uniform(-0.05, 0.05),
                        "timestamp": now_iso,
                    }))
                    tgt["tower_id"] = new_tower["id"]
                    tgt["tower_name"] = new_tower["name"]

                # 12% chance of ending call
                if random.random() < 0.12:
                    st["state"] = "ENDED"
                    events.append(("sigint_call_ended", {
                        "cdr": _cdr(tgt, st["call_id"], st["duration"], st["partner"]),
                        "event_text": f"Call terminated — total duration {st['duration']}s",
                        "call_state": "ENDED",
                        "cause": random.choice(["normal_clearing", "radio_link_failure", "subscriber_absent", "call_rejected"]),
                    }))

            elif st["state"] == "ENDED":
                st["state"] = "IDLE"
                st["call_id"] = None
                st["duration"] = 0

        # SS7 probe event every 4 ticks
        if tick % 4 == 0:
            tgt = random.choice(_SIGINT_TARGETS)
            events.append(("sigint_ss7_probe", {
                "target_id": tgt["id"],
                "label": tgt["label"],
                "msisdn": tgt["phone"],
                "imsi": tgt["imsi"],
                "probe_type": random.choice(["MAP-SRI", "MAP-ATI", "MAP-PSI", "HLR-Query"]),
                "event_text": random.choice(_SS7_EVENTS),
                "tower_id": tgt["tower_id"],
                "lat": tgt["lat"] + random.uniform(-0.02, 0.02),
                "lng": tgt["lng"] + random.uniform(-0.02, 0.02),
                "timestamp": now_iso,
            }))

        # IMSI passive detection every 6 ticks
        if tick % 6 == 0:
            tgt = random.choice(_SIGINT_TARGETS)
            tower = random.choice(_CELL_TOWERS)
            events.append(("sigint_imsi_seen", {
                "target_id": tgt["id"],
                "label": tgt["label"],
                "imsi": tgt["imsi"],
                "imei": tgt["imei"],
                "tower_id": tower["id"],
                "tower_name": tower["name"],
                "carrier": tower["carrier"],
                "lat": tower["lat"] + random.uniform(-0.03, 0.03),
                "lng": tower["lng"] + random.uniform(-0.03, 0.03),
                "signal": _random_signal(),
                "event_text": f"IMSI {tgt['imsi'][:8]}... passive capture on {tower['name']}",
                "timestamp": now_iso,
            }))

        # Threat alert every 10 ticks
        if tick % 10 == 0:
            tgt = random.choice([t for t in _SIGINT_TARGETS if t["risk"] == "CRITICAL"])
            events.append(("sigint_alert", {
                "target_id": tgt["id"],
                "label": tgt["label"],
                "severity": "CRITICAL",
                "event_text": random.choice([
                    f"CRITICAL: {tgt['label']} — encrypted burst detected, decryption required",
                    f"ALERT: Multiple IMSI registrations for {tgt['phone']} — possible SIM swap",
                    f"WARNING: {tgt['label']} entered exclusion zone — escalate to commander",
                    f"PRIORITY: SS7 interception confirmed for {tgt['imsi'][:10]}...",
                ]),
                "timestamp": now_iso,
            }))

        for evt_type, payload in events:
            data = json.dumps({"type": evt_type, "payload": payload})
            yield f"data: {data}\n\n"

        await asyncio.sleep(3.0)


@app.get("/api/v1/sigint/stream")
async def sigint_stream(operator: Dict[str, Any] = Depends(get_current_operator)):
    """
    Real-time SIGINT / GSM call tracing SSE stream.
    Emits CDR events, call state transitions, SS7 probes, IMSI captures,
    tower handoffs, and threat alerts on a realistic 3-second cadence.
    Requires authentication — access_module: comms.
    """
    _enforce(operator, "access_module", "comms")
    return StreamingResponse(_sigint_event_generator(), media_type="text/event-stream")


@app.get("/api/v1/sigint/targets")
async def get_sigint_targets(operator: Dict[str, Any] = Depends(get_current_operator)):
    """Returns the current SIGINT target roster for bootstrap / initial load."""
    _enforce(operator, "access_module", "comms")
    return {"targets": _SIGINT_TARGETS, "towers": _CELL_TOWERS, "count": len(_SIGINT_TARGETS)}

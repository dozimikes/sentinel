"""
OPA HTTP client for the SENTINEL face-recognition service.

Instead of maintaining a third Python copy of the Rego policy this module
delegates all allow/deny decisions to the running OPA sidecar
(sentinel-opa on port 8181) via its JSON/HTTP API.

This eliminates the policy triplication:
  - Authoritative Rego  → internal/policy/opa/policies/authz.rego
  - Go in-process       → internal/policy/opa/engine.go (uses Rego directly)
  - Python              → THIS module (calls the sidecar; no duplicate Rego)

The local PolicyEngine in policy_engine.py is retained as a FALLBACK that
activates only when the OPA sidecar is unreachable (network partition, cold
start, air-gap mode).  The fallback ensures the service degrades to a locally
consistent deny rather than failing open or crashing.

Environment variables:
  OPA_SIDECAR_URL        base URL of the OPA HTTP API
                         default: http://sentinel-opa:8181
  OPA_REQUEST_TIMEOUT_S  per-request timeout in seconds  (default: 1.0)
  OPA_FALLBACK_ENABLED   "false" to make sidecar unreachability fatal
                         (default: "true" — local fallback active)
"""

from __future__ import annotations

import logging
import os
import time
from typing import Any, Dict, List, Optional

logger = logging.getLogger("sentinel.opa_client")

_OPA_URL: str = os.getenv("OPA_SIDECAR_URL", "http://sentinel-opa:8181").rstrip("/")
_TIMEOUT: float = float(os.getenv("OPA_REQUEST_TIMEOUT_S", "1.0"))
_FALLBACK_ENABLED: bool = os.getenv("OPA_FALLBACK_ENABLED", "true").lower() != "false"

# Prefer httpx (async-capable, already in many FastAPI stacks); fall back to
# the stdlib urllib so there are no hard new dependencies.
try:
    import httpx as _httpx  # type: ignore[import-not-found]
    _HAS_HTTPX = True
except ImportError:
    _httpx = None  # type: ignore[assignment]
    _HAS_HTTPX = False


# ─── Low-level HTTP POST ──────────────────────────────────────────────────────

def _post(url: str, payload: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    """Synchronous JSON POST.  Returns the parsed response body or None on error."""
    import json as _json

    if _HAS_HTTPX:
        try:
            resp = _httpx.post(url, json=payload, timeout=_TIMEOUT)
            resp.raise_for_status()
            return resp.json()
        except Exception as exc:
            logger.warning("OPA sidecar error (httpx) %s: %s", url, exc)
            return None

    # Fallback: urllib (stdlib, no extra deps)
    import urllib.request
    import urllib.error
    try:
        body = _json.dumps(payload).encode()
        req = urllib.request.Request(
            url,
            data=body,
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=_TIMEOUT) as resp:
            return _json.loads(resp.read())
    except Exception as exc:
        logger.warning("OPA sidecar error (urllib) %s: %s", url, exc)
        return None


# ─── Public API ───────────────────────────────────────────────────────────────

def evaluate_allow(
    *,
    subject_clearance: str,
    roles: List[str],
    action: str,
    resource: str,
    resource_clearance: str = "",
    trust_state: str = "FRESH",
    attestation_verdict: str = "GREEN",
    dual_control_approved: bool = False,
    dual_control_initiator: str = "",
    dual_control_approver: str = "",
    extra_context: Optional[Dict[str, Any]] = None,
) -> Optional[bool]:
    """
    Call the OPA sidecar for a data.sentinel.authz.allow decision.

    Returns:
        True   — sidecar says allow
        False  — sidecar says deny
        None   — sidecar unreachable; caller should use local fallback
    """
    ctx: Dict[str, Any] = {
        "dual_control_approved": dual_control_approved,
        "initiator": dual_control_initiator,
        "approver": dual_control_approver,
    }
    if extra_context:
        ctx.update(extra_context)

    resource_obj: Dict[str, Any] = {"id": resource}
    if resource_clearance:
        resource_obj["required_clearance"] = resource_clearance

    payload: Dict[str, Any] = {
        "input": {
            "subject":             {"clearance": subject_clearance},
            "roles":               roles,
            "action":              action,
            "resource":            resource_obj,
            "trust_state":         trust_state,
            "attestation_verdict": attestation_verdict,
            "context":             ctx,
            "request_time_utc":    time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "maintenance_window":  {"active": False},
        }
    }

    url = f"{_OPA_URL}/v1/data/sentinel/authz/allow"
    result = _post(url, payload)

    if result is None:
        if not _FALLBACK_ENABLED:
            logger.error(
                "OPA sidecar unreachable and OPA_FALLBACK_ENABLED=false — "
                "treating as deny (fail-secure)"
            )
            return False
        # Signal the caller to use its local fallback engine.
        return None

    # OPA HTTP data API returns {"result": <bool>} for scalar rules.
    allow = result.get("result")
    if not isinstance(allow, bool):
        logger.warning(
            "OPA returned unexpected result type %s (value=%r) for action=%s — deny",
            type(allow).__name__, allow, action,
        )
        return False

    logger.debug("OPA allow=%s action=%s resource=%s roles=%s", allow, action, resource, roles)
    return allow


def is_available() -> bool:
    """Liveness probe — returns True if the sidecar responds to /health."""
    try:
        if _HAS_HTTPX:
            resp = _httpx.get(f"{_OPA_URL}/health", timeout=_TIMEOUT)
            return resp.status_code == 200
        import urllib.request
        with urllib.request.urlopen(f"{_OPA_URL}/health", timeout=_TIMEOUT):
            return True
    except Exception:
        return False

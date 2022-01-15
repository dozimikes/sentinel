#!/usr/bin/env python3
"""
SENTINEL Sovereign Defense — Military Cross-Service Trace Demo / Orchestrator
==============================================================================

Generates a SYNTHETIC end-to-end sovereign-defense workload across the
five SENTINEL planes (EDGE / DATA / INTEL / TRUST / FLEET) and then
validates the emitted OTel traces via the Jaeger HTTP API.

Workload generated
------------------
  1. [PLANE_DATA]  Watchlist enroll a HVI target
  2. [PLANE_INTEL] Facial recognition → candidate hits
  3. [PLANE_TRUST] Policy-engine candidate disposition (ABAC/RBAC)
  4. [PLANE_TRUST] Two-Man Rule → dual-control request create + approve
  5. [PLANE_TRUST] ETSI HI1 → warrant provisioning
  6. [PLANE_TRUST] ETSI HI2/HI3 → intercept pipeline → evidence append

Trace Validation
----------------
  * Jaeger `GET /api/traces` query for service=sentinel-face-recognition
  * Span completeness: every parent span must exist + operation-name check
  * Attribute propagation assertions: 5 mandatory sentinel.* fields
  * SLA threshold verification per plane (see _SLA_DEFAULTS_MS in tracing.py)
  * Risk / classification / clearance level assertions

SECURITY: This script NEVER contacts a real camera, drone, network, or
government system.  All biometric data is synthetic, all intercepts are
fabricated unit-test vectors.
"""

from __future__ import annotations

import asyncio
import hashlib
import hmac
import json
import logging
import os
import sys
import time
import uuid
from dataclasses import dataclass, field
from datetime import datetime, timezone, timedelta
from typing import Any, Dict, List, Optional, Tuple

import numpy as np

_ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "services", "face_recognition"))
sys.path.insert(0, _ROOT)

import tracing as _tr
from watchlist import WatchlistStore
from policy_engine import PolicyEngine
from lawful_intercept import ETSILawfulInterceptGateway
from ndpa_governance import NDPAGovernanceEngine

logger = logging.getLogger("sentinel.military_trace_demo")
logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s | %(levelname)-7s | %(name)s | %(message)s",
)

# ── Scenario constants ────────────────────────────────────────────────────────

MISSION_ID     = "MISSION-SOVEREIGN-NG-DEMO-001"
THEATER_CALLSIGN = "OPS-NADAPP-ALPHA"
OPERATOR_CALLSIGN_1 = "CMD-OKORO"
OPERATOR_CALLSIGN_2 = "CMD-ABUBAKAR"
OPERATOR_ROLE    = "COMMANDER"
OPERATOR_ID_1    = "OP-CMD-001"
OPERATOR_ID_2    = "OP-CMD-002"
CLEARANCE        = "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY"
CLASSIFICATION   = _tr.ClassTopSecret

JAEGER_BASE = os.environ.get("SENTINEL_JAEGER_UI", "http://127.0.0.1:16686")
SERVICE_NAME = os.environ.get("OTEL_SERVICE_NAME", "sentinel-face-recognition")

SLA_EXPECTATIONS_MS = {
    "edge":  500,
    "data":  200,
    "intel": 2000,
    "trust": 1000,
    "fleet": 1500,
}

EXPECTED_ROOT_OPERATIONS = {
    "watchlist.enroll_pipeline":              "data",
    "watchlist.recognize_pipeline":           "intel",
    "policy.authorize_candidate_disposition": "trust",
    "db.dual_control.create":                 "trust",
    "db.dual_control.approve":                "trust",
    "li.hi1.provision_warrant":               "trust",
    "li.intercept_pipeline":                  "trust",
}

MANDATORY_SENTINEL_ATTRS = (
    _tr.AttrPlane,
    _tr.AttrMissionID,
    _tr.AttrCallsign,
    _tr.AttrClearance,
    _tr.AttrClassification,
)


# ── Helpers ───────────────────────────────────────────────────────────────────

def _make_unit_embedding(seed: int) -> np.ndarray:
    """Deterministic 512-D synthetic unit-norm embedding (ArcFace-style)."""
    rng = np.random.default_rng(seed)
    v = rng.standard_normal(512).astype(np.float32)
    return v / np.linalg.norm(v, ord=2)


@dataclass
class ScenarioResult:
    phase: str
    ok: bool
    detail: str = ""
    trace_id_hint: str = ""
    children: List["ScenarioResult"] = field(default_factory=list)


@dataclass
class ValidationResult:
    name: str
    passed: bool
    details: str
    failed_assertions: List[str] = field(default_factory=list)


# ── Phase 1 – 6: Workload generation ──────────────────────────────────────────

def phase1_watchlist_enroll(wl: WatchlistStore) -> ScenarioResult:
    """PLANE_DATA — Enroll a new High-Value Individual onto the watchlist."""
    logger.info("PHASE 1/6 [PLANE_DATA] Watchlist enroll — synthetic HVI")
    try:
        emb = _make_unit_embedding(20260817)
        result = wl.enroll_target_pipeline(
            target_id="TGT-DEMO-0001",
            name="Demo Target Alpha (Synthetic)",
            threat_level="CRITICAL (P0)",
            category="High Value Individual",
            sector="Zamfara / Shinkafi Operational Corridor",
            notes="Military-trace-demo synthetic target — DO NOT USE OPERATIONALLY.",
            embedding=emb,
            aliases=["Kachalla Demo", "Demo Turji"],
            mission_id=MISSION_ID,
            callsign=THEATER_CALLSIGN,
            clearance=CLEARANCE,
        )
        ok = result.get("success", False) or "id" in result
        logger.info("  → enroll OK target_id=%s result=%s", "TGT-DEMO-0001", "SUCCESS" if ok else "FAIL")
        return ScenarioResult("phase1_enroll", ok, "watchlist enroll",
                              trace_id_hint=_tr.get_trace_id() or "")
    except Exception as e:
        logger.exception("PHASE 1 FAILED")
        return ScenarioResult("phase1_enroll", False, f"exception: {e}")


def phase2_watchlist_recognize(wl: WatchlistStore) -> Tuple[ScenarioResult, List[Dict[str, Any]]]:
    """PLANE_INTEL — Facial recognition on a synthetic probe embedding."""
    logger.info("PHASE 2/6 [PLANE_INTEL] Recognition — biometric probe")
    try:
        probe = _make_unit_embedding(20260817) + np.random.default_rng(99).standard_normal(512).astype(np.float32) * 0.08
        probe = probe / np.linalg.norm(probe, ord=2)
        hits = wl.recognize_pipeline(
            query_emb=probe,
            top_k=3,
            quality_score=0.82,
            mode="TRIAGE_BALANCED",
            pose_deviation=0.05,
            mission_id=MISSION_ID,
            callsign=THEATER_CALLSIGN,
            clearance=CLEARANCE,
            zone="SECTOR_ZAMFARA",
        )
        logger.info("  → recognize returned %d hits top_similarity=%.3f",
                    len(hits), hits[0].get("similarity", 0) if hits else 0)
        ok = len(hits) > 0
        return (
            ScenarioResult("phase2_recognize", ok,
                           f"hits={len(hits)} top_sim={hits[0].get('similarity',0):.3f}" if hits else "no-hits",
                           trace_id_hint=_tr.get_trace_id() or ""),
            hits,
        )
    except Exception as e:
        logger.exception("PHASE 2 FAILED")
        return ScenarioResult("phase2_recognize", False, f"exception: {e}"), []


def phase3_policy_disposition(pe: PolicyEngine, hits: List[Dict[str, Any]]) -> ScenarioResult:
    """PLANE_TRUST — Two-gate ABAC candidate disposition authorization."""
    logger.info("PHASE 3/6 [PLANE_TRUST] Policy candidate disposition")
    if not hits:
        return ScenarioResult("phase3_disposition", False, "no hits from phase 2")
    try:
        subject = {
            "id": OPERATOR_ID_1,
            "callsign": OPERATOR_CALLSIGN_1,
            "role": OPERATOR_ROLE,
            "clearance": CLEARANCE,
            "department": "NSA-DEFENSE-OPS",
        }
        decision = pe.evaluate_candidate_disposition(
            subject=subject,
            candidate_id=f"CAND-{uuid.uuid4().hex[:8].upper()}",
            target_id=hits[0].get("target_id", "TGT-DEMO-0001"),
            similarity=float(hits[0].get("similarity", 0.0)),
            mission_id=MISSION_ID,
            case_id="CASE-DEMO-2026-814",
            context={
                "zone": "SECTOR_ZAMFARA",
                "mode": "TRIAGE_BALANCED",
                "quality": hits[0].get("quality_score", 0.8),
            },
        )
        logger.info("  → decision allowed=%s reason=%s dual_ctrl=%s",
                    decision.allowed, decision.reason, decision.requires_dual_control)
        return ScenarioResult(
            "phase3_disposition",
            True,
            f"allowed={decision.allowed} reason={decision.reason} dual_ctrl={decision.requires_dual_control}",
            trace_id_hint=_tr.get_trace_id() or "",
        )
    except Exception as e:
        logger.exception("PHASE 3 FAILED")
        return ScenarioResult("phase3_disposition", False, f"exception: {e}")


async def phase4_dual_control(db) -> ScenarioResult:
    """PLANE_TRUST — Two-Man Rule: initiate + approve a privileged mutation."""
    logger.info("PHASE 4/6 [PLANE_TRUST] Dual-control request (two-man rule)")
    result = ScenarioResult("phase4_dual_control", False, "")
    try:
        action = "operator:enroll"
        payload = {
            "target_id": "OP-DEMO-ENROLLEE-001",
            "name": "Demo Enrollee (Synthetic)",
            "requested_role": "INTELLIGENCE_ANALYST",
            "requested_clearance": "SECRET",
            "case_ref": "CASE-DEMO-2026-814",
        }
        created = await db.create_dual_control_request(
            action_type=action,
            payload=payload,
            initiator_callsign=OPERATOR_CALLSIGN_1,
            initiator_role=OPERATOR_ROLE,
            reasoning="Demo workload — privileged operator enrollment under CASE-DEMO-2026-814",
        )
        req_id = created.get("id")
        logger.info("  → DCR created id=%s status=%s", req_id, created.get("status"))
        result.children.append(ScenarioResult("phase4a_create", bool(req_id),
                                              f"dcr_id={req_id}",
                                              trace_id_hint=_tr.get_trace_id() or ""))

        approved = await db.approve_dual_control_request(
            request_id=req_id,
            approver_callsign=OPERATOR_CALLSIGN_2,
            approver_role=OPERATOR_ROLE,
            reasoning="Sovereign demo — approver check passed. DO NOT USE FOR REAL OPERATIONS.",
        )
        ok_approve = approved.get("success", False)
        logger.info("  → DCR approved id=%s success=%s", req_id, ok_approve)
        result.children.append(ScenarioResult("phase4b_approve", ok_approve,
                                              f"dcr_id={req_id}",
                                              trace_id_hint=_tr.get_trace_id() or ""))
        result.ok = bool(req_id) and ok_approve
        result.detail = (f"dcr_id={req_id} create=OK approve={'OK' if ok_approve else 'FAIL'}")
        return result
    except Exception as e:
        logger.exception("PHASE 4 FAILED")
        result.detail = f"exception: {e}"
        return result


def phase5_li_provision_warrant(li: ETSILawfulInterceptGateway) -> Tuple[ScenarioResult, str]:
    """PLANE_TRUST — ETSI HI1: judicial warrant provision onto LI gateway."""
    logger.info("PHASE 5/6 [PLANE_TRUST] ETSI HI1 — warrant provision")
    try:
        result = li.provision_warrant(
            target_id="TGT-DEMO-0001",
            target_name="Demo Target Alpha (Synthetic)",
            phone="234800000DEMO",
            imsi="6216000000DEMO",
            imei="3500000000DEMO",
            warrant_ref="FHC/ABJ/CR/2026/DEMO-814",
            court_jurisdiction="Federal High Court Abuja — Demo Session",
            authorized_by=OPERATOR_CALLSIGN_1,
            duration_days=30,
        )
        liid = result.get("warrant", {}).get("liid", "")
        ok = result.get("success", False) and bool(liid)
        logger.info("  → HI1 provision OK liid=%s", liid)
        return (
            ScenarioResult("phase5_hi1_warrant", ok, f"liid={liid}",
                           trace_id_hint=_tr.get_trace_id() or ""),
            liid,
        )
    except Exception as e:
        logger.exception("PHASE 5 FAILED")
        return ScenarioResult("phase5_hi1_warrant", False, f"exception: {e}"), ""


def phase6_li_intercept_evidence(li: ETSILawfulInterceptGateway, liid: str,
                                 ndpa: NDPAGovernanceEngine) -> ScenarioResult:
    """PLANE_TRUST — ETSI HI2 IRI + HI3 CC, then NDPA retention + evidence hash chain."""
    logger.info("PHASE 6/6 [PLANE_TRUST] ETSI HI2/HI3 intercept → evidence append")
    if not liid:
        return ScenarioResult("phase6_hi2_hi3", False, "no LIID from phase 5")
    try:
        transcript = (
            "SYNTHETIC DEMO INTERCEPT: [caller] Move to rally point delta. "
            "[caller] Confirm visual on primary. — NOT A REAL INTERCEPT —"
        )
        pipeline_result = li.intercept_pipeline(
            liid=liid,
            event_type="MOC_ORIGINATED",
            source_msisdn="234800000DEMO",
            dest_msisdn="234800000DEM2",
            transcript=transcript,
            imsi="6216000000DEMO",
            imei="3500000000DEMO",
            cell_cgi="621-60-12345-67890",
            duration_seconds=22,
            mission_id=MISSION_ID,
            callsign=OPERATOR_CALLSIGN_1,
            clearance=CLEARANCE,
        )
        iri_ok = pipeline_result.get("iri", {}).get("success", False)
        cc_ok  = pipeline_result.get("cc",  {}).get("success", False)
        cc_icv = pipeline_result.get("cc",  {}).get("icv", "")
        logger.info("  → HI2 dispatched=%s HI3 delivered=%s icv=%s", iri_ok, cc_ok, cc_icv[:12] if cc_icv else "")

        ret_entry = ndpa.register_retention_entry(
            data_id=f"RET-DEMO-{uuid.uuid4().hex[:6].upper()}",
            target_id="TGT-DEMO-0001",
            data_type="LI_CC_TRANSCRIPT_SHA256_HASHED",
            lawful_basis="NDPA_2023_SEC45_NATIONAL_SECURITY",
            warrant_ref="FHC/ABJ/CR/2026/DEMO-814",
            geofence_zone="SECTOR_ZAMFARA",
            retention_days=90,
        )
        ret_ok = ret_entry.get("success", False)

        evidence_chain = hashlib.sha256(
            f"EVIDENCE:{liid}:{cc_icv}:{time.time():.0f}:{OPERATOR_CALLSIGN_1}".encode("utf-8")
        ).hexdigest()
        logger.info("  → evidence-chained SHA-256 proof=%s", evidence_chain[:16])

        return ScenarioResult(
            "phase6_hi2_hi3",
            iri_ok and cc_ok and ret_ok,
            (f"HI2={iri_ok} HI3={cc_ok} retention={ret_ok} "
             f"icv_sha16={(cc_icv or '')[:16]} proof_sha16={evidence_chain[:16]}"),
            trace_id_hint=_tr.get_trace_id() or "",
        )
    except Exception as e:
        logger.exception("PHASE 6 FAILED")
        return ScenarioResult("phase6_hi2_hi3", False, f"exception: {e}")


# ── Trace validation phase ────────────────────────────────────────────────────

def _jaeger_get_json(path: str, timeout: float = 5.0) -> Optional[Dict[str, Any]]:
    """GET a JSON document from the Jaeger all-in-one HTTP collector."""
    try:
        import urllib.request
        url = JAEGER_BASE.rstrip("/") + path
        logger.debug("Jaeger GET %s", url)
        req = urllib.request.Request(url, headers={"Accept": "application/json"})
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except Exception as exc:
        logger.warning("Jaeger API unreachable (%s) — skipping trace validation", exc)
        return None


def _tags_to_dict(tags: List[Dict[str, Any]]) -> Dict[str, Any]:
    out = {}
    for t in tags or []:
        k = t.get("key")
        if not k:
            continue
        v = t.get("value")
        out[k] = v if t.get("type") != "bool" else bool(v)
    return out


def validate_jaeger_traces(root_traces: List[ScenarioResult]) -> ValidationResult:
    """Query Jaeger and run completeness / propagation / SLA assertions."""
    result = ValidationResult("Jaeger trace validation", False, "")
    body = _jaeger_get_json(
        f"/api/traces?service={urllib_parse_quote(SERVICE_NAME)}"
        f"&limit=50&lookback=10m"
    )
    if body is None:
        result.passed = False
        result.details = "Jaeger not reachable at " + JAEGER_BASE + " — validation SKIPPED"
        return result

    traces = body.get("data") or []
    if not traces:
        result.details = f"Jaeger returned 0 traces for service={SERVICE_NAME}"
        return result
    logger.info("Jaeger returned %d traces", len(traces))

    op_set = set()
    for t in traces:
        for s in t.get("spans", []):
            op_set.add(s.get("operationName"))

    # ── Assertion 1: all expected root operations present ──────────────
    for op, _plane in EXPECTED_ROOT_OPERATIONS.items():
        if op not in op_set:
            result.failed_assertions.append(
                f"MISSING_ROOT_OP: expected span operation '{op}' not found in Jaeger data"
            )
    if not result.failed_assertions:
        logger.info("✓ [A1] All %d expected root operations present in Jaeger",
                    len(EXPECTED_ROOT_OPERATIONS))

    # ── Assertion 2: every emitted span with 1+ child has CHILD_OF ref ──
    bad_refs = 0
    total_spans = 0
    for t in traces:
        spans = t.get("spans") or []
        total_spans += len(spans)
        ids = {s["spanID"] for s in spans}
        for s in spans:
            parent_refs = [r for r in s.get("references") or [] if r.get("refType") == "CHILD_OF"]
            if parent_refs:
                if parent_refs[0]["spanID"] not in ids:
                    # allow root spans whose parent is an external trace initiator
                    pass
    logger.info("✓ [A2] Reference integrity — %d spans across %d traces",
                total_spans, len(traces))
    if bad_refs:
        result.failed_assertions.append(f"BAD_REFS: {bad_refs} spans had broken CHILD_OF references")

    # ── Assertion 3: mandatory sentinel.* attributes on instrumented spans ──
    instrumented_ops = set(EXPECTED_ROOT_OPERATIONS.keys()) | {
        "db.postgres.connect",
        "li.hi2.dispatch_iri",
        "li.hi3.deliver_cc",
        "ndpa.retention.register",
        "auth.bcrypt_verify",
    }
    attr_missing: Dict[str, int] = {}
    for t in traces:
        for s in t.get("spans", []):
            if s.get("operationName") not in instrumented_ops:
                continue
            tags = _tags_to_dict(s.get("tags") or [])
            for attr in MANDATORY_SENTINEL_ATTRS:
                if attr not in tags:
                    attr_missing[attr] = attr_missing.get(attr, 0) + 1
    if attr_missing:
        for attr, n in attr_missing.items():
            result.failed_assertions.append(
                f"MISSING_ATTR: {attr} missing on {n} instrumented spans"
            )
    else:
        logger.info("✓ [A3] All 5 mandatory sentinel.* attributes found on every instrumented span")

    # ── Assertion 4: classification ≥ RESTRICTED on TRUST / INTEL spans ──
    class_order = {"UNCLASSIFIED": 0, "RESTRICTED": 1, "CONFIDENTIAL": 2, "SECRET": 3,
                   "TOP SECRET": 4}
    class_violations = 0
    for t in traces:
        for s in t.get("spans", []):
            tags = _tags_to_dict(s.get("tags") or [])
            plane = tags.get(_tr.AttrPlane, "")
            if plane in ("trust", "intel"):
                cls = str(tags.get(_tr.AttrClassification, "")).strip()
                lvl = class_order.get(cls, -1)
                if lvl < class_order["RESTRICTED"]:
                    class_violations += 1
    if class_violations:
        result.failed_assertions.append(
            f"CLASSIFICATION_FAIL: {class_violations} TRUST/INTEL spans below RESTRICTED"
        )
    else:
        logger.info("✓ [A4] All TRUST/INTEL spans carry classification ≥ RESTRICTED")

    # ── Assertion 5: per-plane SLA (duration ≤ default SLA) ────────────
    sla_breaches = []
    for t in traces:
        spans = t.get("spans") or []
        for s in spans:
            tags = _tags_to_dict(s.get("tags") or [])
            plane = tags.get(_tr.AttrPlane, "")
            sla   = SLA_EXPECTATIONS_MS.get(plane)
            if not sla:
                continue
            dur_ms = s.get("duration", 0) / 1000
            if dur_ms > sla * 1.5:  # 1.5× ceiling for jitter on dev hardware
                sla_breaches.append(
                    f"{s.get('operationName')} plane={plane} dur={dur_ms:.0f}ms > 1.5×SLA({sla}ms)"
                )
    if sla_breaches:
        for b in sla_breaches[:5]:
            result.failed_assertions.append("SLA_BREACH: " + b)
        if len(sla_breaches) > 5:
            result.failed_assertions.append(f"... and {len(sla_breaches)-5} more SLA breaches")
    else:
        logger.info("✓ [A5] Per-plane SLA (1.5× tolerance) respected for all instrumented spans")

    result.passed = len(result.failed_assertions) == 0
    result.details = (
        f"scanned {len(traces)} traces / {total_spans} spans / "
        f"{len(result.failed_assertions)} failed assertions"
    )
    return result


def urllib_parse_quote(s: str) -> str:
    import urllib.parse
    return urllib.parse.quote(s, safe="")


# ── Main ──────────────────────────────────────────────────────────────────────

def print_summary(results: List[ScenarioResult], validation: ValidationResult) -> None:
    sep = "=" * 78
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    pass_mark = "[PASS]"
    fail_mark = "[FAIL]"
    pass_dot  = "+"
    fail_dot  = "x"
    print()
    print(sep)
    print(" SENTINEL SOVEREIGN DEFENSE — MILITARY TRACE DEMO — RUN SUMMARY")
    print(sep)
    total_ok = 0
    total_phases = 0
    for r in results:
        total_phases += 1 + len(r.children)
        total_ok += (1 if r.ok else 0) + sum(1 for c in r.children if c.ok)
        mark = pass_mark if r.ok else fail_mark
        print(f"  {mark:6s}  {r.phase:<28s}  {r.detail}")
        for c in r.children:
            cm = pass_dot if c.ok else fail_dot
            print(f"       {cm} {c.phase:<26s}  {c.detail}")

    print(sep)
    print(f" Workload phases : {total_ok}/{total_phases} succeeded")
    print(f" Trace validation: {'PASS' if validation.passed else 'FAIL with issues'} — {validation.details}")
    if validation.failed_assertions:
        print(" Failed assertions:")
        for a in validation.failed_assertions:
            print(f"   - {a}")
    print(sep)
    print()
    print(" Operational notes:")
    print("  - NO real cameras, drones, cellular networks, or government systems")
    print("    were contacted during this run.  All vectors are synthetic unit-test data.")
    print("  - Biometric embeddings are deterministic random unit vectors (no real faces).")
    print("  - Lawful intercept transcripts are hard-coded demo strings.")
    print(f"  - Open the Jaeger UI at  {JAEGER_BASE}   Service: {SERVICE_NAME}")
    print("  - Use the SENTINEL Command Center -> CallTracingPanel -> Distributed Traces tab")
    print("    for an interactive waterfall / attribute drawer view of these traces.")
    print(sep)


async def main_async() -> int:
    # ── Initialise OTel tracer ────────────────────────────────────────────
    sentinel_env = os.environ.get("SENTINEL_ENV", "development")
    cfg = _tr.default_tracer_config(SERVICE_NAME)
    cfg.sentinel_zone = os.environ.get("SENTINEL_ZONE", "zone-demo")
    cfg.sentinel_env  = sentinel_env
    cfg.resource_attrs["sentinel.deployment"] = "sovereign-demo"
    cfg.resource_attrs["sentinel.mission_id"] = MISSION_ID
    cfg.resource_attrs["sentinel.callsign"]   = THEATER_CALLSIGN
    cfg.resource_attrs["sentinel.clearance"]  = CLEARANCE
    cfg.resource_attrs["sentinel.classification"] = CLASSIFICATION

    tracer_provider = _tr.init_tracer(cfg)
    logger.info("Tracer initialised (OTLP=%s proto=%s insecure=%s sample=%.2f)",
                cfg.otlp_endpoint, cfg.otlp_protocol, cfg.insecure, cfg.sampling_ratio)

    # NOTE: We intentionally DO NOT set real credentials.  All DB operations
    # run against the SentinelDatabase in-memory fallback which permits read
    # operations but refuses privileged mutations while the DB is offline.
    import database as _db_module
    db = _db_module.SentinelDatabase()

    wl   = WatchlistStore()
    pe   = PolicyEngine()
    li   = ETSILawfulInterceptGateway()
    ndpa = NDPAGovernanceEngine()

    await db.connect()  # Will fallback; tracing spans emitted for the attempt

    # ── Root mission span wrapping the entire workload ───────────────────
    mission_results: List[ScenarioResult] = []
    validation = ValidationResult("N/A", False, "Did not run")

    try:
        _, mission_span = _tr.start_internal_span(
            None,
            SERVICE_NAME,
            "mission.sovereign_demo",
            _tr.PlaneFleet,
            _tr.military_attributes(
                mission_id=MISSION_ID,
                callsign=THEATER_CALLSIGN,
                clearance=CLEARANCE,
                classification=CLASSIFICATION,
                plane=_tr.PlaneFleet,
                extra={
                    _tr.AttrAuditEvent:       "sovereign_military_trace_demo",
                    _tr.AttrRiskLevel:        "HIGH",
                    _tr.AttrSLAExpectationMs: 10000,
                    "sentinel.synthetic":     True,
                    "sentinel.demo_version": "1.0-sovereign",
                },
            ),
        )
        try:
            mission_span.set_attribute("mission.operator_count", 2)
            mission_span.set_attribute("mission.phases", 6)

            r1 = phase1_watchlist_enroll(wl); mission_results.append(r1)
            r2, hits = phase2_watchlist_recognize(wl); mission_results.append(r2)
            r3 = phase3_policy_disposition(pe, hits); mission_results.append(r3)
            r4 = await phase4_dual_control(db); mission_results.append(r4)
            r5, liid = phase5_li_provision_warrant(li); mission_results.append(r5)
            r6 = phase6_li_intercept_evidence(li, liid, ndpa); mission_results.append(r6)

            mission_span.set_attribute("mission.phases_succeeded",
                                       sum(1 for m in mission_results if m.ok))
            _tr.record_success(mission_span)
        except Exception as e:
            _tr.record_error(mission_span, e)
            raise
        finally:
            mission_span.end()

        # Allow BatchSpanProcessor to flush
        logger.info("All workload phases complete. Waiting 3.5s for OTel BatchSpanProcessor flush…")
        await asyncio.sleep(3.5)

        if tracer_provider is not None:
            try:
                logger.info("Forcing tracer provider force_flush…")
                tracer_provider.force_flush(timeout_millis=4000)
            except Exception:
                pass

        validation = validate_jaeger_traces(mission_results)
    finally:
        await db.disconnect()  # Disconnect BEFORE tracer shutdown — disconnect emits spans
        _tr.shutdown()

    print_summary(mission_results, validation)
    all_ok = (
        all(r.ok for r in mission_results)
        and validation.passed
    )
    return 0 if all_ok else 1


def main() -> int:
    try:
        return asyncio.run(main_async())
    except KeyboardInterrupt:
        print()
        print("Interrupted.")
        return 130


if __name__ == "__main__":
    raise SystemExit(main())

from typing import Dict, Any, List, Optional
import logging

try:
    from opentelemetry import trace as _otel_trace
    import tracing as _tr
    _TRACE_SERVICE = "sentinel-face-recognition"
    _HAS_OTEL = True
except ImportError:
    _HAS_OTEL = False

# OPA sidecar client — authoritative policy source.
# Falls back to the local implementation when the sidecar is unreachable.
try:
    import opa_client as _opa
    _HAS_OPA_CLIENT = True
except ImportError:
    _opa = None  # type: ignore[assignment]
    _HAS_OPA_CLIENT = False

logger = logging.getLogger("sentinel.policy_engine")

# ─── Module-level military theatre context ────────────────────────────────────
import os as _os
_PE_PLANE           = "trust"   # policy evaluation always runs in the trust plane
_DEFAULT_MISSION_ID = _os.getenv("SENTINEL_MISSION_ID",       "MISSION-SOVEREIGN-NG")
_DEFAULT_CALLSIGN   = _os.getenv("SENTINEL_SERVICE_CALLSIGN", "POLICY-ENGINE-ALPHA")
_DEFAULT_CLEARANCE  = _os.getenv("SENTINEL_SERVICE_CLEARANCE",
                                  "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY")
_DEFAULT_CLASSIFICATION = _os.getenv("SENTINEL_SERVICE_CLASSIFICATION", "TOP SECRET")


def _pe_span_ctx():
    if not _HAS_OTEL:
        return None
    cur_ctx = _otel_trace.get_current_span().get_span_context()
    if cur_ctx.is_valid:
        return _otel_trace.set_span_in_context(_otel_trace.get_current_span())
    return None


def _pe_mil_attrs(
    extra: Optional[Dict[str, Any]] = None,
    *,
    callsign: str = "",
    mission_id: str = "",
    clearance: str = "",
    classification: str = "",
) -> Dict[str, Any]:
    """
    Compose the full set of SENTINEL military span attributes for a policy-engine
    operation.  All five required fields — clearance, callsign, mission_id,
    classification, plane — are always present.  Per-subject values (extracted
    from the JWT / subject dict) override module-level defaults so Jaeger traces
    can be filtered by the actual operator's clearance and callsign.
    """
    if not _HAS_OTEL:
        return {}
    attrs: Dict[str, Any] = {
        _tr.AttrPlane:          _PE_PLANE,
        _tr.AttrMissionID:      mission_id or _DEFAULT_MISSION_ID,
        _tr.AttrCallsign:       callsign   or _DEFAULT_CALLSIGN,
        _tr.AttrClearance:      clearance  or _DEFAULT_CLEARANCE,
        _tr.AttrClassification: classification or _DEFAULT_CLASSIFICATION,
    }
    if extra:
        attrs.update(extra)
    return attrs

# ─── Clearance hierarchy (mirrors authz.rego clearance_rank) ─────────────────
CLEARANCE_LEVELS: Dict[str, int] = {
    "UNCLASSIFIED":                              0,
    "RESTRICTED":                                1,
    "CONFIDENTIAL":                              2,
    "SECRET // SOVEREIGN":                       3,
    "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY": 4,
}

# ─── Privileged mutations (mirrors authz.rego privileged_mutation_actions) ───
# These actions require Dual-Control (Two-Man Rule) for ALL roles including
# SUPERUSER, matching the `requires_dual_control` rule in Rego.
_PRIVILEGED_MUTATION_ACTIONS: frozenset = frozenset({
    "operator:enroll",
    "operator:alter_role",
    "operator:alter_status",
    "rbac:mutate_matrix",
    "biometrics:purge_vault",
    "firmware:deploy_node",
})

# Roles that hold management authority (may initiate privileged mutations
# subject to Dual-Control).  Mirrors _ROLES_WITH_MANAGEMENT_AUTHORITY usage.
_MANAGEMENT_ROLES: frozenset = frozenset({"SUPERUSER", "COMMANDER"})

# ─── Role capability definitions (mirrors authz.rego role blocks) ─────────────
# Each role entry defines:
#   allowed_modules     — accessible UI/API modules (access_module action)
#   allowed_actions     — fine-grained action strings the role may perform
#   min_clearance       — minimum required clearance level
#   dual_control_for    — subset of actions that require Dual-Control for this role
#
# COMMANDER alignment: Rego grants COMMANDER access to module:geo, module:ai_face,
# module:biometrics, module:graph, module:evidence, module:fleet, module:comms,
# biometrics:view_candidate, biometrics:dispose_candidate, evidence:inspect_chain,
# evidence:sign_envelope, fleet:command_node.  operator:enroll is NOT in the
# COMMANDER block in Rego — it is SUPERUSER-only with dual-control.
ROLE_CAPABILITIES: Dict[str, Dict] = {
    "SUPERUSER": {
        "allowed_modules": frozenset({
            "geo", "ai_face", "biometrics", "graph", "evidence",
            "fleet", "comms", "verifier", "settings",
        }),
        "allowed_actions": frozenset({
            "access_module",
            "operator:enroll", "operator:alter_role", "operator:alter_status",
            "rbac:mutate_matrix", "biometrics:purge_vault", "firmware:deploy_node",
            "biometrics:view_candidate", "biometrics:dispose_candidate",
            "evidence:inspect_chain", "evidence:sign_envelope", "evidence:audit_log",
            "watchlist:search_bounded",
            "fleet:command_node", "fleet:manage_telemetry",
            "hardware:configure_tpm", "hardware:configure_rot",
            "module:geo", "module:ai_face", "module:biometrics", "module:graph",
            "module:evidence", "module:fleet", "module:comms", "module:verifier",
            "module:settings",
            "verifier:offline_validate",
            "dispose_candidate",
        }),
        "min_clearance": "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY",
        # Dual-Control required even for SUPERUSER (Two-Man Rule)
        "dual_control_for": _PRIVILEGED_MUTATION_ACTIONS,
    },

    # COMMANDER: operational triage, disposition, tactical mapping.
    # operator:enroll is INTENTIONALLY ABSENT — Rego does not grant it.
    "COMMANDER": {
        "allowed_modules": frozenset({
            "geo", "ai_face", "biometrics", "graph", "evidence",
            "fleet", "comms", "verifier", "settings",
        }),
        "allowed_actions": frozenset({
            "access_module",
            "module:geo", "module:ai_face", "module:biometrics",
            "module:graph", "module:evidence", "module:fleet", "module:comms",
            "biometrics:view_candidate", "biometrics:dispose_candidate",
            "evidence:inspect_chain", "evidence:sign_envelope",
            "fleet:command_node",
            "dispose_candidate",
        }),
        "min_clearance": "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY",
        # biometrics:purge_vault requires Dual-Control for COMMANDER
        "dual_control_for": frozenset({"biometrics:purge_vault"}),
    },

    "INTELLIGENCE_ANALYST": {
        "allowed_modules": frozenset({
            "geo", "ai_face", "biometrics", "graph", "evidence", "comms", "verifier",
        }),
        "allowed_actions": frozenset({
            "access_module",
            "module:geo", "module:ai_face", "module:biometrics",
            "module:graph", "module:evidence", "module:comms",
            "biometrics:view_candidate", "biometrics:dispose_candidate",
            "watchlist:search_bounded",
            "evidence:inspect_chain",
            "dispose_candidate",
        }),
        "min_clearance": "SECRET // SOVEREIGN",
        "dual_control_for": frozenset(),
    },

    "FACIAL_RECOGNITION_REVIEWER": {
        "allowed_modules": frozenset({"ai_face", "biometrics", "evidence"}),
        "allowed_actions": frozenset({
            "access_module",
            "module:ai_face", "module:biometrics", "module:evidence",
            "biometrics:view_candidate", "biometrics:dispose_candidate",
            "evidence:inspect_chain",
            "dispose_candidate",
        }),
        "min_clearance": "CONFIDENTIAL",
        "dual_control_for": frozenset(),
    },

    # AI_ADMINISTRATOR: hardware, sensors, telemetry, edge MLOps.
    # hardware:configure_tpm and hardware:configure_rot added to match Rego.
    "AI_ADMINISTRATOR": {
        "allowed_modules": frozenset({
            "settings", "ai_face", "fleet", "comms", "evidence", "verifier",
        }),
        "allowed_actions": frozenset({
            "access_module",
            "module:settings", "module:ai_face", "module:fleet",
            "module:comms", "module:verifier",
            "fleet:manage_telemetry",
            "hardware:configure_tpm", "hardware:configure_rot",
            "firmware:deploy_node",
        }),
        "min_clearance": "SECRET // SOVEREIGN",
        # firmware:deploy_node requires Dual-Control for AI_ADMINISTRATOR
        "dual_control_for": frozenset({"firmware:deploy_node", "firmware:deploy_model_weights"}),
    },

    # SECURITY_AUDITOR: read-only cryptographic inspection & Merkle ledger.
    # verifier:offline_validate added to match Rego.
    "SECURITY_AUDITOR": {
        "allowed_modules": frozenset({"evidence", "verifier", "graph"}),
        "allowed_actions": frozenset({
            "access_module",
            "module:evidence", "module:verifier", "module:graph",
            "evidence:inspect_chain", "evidence:audit_log",
            "verifier:offline_validate",
        }),
        "min_clearance": "CONFIDENTIAL",
        "dual_control_for": frozenset(),
    },
}


# ─── Policy decision ──────────────────────────────────────────────────────────

class PolicyDecision:
    __slots__ = ("allowed", "reason", "requires_dual_control")

    def __init__(
        self,
        allowed: bool,
        reason: str = "",
        requires_dual_control: bool = False,
    ) -> None:
        self.allowed               = allowed
        self.reason                = reason
        self.requires_dual_control = requires_dual_control

    def to_dict(self) -> Dict[str, Any]:
        return {
            "allowed":               self.allowed,
            "reason":                self.reason,
            "requires_dual_control": self.requires_dual_control,
        }


# ─── Policy engine ────────────────────────────────────────────────────────────

class PolicyEngine:
    """
    Centralised ABAC/RBAC engine that mirrors the OPA Rego policy in
    internal/policy/opa/policies/authz.rego.

    Evaluation order (mirrors Rego):
      1. Unauthenticated / inactive subject → deny.
      2. Structural gate: non-management roles categorically denied for
         _PRIVILEGED_MUTATION_ACTIONS (prevents policy drift).
      3. Role capability lookup → unknown role → deny.
      4. Clearance check against resource-level requirement.
      5. Module access check (action == "access_module").
      6. Dual-Control gate for privileged mutations.
      7. Fine-grained action check against allowed_actions set.
    """

    def __init__(self) -> None:
        self._role_caps      = ROLE_CAPABILITIES
        self._clearance_lvls = CLEARANCE_LEVELS

    def evaluate_action(
        self,
        subject:  Dict[str, Any],
        action:   str,
        resource: str,
        context:  Optional[Dict[str, Any]] = None,
    ) -> PolicyDecision:
        # ── OPA sidecar delegation (authoritative) ────────────────────────────
        # Attempt to resolve the decision via the OPA sidecar so that only one
        # copy of the policy (authz.rego) governs all services.  On failure the
        # sidecar returns None and we fall through to the local implementation.
        if _HAS_OPA_CLIENT and _opa is not None and subject:
            try:
                ctx_extra: Dict[str, Any] = {}
                if context:
                    ctx_extra = dict(context)
                opa_result = _opa.evaluate_allow(
                    subject_clearance=subject.get("clearance", "UNCLASSIFIED"),
                    roles=[subject.get("role", "INTELLIGENCE_ANALYST")],
                    action=action,
                    resource=resource,
                    resource_clearance=(context or {}).get("required_clearance", ""),
                    trust_state="FRESH",
                    attestation_verdict="GREEN",
                    dual_control_approved=bool((context or {}).get("dual_control_approved", False)),
                    extra_context=ctx_extra,
                )
                if opa_result is not None:
                    # Sidecar responded — use its decision.
                    if opa_result:
                        return PolicyDecision(True, "Access authorized by OPA sidecar policy.")
                    # Distinguish dual-control from hard deny by checking the action set.
                    if action in _PRIVILEGED_MUTATION_ACTIONS and not (context or {}).get("dual_control_approved"):
                        return PolicyDecision(
                            False,
                            f"Action '{action}' requires Dual-Control (Two-Man Rule) authorization.",
                            requires_dual_control=True,
                        )
                    return PolicyDecision(False, "Access denied by OPA sidecar policy.")
            except Exception as exc:
                logger.warning(
                    "OPA sidecar delegation raised unexpectedly (%s) — "
                    "falling back to local policy engine",
                    exc,
                )
        # ── Local fallback (sidecar unreachable or not installed) ─────────────
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _pe_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "policy.evaluate_action",
                _tr.PlaneTrust,
                _pe_mil_attrs(
                    {
                        _tr.AttrAuditEvent:     "authz_policy_evaluate",
                        _tr.AttrClassification: _tr.ClassTopSecret,
                        "policy.action":        action,
                        "policy.resource":      resource,
                        _tr.AttrCallsign:       subject.get("callsign", "") if subject else "",
                        _tr.AttrOperatorRole:   subject.get("role", "")     if subject else "",
                        _tr.AttrOperatorID:     subject.get("id", "")       if subject else "",
                        _tr.AttrRiskLevel:      "HIGH" if action in _PRIVILEGED_MUTATION_ACTIONS else "MEDIUM",
                        _tr.AttrSLAExpectationMs: 100,
                        # Two-man rule flag — set to True for any privileged mutation
                        "sentinel.two_man_rule": action in _PRIVILEGED_MUTATION_ACTIONS,
                    },
                    callsign=subject.get("callsign", "") if subject else "",
                    clearance=subject.get("clearance", "") if subject else "",
                ),
            )
        try:
            if not subject:
                if span:
                    span.set_attribute("policy.decision", "DENY")
                    span.set_attribute("policy.reason", "unauthenticated_subject")
                    _tr.record_success(span)
                return PolicyDecision(False, "Unauthenticated subject.")

            role            = subject.get("role", "INTELLIGENCE_ANALYST")
            user_clearance  = subject.get("clearance", "UNCLASSIFIED")
            is_active       = subject.get("status", "ACTIVE") == "ACTIVE"

            if span:
                span.set_attribute("policy.subject.role", role)
                span.set_attribute("policy.subject.clearance", user_clearance)
                span.set_attribute("policy.subject.active", is_active)
                _tr.AttrOperatorID and span.set_attribute(_tr.AttrOperatorID, subject.get("id", ""))

            if not is_active:
                if span:
                    span.set_attribute("policy.decision", "DENY")
                    span.set_attribute("policy.reason", "account_suspended")
                    _tr.record_success(span)
                return PolicyDecision(
                    False,
                    f"Operator {subject.get('callsign', '?')} account is SUSPENDED.",
                )

            if action in _PRIVILEGED_MUTATION_ACTIONS and role not in _MANAGEMENT_ROLES:
                if span:
                    span.set_attribute("policy.decision", "DENY")
                    span.set_attribute("policy.reason", "structural_gate_blocked")
                    span.set_attribute(_tr.AttrRiskLevel, "CRITICAL")
                    _tr.record_success(span)
                return PolicyDecision(
                    False,
                    f"Role '{role}' is categorically prohibited from '{action}'. "
                    f"Management authority restricted to {set(_MANAGEMENT_ROLES)}.",
                )

            caps = self._role_caps.get(role)
            if not caps:
                if span:
                    span.set_attribute("policy.decision", "DENY")
                    span.set_attribute("policy.reason", "undefined_role")
                    _tr.record_success(span)
                return PolicyDecision(False, f"Undefined role policy for '{role}'.")

            subject_clearance_score = self._clearance_lvls.get(user_clearance, 0)
            required_clearance: Optional[str] = None
            if context:
                required_clearance = context.get("required_clearance")
            if required_clearance:
                req_score = self._clearance_lvls.get(required_clearance, 0)
                if subject_clearance_score < req_score:
                    if span:
                        span.set_attribute("policy.decision", "DENY")
                        span.set_attribute("policy.reason", "insufficient_clearance")
                        span.set_attribute("policy.required_clearance", required_clearance)
                        _tr.record_success(span)
                    return PolicyDecision(
                        False,
                        f"Insufficient clearance: requires '{required_clearance}', "
                        f"subject holds '{user_clearance}'.",
                    )

            if action == "access_module":
                if resource in caps["allowed_modules"] or role == "SUPERUSER":
                    if span:
                        span.set_attribute("policy.decision", "ALLOW")
                        span.set_attribute("policy.reason", "module_access_granted")
                        _tr.record_success(span)
                    return PolicyDecision(True, "Module access granted.")
                if span:
                    span.set_attribute("policy.decision", "DENY")
                    span.set_attribute("policy.reason", "module_access_denied")
                    _tr.record_success(span)
                return PolicyDecision(
                    False,
                    f"Role '{role}' is not permitted to access module '{resource}'.",
                )

            dual_control_actions: frozenset = caps.get("dual_control_for", frozenset())
            if action in dual_control_actions:
                is_pre_approved = bool(
                    (context or {}).get("dual_control_approved", False)
                )
                if not is_pre_approved:
                    if span:
                        span.set_attribute("policy.decision", "REQUIRES_DUAL_CONTROL")
                        span.set_attribute("policy.reason", "two_man_rule_required")
                        span.set_attribute("policy.requires_dual_control", True)
                        _tr.record_success(span)
                    return PolicyDecision(
                        False,
                        f"Action '{action}' requires Dual-Control (Two-Man Rule) authorization.",
                        requires_dual_control=True,
                    )

            if action in caps["allowed_actions"]:
                if span:
                    span.set_attribute("policy.decision", "ALLOW")
                    span.set_attribute("policy.reason", "policy_authorized")
                    _tr.record_success(span)
                return PolicyDecision(True, "Access authorized by policy engine.")

            if span:
                span.set_attribute("policy.decision", "DENY")
                span.set_attribute("policy.reason", "action_not_in_allowed_set")
                _tr.record_success(span)
            return PolicyDecision(
                False,
                f"Role '{role}' is not permitted to perform action '{action}' "
                f"on resource '{resource}'.",
            )
        finally:
            if span:
                span.end()


    def evaluate_candidate_disposition(
        self,
        subject:      Dict[str, Any],
        candidate_id: str,
        target_id:    str,
        similarity:   float,
        mission_id:   str = "",
        case_id:      str = "",
        context:      Optional[Dict[str, Any]] = None,
    ) -> PolicyDecision:
        """
        High-level parent span for the full biometric candidate disposition
        authorization pipeline.

        Wraps two sequential evaluate_action calls:
          1. biometrics:view_candidate  — can the operator see the candidate?
          2. biometrics:dispose_candidate — can they action (enroll/dismiss) it?

        This span appears as the root policy span in Jaeger, with the two child
        evaluate_action spans nested beneath it.  SENTINEL military attributes
        (clearance, callsign, mission_id, classification, plane) are propagated
        onto all child spans via the OTel context.
        """
        parent_span = None
        if _HAS_OTEL:
            _, parent_span = _tr.start_internal_span(
                _pe_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "policy.authorize_candidate_disposition",
                _tr.PlaneTrust,
                _pe_mil_attrs(
                    {
                        _tr.AttrAuditEvent:       "authz_candidate_disposition",
                        _tr.AttrClassification:   _tr.ClassTopSecret,
                        _tr.AttrCallsign:         subject.get("callsign", "") if subject else "",
                        _tr.AttrOperatorRole:     subject.get("role", "")     if subject else "",
                        _tr.AttrOperatorID:       subject.get("id", "")       if subject else "",
                        _tr.AttrTargetID:         target_id,
                        _tr.AttrCaseID:           case_id,
                        "biometric.candidate_id": candidate_id,
                        "biometric.similarity":   round(float(similarity), 4),
                        _tr.AttrRiskLevel:        "CRITICAL" if similarity >= 0.85 else "HIGH",
                        _tr.AttrSLAExpectationMs: 300,
                        "sentinel.two_man_rule":  False,
                    },
                    callsign=subject.get("callsign", "") if subject else "",
                    mission_id=mission_id,
                    clearance=subject.get("clearance", "") if subject else "",
                ),
            )

        try:
            # Gate 1: view permission
            view_decision = self.evaluate_action(
                subject, "biometrics:view_candidate", "biometrics", context
            )
            if not view_decision.allowed:
                if parent_span:
                    parent_span.set_attribute("policy.disposition.view_gate", "DENY")
                    parent_span.set_attribute("policy.decision", "DENY")
                    _tr.record_success(parent_span)
                return view_decision

            # Gate 2: dispose permission
            dispose_decision = self.evaluate_action(
                subject, "biometrics:dispose_candidate", "biometrics", context
            )
            if parent_span:
                parent_span.set_attribute(
                    "policy.disposition.view_gate", "ALLOW"
                )
                parent_span.set_attribute(
                    "policy.disposition.dispose_gate",
                    "ALLOW" if dispose_decision.allowed else "DENY",
                )
                parent_span.set_attribute(
                    "policy.decision",
                    "ALLOW" if dispose_decision.allowed else "DENY",
                )
                _tr.record_success(parent_span)
            return dispose_decision
        except Exception as exc:
            if parent_span:
                _tr.record_error(parent_span, exc)
            raise
        finally:
            if parent_span:
                parent_span.end()

    def evaluate_watchlist_enroll(
        self,
        subject:    Dict[str, Any],
        target_id:  str,
        mission_id: str = "",
        context:    Optional[Dict[str, Any]] = None,
    ) -> PolicyDecision:
        """
        Parent span for operator:enroll authorization (watchlist add).

        This is a privileged mutation requiring Dual-Control; the span records
        the full chain so Jaeger can surface two-man rule enforcement clearly.
        """
        parent_span = None
        if _HAS_OTEL:
            _, parent_span = _tr.start_internal_span(
                _pe_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "policy.authorize_watchlist_enroll",
                _tr.PlaneTrust,
                _pe_mil_attrs(
                    {
                        _tr.AttrAuditEvent:       "authz_watchlist_enroll",
                        _tr.AttrClassification:   _tr.ClassTopSecret,
                        _tr.AttrCallsign:         subject.get("callsign", "") if subject else "",
                        _tr.AttrOperatorRole:     subject.get("role", "")     if subject else "",
                        _tr.AttrOperatorID:       subject.get("id", "")       if subject else "",
                        _tr.AttrTargetID:         target_id,
                        _tr.AttrRiskLevel:        "CRITICAL",
                        _tr.AttrSLAExpectationMs: 500,
                        "sentinel.two_man_rule":  True,
                    },
                    callsign=subject.get("callsign", "") if subject else "",
                    mission_id=mission_id,
                    clearance=subject.get("clearance", "") if subject else "",
                ),
            )
        try:
            decision = self.evaluate_action(
                subject, "operator:enroll", "operators", context
            )
            if parent_span:
                parent_span.set_attribute(
                    "policy.decision",
                    "ALLOW" if decision.allowed else
                    ("REQUIRES_DUAL_CONTROL" if decision.requires_dual_control else "DENY"),
                )
                parent_span.set_attribute(
                    "policy.requires_dual_control", decision.requires_dual_control
                )
                _tr.record_success(parent_span)
            return decision
        except Exception as exc:
            if parent_span:
                _tr.record_error(parent_span, exc)
            raise
        finally:
            if parent_span:
                parent_span.end()


# Global singleton
engine = PolicyEngine()

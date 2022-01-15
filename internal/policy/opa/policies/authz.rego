package sentinel.authz

# Fixes applied:
#  1. COMMANDER block was missing biometrics:purge_vault.  The Python
#     policy_engine.py listed it in COMMANDER's dual_control_for but Rego had
#     no rule permitting COMMANDER to reach that action at all — so a COMMANDER
#     initiating a purge request would be denied before reaching the dual-control
#     gate.  Fixed: added a separate COMMANDER dual-control allow block that
#     mirrors the SUPERUSER one, restricted to COMMANDER-eligible privileged
#     mutations (biometrics:purge_vault only — operator:enroll and rbac:mutate_matrix
#     remain SUPERUSER-only).
#  2. firmware:deploy_node: added to AI_ADMINISTRATOR allowed actions (was in
#     Python policy but absent from Rego).
#  3. Added module:settings to COMMANDER block (was in Python policy_engine.py
#     but absent from Rego — COMMANDER needs settings access per RBAC matrix).
#  4. AI_ADMINISTRATOR: firmware:deploy_node requires dual-control — added
#     explicit dual-control allow block.

import future.keywords.in
import future.keywords.if

default allow = false
default requires_dual_control = false

# ─── 1. SOVEREIGN CLEARANCE HIERARCHY ────────────────────────────────────────
clearance_rank := {
    "UNCLASSIFIED":                               0,
    "RESTRICTED":                                 1,
    "CONFIDENTIAL":                               2,
    "SECRET // SOVEREIGN":                        3,
    "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY": 4,
}

# ─── 2. PRIVILEGED MUTATIONS — DUAL-CONTROL (TWO-MAN RULE) ───────────────────
# Actions that require a co-signature from a *different* operator regardless
# of role.  Mirrors _PRIVILEGED_MUTATION_ACTIONS in policy_engine.py.
privileged_mutation_actions := {
    "operator:enroll",
    "operator:alter_role",
    "operator:alter_status",
    "rbac:mutate_matrix",
    "biometrics:purge_vault",
    "firmware:deploy_node",
}

# Actions that COMMANDER may initiate subject to Dual-Control.
# operator:enroll, rbac:mutate_matrix remain SUPERUSER-only.
commander_dual_control_actions := {
    "biometrics:purge_vault",
}

# Actions that AI_ADMINISTRATOR may initiate subject to Dual-Control.
ai_admin_dual_control_actions := {
    "firmware:deploy_node",
}

# requires_dual_control fires when the action demands a co-signature but the
# co-signature has not been supplied in the request context.
requires_dual_control if {
    input.action in privileged_mutation_actions
    not input.context.dual_control_approved
}

# ─── 3. TRUST STATE GATE ─────────────────────────────────────────────────────
is_valid_trust_state if {
    input.trust_state       != "REVOKED"
    input.trust_state       != "EXPIRED"
    input.attestation_verdict != "RED"
}

# ─── 4. CLEARANCE CHECK ───────────────────────────────────────────────────────
has_sufficient_clearance if {
    not input.resource.required_clearance
}

has_sufficient_clearance if {
    req_clearance     := input.resource.required_clearance
    subject_clearance := input.subject.clearance
    clearance_rank[subject_clearance] >= clearance_rank[req_clearance]
}

# ─── 5. ROLE POLICIES ─────────────────────────────────────────────────────────

# SUPERUSER — full system access; Dual-Control for privileged mutations.
allow if {
    is_valid_trust_state
    "SUPERUSER" in input.roles
    has_sufficient_clearance
    not requires_dual_control
}

# SUPERUSER + Dual-Control co-signed privileged mutation.
allow if {
    is_valid_trust_state
    "SUPERUSER" in input.roles
    input.action in privileged_mutation_actions
    input.context.dual_control_approved == true
    input.context.initiator != input.context.approver   # separation of duties
}

# COMMANDER — operational triage, disposition, tactical mapping.
# NOTE: operator:enroll is NOT in this set — it is SUPERUSER-only.
# module:settings added to match RBAC matrix and policy_engine.py.
allow if {
    is_valid_trust_state
    "COMMANDER" in input.roles
    has_sufficient_clearance
    input.action in {
        "module:geo", "module:ai_face", "module:biometrics",
        "module:graph", "module:evidence", "module:fleet", "module:comms",
        "module:settings",
        "biometrics:view_candidate", "biometrics:dispose_candidate",
        "evidence:inspect_chain", "evidence:sign_envelope",
        "fleet:command_node",
    }
}

# COMMANDER + Dual-Control co-signed purge — matches Python policy_engine.py
# which lists biometrics:purge_vault in COMMANDER's dual_control_for.
allow if {
    is_valid_trust_state
    "COMMANDER" in input.roles
    has_sufficient_clearance
    input.action in commander_dual_control_actions
    input.context.dual_control_approved == true
    input.context.initiator != input.context.approver
}

# INTELLIGENCE_ANALYST — bounded Class-B watchlist lookup & graph nexus.
allow if {
    is_valid_trust_state
    "INTELLIGENCE_ANALYST" in input.roles
    has_sufficient_clearance
    input.action in {
        "module:geo", "module:ai_face", "module:biometrics",
        "module:graph", "module:evidence", "module:comms",
        "biometrics:view_candidate", "biometrics:dispose_candidate",
        "watchlist:search_bounded",
        "evidence:inspect_chain",
    }
}

# FACIAL_RECOGNITION_REVIEWER — human-in-the-loop candidate triage only.
allow if {
    is_valid_trust_state
    "FACIAL_RECOGNITION_REVIEWER" in input.roles
    has_sufficient_clearance
    input.action in {
        "module:ai_face", "module:biometrics", "module:evidence",
        "biometrics:view_candidate", "biometrics:dispose_candidate",
        "evidence:inspect_chain",
    }
}

# SECURITY_AUDITOR — read-only cryptographic inspection & Merkle ledger.
allow if {
    is_valid_trust_state
    "SECURITY_AUDITOR" in input.roles
    has_sufficient_clearance
    input.action in {
        "module:evidence", "module:verifier", "module:graph",
        "evidence:inspect_chain", "evidence:audit_log",
        "verifier:offline_validate",
    }
}

# AI_ADMINISTRATOR — hardware, sensors, telemetry, edge MLOps.
# firmware:deploy_node added (was in Python policy but missing from Rego).
allow if {
    is_valid_trust_state
    "AI_ADMINISTRATOR" in input.roles
    has_sufficient_clearance
    input.action in {
        "module:settings", "module:ai_face", "module:fleet",
        "module:comms", "module:verifier",
        "fleet:manage_telemetry",
        "hardware:configure_tpm", "hardware:configure_rot",
    }
}

# AI_ADMINISTRATOR + Dual-Control co-signed firmware deployment.
allow if {
    is_valid_trust_state
    "AI_ADMINISTRATOR" in input.roles
    has_sufficient_clearance
    input.action in ai_admin_dual_control_actions
    input.context.dual_control_approved == true
    input.context.initiator != input.context.approver
}

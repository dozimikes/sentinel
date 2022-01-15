package sentinel.authz.time_window

# ─── Time-based access window policy ─────────────────────────────────────────
#
# This policy layer augments the main authz.rego with time-based access
# controls.  The diagram specifies "Time-based Window" as a distinct OPA
# policy dimension.  This Rego module implements:
#
#   1. Operational hour windows per role (some roles are restricted to
#      declared duty hours to limit exposure surface).
#   2. Maintenance window blackout: block all write operations during
#      declared maintenance windows.
#   3. Token issue-time freshness: reject tokens issued more than
#      max_token_age_hours before the current request.
#   4. Weekend lockout for privileged mutations (configurable).
#
# Input schema additions (supplied alongside the main authz input):
#   input.request_time_utc   string  ISO-8601 UTC timestamp of the request
#   input.token_issued_at    number  Unix epoch when the JWT was issued
#   input.maintenance_window object  { active: bool, started_at: string }
#
# Usage: evaluate data.sentinel.authz.time_window.allow alongside
#        data.sentinel.authz.allow.  Both must be true for access.

import future.keywords.in
import future.keywords.if

default allow        = false
default in_blackout  = false
default token_fresh  = false

# ─── Configuration ─────────────────────────────────────────────────────────────

# Maximum token age in hours before the policy rejects it regardless of JWT expiry.
max_token_age_hours := 8

# Roles whose access is restricted to declared duty windows (UTC hours, inclusive).
# Format: role → [start_hour, end_hour]
duty_windows := {
    "INTELLIGENCE_ANALYST":     [5, 22],   # 05:00 – 22:00 UTC
    "FACIAL_RECOGNITION_REVIEWER": [6, 20], # 06:00 – 20:00 UTC
    "SECURITY_AUDITOR":         [7, 19],   # 07:00 – 19:00 UTC
}

# Roles exempt from duty-window restrictions (24/7 operational roles).
exempt_from_duty_window := {
    "SUPERUSER",
    "COMMANDER",
    "AI_ADMINISTRATOR",
}

# Privileged mutations are blocked on weekends (Saturday=6, Sunday=0 in JS,
# but in OPA weekday() returns 0=Sunday .. 6=Saturday).
weekend_days := {0, 6}

# ─── Helpers ──────────────────────────────────────────────────────────────────

# Parse the request hour from the ISO-8601 UTC timestamp (HH in position 11-12).
request_hour := to_number(substring(input.request_time_utc, 11, 2)) if {
    count(input.request_time_utc) >= 13
}

# Parse the request weekday.  OPA's time.weekday returns a string Mon-Sun.
request_is_weekend if {
    day := time.weekday(time.parse_ns("2006-01-02T15:04:05Z", input.request_time_utc))
    day in {"Saturday", "Sunday"}
}

# Token age in hours since issue.
token_age_hours := (time.now_ns() - (input.token_issued_at * 1000000000)) / 3600000000000

# ─── Token freshness ───────────────────────────────────────────────────────────

token_fresh if {
    token_age_hours <= max_token_age_hours
}

# ─── Maintenance blackout ──────────────────────────────────────────────────────

in_blackout if {
    input.maintenance_window.active == true
}

# ─── Duty window check ────────────────────────────────────────────────────────

# Returns true if the requesting role is within its duty window.
within_duty_window if {
    some role in input.roles
    role in exempt_from_duty_window
}

within_duty_window if {
    some role in input.roles
    window := duty_windows[role]
    request_hour >= window[0]
    request_hour <= window[1]
}

within_duty_window if {
    # If the role has no defined duty window, allow by default.
    some role in input.roles
    not duty_windows[role]
    not role in exempt_from_duty_window
}

# ─── Weekend mutation block ────────────────────────────────────────────────────

# Privileged mutations are blocked on weekends for all roles except SUPERUSER
# and COMMANDER (who may have operational necessity on weekends).
weekend_mutation_blocked if {
    request_is_weekend
    input.action in {
        "operator:enroll",
        "operator:alter_role",
        "operator:alter_status",
        "rbac:mutate_matrix",
    }
    not "SUPERUSER" in input.roles
    not "COMMANDER" in input.roles
}

# ─── Combined time-window allow ───────────────────────────────────────────────

allow if {
    token_fresh
    not in_blackout
    within_duty_window
    not weekend_mutation_blocked
}

# Provide structured denial reason for policy evaluation logs.
denial_reason := "token_expired_by_time_policy" if {
    not token_fresh
}

denial_reason := "maintenance_window_active" if {
    in_blackout
}

denial_reason := "outside_duty_window" if {
    token_fresh
    not in_blackout
    not within_duty_window
}

denial_reason := "weekend_mutation_blocked" if {
    token_fresh
    not in_blackout
    within_duty_window
    weekend_mutation_blocked
}

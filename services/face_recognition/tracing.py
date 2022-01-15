import os
import logging
import secrets
from dataclasses import dataclass, field
from typing import Optional, Any, Dict, Callable

from opentelemetry import trace, context as otel_context  # baggage intentionally omitted
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import (
    BatchSpanProcessor,
    ConsoleSpanExporter,
)
from opentelemetry.sdk.resources import Resource, SERVICE_NAME, SERVICE_VERSION
from opentelemetry.trace import (
    Span,
    SpanKind,
    Status,
    StatusCode,
    get_current_span,
)
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator
from opentelemetry.propagate import set_global_textmap, inject, extract
from opentelemetry.propagators.composite import CompositePropagator
from opentelemetry.baggage.propagation import W3CBaggagePropagator
from opentelemetry.semconv.trace import SpanAttributes
from opentelemetry.exporter.otlp.proto.grpc.trace_exporter import OTLPSpanExporter as OTLPGRPCExporter
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter as OTLPHTTPExporter

logger = logging.getLogger("sentinel.tracing")

# ---------------------------------------------------------------------------
# Public API surface
# ---------------------------------------------------------------------------
__all__ = [
    # Tags
    "SyntheticTag",
    "ProvenanceTag",
    "PlaneTag",
    # Classification levels — canonical UPPER_SNAKE
    "ClassificationTOPSECRET",
    "ClassificationSECRET",
    "ClassificationCONFIDENTIAL",
    "ClassificationRESTRICTED",
    "ClassificationUNCLASSIFIED",
    # Classification level aliases — backward compatibility with existing callers
    "ClassTopSecret",
    "ClassSecret",
    "ClassConfidential",
    "ClassRestricted",
    "ClassUnclassified",
    # Span attribute keys
    "AttrClearance",
    "AttrClassification",
    "AttrOperationName",
    "AttrMissionID",
    "AttrCallsign",
    "AttrZone",
    "AttrPlane",
    "AttrSensorID",
    "AttrDeviceID",
    "AttrCaseID",
    "AttrEvidenceID",
    "AttrTargetID",
    "AttrRiskLevel",
    "AttrProvenanceGrade",
    "AttrOperatorID",
    "AttrOperatorRole",
    "AttrDept",
    "AttrNeedToKnow",
    "AttrAuditEvent",
    "AttrSyntheticProbe",
    "AttrSLAExpectationMs",
    # Plane constants
    "PLANE_EDGE",
    "PLANE_DATA",
    "PLANE_INTEL",
    "PLANE_TRUST",
    "PLANE_FLEET",
    # Plane aliases (backward compat)
    "PlaneEdge",
    "PlaneData",
    "PlaneIntel",
    "PlaneTrust",
    "PlaneFleet",
    # Config
    "TracerConfig",
    "default_tracer_config",
    # Lifecycle
    "init_tracer",
    "shutdown",
    # Tracer helpers
    "sentinel_tracer",
    "start_span",
    "start_server_span",
    "start_client_span",
    "start_internal_span",
    # Recording
    "record_error",
    "record_success",
    # Attribute builders
    "military_attributes",
    "operator_attributes",
    # ID helpers
    "get_trace_id",
    "get_span_id",
    # Propagation
    "inject_context_to_headers",
    "extract_context_from_headers",
]

# ---------------------------------------------------------------------------
# Constants
# ---------------------------------------------------------------------------
SyntheticTag = "synthetic"
ProvenanceTag = "provenance_grade"
PlaneTag = "plane"

ClassificationTOPSECRET = "TOP SECRET"
ClassificationSECRET = "SECRET"
ClassificationCONFIDENTIAL = "CONFIDENTIAL"
ClassificationRESTRICTED = "RESTRICTED"
ClassificationUNCLASSIFIED = "UNCLASSIFIED"

# CamelCase aliases — retained for backward compatibility.
# New code MUST use the Classification* constants above.
ClassTopSecret   = ClassificationTOPSECRET
ClassSecret      = ClassificationSECRET
ClassConfidential = ClassificationCONFIDENTIAL
ClassRestricted  = ClassificationRESTRICTED
ClassUnclassified = ClassificationUNCLASSIFIED

# Single source of truth for the instrumentation version.
_DEFAULT_VERSION = "1.1.0-sovereign"

SENTINEL_DEPLOYMENT = "sovereign"

_ATTR_PREFIX = "sentinel."

AttrClearance       = _ATTR_PREFIX + "clearance"
AttrClassification  = _ATTR_PREFIX + "classification"
AttrOperationName   = _ATTR_PREFIX + "operation"
AttrMissionID       = _ATTR_PREFIX + "mission_id"
AttrCallsign        = _ATTR_PREFIX + "callsign"
AttrZone            = _ATTR_PREFIX + "zone"
AttrPlane           = _ATTR_PREFIX + "plane"
AttrSensorID        = _ATTR_PREFIX + "sensor_id"
AttrDeviceID        = _ATTR_PREFIX + "device_id"
AttrCaseID          = _ATTR_PREFIX + "case_id"
AttrEvidenceID      = _ATTR_PREFIX + "evidence_id"
AttrTargetID        = _ATTR_PREFIX + "target_id"
AttrRiskLevel       = _ATTR_PREFIX + "risk_level"
AttrProvenanceGrade = _ATTR_PREFIX + "provenance_grade"
AttrOperatorID      = _ATTR_PREFIX + "operator_id"
AttrOperatorRole    = _ATTR_PREFIX + "operator_role"
AttrDept            = _ATTR_PREFIX + "department"
AttrNeedToKnow      = _ATTR_PREFIX + "need_to_know"
AttrAuditEvent      = _ATTR_PREFIX + "audit_event"
AttrSyntheticProbe  = _ATTR_PREFIX + "synthetic_probe"
AttrSLAExpectationMs = _ATTR_PREFIX + "sla_ms"

# Plane names — canonical UPPER_SNAKE constants.
PLANE_EDGE  = "edge"
PLANE_DATA  = "data"
PLANE_INTEL = "intel"
PLANE_TRUST = "trust"
PLANE_FLEET = "fleet"

# CamelCase aliases retained for backward compatibility with existing callers.
# New code should use the PLANE_* constants above.
PlaneEdge  = PLANE_EDGE
PlaneData  = PLANE_DATA
PlaneIntel = PLANE_INTEL
PlaneTrust = PLANE_TRUST
PlaneFleet = PLANE_FLEET

_SLA_DEFAULTS_MS: Dict[str, int] = {
    PLANE_EDGE:  500,
    PLANE_DATA:  200,
    PLANE_INTEL: 2000,
    PLANE_TRUST: 1000,
    PLANE_FLEET: 1500,
}

# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------

@dataclass
class TracerConfig:
    service_name:    str            = "sentinel-face-recognition"
    service_version: str            = _DEFAULT_VERSION
    otlp_endpoint:   str            = ""
    otlp_protocol:   str            = "grpc"
    # Fail-safe default: TLS on. Override via OTEL_EXPORTER_OTLP_INSECURE=true.
    insecure:        bool           = False
    sampling_ratio:  float          = 1.0
    resource_attrs:  Dict[str, Any] = field(default_factory=dict)
    sentinel_zone:   str            = ""
    sentinel_env:    str            = ""


def default_tracer_config(service_name: str = "sentinel-face-recognition") -> TracerConfig:
    insecure = os.environ.get("OTEL_EXPORTER_OTLP_INSECURE", "false").lower() == "true"

    endpoint = os.environ.get("OTEL_EXPORTER_OTLP_ENDPOINT", "")
    protocol = os.environ.get("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc") or "grpc"

    if not endpoint:
        jaeger_host = os.environ.get("JAEGER_HOST", "")
        endpoint = f"{jaeger_host}:4317" if jaeger_host else "sentinel-jaeger:4317"
        protocol  = "grpc"

    sampling_ratio = 1.0
    ratio_env = os.environ.get("OTEL_TRACES_SAMPLER_ARG", "")
    if ratio_env:
        try:
            sampling_ratio = float(ratio_env)
        except ValueError:
            sampling_ratio = 1.0
    if sampling_ratio <= 0:
        sampling_ratio = 1.0

    return TracerConfig(
        service_name=service_name,
        service_version=_DEFAULT_VERSION,
        otlp_endpoint=endpoint,
        otlp_protocol=protocol,
        insecure=insecure,
        sampling_ratio=sampling_ratio,
        sentinel_zone=os.environ.get("SENTINEL_ZONE", "zone-alpha") or "zone-alpha",
        sentinel_env=os.environ.get("SENTINEL_ENV", "prod") or "prod",
    )

# ---------------------------------------------------------------------------
# Lifecycle
# ---------------------------------------------------------------------------

_tracer_provider: Optional[TracerProvider] = None
_cleanup_fn: Optional[Callable[[], None]] = None


def init_tracer(cfg: TracerConfig) -> Callable[[], None]:
    """Initialise the global OTel tracer provider.

    Idempotent: if already initialised, logs a warning and returns the
    existing cleanup function without creating a second provider.
    """
    global _tracer_provider, _cleanup_fn

    if _tracer_provider is not None:
        logger.warning(
            "[TRACE] init_tracer called more than once — skipping; "
            "call shutdown() first if re-initialisation is intended"
        )
        assert _cleanup_fn is not None
        return _cleanup_fn

    resource_attrs = {
        SERVICE_NAME:             cfg.service_name,
        SERVICE_VERSION:          cfg.service_version,
        "deployment.environment": cfg.sentinel_env,
        "sentinel.deployment":    SENTINEL_DEPLOYMENT,
        "sentinel.zone":          cfg.sentinel_zone,
    }
    resource_attrs.update(cfg.resource_attrs)
    resource = Resource.create(resource_attrs)

    exporter = None
    exporter_log_msg = "ConsoleSpanExporter"

    # Fast path: allow demo/unit-test runs to skip OTLP entirely and avoid
    # the long OTLP retry-backoff when Jaeger is not reachable.
    force_console = (
        os.environ.get("SENTINEL_FORCE_CONSOLE_TRACES", "false").lower() == "true"
    )

    if force_console:
        logger.info(
            "[TRACE] SENTINEL_FORCE_CONSOLE_TRACES=true — "
            "skipping OTLP entirely; spans go to ConsoleSpanExporter only"
        )
        exporter = None
    else:
        try:
            if cfg.otlp_protocol == "http":
                endpoint = cfg.otlp_endpoint
                if not endpoint.startswith("http://") and not endpoint.startswith("https://"):
                    scheme = "http://" if cfg.insecure else "https://"
                    endpoint = f"{scheme}{endpoint}"
                    if cfg.insecure and ":4318" not in endpoint:
                        endpoint = endpoint.rstrip("/") + ":4318"
                # OTLPHTTPExporter does not accept insecure=; TLS is controlled by
                # the scheme (http:// vs https://) set above.
                exporter = OTLPHTTPExporter(
                    endpoint=endpoint,
                    timeout=5,
                )
                exporter_log_msg = f"OTLP HTTP -> {endpoint}"
            else:
                endpoint = cfg.otlp_endpoint
                if "://" in endpoint:
                    endpoint = endpoint.split("://", 1)[1]
                
                # Check if host is resolvable to prevent background gRPC retry loops when Jaeger is offline
                host = endpoint.split(":")[0] if ":" in endpoint else endpoint
                import socket
                try:
                    socket.getaddrinfo(host, None)
                except socket.gaierror:
                    raise ConnectionError(f"Host '{host}' is unresolvable (Jaeger offline outside Docker)")

                exporter = OTLPGRPCExporter(
                    endpoint=endpoint,
                    insecure=cfg.insecure,
                    timeout=5,
                )
                exporter_log_msg = f"OTLP gRPC -> {endpoint}"
        except Exception as exc:
            logger.info(
                f"[TRACE] OTLP exporter unavailable ({exc}) — "
                "operating with ConsoleSpanExporter fallback."
            )
            exporter = None

    if exporter is None:
        exporter = ConsoleSpanExporter()

    try:
        from opentelemetry.sdk.trace.sampling import (
            ParentBased,
            TraceIdRatioBased,
            ALWAYS_ON,
        )
        # ParentBased(…) is the canonical OTel 1.x API.  We try two
        # constructors for version robustness:
        #   (a) ParentBased(root=TraceIdRatioBased(ratio)) — newer/standard
        #   (b) ParentBasedTraceIdRatio(rate=ratio)            — older naming
        try:
            sampler = ParentBased(root=TraceIdRatioBased(cfg.sampling_ratio))
        except Exception:
            try:
                from opentelemetry.sdk.trace.sampling import (
                    ParentBasedTraceIdRatio,
                )
                sampler = ParentBasedTraceIdRatio(rate=cfg.sampling_ratio)
            except Exception:
                sampler = ParentBased(root=TraceIdRatioBased(1.0))
                logger.warning("[TRACE] ParentBased sampler constructors failed; defaulting to ratio=1.0")
    except ImportError:
        from opentelemetry.sdk.trace.sampling import ALWAYS_ON
        sampler = ALWAYS_ON
        logger.warning("[TRACE] sampling classes unavailable; defaulting to ALWAYS_ON")

    bsp = BatchSpanProcessor(
        exporter,
        max_export_batch_size=512,
        schedule_delay_millis=1000,
        max_queue_size=8192,
    )

    tp = TracerProvider(resource=resource, sampler=sampler)
    tp.add_span_processor(bsp)
    trace.set_tracer_provider(tp)

    set_global_textmap(CompositePropagator([
        TraceContextTextMapPropagator(),
        W3CBaggagePropagator(),
    ]))

    _tracer_provider = tp

    def _cleanup() -> None:
        try:
            tp.force_flush()
        except Exception:
            pass
        try:
            tp.shutdown()
        except Exception:
            pass

    _cleanup_fn = _cleanup

    logger.info(
        f"[TRACE] initialized tracer service={cfg.service_name} "
        f"exporter={exporter_log_msg} sampler={cfg.sampling_ratio:.2f}"
    )
    return _cleanup_fn


def shutdown() -> None:
    """Flush and shut down the tracer provider, resetting module state.

    Safe to call even if init_tracer was never called.
    """
    global _tracer_provider, _cleanup_fn
    if _cleanup_fn is not None:
        _cleanup_fn()
    _tracer_provider = None
    _cleanup_fn = None

# ---------------------------------------------------------------------------
# Tracer factory
# ---------------------------------------------------------------------------

def sentinel_tracer(name: str) -> trace.Tracer:
    return trace.get_tracer(name, _DEFAULT_VERSION)

# ---------------------------------------------------------------------------
# Context normalisation
# ---------------------------------------------------------------------------

def _as_otel_context(ctx: Any) -> otel_context.Context:
    """Normalise *ctx* to an OTel Context object.

    Accepts:
    - An OTel ``Context`` — returned as-is.
    - A ``Span`` (or any object with ``get_span_context``) — wrapped into a
      Context via ``set_span_in_context``.
    - ``None`` — returns the ambient current context.
    """
    if ctx is None:
        return otel_context.get_current()
    if hasattr(ctx, "get_span_context"):
        # ctx is a Span; wrap it so callers receive a proper Context.
        return trace.set_span_in_context(ctx)
    # Assume it's already a Context.
    return ctx

# ---------------------------------------------------------------------------
# Span helpers
# ---------------------------------------------------------------------------

def start_span(
    ctx: Any,
    tracer_name: str,
    span_name: str,
    kind: SpanKind = SpanKind.INTERNAL,
    attributes: Optional[Dict[str, Any]] = None,
):
    otel_ctx = _as_otel_context(ctx)
    tr = sentinel_tracer(tracer_name)
    attrs = _normalize_attrs(attributes)
    span = tr.start_span(span_name, context=otel_ctx, kind=kind, attributes=attrs)
    new_ctx = trace.set_span_in_context(span, context=otel_ctx)
    return new_ctx, span


def start_server_span(
    ctx: Any,
    tracer_name: str,
    span_name: str,
    plane: str,
    attributes: Optional[Dict[str, Any]] = None,
):
    attrs: Dict[str, Any] = {AttrPlane: plane}
    if attributes:
        attrs.update(attributes)
    return start_span(ctx, tracer_name, span_name, SpanKind.SERVER, attrs)


def start_client_span(
    ctx: Any,
    tracer_name: str,
    span_name: str,
    target_service: str,
    attributes: Optional[Dict[str, Any]] = None,
):
    attrs: Dict[str, Any] = {SpanAttributes.PEER_SERVICE: target_service}
    if attributes:
        attrs.update(attributes)
    return start_span(ctx, tracer_name, span_name, SpanKind.CLIENT, attrs)


def start_internal_span(
    ctx: Any,
    tracer_name: str,
    span_name: str,
    plane: str,
    attributes: Optional[Dict[str, Any]] = None,
):
    attrs: Dict[str, Any] = {AttrPlane: plane}
    if plane in _SLA_DEFAULTS_MS and AttrSLAExpectationMs not in (attributes or {}):
        attrs[AttrSLAExpectationMs] = _SLA_DEFAULTS_MS[plane]
    if attributes:
        attrs.update(attributes)
    return start_span(ctx, tracer_name, span_name, SpanKind.INTERNAL, attrs)

# ---------------------------------------------------------------------------
# Recording helpers
# ---------------------------------------------------------------------------

def record_error(span: Optional[Span], err: Exception, attributes: Optional[Dict[str, Any]] = None) -> None:
    """Record *err* on *span* and set its status to ERROR."""
    if span is None:
        return
    span.set_status(Status(StatusCode.ERROR, str(err)))
    span.record_exception(err, attributes=_normalize_attrs(attributes))


def record_success(span: Optional[Span], attributes: Optional[Dict[str, Any]] = None) -> None:
    if span is None:
        return
    span.set_status(Status(StatusCode.OK))
    if attributes:
        span.set_attributes(_normalize_attrs(attributes))

# ---------------------------------------------------------------------------
# Attribute builders
# ---------------------------------------------------------------------------

def military_attributes(
    callsign:       str = "",
    mission_id:     str = "",
    clearance:      str = "",
    classification: str = "",
    operation:      str = "",
    operator_id:    str = "",
    operator_role:  str = "",
    dept:           str = "",
    plane:          str = "",
    extra:          Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """Build a span-attribute dict from mission/operator metadata.

    Five canonical SENTINEL military fields — callsign, mission_id, clearance,
    classification, plane — are emitted only when non-empty.  Arbitrary
    additional attributes can be passed via *extra* and are merged in last
    (so *extra* can override the keyword args if both provide the same key).

    Only non-empty values are included.  Callers are responsible for ensuring
    that values are validated and appropriately sanitised before being attached
    to spans, particularly for classified fields.
    """
    out: Dict[str, Any] = {}
    if callsign:        out[AttrCallsign]       = callsign
    if mission_id:      out[AttrMissionID]      = mission_id
    if clearance:       out[AttrClearance]      = clearance
    if classification:  out[AttrClassification] = classification
    if operation:       out[AttrOperationName]  = operation
    if operator_id:     out[AttrOperatorID]     = operator_id
    if operator_role:   out[AttrOperatorRole]   = operator_role
    if dept:            out[AttrDept]           = dept
    if plane:           out[AttrPlane]          = plane
    if extra:
        for k, v in extra.items():
            if v is None:
                continue
            out[k] = v
    return out


def operator_attributes(operator: Dict[str, Any]) -> Dict[str, Any]:
    """Build span attributes from an operator dict.

    Callers are responsible for ensuring that the operator dict does not
    contain fields that should not propagate beyond the current trust boundary
    (e.g. do not include this in baggage that crosses external service calls).
    """
    if not operator:
        return {}
    return military_attributes(
        callsign=str(operator.get("callsign", "")),
        clearance=str(operator.get("clearance", "")),
        operator_id=str(operator.get("id", "")),
        operator_role=str(operator.get("role", "")),
        dept=str(operator.get("department", "")),
    )

# ---------------------------------------------------------------------------
# ID helpers
# ---------------------------------------------------------------------------

def get_trace_id(ctx: Any = None) -> str:
    """Return the hex trace-id for *ctx* (or the ambient span if None)."""
    if ctx is not None:
        otel_ctx = _as_otel_context(ctx)
        span = trace.get_current_span(otel_ctx)
    else:
        span = get_current_span()
    sc = span.get_span_context()
    if sc and sc.is_valid and sc.trace_id:
        return format(sc.trace_id, "032x")
    return secrets.token_hex(16)


def get_span_id(ctx: Any = None) -> str:
    """Return the hex span-id for *ctx* (or the ambient span if None)."""
    if ctx is not None:
        otel_ctx = _as_otel_context(ctx)
        span = trace.get_current_span(otel_ctx)
    else:
        span = get_current_span()
    sc = span.get_span_context()
    if sc and sc.is_valid and sc.span_id:
        return format(sc.span_id, "016x")
    return secrets.token_hex(8)

# ---------------------------------------------------------------------------
# Propagation helpers
# ---------------------------------------------------------------------------

def inject_context_to_headers(ctx: Any, headers: Optional[Dict[str, str]] = None) -> Dict[str, str]:
    """Inject the OTel context into a carrier dict suitable for HTTP headers.

    *ctx* may be a Context or a Span; both are handled correctly.
    Note: do NOT inject contexts that carry classified sentinel attributes
    (clearance, classification, etc.) across external or untrusted boundaries.
    """
    otel_ctx = _as_otel_context(ctx)
    carrier: Dict[str, str] = {}
    inject(carrier, context=otel_ctx)
    if headers:
        carrier.update(headers)
    return carrier


def extract_context_from_headers(headers: Dict[str, Any]) -> otel_context.Context:
    """Extract an OTel context from incoming HTTP headers."""
    carrier: Dict[str, str] = {}
    if headers:
        for k, v in headers.items():
            carrier[k] = v[0] if isinstance(v, list) else v
    return extract(carrier)

# ---------------------------------------------------------------------------
# Internal utilities
# ---------------------------------------------------------------------------

def _normalize_attrs(attributes: Optional[Dict[str, Any]]) -> Dict[str, Any]:
    if not attributes:
        return {}
    out: Dict[str, Any] = {}
    for k, v in attributes.items():
        if v is None:
            continue
        if isinstance(v, (bool, int, float, str)):
            out[k] = v
        elif isinstance(v, (list, tuple)):
            out[k] = [str(x) if not isinstance(x, (bool, int, float, str)) else x for x in v]
        else:
            out[k] = str(v)
    return out

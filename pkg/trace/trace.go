package trace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.25.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type contextKey string

const (
	traceIDKey    contextKey = "sentinel-trace-id"
	SyntheticTag             = "synthetic"
	ProvenanceTag            = "provenance_grade"
	PlaneTag                 = "plane"
)

const (
	ClassificationTOPSECRET    = "TOP SECRET"
	ClassificationSECRET       = "SECRET"
	ClassificationCONFIDENTIAL = "CONFIDENTIAL"
	ClassificationRESTRICTED   = "RESTRICTED"
	ClassificationUNCLASSIFIED = "UNCLASSIFIED"
)

const (
	AttrClearance        = attribute.Key("sentinel.clearance")
	AttrClassification   = attribute.Key("sentinel.classification")
	AttrOperationName    = attribute.Key("sentinel.operation")
	AttrMissionID        = attribute.Key("sentinel.mission_id")
	AttrCallsign         = attribute.Key("sentinel.callsign")
	AttrZone             = attribute.Key("sentinel.zone")
	AttrPlane            = attribute.Key("sentinel.plane")
	AttrSensorID         = attribute.Key("sentinel.sensor_id")
	AttrDeviceID         = attribute.Key("sentinel.device_id")
	AttrCaseID           = attribute.Key("sentinel.case_id")
	AttrEvidenceID       = attribute.Key("sentinel.evidence_id")
	AttrTargetID         = attribute.Key("sentinel.target_id")
	AttrRiskLevel        = attribute.Key("sentinel.risk_level")
	AttrProvenanceGrade  = attribute.Key("sentinel.provenance_grade")
	AttrOperatorID       = attribute.Key("sentinel.operator_id")
	AttrOperatorRole     = attribute.Key("sentinel.operator_role")
	AttrDept             = attribute.Key("sentinel.department")
	AttrNeedToKnow       = attribute.Key("sentinel.need_to_know")
	AttrAuditEvent       = attribute.Key("sentinel.audit_event")
	AttrSyntheticProbe   = attribute.Key("sentinel.synthetic_probe")
	AttrSLAExpectationMs = attribute.Key("sentinel.sla_ms")
)

type SpanKind string

const (
	SpanEdge      SpanKind = "edge"
	SpanDataPlane SpanKind = "data"
	SpanIntel     SpanKind = "intel"
	SpanTrust     SpanKind = "trust"
	SpanFleet     SpanKind = "fleet"
)

type Attr struct {
	Key   string
	Value string
}

func NewTraceID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("trace: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func WithTraceID(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, traceIDKey, traceID)
}

func FromContext(ctx context.Context) string {
	if v, ok := ctx.Value(traceIDKey).(string); ok && v != "" {
		return v
	}
	return NewTraceID()
}

func OTelTraceID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if sc.HasTraceID() {
		return sc.TraceID().String()
	}
	return FromContext(ctx)
}

type TracerConfig struct {
	ServiceName    string
	ServiceVersion string
	OTLPEndpoint   string
	OTLPProtocol   string
	Insecure       bool
	SamplingRatio  float64
	ResourceAttrs  []attribute.KeyValue
}

func DefaultTracerConfig(serviceName string) TracerConfig {
	cfg := TracerConfig{
		ServiceName:    serviceName,
		ServiceVersion: "1.1.0-sovereign",
		OTLPEndpoint:   os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		OTLPProtocol:   os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"),
		Insecure:       os.Getenv("OTEL_EXPORTER_OTLP_INSECURE") == "true",
		SamplingRatio:  1.0,
	}
	if cfg.OTLPEndpoint == "" {
		if os.Getenv("JAEGER_HOST") != "" {
			cfg.OTLPEndpoint = fmt.Sprintf("%s:4317", os.Getenv("JAEGER_HOST"))
		} else {
			cfg.OTLPEndpoint = "sentinel-jaeger:4317"
		}
	}
	if cfg.OTLPProtocol == "" {
		cfg.OTLPProtocol = "grpc"
	}
	if ratio := os.Getenv("OTEL_TRACES_SAMPLER_ARG"); ratio != "" {
		if r, err := fmt.Sscanf(ratio, "%f", &cfg.SamplingRatio); err != nil || r == 0 {
			cfg.SamplingRatio = 1.0
		}
	}
	return cfg
}

func InitTracer(ctx context.Context, cfg TracerConfig) (func(), error) {
	if cfg.SamplingRatio <= 0 {
		cfg.SamplingRatio = 1.0
	}

	var exporter *otlptrace.Exporter
	var expErr error
	timeoutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if cfg.OTLPProtocol == "http" {
		opts := []otlptracehttp.Option{
			otlptracehttp.WithEndpoint(cfg.OTLPEndpoint),
		}
		if cfg.Insecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		exporter, expErr = otlptracehttp.New(timeoutCtx, opts...)
	} else {
		opts := []otlptracegrpc.Option{
			otlptracegrpc.WithEndpoint(cfg.OTLPEndpoint),
		}
		if cfg.Insecure {
			opts = append(opts, otlptracegrpc.WithDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())))
		}
		exporter, expErr = otlptracegrpc.New(timeoutCtx, opts...)
	}

	resourceAttrs := []attribute.KeyValue{
		semconv.ServiceNameKey.String(cfg.ServiceName),
		semconv.ServiceVersionKey.String(cfg.ServiceVersion),
		semconv.DeploymentEnvironmentKey.String(getEnvOrDefault("SENTINEL_ENV", "prod")),
		attribute.String("sentinel.deployment", "sovereign"),
		attribute.String("sentinel.zone", getEnvOrDefault("SENTINEL_ZONE", "zone-alpha")),
	}
	resourceAttrs = append(resourceAttrs, cfg.ResourceAttrs...)

	sampler := sdktrace.ParentBased(
		sdktrace.TraceIDRatioBased(cfg.SamplingRatio),
	)

	var tp *sdktrace.TracerProvider
	if expErr != nil {
		log.Printf("[TRACE] OTLP exporter init failed (%v) — starting with NoopTracerProvider; spans buffered locally only", expErr)
		tp = sdktrace.NewTracerProvider(
			sdktrace.WithSampler(sampler),
			sdktrace.WithResource(newResource(resourceAttrs)),
		)
	} else {
		bsp := sdktrace.NewBatchSpanProcessor(exporter,
			sdktrace.WithMaxExportBatchSize(512),
			sdktrace.WithBatchTimeout(1*time.Second),
			sdktrace.WithMaxQueueSize(8192),
		)
		tp = sdktrace.NewTracerProvider(
			sdktrace.WithSampler(sampler),
			sdktrace.WithSpanProcessor(bsp),
			sdktrace.WithResource(newResource(resourceAttrs)),
		)
	}

	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	cleanup := func() {
		shutdownCtx, sc := context.WithTimeout(context.Background(), 5*time.Second)
		defer sc()
		if err := tp.ForceFlush(shutdownCtx); err != nil {
			log.Printf("[TRACE] force flush: %v", err)
		}
		if err := tp.Shutdown(shutdownCtx); err != nil {
			log.Printf("[TRACE] shutdown: %v", err)
		}
	}

	log.Printf("[TRACE] initialized tracer service=%s otlp_endpoint=%s protocol=%s sampler=%.2f",
		cfg.ServiceName, cfg.OTLPEndpoint, cfg.OTLPProtocol, cfg.SamplingRatio)

	return cleanup, nil
}

func SentinelTracer(name string) trace.Tracer {
	return otel.Tracer(name,
		trace.WithInstrumentationVersion("1.1.0-sovereign"),
		trace.WithSchemaURL(semconv.SchemaURL),
	)
}

func StartSpan(ctx context.Context, tracerName, spanName string, kind trace.SpanKind, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	tr := SentinelTracer(tracerName)
	ctx, span := tr.Start(ctx, spanName,
		trace.WithSpanKind(kind),
		trace.WithAttributes(attrs...),
	)
	return ctx, span
}

func StartServerSpan(ctx context.Context, tracerName, spanName string, plane SpanKind, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	all := append([]attribute.KeyValue{
		AttrPlane.String(string(plane)),
	}, attrs...)
	return StartSpan(ctx, tracerName, spanName, trace.SpanKindServer, all...)
}

func StartClientSpan(ctx context.Context, tracerName, spanName, targetService string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	all := append([]attribute.KeyValue{
		semconv.PeerService(targetService),
	}, attrs...)
	return StartSpan(ctx, tracerName, spanName, trace.SpanKindClient, all...)
}

func StartInternalSpan(ctx context.Context, tracerName, spanName string, plane SpanKind, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	all := append([]attribute.KeyValue{
		AttrPlane.String(string(plane)),
	}, attrs...)
	return StartSpan(ctx, tracerName, spanName, trace.SpanKindInternal, all...)
}

func RecordError(span trace.Span, err error, attrs ...attribute.KeyValue) {
	if span == nil || err == nil {
		return
	}
	span.SetStatus(codes.Error, err.Error())
	span.RecordError(err, trace.WithAttributes(attrs...))
}

func RecordSuccess(span trace.Span, attrs ...attribute.KeyValue) {
	if span == nil {
		return
	}
	span.SetStatus(codes.Ok, "")
	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

func MilitaryAttrs(callsign, missionID, clearance, classification, operation, operatorID, operatorRole, dept string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{}
	if callsign != "" {
		attrs = append(attrs, AttrCallsign.String(callsign))
	}
	if missionID != "" {
		attrs = append(attrs, AttrMissionID.String(missionID))
	}
	if clearance != "" {
		attrs = append(attrs, AttrClearance.String(clearance))
	}
	if classification != "" {
		attrs = append(attrs, AttrClassification.String(classification))
	}
	if operation != "" {
		attrs = append(attrs, AttrOperationName.String(operation))
	}
	if operatorID != "" {
		attrs = append(attrs, AttrOperatorID.String(operatorID))
	}
	if operatorRole != "" {
		attrs = append(attrs, AttrOperatorRole.String(operatorRole))
	}
	if dept != "" {
		attrs = append(attrs, AttrDept.String(dept))
	}
	return attrs
}

func getEnvOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newResource(attrs []attribute.KeyValue) *resource.Resource {
	r, err := resource.Merge(
		resource.Default(),
		resource.NewSchemaless(attrs...),
	)
	if err != nil {
		log.Printf("[TRACE] resource merge warn: %v", err)
		return resource.NewSchemaless(attrs...)
	}
	return r
}

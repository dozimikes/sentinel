package observability

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/survetic/sentinel/pkg/trace"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.25.0"
	oteltrace "go.opentelemetry.io/otel/trace"

	"google.golang.org/grpc"
	grpcMetadata "google.golang.org/grpc/metadata"
	grpcStatus "google.golang.org/grpc/status"
)

type HTTPTracingMiddleware struct {
	serviceName string
	plane       trace.SpanKind
}

func NewHTTPTracingMiddleware(serviceName string, plane trace.SpanKind) *HTTPTracingMiddleware {
	return &HTTPTracingMiddleware{serviceName: serviceName, plane: plane}
}

func (m *HTTPTracingMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		propagator := otel.GetTextMapPropagator()
		ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))

		route := r.URL.Path
		spanName := fmt.Sprintf("%s %s", r.Method, route)

		serverAttrs := []attribute.KeyValue{
			semconv.HTTPRequestMethodKey.String(r.Method),
			semconv.URLScheme(r.URL.Scheme),
			semconv.URLPath(route),
			semconv.HTTPRoute(route),
			semconv.NetworkProtocolVersion(r.Proto),
			semconv.ClientAddress(r.RemoteAddr),
			semconv.UserAgentOriginal(r.UserAgent()),
			semconv.ServerAddress(r.Host),
		}
		if referer := r.Referer(); referer != "" {
			serverAttrs = append(serverAttrs, attribute.String("http.request.header.referer", referer))
		}
		if contentLen := r.ContentLength; contentLen > 0 {
			serverAttrs = append(serverAttrs, semconv.HTTPRequestSize(int(contentLen)))
		}

		ctx, span := trace.StartServerSpan(ctx, m.serviceName, spanName, m.plane, serverAttrs...)
		defer span.End()

		r = r.WithContext(ctx)

		rww := &responseWriterWrapper{ResponseWriter: w, statusCode: http.StatusOK}
		start := time.Now()

		next.ServeHTTP(rww, r)

		duration := time.Since(start)
		statusCode := rww.statusCode

		responseAttrs := []attribute.KeyValue{
			semconv.HTTPResponseStatusCode(statusCode),
			attribute.Int64("http.server.duration_ms", duration.Milliseconds()),
		}
		if rww.bytesWritten > 0 {
			responseAttrs = append(responseAttrs, semconv.HTTPResponseSize(rww.bytesWritten))
		}
		span.SetAttributes(responseAttrs...)

		if statusCode >= 500 {
			span.SetStatus(1, fmt.Sprintf("HTTP %d", statusCode))
		} else if statusCode >= 400 {
			span.SetStatus(0, fmt.Sprintf("HTTP %d", statusCode))
		}
	})
}

type responseWriterWrapper struct {
	http.ResponseWriter
	statusCode   int
	bytesWritten int
}

func (w *responseWriterWrapper) WriteHeader(code int) {
	w.statusCode = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriterWrapper) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.bytesWritten += n
	return n, err
}

func (w *responseWriterWrapper) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

type TracingRoundTripper struct {
	base       http.RoundTripper
	service    string
	targetSvc  string
	extraAttrs []attribute.KeyValue
}

func NewTracingRoundTripper(base http.RoundTripper, serviceName, targetService string, attrs ...attribute.KeyValue) *TracingRoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &TracingRoundTripper{
		base:       base,
		service:    serviceName,
		targetSvc:  targetService,
		extraAttrs: attrs,
	}
}

func (rt *TracingRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()

	attrs := append([]attribute.KeyValue{
		semconv.HTTPRequestMethodKey.String(r.Method),
		semconv.URLFull(r.URL.String()),
		semconv.ServerAddress(r.URL.Host),
		semconv.HTTPRoute(r.URL.Path),
	}, rt.extraAttrs...)
	if contentLen := r.ContentLength; contentLen > 0 {
		attrs = append(attrs, semconv.HTTPRequestSize(int(contentLen)))
	}

	spanName := fmt.Sprintf("HTTP %s %s", r.Method, r.URL.Path)
	ctx, span := trace.StartClientSpan(ctx, rt.service, spanName, rt.targetSvc, attrs...)
	defer span.End()

	req := r.Clone(ctx)
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))

	start := time.Now()
	resp, err := rt.base.RoundTrip(req)
	duration := time.Since(start)

	if err != nil {
		trace.RecordError(span, err, attribute.Int64("http.client.duration_ms", duration.Milliseconds()))
		return nil, err
	}

	respAttrs := []attribute.KeyValue{
		semconv.HTTPResponseStatusCode(resp.StatusCode),
		attribute.Int64("http.client.duration_ms", duration.Milliseconds()),
	}
	if resp.ContentLength > 0 {
		respAttrs = append(respAttrs, semconv.HTTPResponseSize(int(resp.ContentLength)))
	}
	span.SetAttributes(respAttrs...)

	if resp.StatusCode >= 500 {
		span.SetStatus(1, fmt.Sprintf("HTTP %d", resp.StatusCode))
	}

	return resp, nil
}

type TracingClient struct {
	*http.Client
}

func NewTracingHTTPClient(serviceName, targetService string, timeout time.Duration, attrs ...attribute.KeyValue) *TracingClient {
	return &TracingClient{
		Client: &http.Client{
			Timeout:   timeout,
			Transport: NewTracingRoundTripper(nil, serviceName, targetService, attrs...),
		},
	}
}

func TracingGRPCServerInterceptor(serviceName string, plane trace.SpanKind) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
		md, ok := grpcMetadata.FromIncomingContext(ctx)
		if ok {
			ctx = otel.GetTextMapPropagator().Extract(ctx, metadataCarrier(md))
		}

		attrs := []attribute.KeyValue{
			semconv.RPCSystemGRPC,
			semconv.RPCService(serviceName),
			semconv.RPCMethod(info.FullMethod),
		}

		ctx, span := trace.StartServerSpan(ctx, serviceName, info.FullMethod, plane, attrs...)
		defer span.End()

		start := time.Now()
		resp, err := handler(ctx, req)
		duration := time.Since(start)

		span.SetAttributes(attribute.Int64("grpc.server.duration_ms", duration.Milliseconds()))

		if err != nil {
			if s, ok := grpcStatus.FromError(err); ok {
				span.SetAttributes(attribute.Int64("grpc.response.status_code", int64(s.Code())))
			}
			trace.RecordError(span, err)
		} else {
			trace.RecordSuccess(span)
		}
		return resp, err
	}
}

func TracingGRPCClientInterceptor(serviceName, targetService string) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply interface{}, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		attrs := []attribute.KeyValue{
			semconv.RPCSystemGRPC,
			semconv.RPCMethod(method),
		}

		ctx, span := trace.StartClientSpan(ctx, serviceName, method, targetService, attrs...)
		defer span.End()

		md := grpcMetadata.New(nil)
		ctx = grpcMetadata.NewOutgoingContext(ctx, md)
		otel.GetTextMapPropagator().Inject(ctx, metadataCarrier(md))

		start := time.Now()
		err := invoker(ctx, method, req, reply, cc, opts...)
		duration := time.Since(start)

		span.SetAttributes(attribute.Int64("grpc.client.duration_ms", duration.Milliseconds()))

		if err != nil {
			if s, ok := grpcStatus.FromError(err); ok {
				span.SetAttributes(attribute.Int64("grpc.response.status_code", int64(s.Code())))
			}
			trace.RecordError(span, err)
		} else {
			trace.RecordSuccess(span)
		}
		return err
	}
}

type metadataCarrier grpcMetadata.MD

func (mc metadataCarrier) Get(key string) string {
	v := grpcMetadata.MD(mc).Get(key)
	if len(v) > 0 {
		return v[0]
	}
	return ""
}

func (mc metadataCarrier) Set(key, value string) {
	grpcMetadata.MD(mc).Set(key, value)
}

func (mc metadataCarrier) Keys() []string {
	out := make([]string, 0, len(grpcMetadata.MD(mc)))
	for k := range grpcMetadata.MD(mc) {
		out = append(out, k)
	}
	return out
}

type KafkaTracingCarrier map[string]string

func (c KafkaTracingCarrier) Get(key string) string {
	if v, ok := c[key]; ok {
		return v
	}
	return ""
}

func (c KafkaTracingCarrier) Set(key, value string) {
	c[key] = value
}

func (c KafkaTracingCarrier) Keys() []string {
	out := make([]string, 0, len(c))
	for k := range c {
		out = append(out, k)
	}
	return out
}

func InjectKafkaTraceContext(ctx context.Context, headers map[string][]byte) map[string][]byte {
	if headers == nil {
		headers = make(map[string][]byte)
	}
	carrier := KafkaTracingCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	for k, v := range carrier {
		headers[k] = []byte(v)
	}
	return headers
}

func ExtractKafkaTraceContext(ctx context.Context, headers map[string][]byte) context.Context {
	if headers == nil {
		return ctx
	}
	carrier := KafkaTracingCarrier{}
	for k, v := range headers {
		carrier[k] = string(v)
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

func StartKafkaProducerSpan(ctx context.Context, serviceName, topic, key string, plane trace.SpanKind, attrs ...attribute.KeyValue) (context.Context, oteltrace.Span, map[string][]byte) {
	spanName := fmt.Sprintf("kafka send %s", topic)
	allAttrs := append([]attribute.KeyValue{
		attribute.String("messaging.system", "kafka"),
		attribute.String("messaging.destination.name", topic),
		attribute.String("messaging.message.key", key),
		attribute.String("messaging.operation", "publish"),
	}, attrs...)
	ctx, span := trace.StartClientSpan(ctx, serviceName, spanName, "kafka", allAttrs...)
	headers := InjectKafkaTraceContext(ctx, nil)
	return ctx, span, headers
}

func StartKafkaConsumerSpan(ctx context.Context, serviceName, topic, key, groupID string, plane trace.SpanKind, headers map[string][]byte, attrs ...attribute.KeyValue) (context.Context, oteltrace.Span) {
	ctx = ExtractKafkaTraceContext(ctx, headers)
	spanName := fmt.Sprintf("kafka receive %s", topic)
	allAttrs := append([]attribute.KeyValue{
		attribute.String("messaging.system", "kafka"),
		attribute.String("messaging.destination.name", topic),
		attribute.String("messaging.message.key", key),
		attribute.String("messaging.operation", "receive"),
		attribute.String("messaging.consumer.group", groupID),
	}, attrs...)
	return trace.StartServerSpan(ctx, serviceName, spanName, plane, allAttrs...)
}

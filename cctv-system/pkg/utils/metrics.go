package utils

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics holds all Prometheus metrics for the CCTV system.
// Each Metrics instance owns its own isolated Registry, so NewMetrics can be
// called multiple times (e.g. in tests) without panicking on duplicate
// registration — which promauto + the default registry would cause.
type Metrics struct {
	// Registry is the isolated Prometheus registry for this instance.
	// Pass it to promhttp.HandlerFor to expose only these metrics.
	Registry *prometheus.Registry

	// Stream counters
	StreamsActive    prometheus.Gauge
	StreamsTotal     prometheus.Counter
	StreamErrors     *prometheus.CounterVec
	StreamReconnects *prometheus.CounterVec

	// RTP / frame metrics
	RTPPacketsReceived  *prometheus.CounterVec
	RTPPacketsDropped   *prometheus.CounterVec
	FramesDecoded       *prometheus.CounterVec
	FrameDecodingErrors *prometheus.CounterVec

	// Recording metrics
	RecordingBytesWritten *prometheus.CounterVec
	RecordingDuration     *prometheus.HistogramVec

	// API metrics
	HTTPRequestDuration *prometheus.HistogramVec
	HTTPRequestsTotal   *prometheus.CounterVec

	// WebSocket metrics
	WebSocketConnections prometheus.Gauge
	WebSocketMessages    *prometheus.CounterVec

	// Analytics
	MotionEventsTotal *prometheus.CounterVec
	AlertsSent        *prometheus.CounterVec

	// Kafka publish errors — labelled by camera_id and topic.
	KafkaPublishErrors *prometheus.CounterVec
}

// NewMetrics creates a new Metrics with its own private Prometheus registry.
// Calling NewMetrics multiple times is safe (no duplicate-registration panic).
func NewMetrics(namespace string) *Metrics {
	reg := prometheus.NewRegistry()
	// Register standard Go runtime metrics on this registry.
	reg.MustRegister(prometheus.NewGoCollector())
	reg.MustRegister(prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))

	factory := func(opts prometheus.Opts) prometheus.Counter {
		c := prometheus.NewCounter(prometheus.CounterOpts(opts))
		reg.MustRegister(c)
		return c
	}
	factoryGauge := func(opts prometheus.GaugeOpts) prometheus.Gauge {
		g := prometheus.NewGauge(opts)
		reg.MustRegister(g)
		return g
	}
	factoryCounterVec := func(opts prometheus.CounterOpts, labels []string) *prometheus.CounterVec {
		v := prometheus.NewCounterVec(opts, labels)
		reg.MustRegister(v)
		return v
	}
	factoryHistogramVec := func(opts prometheus.HistogramOpts, labels []string) *prometheus.HistogramVec {
		v := prometheus.NewHistogramVec(opts, labels)
		reg.MustRegister(v)
		return v
	}

	m := &Metrics{Registry: reg}

	m.StreamsActive = factoryGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "streams_active",
		Help: "Number of currently active RTSP streams.",
	})
	m.StreamsTotal = factory(prometheus.Opts{
		Namespace: namespace, Name: "streams_total",
		Help: "Total RTSP streams ever started.",
	})
	m.StreamErrors = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "stream_errors_total",
		Help: "Total stream errors by camera and reason.",
	}, []string{"camera_id", "reason"})
	m.StreamReconnects = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "stream_reconnects_total",
		Help: "Total stream reconnection attempts by camera.",
	}, []string{"camera_id"})

	m.RTPPacketsReceived = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "rtp_packets_received_total",
		Help: "Total RTP packets received per camera.",
	}, []string{"camera_id"})
	m.RTPPacketsDropped = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "rtp_packets_dropped_total",
		Help: "Total RTP packets dropped due to back-pressure.",
	}, []string{"camera_id"})
	m.FramesDecoded = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "frames_decoded_total",
		Help: "Total H.264 NAL access units delivered to the frame sink per camera.",
	}, []string{"camera_id"})
	m.FrameDecodingErrors = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "frame_decode_errors_total",
		Help: "Total frame decoding errors per camera.",
	}, []string{"camera_id"})

	m.RecordingBytesWritten = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "recording_bytes_written_total",
		Help: "Total bytes written to recordings per camera.",
	}, []string{"camera_id"})
	m.RecordingDuration = factoryHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace, Name: "recording_duration_seconds",
		Help:    "Duration of completed recordings.",
		Buckets: prometheus.ExponentialBuckets(10, 2, 10),
	}, []string{"camera_id"})

	m.HTTPRequestDuration = factoryHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace, Name: "http_request_duration_seconds",
		Help:    "HTTP request latency by method and path.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path", "status"})
	m.HTTPRequestsTotal = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "http_requests_total",
		Help: "Total HTTP requests by method, path and status.",
	}, []string{"method", "path", "status"})

	m.WebSocketConnections = factoryGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "websocket_connections",
		Help: "Current number of active WebSocket connections.",
	})
	m.WebSocketMessages = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "websocket_messages_total",
		Help: "Total WebSocket messages by direction (in/out).",
	}, []string{"direction"})

	m.MotionEventsTotal = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "motion_events_total",
		Help: "Total motion detection events per camera.",
	}, []string{"camera_id"})
	m.AlertsSent = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "alerts_sent_total",
		Help: "Total alerts successfully sent by channel.",
	}, []string{"channel", "camera_id"})

	m.KafkaPublishErrors = factoryCounterVec(prometheus.CounterOpts{
		Namespace: namespace, Name: "kafka_publish_errors_total",
		Help: "Total Kafka publish failures by camera and topic.",
	}, []string{"camera_id", "topic"})

	return m
}

// Handler returns an HTTP handler that exposes only this Metrics instance's
// registry (not the global default registry).
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

// MetricsHandler is a package-level convenience wrapper used in routes.go.
// It returns a handler for the Metrics passed in — callers should prefer
// m.Handler() directly when possible.
func MetricsHandler(m *Metrics) http.Handler {
	return m.Handler()
}

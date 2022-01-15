// Package observability — Prometheus metrics exporter and structured log bridge.
//
// This file adds what the architecture diagram requires but was missing:
//   - Prometheus text-format exposition at /metrics
//   - Structured log formatting compatible with Loki (key=value pairs that
//     Loki's LogQL parser understands)
//   - Alertmanager webhook sender for firing alerts
//   - SLA probe evaluator (ties into the SyntheticInjected/SyntheticExpected
//     mechanism in metrics.go)
//
// The package intentionally has NO external dependencies beyond the Go stdlib
// so it compiles on air-gapped edge nodes.  A production deployment would swap
// MemoryCollector for a real prometheus/client_go Registerer, but the interface
// contract is identical.
package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// ─── Prometheus text exporter ─────────────────────────────────────────────────

// PrometheusExporter wraps a MemoryCollector and produces Prometheus
// text-format output (https://prometheus.io/docs/instrumenting/exposition_formats/).
type PrometheusExporter struct {
	mu        sync.RWMutex
	collector *MemoryCollector
	namespace string
}

// NewPrometheusExporter wraps collector with a metric namespace prefix.
func NewPrometheusExporter(collector *MemoryCollector, namespace string) *PrometheusExporter {
	if namespace == "" {
		namespace = "sentinel"
	}
	return &PrometheusExporter{collector: collector, namespace: namespace}
}

// ServeHTTP implements http.Handler.  Mount at /metrics.
func (e *PrometheusExporter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(e.Render()))
}

// Render returns the complete Prometheus text payload.
func (e *PrometheusExporter) Render() string {
	e.mu.RLock()
	c := e.collector
	e.mu.RUnlock()

	c.mu.Lock()
	counters := make(map[string]float64, len(c.counters))
	for k, v := range c.counters {
		counters[k] = v
	}
	gauges := make(map[string]float64, len(c.gauges))
	for k, v := range c.gauges {
		gauges[k] = v
	}
	c.mu.Unlock()

	var sb strings.Builder
	writeMetric := func(name string, value float64, help, metricType string) {
		safe := strings.ReplaceAll(name, ".", "_")
		safe = strings.ReplaceAll(safe, "-", "_")
		fmt.Fprintf(&sb, "# HELP %s %s\n", safe, help)
		fmt.Fprintf(&sb, "# TYPE %s %s\n", safe, metricType)
		fmt.Fprintf(&sb, "%s %.6g\n", safe, value)
	}

	// Counters
	ckeys := make([]string, 0, len(counters))
	for k := range counters {
		ckeys = append(ckeys, k)
	}
	sort.Strings(ckeys)
	for _, k := range ckeys {
		writeMetric(k, counters[k], k+" total", "counter")
	}

	// Gauges
	gkeys := make([]string, 0, len(gauges))
	for k := range gauges {
		gkeys = append(gkeys, k)
	}
	sort.Strings(gkeys)
	for _, k := range gkeys {
		writeMetric(k, gauges[k], k, "gauge")
	}

	return sb.String()
}

// ─── Loki structured logger ───────────────────────────────────────────────────

// LokiLevel is a log severity level.
type LokiLevel string

const (
	LevelDebug LokiLevel = "debug"
	LevelInfo  LokiLevel = "info"
	LevelWarn  LokiLevel = "warn"
	LevelError LokiLevel = "error"
	LevelAudit LokiLevel = "audit"
)

// LokiEntry is a single structured log record.
type LokiEntry struct {
	Timestamp time.Time
	Level     LokiLevel
	Service   string
	TraceID   string
	Message   string
	Fields    map[string]interface{}
}

// Format returns a Loki-compatible logfmt string.
func (e *LokiEntry) Format() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "ts=%s level=%s service=%s", e.Timestamp.UTC().Format(time.RFC3339Nano), e.Level, e.Service)
	if e.TraceID != "" {
		fmt.Fprintf(&sb, " trace_id=%s", e.TraceID)
	}
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := e.Fields[k]
		fmt.Fprintf(&sb, " %s=%v", k, v)
	}
	fmt.Fprintf(&sb, " msg=%q", e.Message)
	return sb.String()
}

// LokiLogger is an in-process structured logger with a ring buffer.
// In production it would ship entries to Loki via the push API.
type LokiLogger struct {
	mu      sync.RWMutex
	service string
	entries []LokiEntry
	maxSize int
	// PushURL is the Loki push endpoint, e.g. http://loki:3100/loki/api/v1/push
	// If empty, entries are only buffered locally.
	PushURL string
}

// NewLokiLogger creates a logger with a ring buffer of maxSize entries.
func NewLokiLogger(service string, maxSize int, pushURL string) *LokiLogger {
	if maxSize <= 0 {
		maxSize = 10_000
	}
	return &LokiLogger{service: service, entries: make([]LokiEntry, 0, maxSize), maxSize: maxSize, PushURL: pushURL}
}

// Log records a structured log entry.
func (l *LokiLogger) Log(ctx context.Context, level LokiLevel, msg string, fields map[string]interface{}) {
	e := LokiEntry{
		Timestamp: time.Now().UTC(),
		Level:     level,
		Service:   l.service,
		Message:   msg,
		Fields:    fields,
	}
	l.mu.Lock()
	if len(l.entries) >= l.maxSize {
		l.entries = l.entries[1:]
	}
	l.entries = append(l.entries, e)
	l.mu.Unlock()

	if l.PushURL != "" {
		go l.push(e)
	}
}

// Recent returns entries newer than since.
func (l *LokiLogger) Recent(since time.Time, level LokiLevel) []LokiEntry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []LokiEntry
	for _, e := range l.entries {
		if e.Timestamp.After(since) && (level == "" || e.Level == level) {
			out = append(out, e)
		}
	}
	return out
}

// push ships a single entry to the Loki push API.
func (l *LokiLogger) push(e LokiEntry) {
	body := map[string]interface{}{
		"streams": []map[string]interface{}{
			{
				"stream": map[string]string{
					"service": e.Service,
					"level":   string(e.Level),
				},
				"values": [][]string{
					{fmt.Sprintf("%d", e.Timestamp.UnixNano()), e.Format()},
				},
			},
		},
	}
	data, err := json.Marshal(body)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.PushURL, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
}

// ─── Alertmanager webhook sender ──────────────────────────────────────────────

// AlertSeverity maps to Alertmanager severity labels.
type AlertSeverity string

const (
	AlertCritical AlertSeverity = "critical"
	AlertWarning  AlertSeverity = "warning"
	AlertInfo     AlertSeverity = "info"
)

// Alert is a Prometheus/Alertmanager-compatible alert.
type Alert struct {
	Name        string
	Severity    AlertSeverity
	Summary     string
	Description string
	Labels      map[string]string
	Annotations map[string]string
	StartsAt    time.Time
	EndsAt      *time.Time
}

// AlertSender fires alerts to an Alertmanager-compatible webhook endpoint.
type AlertSender struct {
	WebhookURL string
	Service    string
}

// NewAlertSender creates an AlertSender.
func NewAlertSender(webhookURL, service string) *AlertSender {
	return &AlertSender{WebhookURL: webhookURL, Service: service}
}

// Fire sends an alert to the Alertmanager webhook.
func (s *AlertSender) Fire(ctx context.Context, a Alert) error {
	if s.WebhookURL == "" {
		return nil // no-op if no webhook configured
	}
	labels := map[string]string{
		"alertname": a.Name,
		"severity":  string(a.Severity),
		"service":   s.Service,
	}
	for k, v := range a.Labels {
		labels[k] = v
	}
	annotations := map[string]string{
		"summary":     a.Summary,
		"description": a.Description,
	}
	for k, v := range a.Annotations {
		annotations[k] = v
	}
	if a.StartsAt.IsZero() {
		a.StartsAt = time.Now().UTC()
	}

	payload := []map[string]interface{}{
		{
			"labels":      labels,
			"annotations": annotations,
			"startsAt":    a.StartsAt.Format(time.RFC3339),
		},
	}
	if a.EndsAt != nil {
		payload[0]["endsAt"] = a.EndsAt.Format(time.RFC3339)
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("alert marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.WebhookURL, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("alert request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("alert send: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("alertmanager returned %d", resp.StatusCode)
	}
	return nil
}

// ─── SLA probe evaluator ──────────────────────────────────────────────────────

// SLAProbeResult captures the outcome of one synthetic probe delivery check.
type SLAProbeResult struct {
	ProbeID     string
	SensorID    string
	Injected    time.Time
	Received    time.Time
	LatencyMs   int64
	SLABreached bool
	SLABudgetMs int64
}

// SLAEvaluator ties the MemoryCollector's synthetic tracking to SLA budget checks
// and fires alerts when a probe exceeds its latency budget.
type SLAEvaluator struct {
	collector  *MemoryCollector
	sender     *AlertSender
	configs    []SyntheticSLAConfig
	injections map[string]time.Time // probeID → injected time
	mu         sync.Mutex
}

// NewSLAEvaluator creates an SLA evaluator.
func NewSLAEvaluator(c *MemoryCollector, sender *AlertSender, configs []SyntheticSLAConfig) *SLAEvaluator {
	return &SLAEvaluator{
		collector:  c,
		sender:     sender,
		configs:    configs,
		injections: make(map[string]time.Time),
	}
}

// Inject records a synthetic probe injection.  Returns the probe ID.
func (e *SLAEvaluator) Inject(ctx context.Context, cfg SyntheticSLAConfig) string {
	probeID := e.collector.SyntheticInjected(ctx, cfg.SensorID, cfg.Name)
	e.mu.Lock()
	e.injections[probeID] = time.Now().UTC()
	e.mu.Unlock()
	e.collector.Record(Sample{
		Name:  MetricSyntheticDelivered,
		Type:  MetricCounter,
		Value: 0,
		Tags:  map[string]string{"sensor_id": cfg.SensorID, "probe": cfg.Name},
	})
	return probeID
}

// Confirm records delivery of a probe and checks SLA compliance.
func (e *SLAEvaluator) Confirm(ctx context.Context, probeID string, cfg SyntheticSLAConfig) (*SLAProbeResult, error) {
	e.mu.Lock()
	injectedAt, ok := e.injections[probeID]
	if ok {
		delete(e.injections, probeID)
	}
	e.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("probe %s not found", probeID)
	}

	now := time.Now().UTC()
	latency := now.Sub(injectedAt)
	breached := latency > cfg.MaxDeliveryLatency

	result := &SLAProbeResult{
		ProbeID:     probeID,
		SensorID:    cfg.SensorID,
		Injected:    injectedAt,
		Received:    now,
		LatencyMs:   latency.Milliseconds(),
		SLABreached: breached,
		SLABudgetMs: cfg.MaxDeliveryLatency.Milliseconds(),
	}

	e.collector.Record(Sample{
		Name:  MetricSyntheticDelivered,
		Type:  MetricCounter,
		Value: 1,
		Tags:  map[string]string{"sensor_id": cfg.SensorID},
	})

	if breached {
		e.collector.Record(Sample{
			Name:  MetricSyntheticSLAViolation,
			Type:  MetricCounter,
			Value: 1,
			Tags:  map[string]string{"sensor_id": cfg.SensorID},
		})
		if e.sender != nil {
			_ = e.sender.Fire(ctx, Alert{
				Name:     "SyntheticProbeSLAViolation",
				Severity: AlertWarning,
				Summary:  fmt.Sprintf("Synthetic probe SLA breach: %s/%s", cfg.SensorID, cfg.Name),
				Description: fmt.Sprintf(
					"Probe latency %dms exceeds budget %dms for sensor %s probe %s",
					result.LatencyMs, result.SLABudgetMs, cfg.SensorID, cfg.Name,
				),
			})
		}
	}
	return result, nil
}

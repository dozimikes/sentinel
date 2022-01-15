package observability

import (
	"context"
	"sync"
	"time"

	"github.com/survetic/sentinel/pkg/trace"
)

type MetricType int

const (
	MetricCounter MetricType = iota
	MetricGauge
	MetricHistogram
)

type Sample struct {
	Name       string
	Tags       map[string]string
	Value      float64
	Type       MetricType
	TraceID    string
	Plane      trace.SpanKind
	Timestamp  time.Time
}

type Collector interface {
	Record(s Sample)
	Now() time.Time
	NewTraceID() string
	SyntheticInjected(ctx context.Context, sensorID, name string) string
	SyntheticExpected(ctx context.Context, sensorID, name string) (string, bool)
}

type MemoryCollector struct {
	mu         sync.Mutex
	samples    []Sample
	counters   map[string]float64
	gauges     map[string]float64
	synthSeen  map[string]string
	synthExpect map[string]map[string]string
}

func NewMemoryCollector() *MemoryCollector {
	return &MemoryCollector{
		samples:    make([]Sample, 0, 4096),
		counters:   make(map[string]float64),
		gauges:     make(map[string]float64),
		synthSeen:  make(map[string]string),
		synthExpect: make(map[string]map[string]string),
	}
}

func (c *MemoryCollector) Record(s Sample) {
	if s.Timestamp.IsZero() {
		s.Timestamp = time.Now().UTC()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.samples = append(c.samples, s)
	switch s.Type {
	case MetricCounter:
		c.counters[s.Name] += s.Value
	case MetricGauge:
		c.gauges[s.Name] = s.Value
	}
}

func (c *MemoryCollector) Now() time.Time { return time.Now().UTC() }

func (c *MemoryCollector) NewTraceID() string { return trace.NewTraceID() }

func (c *MemoryCollector) SyntheticInjected(ctx context.Context, sensorID, name string) string {
	tid := trace.FromContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	key := sensorID + ":" + name
	if c.synthExpect[sensorID] == nil {
		c.synthExpect[sensorID] = make(map[string]string)
	}
	c.synthExpect[sensorID][name] = tid
	c.synthSeen[key] = tid
	return tid
}

func (c *MemoryCollector) SyntheticExpected(ctx context.Context, sensorID, name string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.synthExpect[sensorID]
	if !ok {
		return "", false
	}
	tid, ok := m[name]
	return tid, ok
}

const (
	MetricEvidenceIngested     = "sentinel.evidence.ingested"
	MetricEvidenceRejected     = "sentinel.evidence.rejected"
	MetricQueueDepth           = "sentinel.queue.depth"
	MetricQueueBytes           = "sentinel.queue.bytes"
	MetricConnectivityState    = "sentinel.connectivity.state"
	MetricAttestationVerdict   = "sentinel.attestation.verdict"
	MetricTrustState           = "sentinel.trust.state"
	MetricInferenceLatencyMs   = "sentinel.inference.latency_ms"
	MetricFlushLatencyMs       = "sentinel.flush.latency_ms"
	MetricFlushBytes           = "sentinel.flush.bytes"
	MetricLedgerSequenced      = "sentinel.ledger.sequenced"
	MetricLedgerSTHSize        = "sentinel.ledger.sth_size"
	MetricSyntheticDelivered   = "sentinel.synthetic.delivered"
	MetricSyntheticSLAViolation = "sentinel.synthetic.sla_violation"
	MetricCommandIssued        = "sentinel.command.issued"
	MetricCommandResult        = "sentinel.command.result"
)

type SyntheticSLAConfig struct {
	Name              string
	SensorID          string
	InjectInterval    time.Duration
	MaxDeliveryLatency time.Duration
}

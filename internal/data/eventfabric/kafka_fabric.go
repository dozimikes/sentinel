// Package eventfabric provides Kafka/Redpanda-backed event bus implementations.
//
// KafkaFabric wraps segmentio/kafka-go and provides the same Producer/Consumer
// interface as InMemoryFabric so callers can switch between implementations
// at startup without changing any call sites.
//
// Configuration:
//
//	SENTINEL_KAFKA_BROKERS  — comma-separated broker list, e.g. "redpanda:9092"
//	SENTINEL_KAFKA_TLS      — set to "true" to enable TLS (no client certs)
//	SENTINEL_KAFKA_SASL_USER / SENTINEL_KAFKA_SASL_PASS — SCRAM-SHA-256 creds
//
// Topic provisioning:
//
//	KafkaFabric.EnsureTopics(ctx, partitions, replicationFactor) creates all
//	SENTINEL canonical topics if they do not exist.
package eventfabric

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	kafka "github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl/scram"
)

// ─── Canonical topics ─────────────────────────────────────────────────────────

// AllTopics returns all canonical SENTINEL Kafka topic names.
func AllTopics() []Topic {
	return []Topic{
		TopicDetections,
		TopicTracks,
		TopicEvidenceLedger,
		TopicDeviceStatus,
		TopicAlerts,
		TopicFleetCommands,
		TopicSynthetic,
	}
}

// ─── KafkaConfig ─────────────────────────────────────────────────────────────

// KafkaConfig holds connection parameters for the Kafka/Redpanda broker.
type KafkaConfig struct {
	// Brokers is a list of broker addresses, e.g. ["redpanda:9092"].
	Brokers []string
	// TLS enables TLS transport (no client certificates).
	TLS bool
	// SASLUser and SASLPass enable SCRAM-SHA-256 authentication.
	SASLUser string
	SASLPass string
	// DialTimeout for initial broker connection.
	DialTimeout time.Duration
	// ReadTimeout and WriteTimeout per operation.
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	// MaxMessageBytes caps the size of a single Kafka message.
	MaxMessageBytes int
}

// KafkaConfigFromEnv reads broker configuration from environment variables.
func KafkaConfigFromEnv() KafkaConfig {
	brokers := strings.Split(os.Getenv("SENTINEL_KAFKA_BROKERS"), ",")
	if len(brokers) == 0 || brokers[0] == "" {
		brokers = []string{"localhost:9092"}
	}
	cfg := KafkaConfig{
		Brokers:         brokers,
		TLS:             os.Getenv("SENTINEL_KAFKA_TLS") == "true",
		SASLUser:        os.Getenv("SENTINEL_KAFKA_SASL_USER"),
		SASLPass:        os.Getenv("SENTINEL_KAFKA_SASL_PASS"),
		DialTimeout:     10 * time.Second,
		ReadTimeout:     10 * time.Second,
		WriteTimeout:    10 * time.Second,
		MaxMessageBytes: 1 << 20, // 1 MiB
	}
	return cfg
}

// ─── KafkaFabric ─────────────────────────────────────────────────────────────

// KafkaFabric implements Fabric backed by a real Kafka/Redpanda cluster.
type KafkaFabric struct {
	cfg     KafkaConfig
	dialer  *kafka.Dialer
	mu      sync.Mutex
	writers map[Topic]*kafka.Writer
}

// NewKafkaFabric creates a KafkaFabric. Call EnsureTopics before producing.
func NewKafkaFabric(cfg KafkaConfig) (*KafkaFabric, error) {
	if len(cfg.Brokers) == 0 {
		return nil, errors.New("kafka: no brokers configured")
	}

	dialer := &kafka.Dialer{
		Timeout:   cfg.DialTimeout,
		DualStack: true,
	}

	if cfg.TLS {
		dialer.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	}

	if cfg.SASLUser != "" && cfg.SASLPass != "" {
		mechanism, err := scram.Mechanism(scram.SHA256, cfg.SASLUser, cfg.SASLPass)
		if err != nil {
			return nil, fmt.Errorf("kafka sasl: %w", err)
		}
		dialer.SASLMechanism = mechanism
	}

	return &KafkaFabric{
		cfg:     cfg,
		dialer:  dialer,
		writers: make(map[Topic]*kafka.Writer),
	}, nil
}

// EnsureTopics creates each canonical SENTINEL topic if it does not already
// exist. Safe to call multiple times — existing topics are ignored.
func (f *KafkaFabric) EnsureTopics(ctx context.Context, partitions, replication int) error {
	if replication < 1 {
		replication = 1
	}
	conn, err := f.dialer.DialContext(ctx, "tcp", f.cfg.Brokers[0])
	if err != nil {
		return fmt.Errorf("kafka: dial for topic creation: %w", err)
	}
	defer conn.Close()

	// kafka-go requires a controller connection for CreateTopics.
	ctrl, err := conn.Controller()
	if err != nil {
		return fmt.Errorf("kafka: lookup controller: %w", err)
	}
	ctrlConn, err := f.dialer.DialContext(ctx, "tcp",
		fmt.Sprintf("%s:%d", ctrl.Host, ctrl.Port))
	if err != nil {
		return fmt.Errorf("kafka: dial controller: %w", err)
	}
	defer ctrlConn.Close()

	specs := make([]kafka.TopicConfig, 0, len(AllTopics()))
	for _, t := range AllTopics() {
		specs = append(specs, kafka.TopicConfig{
			Topic:             string(t),
			NumPartitions:     partitions,
			ReplicationFactor: replication,
		})
	}
	if err := ctrlConn.CreateTopics(specs...); err != nil {
		// Redpanda / Kafka return TOPIC_ALREADY_EXISTS as an error code;
		// that is not fatal — swallow it silently.
		if !strings.Contains(err.Error(), "Already") &&
			!strings.Contains(err.Error(), "exists") &&
			!strings.Contains(err.Error(), "TOPIC_ALREADY_EXISTS") {
			return fmt.Errorf("kafka create topics: %w", err)
		}
	}
	return nil
}

// Health performs a metadata ping to the first broker.
func (f *KafkaFabric) Health() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := f.dialer.DialContext(ctx, "tcp", f.cfg.Brokers[0])
	if err != nil {
		return fmt.Errorf("kafka health: %w", err)
	}
	conn.Close()
	return nil
}

// Producer returns a KafkaProducer that writes to the first broker.
func (f *KafkaFabric) Producer() Producer {
	return &kafkaProducer{fabric: f}
}

// Consumer returns a KafkaConsumer. Call Subscribe before Read.
func (f *KafkaFabric) Consumer() Consumer {
	return &kafkaConsumer{fabric: f}
}

// writer returns (creating if needed) a *kafka.Writer for the given topic.
func (f *KafkaFabric) writer(topic Topic) *kafka.Writer {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, ok := f.writers[topic]
	if !ok {
		w = &kafka.Writer{
			Addr:                   kafka.TCP(f.cfg.Brokers...),
			Topic:                  string(topic),
			Balancer:               &kafka.LeastBytes{},
			WriteTimeout:           f.cfg.WriteTimeout,
			RequiredAcks:           kafka.RequireOne,
			MaxAttempts:            3,
			AllowAutoTopicCreation: false,
		}
		if f.cfg.TLS {
			w.Transport = &kafka.Transport{
				TLS:    &tls.Config{MinVersion: tls.VersionTLS13},
				SASL:   f.dialer.SASLMechanism,
				DialTimeout: f.cfg.DialTimeout,
			}
		}
		f.writers[topic] = w
	}
	return w
}

// Close shuts down all open writers.
func (f *KafkaFabric) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var lastErr error
	for _, w := range f.writers {
		if err := w.Close(); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

// ─── kafkaProducer ────────────────────────────────────────────────────────────

type kafkaProducer struct {
	fabric *KafkaFabric
}

func (p *kafkaProducer) Close() error { return nil }

func (p *kafkaProducer) Produce(ctx context.Context, topic Topic, key string, value []byte, headers map[string]string) error {
	w := p.fabric.writer(topic)

	kmsg := kafka.Message{
		Key:   []byte(key),
		Value: append([]byte(nil), value...),
	}
	for k, v := range headers {
		kmsg.Headers = append(kmsg.Headers, kafka.Header{Key: k, Value: []byte(v)})
	}
	return w.WriteMessages(ctx, kmsg)
}

// ─── kafkaConsumer ────────────────────────────────────────────────────────────

type kafkaConsumer struct {
	fabric *KafkaFabric
	reader *kafka.Reader
	mu     sync.Mutex
}

func (c *kafkaConsumer) Subscribe(topic Topic, group string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reader != nil {
		_ = c.reader.Close()
	}
	cfg := kafka.ReaderConfig{
		Brokers:        c.fabric.cfg.Brokers,
		Topic:          string(topic),
		GroupID:        group,
		MinBytes:       1,
		MaxBytes:       c.fabric.cfg.MaxMessageBytes,
		MaxWait:        c.fabric.cfg.ReadTimeout,
		CommitInterval: 0, // manual commit
	}
	if c.fabric.cfg.TLS {
		cfg.Dialer = c.fabric.dialer
	}
	c.reader = kafka.NewReader(cfg)
	return nil
}

func (c *kafkaConsumer) Read(ctx context.Context) (*Message, error) {
	c.mu.Lock()
	r := c.reader
	c.mu.Unlock()
	if r == nil {
		return nil, errors.New("kafka consumer: not subscribed — call Subscribe first")
	}
	km, err := r.FetchMessage(ctx)
	if err != nil {
		return nil, err
	}
	headers := make(map[string]string, len(km.Headers))
	traceID := ""
	for _, h := range km.Headers {
		headers[h.Key] = string(h.Value)
		if h.Key == "trace_id" {
			traceID = string(h.Value)
		}
	}
	return &Message{
		Topic:      Topic(km.Topic),
		Key:        string(km.Key),
		Value:      km.Value,
		Headers:    headers,
		TraceID:    traceID,
		ProducedAt: km.Time,
		Offset:     km.Offset,
		Partition:  int32(km.Partition),
	}, nil
}

func (c *kafkaConsumer) Commit(ctx context.Context, m *Message) error {
	c.mu.Lock()
	r := c.reader
	c.mu.Unlock()
	if r == nil {
		return errors.New("kafka consumer: not subscribed")
	}
	return r.CommitMessages(ctx, kafka.Message{
		Topic:     string(m.Topic),
		Partition: int(m.Partition),
		Offset:    m.Offset,
	})
}

func (c *kafkaConsumer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reader != nil {
		return c.reader.Close()
	}
	return nil
}

// ─── FabricFromEnv ────────────────────────────────────────────────────────────

// FabricFromEnv returns a KafkaFabric when SENTINEL_KAFKA_BROKERS is set,
// otherwise falls back to InMemoryFabric. This lets the same binary run
// in both development (no broker) and production (real broker) modes.
func FabricFromEnv() Fabric {
	brokers := os.Getenv("SENTINEL_KAFKA_BROKERS")
	if brokers == "" {
		return NewInMemory()
	}
	cfg := KafkaConfigFromEnv()
	f, err := NewKafkaFabric(cfg)
	if err != nil {
		// Log and degrade to in-memory — never crash on fabric init.
		return NewInMemory()
	}
	return f
}

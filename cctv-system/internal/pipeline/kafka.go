// Package pipeline — Kafka / Redpanda publisher.
//
// KafkaPublisher wraps a segmentio/kafka-go writer and publishes three classes
// of messages to Redpanda:
//
//	Topic sentinel.frames          — raw Annex-B H.264 frame envelopes (JSON)
//	                                 (disabled by default; opt-in via Config.KafkaFramesEnabled)
//	Topic sentinel.motion_events   — MotionEvent JSON
//	Topic sentinel.ai_detections   — AIResult JSON
//	Topic sentinel.stream_status   — stream connect/disconnect events
//
// Each message uses the camera ID as the Kafka partition key so that all
// events from one camera land on the same partition, preserving order for
// downstream consumers (evidence-ledger, fusion-engine).
package pipeline

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/analytics"
	"github.com/survetic/sentinel/cctv-system/internal/camera"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// KafkaTopic constants — referenced by pipeline.go for metric labels.
const (
	TopicFrames      = "sentinel.frames"
	TopicMotion      = "sentinel.motion_events"
	TopicAIDetection = "sentinel.ai_detections"
	TopicStatus      = "sentinel.stream_status"
)

// KafkaConfig holds publisher settings.
type KafkaConfig struct {
	Brokers      []string
	WriteTimeout time.Duration
	BatchSize    int
	BatchTimeout time.Duration
	// Async controls fire-and-forget writes.  Set to false for at-least-once
	// delivery guarantees (adds latency proportional to RTT to broker).
	Async bool
}

// DefaultKafkaConfig returns a high-throughput default suitable for local
// Redpanda development.
func DefaultKafkaConfig(brokers []string) KafkaConfig {
	return KafkaConfig{
		Brokers:      brokers,
		WriteTimeout: 5 * time.Second,
		BatchSize:    100,
		BatchTimeout: 50 * time.Millisecond,
		Async:        true,
	}
}

// frameEnvelope is the Kafka message payload for a raw H.264 frame.
type frameEnvelope struct {
	SchemaVersion string `json:"schema_version"`
	CameraID      string `json:"camera_id"`
	Seq           uint64 `json:"seq"`
	CapturedAtMs  int64  `json:"captured_at_ms"`
	// PTSNs is the presentation timestamp in nanoseconds, derived from the
	// RTP clock.  Non-zero only when the camera package provides a valid PTS.
	PTSNs      int64  `json:"pts_ns"`
	FrameB64   string `json:"frame_b64"`
	IsKeyframe bool   `json:"is_keyframe"`
	SizeBytes  int    `json:"size_bytes"`
}

type motionEnvelope struct {
	SchemaVersion string  `json:"schema_version"`
	CameraID      string  `json:"camera_id"`
	OccurredAtMs  int64   `json:"occurred_at_ms"`
	Confidence    float64 `json:"confidence"`
	Zone          string  `json:"zone,omitempty"`
	RegionX       int     `json:"region_x"`
	RegionY       int     `json:"region_y"`
	RegionW       int     `json:"region_w"`
	RegionH       int     `json:"region_h"`
}

type aiEnvelope struct {
	SchemaVersion string            `json:"schema_version"`
	CameraID      string            `json:"camera_id"`
	FrameID       uint64            `json:"frame_id"`
	OccurredAtMs  int64             `json:"occurred_at_ms"`
	Detections    []aiDetectionItem `json:"detections"`
}

type aiDetectionItem struct {
	Label      string  `json:"label"`
	Confidence float64 `json:"confidence"`
	BBoxX      int     `json:"bbox_x"`
	BBoxY      int     `json:"bbox_y"`
	BBoxW      int     `json:"bbox_w"`
	BBoxH      int     `json:"bbox_h"`
}

// KafkaPublisher publishes pipeline events to Redpanda.
type KafkaPublisher struct {
	cfg     KafkaConfig
	log     *zap.Logger
	metrics *utils.Metrics

	wFrames *kafka.Writer
	wMotion *kafka.Writer
	wAI     *kafka.Writer
	wStatus *kafka.Writer
}

// NewKafkaPublisher creates a KafkaPublisher and initialises the topic writers.
func NewKafkaPublisher(cfg KafkaConfig, metrics *utils.Metrics) *KafkaPublisher {
	mk := func(topic string) *kafka.Writer {
		return &kafka.Writer{
			Addr:         kafka.TCP(cfg.Brokers...),
			Topic:        topic,
			Balancer:     &kafka.Hash{},
			WriteTimeout: cfg.WriteTimeout,
			BatchSize:    cfg.BatchSize,
			BatchTimeout: cfg.BatchTimeout,
			Async:        cfg.Async,
			Compression:  kafka.Snappy,
			RequiredAcks: kafka.RequireOne,
		}
	}
	return &KafkaPublisher{
		cfg:     cfg,
		log:     utils.Named("pipeline.kafka"),
		metrics: metrics,
		wFrames: mk(TopicFrames),
		wMotion: mk(TopicMotion),
		wAI:     mk(TopicAIDetection),
		wStatus: mk(TopicStatus),
	}
}

// Close flushes and closes all Kafka writers.  Returns the last non-nil error.
func (k *KafkaPublisher) Close() error {
	var lastErr error
	for _, w := range []*kafka.Writer{k.wFrames, k.wMotion, k.wAI, k.wStatus} {
		if err := w.Close(); err != nil {
			lastErr = err
			k.log.Warn("kafka writer close error", zap.String("topic", w.Topic), zap.Error(err))
		}
	}
	return lastErr
}

// PublishFrame publishes a raw H.264 frame envelope to the frames topic.
// pts is the presentation timestamp from the RTP clock; it is forwarded as-is
// into the PTSNs field so downstream consumers can synchronise streams.
func (k *KafkaPublisher) PublishFrame(
	ctx      context.Context,
	cameraID string,
	seq      uint64,
	annexB   []byte,
	pts      time.Duration,
	ts       time.Time,
) error {
	env := frameEnvelope{
		SchemaVersion: "1.0",
		CameraID:      cameraID,
		Seq:           seq,
		CapturedAtMs:  ts.UnixMilli(),
		PTSNs:         pts.Nanoseconds(), // Fix: was always zero in previous version
		FrameB64:      base64.StdEncoding.EncodeToString(annexB),
		IsKeyframe:    camera.IsKeyFrame(annexB), // Fix: use camera package, no duplication
		SizeBytes:     len(annexB),
	}
	return k.publish(ctx, k.wFrames, cameraID, env)
}

// PublishMotionEvent publishes a MotionEvent to the motion topic.
func (k *KafkaPublisher) PublishMotionEvent(ctx context.Context, evt *analytics.MotionEvent) error {
	if evt == nil {
		return nil
	}
	env := motionEnvelope{
		SchemaVersion: "1.0",
		CameraID:      evt.CameraID,
		OccurredAtMs:  evt.OccurredAt.UnixMilli(),
		Confidence:    evt.Confidence,
		Zone:          evt.Zone,
		RegionX:       evt.Region.X,
		RegionY:       evt.Region.Y,
		RegionW:       evt.Region.W,
		RegionH:       evt.Region.H,
	}
	return k.publish(ctx, k.wMotion, evt.CameraID, env)
}

// PublishAIResult publishes an AIResult to the AI detections topic.
func (k *KafkaPublisher) PublishAIResult(ctx context.Context, result *analytics.AIResult) error {
	if result == nil {
		return nil
	}
	items := make([]aiDetectionItem, len(result.Detections))
	for i, d := range result.Detections {
		items[i] = aiDetectionItem{
			Label:      d.Label,
			Confidence: d.Confidence,
			BBoxX:      d.BBox.X,
			BBoxY:      d.BBox.Y,
			BBoxW:      d.BBox.W,
			BBoxH:      d.BBox.H,
		}
	}
	env := aiEnvelope{
		SchemaVersion: "1.0",
		CameraID:      result.CameraID,
		FrameID:       result.FrameID,
		OccurredAtMs:  result.OccurredAt.UnixMilli(),
		Detections:    items,
	}
	return k.publish(ctx, k.wAI, result.CameraID, env)
}

// PublishStreamStatus publishes a stream status change to the status topic.
func (k *KafkaPublisher) PublishStreamStatus(ctx context.Context, cameraID, status, lastError string) error {
	env := map[string]any{
		"schema_version": "1.0",
		"camera_id":      cameraID,
		"status":         status,
		"last_error":     lastError,
		"reported_at_ms": time.Now().UnixMilli(),
	}
	return k.publish(ctx, k.wStatus, cameraID, env)
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// publish marshals payload to JSON and writes it to the given writer using
// cameraID as the partition key.  On error it increments the Kafka error
// metric and returns the error to the caller for further handling.
func (k *KafkaPublisher) publish(ctx context.Context, w *kafka.Writer, cameraID string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("kafka: marshal: %w", err)
	}
	msg := kafka.Message{
		Key:   []byte(cameraID),
		Value: b,
		Time:  time.Now(),
	}
	if err := w.WriteMessages(ctx, msg); err != nil {
		// Increment error counter so every publish failure is visible in Prometheus.
		k.metrics.KafkaPublishErrors.WithLabelValues(cameraID, w.Topic).Inc()
		k.log.Debug("kafka write error",
			zap.String("topic", w.Topic),
			zap.String("camera_id", cameraID),
			zap.Error(err),
		)
		return fmt.Errorf("kafka: write to %s: %w", w.Topic, err)
	}
	return nil
}

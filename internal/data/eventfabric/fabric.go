package eventfabric

import (
	"context"
	"errors"
	"sync"
	"time"

	ev "github.com/survetic/sentinel/pkg/evidence"
	"github.com/survetic/sentinel/pkg/trace"
)

type Topic string

const (
	TopicDetections        Topic = "sentinel.detections.v1"
	TopicTracks          Topic = "sentinel.tracks.v1"
	TopicEvidenceLedger  Topic = "sentinel.evidence.v1"
	TopicDeviceStatus      Topic = "sentinel.device.status.v1"
	TopicAlerts           Topic = "sentinel.alerts.v1"
	TopicFleetCommands    Topic = "sentinel.fleet.commands.v1"
	TopicSynthetic        Topic = "sentinel.synthetic.v1"
)

type Message struct {
	Topic       Topic
	Key         string
	Value       []byte
	Headers     map[string]string
	TraceID     string
	ProducedAt  time.Time
	Offset      int64
	Partition   int32
}

type Producer interface {
	Produce(ctx context.Context, topic Topic, key string, value []byte, headers map[string]string) error
	Close() error
}

type Consumer interface {
	Subscribe(topic Topic, group string) error
	Read(ctx context.Context) (*Message, error)
	Commit(ctx context.Context, m *Message) error
	Close() error
}

type Fabric interface {
	Producer() Producer
	Consumer() Consumer
	Health() error
}

type InMemoryFabric struct {
	mu        sync.RWMutex
	topics    map[Topic][]*Message
	consumers map[string]map[Topic]int64
	notify    map[Topic]chan struct{}
}

func NewInMemory() *InMemoryFabric {
	return &InMemoryFabric{
		topics:    make(map[Topic][]*Message),
		consumers: make(map[string]map[Topic]int64),
		notify:    make(map[Topic]chan struct{}),
	}
}

func (f *InMemoryFabric) getNotifyChan(t Topic) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, ok := f.notify[t]
	if !ok {
		ch = make(chan struct{}, 100)
		f.notify[t] = ch
	}
	return ch
}

func (f *InMemoryFabric) Health() error { return nil }

func (f *InMemoryFabric) Producer() Producer { return &memProducer{f: f} }
func (f *InMemoryFabric) Consumer() Consumer { return &memConsumer{f: f, group: "default"} }

type memProducer struct{ f *InMemoryFabric }

func (p *memProducer) Close() error { return nil }

func (p *memProducer) Produce(ctx context.Context, topic Topic, key string, value []byte, headers map[string]string) error {
	p.f.mu.Lock()
	tid := trace.FromContext(ctx)
	_ = ev.Detection{}
	m := &Message{
		Topic:      topic,
		Key:        key,
		Value:      append([]byte(nil), value...),
		Headers:    headers,
		TraceID:    tid,
		ProducedAt: time.Now().UTC(),
		Offset:     int64(len(p.f.topics[topic])),
	}
	p.f.topics[topic] = append(p.f.topics[topic], m)
	p.f.mu.Unlock()

	ch := p.f.getNotifyChan(topic)
	select {
	case ch <- struct{}{}:
	default:
	}
	return nil
}

type memConsumer struct {
	f     *InMemoryFabric
	group string
	topic Topic
}

func (c *memConsumer) Subscribe(topic Topic, group string) error {
	c.topic = topic
	c.group = group
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if _, ok := c.f.consumers[group]; !ok {
		c.f.consumers[group] = make(map[Topic]int64)
	}
	return nil
}

func (c *memConsumer) Read(ctx context.Context) (*Message, error) {
	ch := c.f.getNotifyChan(c.topic)
	timeout := 5 * time.Second
	if d, ok := ctx.Deadline(); ok {
		timeout = time.Until(d)
		if timeout <= 0 {
			return nil, ctx.Err()
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		c.f.mu.RLock()
		offset := c.f.consumers[c.group][c.topic]
		msgs := c.f.topics[c.topic]
		c.f.mu.RUnlock()

		if int(offset) < len(msgs) {
			return msgs[offset], nil
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, errors.New("timeout")
		case <-ch:
		}
	}
}

func (c *memConsumer) Commit(ctx context.Context, m *Message) error {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if _, ok := c.f.consumers[c.group]; !ok {
		c.f.consumers[c.group] = make(map[Topic]int64)
	}
	if m.Offset+1 > c.f.consumers[c.group][c.topic] {
		c.f.consumers[c.group][c.topic] = m.Offset + 1
	}
	return nil
}

func (c *memConsumer) Close() error { return nil }

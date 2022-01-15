package eventfabric_test

import (
	"context"
	"testing"
	"time"

	"github.com/survetic/sentinel/internal/data/eventfabric"
)

func TestEventFabric_ProduceAndRead(t *testing.T) {
	fab := eventfabric.NewInMemory()
	prod := fab.Producer()
	cons := fab.Consumer()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := cons.Subscribe(eventfabric.TopicDetections, "test-group")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}

	err = prod.Produce(ctx, eventfabric.TopicDetections, "key-1", []byte("msg-value-1"), nil)
	if err != nil {
		t.Fatalf("produce failed: %v", err)
	}

	msg, err := cons.Read(ctx)
	if err != nil {
		t.Fatalf("consumer read failed: %v", err)
	}

	if string(msg.Value) != "msg-value-1" {
		t.Errorf("expected msg value 'msg-value-1', got '%s'", string(msg.Value))
	}

	_ = cons.Commit(ctx, msg)
}

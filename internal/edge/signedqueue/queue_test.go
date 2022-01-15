package signedqueue_test

import (
	"context"
	"testing"
	"time"

	"github.com/survetic/sentinel/internal/edge/signedqueue"
	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/evidence"
)

func TestQueue_EnqueueAndFlushPriority(t *testing.T) {
	q := signedqueue.New("dev-01", 1024*1024, 1*time.Hour)
	ctx := context.Background()

	env1 := &evidence.Envelope{
		Sequence:   1,
		EvidenceID: "ev-1",
		Payload:    []byte("bulk data"),
		Provenance: api.Provenance{Grade: api.ProvenanceGradeP4, Synthetic: true},
	}
	env2 := &evidence.Envelope{
		Sequence:   2,
		EvidenceID: "ev-2",
		Payload:    []byte("critical alert"),
		Provenance: api.Provenance{Grade: api.ProvenanceGradeP0},
	}

	p1, err := q.Enqueue(ctx, env1)
	if err != nil {
		t.Fatalf("enqueue env1 failed: %v", err)
	}
	if p1 != signedqueue.PriorityBulk {
		t.Errorf("expected PriorityBulk for synthetic data, got %v", p1)
	}

	p2, err := q.Enqueue(ctx, env2)
	if err != nil {
		t.Fatalf("enqueue env2 failed: %v", err)
	}
	if p2 != signedqueue.PriorityCritical {
		t.Errorf("expected PriorityCritical for P0 grade, got %v", p2)
	}

	if q.Depth() != 2 {
		t.Fatalf("expected queue depth 2, got %d", q.Depth())
	}

	res := q.Flush(ctx, signedqueue.FlushPolicy{
		Mode:            signedqueue.FlushModePriorityFirst,
		MaxBatchEntries: 1,
	})

	if len(res.Entries) != 1 {
		t.Fatalf("expected 1 entry in partial flush, got %d", len(res.Entries))
	}
	if res.Entries[0].Envelope.Sequence != 2 {
		t.Errorf("expected highest priority sequence 2 flushed first, got %d", res.Entries[0].Envelope.Sequence)
	}

	if q.Depth() != 1 {
		t.Fatalf("expected 1 entry remaining in queue, got %d", q.Depth())
	}

	res2 := q.Flush(ctx, signedqueue.FlushPolicy{
		Mode:            signedqueue.FlushModePriorityFirst,
		MaxBatchEntries: 10,
	})
	if len(res2.Entries) != 1 || res2.Entries[0].Envelope.Sequence != 1 {
		t.Errorf("expected remaining bulk entry seq 1 in second flush")
	}
}

func TestQueue_ChronologicalFlushNoPriorityCorruption(t *testing.T) {
	q := signedqueue.New("dev-02", 1024*1024, 1*time.Hour)
	ctx := context.Background()

	env1 := &evidence.Envelope{
		Sequence:   10,
		EvidenceID: "ev-10",
		Payload:    []byte("older low priority"),
		Provenance: api.Provenance{Grade: api.ProvenanceGradeP3},
	}
	env2 := &evidence.Envelope{
		Sequence:   11,
		EvidenceID: "ev-11",
		Payload:    []byte("newer high priority"),
		Provenance: api.Provenance{Grade: api.ProvenanceGradeP0},
	}

	_, _ = q.Enqueue(ctx, env1)
	time.Sleep(10 * time.Millisecond)
	_, _ = q.Enqueue(ctx, env2)

	res := q.Flush(ctx, signedqueue.FlushPolicy{
		Mode:            signedqueue.FlushModeChronological,
		MaxBatchEntries: 1,
	})

	if len(res.Entries) != 1 || res.Entries[0].Envelope.Sequence != 10 {
		t.Fatalf("expected chronological flush to return older sequence 10 first")
	}

	res2 := q.Flush(ctx, signedqueue.FlushPolicy{
		Mode:            signedqueue.FlushModePriorityFirst,
		MaxBatchEntries: 10,
	})
	if len(res2.Entries) != 1 || res2.Entries[0].Envelope.Sequence != 11 {
		t.Fatalf("expected remaining item sequence 11 to retain its original priority")
	}
}

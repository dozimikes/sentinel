package ledger_test

import (
	"context"
	"sync"
	"testing"

	"github.com/survetic/sentinel/internal/data/ledger"
	"github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

func TestTrillian_QueueLeafAndInclusionProof(t *testing.T) {
	tri := ledger.NewMemoryTrillian()
	ctx := context.Background()

	env := &ev.Envelope{
		Sequence:   1,
		EvidenceID: "ev-proof-1",
		Payload:    []byte("ledger payload data"),
		PayloadHash: api.HashRef{
			Algorithm: "sha256",
			Digest:    []byte("0123456789abcdef0123456789abcdef"),
		},
	}

	idx, err := tri.QueueLeaf(ctx, "dev-led-01", env)
	if err != nil {
		t.Fatalf("QueueLeaf failed: %v", err)
	}

	proof, err := tri.Sequenced(ctx, idx)
	if err != nil {
		t.Fatalf("Sequenced failed: %v", err)
	}

	if proof.LeafIndex != idx {
		t.Errorf("expected leaf index %d in proof, got %d", idx, proof.LeafIndex)
	}

	treeSize, rootHash, err := tri.LatestSTH(ctx, "SENTINEL-EVIDENCE")
	if err != nil || treeSize != 1 || len(rootHash) == 0 {
		t.Fatalf("LatestSTH invalid: size=%d rootLen=%d err=%v", treeSize, len(rootHash), err)
	}
}

func TestTrillian_ConcurrentSequencedNoRace(t *testing.T) {
	tri := ledger.NewMemoryTrillian()
	ctx := context.Background()

	for i := 0; i < 10; i++ {
		_, _ = tri.QueueLeaf(ctx, "dev-led-01", &ev.Envelope{
			Sequence:   uint64(i + 1),
			EvidenceID: "ev-test",
			Payload:    []byte("concurrent leaf data"),
		})
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		leafIdx := uint64(i)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = tri.Sequenced(ctx, leafIdx)
		}()
		go func() {
			defer wg.Done()
			_, _, _ = tri.LatestSTH(ctx, "SENTINEL")
		}()
	}
	wg.Wait()
}

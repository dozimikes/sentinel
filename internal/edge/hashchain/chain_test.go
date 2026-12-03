package hashchain_test

import (
	"context"
	"testing"
	"time"

	"github.com/survetic/sentinel/internal/edge/hashchain"
	"github.com/survetic/sentinel/internal/trust/crypto"
	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/evidence"
)

func TestHashChain_AppendAndVerify(t *testing.T) {
	prov, err := crypto.NewClassicalProvider(crypto.SuiteClassicalEd25519)
	if err != nil {
		t.Fatalf("crypto provider init failed: %v", err)
	}

	chain := hashchain.New("dev-node-01", prov)
	ctx := context.Background()

	pData := api.Provenance{
		Grade:      api.ProvenanceGradeP1,
		SensorID:   "s-1",
		DeviceID:   "dev-node-01",
		CapturedAt: time.Now().UTC(),
	}

	env1, err := chain.Append(ctx, "telemetry", []byte("sample-data-1"), pData)
	if err != nil {
		t.Fatalf("chain append 1 failed: %v", err)
	}

	if env1.Sequence != 1 {
		t.Errorf("expected sequence 1, got %d", env1.Sequence)
	}

	ok, err := chain.VerifyLink(chain.LastHash(), env1)
	if !ok || err != nil {
		t.Fatalf("verify link env1 failed: ok=%v err=%v", ok, err)
	}

	badEnv := &evidence.Envelope{
		Sequence:   2,
		PrevHash:   []byte("wrong-hash"),
		CapturedAt: time.Now().UTC(),
		Payload:    []byte("tampered"),
	}

	ok, err = chain.VerifyLink(chain.LastHash(), badEnv)
	if ok || err == nil {
		t.Errorf("expected verify link to fail for tampered envelope")
	}
}

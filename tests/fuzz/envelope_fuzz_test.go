// Package fuzz contains fuzz tests for SENTINEL's evidence envelope parsing
// and cryptographic verification routines.
//
// Run with:
//
//	go test -race -fuzz=FuzzEnvelopeJSON  -fuzztime=60s ./tests/fuzz/...
//	go test -race -fuzz=FuzzVerifyLink    -fuzztime=60s ./tests/fuzz/...
//	go test -race -fuzz=FuzzBboxToGeoJSON -fuzztime=60s ./tests/fuzz/...
package fuzz

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"testing"
	"time"

	"github.com/survetic/sentinel/internal/edge/hashchain"
	"github.com/survetic/sentinel/internal/trust/crypto"
	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/evidence"
)

// ── FuzzEnvelopeJSON ─────────────────────────────────────────────────────────

// FuzzEnvelopeJSON verifies that evidence.Envelope JSON unmarshaling never
// panics and that ComputeContentID never panics on arbitrary parsed envelopes.
func FuzzEnvelopeJSON(f *testing.F) {
	// Seed corpus: a minimal valid envelope.
	seed := evidence.Envelope{
		EvidenceID:  "test-1",
		DeviceID:    "dev-fuzz",
		Sequence:    1,
		PayloadType: "test.event",
		Payload:     []byte("hello fuzz"),
		CapturedAt:  time.Unix(1700000000, 0).UTC(),
		PayloadHash: api.HashRef{
			Algorithm: "sha256",
			Digest:    func() []byte { h := sha256.Sum256([]byte("hello fuzz")); return h[:] }(),
		},
		Provenance: api.Provenance{
			Grade:    api.ProvenanceGradeP1,
			SensorID: "sensor-fuzz",
			DeviceID: "dev-fuzz",
		},
		Lineage: evidence.LineageRecord{
			Class:             evidence.LineageOriginal,
			ProcessorIdentity: "fuzz-test",
		},
	}
	seedBytes, _ := json.Marshal(seed)
	f.Add(seedBytes)

	// Additional seeds with edge-case fields.
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"evidence_id":"","sequence":0,"payload":null}`))
	f.Add([]byte(`{"sequence":18446744073709551615,"payload":"aGVsbG8="}`)) // max uint64
	f.Add([]byte(`{"signatures":[{"algorithm_suite":"hybrid/archival-ed25519-mldsa87","signature":"AAAA"}]}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		// Must not panic.
		var env evidence.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			// Invalid JSON is expected and fine.
			return
		}

		// ComputeContentID must not panic on any parsed envelope.
		_ = evidence.ComputeContentID(&env)

		// DataTier.Evictable() and String() must not panic.
		_ = env.Tier.Evictable()
		_ = env.Tier.String()

		// Lineage class field access must not panic.
		_ = string(env.Lineage.Class)
	})
}

// ── FuzzVerifyLink ───────────────────────────────────────────────────────────

// FuzzVerifyLink verifies that chain.VerifyLink never panics regardless of
// what envelope bytes are provided as input.
func FuzzVerifyLink(f *testing.F) {
	provider, err := crypto.NewClassicalProvider(crypto.SuiteClassicalEd25519)
	if err != nil {
		f.Fatalf("crypto provider: %v", err)
	}
	chain := hashchain.New("dev-fuzz-verify", provider)
	ctx := context.Background()

	// Seed the chain with one real entry so LastHash() is non-genesis.
	prov := api.Provenance{
		Grade:      api.ProvenanceGradeP1,
		SensorID:   "sensor-fuzz",
		DeviceID:   "dev-fuzz-verify",
		CapturedAt: time.Unix(1700000000, 0).UTC(),
	}
	realEnv, err := chain.Append(ctx, "seed.event", []byte("seed payload"), prov)
	if err != nil {
		f.Fatalf("seed append: %v", err)
	}

	// Corpus: the real envelope JSON and variations.
	realJSON, _ := json.Marshal(realEnv)
	f.Add(realJSON)
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"sequence":1,"prev_hash":"AAEC","payload":"aGVsbG8="}`))
	f.Add([]byte(`{"sequence":999,"prev_hash":null,"payload":null,"signatures":[]}`))

	genesis := sha256.Sum256([]byte("SENTINEL-GENESIS:dev-fuzz-verify"))
	prevHashSeed := genesis[:]

	f.Fuzz(func(t *testing.T, data []byte) {
		var env evidence.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			return
		}

		// Must not panic regardless of content.
		_, _ = chain.VerifyLink(prevHashSeed, &env)

		// Also exercise with a nil envelope — must return an error, not panic.
		ok, err2 := chain.VerifyLink(prevHashSeed, nil)
		if ok || err2 == nil {
			t.Error("VerifyLink(nil) should return false and a non-nil error")
		}
	})
}

// ── FuzzHashRef ──────────────────────────────────────────────────────────────

// FuzzHashRef verifies that constructing and inspecting api.HashRef values
// never panics.
func FuzzHashRef(f *testing.F) {
	f.Add([]byte("sha256"), []byte("aabbccddeeff"))
	f.Add([]byte(""), []byte(""))
	f.Add([]byte("sha512"), make([]byte, 64))
	f.Add([]byte("ml-dsa-87"), make([]byte, 128))

	f.Fuzz(func(t *testing.T, algorithm []byte, digest []byte) {
		hr := api.HashRef{
			Algorithm: string(algorithm),
			Digest:    digest,
		}
		// Marshal/unmarshal roundtrip must not panic.
		data, err := json.Marshal(hr)
		if err != nil {
			return
		}
		var hr2 api.HashRef
		if err := json.Unmarshal(data, &hr2); err != nil {
			return
		}
		// Digest bytes must survive the roundtrip unchanged.
		if !bytes.Equal(hr.Digest, hr2.Digest) {
			t.Errorf("HashRef digest changed after JSON roundtrip")
		}
	})
}

// ── FuzzProvenance ───────────────────────────────────────────────────────────

// FuzzProvenance verifies that api.Provenance serialization never panics and
// ProvenanceGrade.NumericWeight() always returns a value in [0,1].
func FuzzProvenance(f *testing.F) {
	f.Add(int32(0), "sensor-1", "device-1", int64(1700000000))
	f.Add(int32(5), "", "", int64(0))
	f.Add(int32(-1), "x", "y", int64(-1))
	f.Add(int32(999), "s", "d", int64(9999999999))

	f.Fuzz(func(t *testing.T, gradeRaw int32, sensorID, deviceID string, capturedAtUnix int64) {
		grade := api.ProvenanceGrade(gradeRaw)

		// NumericWeight must always be in [0, 1] — no panics.
		w := grade.NumericWeight()
		if w < 0 || w > 1 {
			t.Errorf("NumericWeight out of range [0,1]: got %f for grade %d", w, gradeRaw)
		}

		// String() must not panic.
		_ = grade.String()

		prov := api.Provenance{
			Grade:      grade,
			SensorID:   sensorID,
			DeviceID:   deviceID,
			CapturedAt: time.Unix(capturedAtUnix, 0).UTC(),
		}
		data, err := json.Marshal(prov)
		if err != nil {
			return
		}
		var prov2 api.Provenance
		_ = json.Unmarshal(data, &prov2)
	})
}

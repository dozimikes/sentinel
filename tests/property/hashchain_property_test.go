// Package property contains property-based tests for SENTINEL's cryptographic
// evidence chain. These tests verify invariants that must hold for any
// arbitrary sequence of operations, not just the specific cases covered by
// unit tests.
//
// Run with:
//
//	go test -race -tags=property -count=5 -timeout=600s ./tests/property/...
package property

import (
	"bytes"
	"context"
	"crypto/sha256"
	"math/rand"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	edgefsm "github.com/survetic/sentinel/internal/edge"
	"github.com/survetic/sentinel/internal/edge/hashchain"
	"github.com/survetic/sentinel/internal/trust/crypto"
	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/evidence"
)

// ── helpers ──────────────────────────────────────────────────────────────────

func newClassicalProvider(t *testing.T) crypto.Provider {
	t.Helper()
	p, err := crypto.NewClassicalProvider(crypto.SuiteClassicalEd25519)
	require.NoError(t, err)
	return p
}

func newChain(t *testing.T, deviceID string) *hashchain.Chain {
	t.Helper()
	return hashchain.New(deviceID, newClassicalProvider(t))
}

func provAt(ts time.Time) api.Provenance {
	return api.Provenance{
		Grade:      api.ProvenanceGradeP1,
		SensorID:   "sensor-test",
		DeviceID:   "dev-test",
		CapturedAt: ts,
		TraceID:    "test-trace",
	}
}

// randomPayload generates a pseudorandom payload of n bytes.
func randomPayload(rng *rand.Rand, n int) []byte {
	if n < 1 {
		n = 1
	}
	b := make([]byte, n)
	rng.Read(b)
	return b
}

// ── Property 1: Monotonic sequence ───────────────────────────────────────────

// Property: sequence numbers are strictly monotonically increasing, starting
// at 1 for the first entry.
func TestProperty_SequenceMonotonicallyIncreasing(t *testing.T) {
	const iterations = 20
	rng := rand.New(rand.NewSource(42))
	chain := newChain(t, "dev-seq-monotonic")
	ctx := context.Background()
	prev := uint64(0)

	for i := 0; i < iterations; i++ {
		payload := randomPayload(rng, rng.Intn(512)+1)
		env, err := chain.Append(ctx, "test.event", payload, provAt(time.Now()))
		require.NoError(t, err)

		assert.Greater(t, env.Sequence, prev,
			"sequence must be strictly increasing: prev=%d got=%d", prev, env.Sequence)
		prev = env.Sequence
	}

	assert.Equal(t, uint64(iterations), chain.EntryCount(),
		"entry count must equal number of Append calls")
}

// ── Property 2: PrevHash linkage ─────────────────────────────────────────────

// Property: each envelope's PrevHash equals the hash computed from the
// previous envelope's chain link, and chain.LastHash() always equals the
// hash that will become the next entry's PrevHash.
func TestProperty_HashChainLinkage(t *testing.T) {
	const n = 30
	rng := rand.New(rand.NewSource(99))
	chain := newChain(t, "dev-linkage")
	ctx := context.Background()

	genesis := sha256.Sum256([]byte("SENTINEL-GENESIS:dev-linkage"))
	prevHash := genesis[:]

	for i := 0; i < n; i++ {
		payload := randomPayload(rng, rng.Intn(256)+1)
		env, err := chain.Append(ctx, "sensor.frame", payload, provAt(time.Now()))
		require.NoError(t, err, "Append iteration %d failed", i)

		// PrevHash must equal the hash we computed from the previous iteration.
		assert.True(t, bytes.Equal(prevHash, env.PrevHash),
			"iteration %d: PrevHash mismatch\n  want: %x\n  got:  %x", i, prevHash, env.PrevHash)

		// Advance prevHash: recompute the link (mirrors chain.Append internals).
		payloadHash := sha256.Sum256(payload)
		seqBuf := make([]byte, 8)
		tsBuf := make([]byte, 8)
		for j, b := range uint64ToBytes(env.Sequence) {
			seqBuf[j] = b
		}
		for j, b := range int64ToBytes(env.CapturedAt.UnixNano()) {
			tsBuf[j] = b
		}
		linkInput := append(seqBuf, prevHash...)
		linkInput = append(linkInput, tsBuf...)
		linkInput = append(linkInput, payloadHash[:]...)
		next := sha256.Sum256(linkInput)
		prevHash = next[:]

		// chain.LastHash must equal the hash we just computed.
		assert.True(t, bytes.Equal(prevHash, chain.LastHash()),
			"iteration %d: LastHash mismatch after append", i)
	}
}

// ── Property 3: VerifyLink accepts all legitimately appended entries ──────────

// Property: VerifyLink(prevHash, env) returns true for every entry produced
// by chain.Append, regardless of payload size or content.
func TestProperty_VerifyLinkAcceptsAllLegitimateEntries(t *testing.T) {
	const n = 40
	rng := rand.New(rand.NewSource(7))
	chain := newChain(t, "dev-verify")
	ctx := context.Background()

	genesis := sha256.Sum256([]byte("SENTINEL-GENESIS:dev-verify"))
	prevHash := genesis[:]

	for i := 0; i < n; i++ {
		size := rng.Intn(1024) + 1
		payload := randomPayload(rng, size)
		env, err := chain.Append(ctx, "verify.test", payload, provAt(time.Now()))
		require.NoError(t, err)

		ok, err := chain.VerifyLink(prevHash, env)
		assert.NoError(t, err, "VerifyLink iteration %d returned error", i)
		assert.True(t, ok, "VerifyLink iteration %d returned false", i)

		prevHash = env.PrevHash
		// Advance: the next prevHash is the chain's current LastHash.
		prevHash = chain.LastHash()
	}
}

// ── Property 4: VerifyLink rejects tampered payloads ─────────────────────────

// Property: modifying even a single byte of the payload causes VerifyLink
// to return an error for any valid chain entry.
func TestProperty_VerifyLinkRejectsTamperedPayload(t *testing.T) {
	rng := rand.New(rand.NewSource(13))
	chain := newChain(t, "dev-tamper")
	ctx := context.Background()

	genesis := sha256.Sum256([]byte("SENTINEL-GENESIS:dev-tamper"))
	prevHash := genesis[:]

	// Append one entry to tamper with.
	payload := randomPayload(rng, 64)
	env, err := chain.Append(ctx, "tamper.test", payload, provAt(time.Now()))
	require.NoError(t, err)

	// Flip one bit in the payload copy.
	tampered := make([]byte, len(env.Payload))
	copy(tampered, env.Payload)
	tampered[0] ^= 0xFF
	env.Payload = tampered

	// VerifyLink must detect the mismatch.
	ok, err := chain.VerifyLink(prevHash, env)
	assert.False(t, ok, "VerifyLink should return false for tampered payload")
	assert.Error(t, err, "VerifyLink should return an error for tampered payload")
}

// ── Property 5: Checkpoint covers all appended entries ───────────────────────

// Property: after N appends, the checkpoint's LastSequence equals N and
// EntryCount equals N.
func TestProperty_CheckpointCoversAllEntries(t *testing.T) {
	const n = 25
	rng := rand.New(rand.NewSource(55))
	chain := newChain(t, "dev-checkpoint")
	ctx := context.Background()

	for i := 0; i < n; i++ {
		_, err := chain.Append(ctx, "ckpt.test", randomPayload(rng, 32), provAt(time.Now()))
		require.NoError(t, err)
	}

	ckpt, err := chain.Checkpoint()
	require.NoError(t, err)

	assert.Equal(t, uint64(n), ckpt.LastSequence, "checkpoint LastSequence must equal N")
	assert.Equal(t, uint64(n), ckpt.EntryCount, "checkpoint EntryCount must equal N")
	assert.True(t, bytes.Equal(chain.LastHash(), ckpt.LastHash),
		"checkpoint LastHash must equal chain.LastHash()")
}

// ── Property 6: ContentAddressedID is deterministic ──────────────────────────

// Property: ComputeContentID returns the same value given identical inputs.
// Two envelopes with different payloads must have different ContentAddressedIDs.
func TestProperty_ContentIDDeterministic(t *testing.T) {
	rng := rand.New(rand.NewSource(101))
	ts := time.Unix(1700000000, 0).UTC()
	prov := provAt(ts)

	payload := randomPayload(rng, 64)
	payloadHash := sha256.Sum256(payload)

	env := &evidence.Envelope{
		EvidenceID:  "test-1",
		DeviceID:    "dev-det",
		CapturedAt:  ts,
		PayloadType: "test.event",
		PayloadHash: api.HashRef{Algorithm: "sha256", Digest: payloadHash[:]},
		Provenance:  prov,
		Payload:     payload,
	}

	id1 := evidence.ComputeContentID(env)
	id2 := evidence.ComputeContentID(env)
	assert.Equal(t, id1, id2, "ComputeContentID must be deterministic")

	// Different payload → different ID.
	payload2 := randomPayload(rng, 64)
	payloadHash2 := sha256.Sum256(payload2)
	env2 := *env
	env2.Payload = payload2
	env2.PayloadHash = api.HashRef{Algorithm: "sha256", Digest: payloadHash2[:]}
	id3 := evidence.ComputeContentID(&env2)
	assert.NotEqual(t, id1, id3, "different payloads must produce different ContentAddressedIDs")
}

// ── Property 7: Empty payload rejected ───────────────────────────────────────

// Property: Append rejects empty payloads without panicking.
func TestProperty_EmptyPayloadRejected(t *testing.T) {
	chain := newChain(t, "dev-empty")
	ctx := context.Background()

	_, err := chain.Append(ctx, "empty.test", []byte{}, provAt(time.Now()))
	assert.Error(t, err, "Append with empty payload must return an error")

	assert.Equal(t, uint64(0), chain.LastSequence(),
		"sequence must not advance after rejected append")
}

// ── Property 8: Restore from checkpoint preserves continuity ─────────────────

// Property: a chain restored from a checkpoint can continue appending
// with correct sequence numbers and hash linkage.
func TestProperty_RestoreFromCheckpointPreservesContinuity(t *testing.T) {
	rng := rand.New(rand.NewSource(200))
	provider := newClassicalProvider(t)
	original := hashchain.New("dev-restore", provider)
	ctx := context.Background()

	const preCheckpoint = 10
	for i := 0; i < preCheckpoint; i++ {
		_, err := original.Append(ctx, "pre.event", randomPayload(rng, 32), provAt(time.Now()))
		require.NoError(t, err)
	}

	ckpt, err := original.Checkpoint()
	require.NoError(t, err)

	// Restore a new chain from the checkpoint.
	restored, err := hashchain.Restore("dev-restore", provider, *ckpt)
	require.NoError(t, err)

	// The restored chain must reflect the checkpoint state.
	assert.Equal(t, original.LastSequence(), restored.LastSequence())
	assert.Equal(t, original.EntryCount(), restored.EntryCount())
	assert.True(t, bytes.Equal(original.LastHash(), restored.LastHash()))

	// Appending to the restored chain must continue from seq=11.
	env, err := restored.Append(ctx, "post.event", randomPayload(rng, 32), provAt(time.Now()))
	require.NoError(t, err)
	assert.Equal(t, uint64(preCheckpoint+1), env.Sequence,
		"first append after restore must continue from checkpoint sequence")
}

// ── Property 9: FSM ClassD is always blocked ─────────────────────────────────

// Property: regardless of FSM state or pre-authorized policies,
// AllowEventClass(ClassD) is always false.
func TestProperty_ClassDAlwaysBlocked(t *testing.T) {
	states := []struct {
		name    string
		trigger edgefsm.Trigger
	}{
		{"connected", edgefsm.TriggerHeartbeatOK},
		{"degraded", edgefsm.TriggerHeartbeatLate},
		{"disconnected", edgefsm.TriggerHeartbeatMissed},
	}

	for _, tc := range states {
		t.Run(tc.name, func(t *testing.T) {
			fsm := edgefsm.New(edgefsm.Config{
				InitialState:  edgefsm.StateConnected,
				HeartbeatTol:  time.Second,
				DegradedAfter: 1,
			}, nil, nil)
			ctx := context.Background()
			fsm.Fire(ctx, tc.trigger)
			fsm.PreAuthorizeLocalPolicy("policy-all")

			allowed, reason := fsm.AllowEventClass(api.ClassD, "policy-all")
			assert.False(t, allowed,
				"ClassD must be blocked in state=%s, got reason=%s", tc.name, reason)
		})
	}
}

// ── Property 10: FSM ClassC blocked in non-connected states ──────────────────

// Property: ClassC is only allowed in StateConnected (or when pre-authorized).
// Without pre-authorization, any non-connected state must block ClassC.
func TestProperty_ClassCBlockedWhenDisconnectedWithoutPreAuth(t *testing.T) {
	ctx := context.Background()
	fsm := edgefsm.New(edgefsm.Config{
		InitialState:  edgefsm.StateConnected,
		HeartbeatTol:  time.Second,
		DegradedAfter: 1,
	}, nil, nil)

	// Drive to disconnected.
	fsm.Fire(ctx, edgefsm.TriggerHeartbeatMissed)
	assert.Equal(t, edgefsm.StateDisconnected, fsm.State())

	allowed, _ := fsm.AllowEventClass(api.ClassC, "")
	assert.False(t, allowed, "ClassC must be blocked when disconnected without pre-auth")
}

// ── helpers for byte encoding ─────────────────────────────────────────────────

func uint64ToBytes(v uint64) []byte {
	b := make([]byte, 8)
	b[0] = byte(v >> 56)
	b[1] = byte(v >> 48)
	b[2] = byte(v >> 40)
	b[3] = byte(v >> 32)
	b[4] = byte(v >> 24)
	b[5] = byte(v >> 16)
	b[6] = byte(v >> 8)
	b[7] = byte(v)
	return b
}

func int64ToBytes(v int64) []byte {
	return uint64ToBytes(uint64(v))
}

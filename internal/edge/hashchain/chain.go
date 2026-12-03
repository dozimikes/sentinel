package hashchain

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/survetic/sentinel/internal/trust/crypto"
	"github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/evidence"
	"github.com/survetic/sentinel/pkg/trace"
)

// Chain maintains an append-only hash-chain of evidence envelopes for a single
// edge device.  Every entry cryptographically links to its predecessor via
// SHA-256(sequence || prevHash || capturedAt || payloadHash).
type Chain struct {
	mu         sync.RWMutex
	deviceID   string
	lastSeq    uint64
	lastHash   []byte
	entryCount uint64
	provider   crypto.Provider
	payloads   map[uint64][]byte
}

// New creates a new chain seeded with the genesis hash for deviceID.
func New(deviceID string, provider crypto.Provider) *Chain {
	genesis := sha256.Sum256([]byte("SENTINEL-GENESIS:" + deviceID))
	return &Chain{
		deviceID: deviceID,
		lastSeq:  0,
		lastHash: genesis[:],
		provider: provider,
		payloads: make(map[uint64][]byte),
	}
}

// Restore reconstructs a chain from a persisted checkpoint.
func Restore(deviceID string, provider crypto.Provider, checkpoint evidence.HashChainCheckpoint) (*Chain, error) {
	if checkpoint.DeviceID != deviceID {
		return nil, fmt.Errorf("checkpoint device mismatch: want %s got %s", deviceID, checkpoint.DeviceID)
	}
	return &Chain{
		deviceID:   deviceID,
		lastSeq:    checkpoint.LastSequence,
		lastHash:   append([]byte(nil), checkpoint.LastHash...),
		entryCount: checkpoint.EntryCount,
		provider:   provider,
		payloads:   make(map[uint64][]byte),
	}, nil
}

func (c *Chain) DeviceID() string { return c.deviceID }

func (c *Chain) LastSequence() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSeq
}

func (c *Chain) LastHash() []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]byte(nil), c.lastHash...)
}

func (c *Chain) EntryCount() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.entryCount
}

// Append adds a new signed entry to the chain and returns the completed
// evidence.Envelope.  The envelope's ContentAddressedID is populated using the
// canonical evidence.ComputeContentID function.
func (c *Chain) Append(
	ctx context.Context,
	payloadType string,
	payload []byte,
	prov api.Provenance,
) (*evidence.Envelope, error) {
	if len(payload) == 0 {
		return nil, errors.New("empty payload")
	}
	tid := trace.FromContext(ctx)
	_ = tid

	c.mu.Lock()
	defer c.mu.Unlock()

	nextSeq := c.lastSeq + 1
	payloadHash := sha256.Sum256(payload)

	// Build the link input: seq(8) || prevHash(32) || capturedAt(8) || payloadHash(32)
	seqBuf := make([]byte, 8)
	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(seqBuf, nextSeq)
	binary.BigEndian.PutUint64(tsBuf, uint64(prov.CapturedAt.UnixNano()))

	linkInput := make([]byte, 0, 8+32+8+32)
	linkInput = append(linkInput, seqBuf...)
	linkInput = append(linkInput, c.lastHash...)
	linkInput = append(linkInput, tsBuf...)
	linkInput = append(linkInput, payloadHash[:]...)
	nextHash := sha256.Sum256(linkInput)

	env := &evidence.Envelope{
		EvidenceID:  fmt.Sprintf("%s-%d", c.deviceID, nextSeq),
		Sequence:    nextSeq,
		PrevHash:    append([]byte(nil), c.lastHash...),
		CapturedAt:  prov.CapturedAt,
		DeviceID:    c.deviceID,
		Provenance:  prov,
		PayloadType: payloadType,
		Payload:     payload,
		PayloadHash: api.HashRef{
			Algorithm: "sha256",
			Digest:    append([]byte(nil), payloadHash[:]...),
		},
	}

	// Populate ContentAddressedID using the canonical computation.
	// This must happen after EvidenceID, DeviceID, CapturedAt, PayloadType,
	// PayloadHash, and Provenance are all set.
	env.ContentAddressedID = evidence.ComputeContentID(env)

	// Sign: nextHash || payloadHash — binds both the chain position and content.
	signInput := make([]byte, 0, len(nextHash)+len(payloadHash))
	signInput = append(signInput, nextHash[:]...)
	signInput = append(signInput, payloadHash[:]...)

	sigs, err := c.provider.SignEvidence(ctx, signInput)
	if err != nil {
		return nil, fmt.Errorf("sign evidence: %w", err)
	}
	env.Signatures = sigs
	if len(env.Signatures) > 0 {
		env.SignedAt = env.Signatures[0].SignedAt
	}

	c.lastSeq = nextSeq
	c.lastHash = nextHash[:]
	c.entryCount++
	c.payloads[nextSeq] = append([]byte(nil), payload...)
	return env, nil
}

// VerifyLink verifies that env's hash-chain link is internally consistent and
// that its signature is valid.
func (c *Chain) VerifyLink(prevHash []byte, env *evidence.Envelope) (bool, error) {
	if env == nil {
		return false, errors.New("nil envelope")
	}
	if env.Sequence == 0 {
		return false, errors.New("sequence 0 is genesis")
	}
	if len(env.PrevHash) == 0 {
		return false, errors.New("missing prev_hash")
	}
	if !bytes.Equal(prevHash, env.PrevHash) {
		return false, fmt.Errorf("prev_hash mismatch at seq %d", env.Sequence)
	}

	payloadHash := sha256.Sum256(env.Payload)
	if len(env.PayloadHash.Digest) > 0 && !bytes.Equal(payloadHash[:], env.PayloadHash.Digest) {
		return false, fmt.Errorf("payload hash mismatch at seq %d", env.Sequence)
	}

	seqBuf := make([]byte, 8)
	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(seqBuf, env.Sequence)
	binary.BigEndian.PutUint64(tsBuf, uint64(env.CapturedAt.UnixNano()))

	linkInput := make([]byte, 0, 8+32+8+32)
	linkInput = append(linkInput, seqBuf...)
	linkInput = append(linkInput, env.PrevHash...)
	linkInput = append(linkInput, tsBuf...)
	linkInput = append(linkInput, payloadHash[:]...)
	expected := sha256.Sum256(linkInput)

	if len(env.Signatures) > 0 && c.provider != nil {
		signInput := make([]byte, 0, len(expected)+len(payloadHash))
		signInput = append(signInput, expected[:]...)
		signInput = append(signInput, payloadHash[:]...)
		ok, err := c.provider.VerifyEvidence(context.Background(), signInput, env.Signatures)
		if err != nil || !ok {
			return false, fmt.Errorf("signature verification failed at seq %d: %v", env.Sequence, err)
		}
	}
	return true, nil
}

// Checkpoint produces a signed snapshot of the chain's current head state.
//
// FIX: the previous implementation signed sha256(lastHash || lastHash) —
// both operands were identical, making it a degenerate hash of nothing useful.
// The canonical checkpoint digest now covers:
//
//	"SENTINEL-CHECKPOINT-V1" || deviceID || seq(8BE) || entryCount(8BE) || lastHash(32)
//
// This binds the device identity, sequence number, entry count, and tip hash
// into a single verifiable commitment.
func (c *Chain) Checkpoint() (*evidence.HashChainCheckpoint, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	ckpt := &evidence.HashChainCheckpoint{
		DeviceID:     c.deviceID,
		LastSequence: c.lastSeq,
		LastHash:     append([]byte(nil), c.lastHash...),
		EntryCount:   c.entryCount,
		CheckpointAt: time.Now().UTC(),
	}

	// Build a canonical digest that covers all meaningful checkpoint fields.
	seqBuf := make([]byte, 8)
	cntBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(seqBuf, c.lastSeq)
	binary.BigEndian.PutUint64(cntBuf, c.entryCount)

	sigInput := make([]byte, 0, 23+len(c.deviceID)+8+8+32)
	sigInput = append(sigInput, []byte("SENTINEL-CHECKPOINT-V1")...)
	sigInput = append(sigInput, []byte(c.deviceID)...)
	sigInput = append(sigInput, seqBuf...)
	sigInput = append(sigInput, cntBuf...)
	sigInput = append(sigInput, c.lastHash...)
	digest := sha256.Sum256(sigInput)

	sigs, err := c.provider.SignEvidence(context.Background(), digest[:])
	if err != nil {
		return nil, fmt.Errorf("checkpoint sign: %w", err)
	}
	if len(sigs) > 0 {
		ckpt.Signature = sigs[0]
	}
	return ckpt, nil
}

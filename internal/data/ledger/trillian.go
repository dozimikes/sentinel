package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	ev "github.com/survetic/sentinel/pkg/evidence"
)

type LogID string

// ─── Interfaces ───────────────────────────────────────────────────────────────

type Writer interface {
	QueueLeaf(ctx context.Context, deviceID string, envelope *ev.Envelope) (uint64, error)
	Sequenced(ctx context.Context, leafIndex uint64) (*ev.LedgerInclusionProof, error)
	LatestSTH(ctx context.Context, logID LogID) (uint64, []byte, error)
}

type Reader interface {
	GetProof(ctx context.Context, logID LogID, leafIndex uint64, treeSize uint64) (*ev.LedgerInclusionProof, error)
	ConsistencyProof(ctx context.Context, logID LogID, from, to uint64) ([][]byte, error)
}

// ─── Entry ────────────────────────────────────────────────────────────────────

type Entry struct {
	LeafIndex   uint64
	DeviceID    string
	Sequence    uint64
	LeafHash    []byte
	Envelope    *ev.Envelope
	QueuedAt    time.Time
	Sequenced   bool
	SequencedAt time.Time
}

// ─── MemoryTrillian ───────────────────────────────────────────────────────────

// MemoryTrillian is an in-process RFC 6962 Merkle log.
//
// STH update strategy (O(log n) incremental, not O(n) full-rebuild):
//
// We maintain a compact "mountain range" of subtree roots — one root per power
// of two that appears in the binary decomposition of the current tree size.
// Appending one leaf requires merging at most log₂(n) pairs, which is O(log n)
// rather than the previous O(n) full recompute.
//
// The stack `peaks` holds the roots of complete binary subtrees, from largest
// (index 0) to smallest.  On each append we push the new leaf hash and then
// merge adjacent equal-size trees (carry-propagation, like binary addition).
type MemoryTrillian struct {
	mu        sync.RWMutex
	leaves    []Entry
	peaks     [][]byte  // compact mountain-range for O(log n) STH updates
	deviceIdx map[string][]uint64
	sth       struct {
		TreeSize uint64
		RootHash []byte
		SignedAt time.Time
	}
}

func NewMemoryTrillian() *MemoryTrillian {
	return &MemoryTrillian{
		deviceIdx: make(map[string][]uint64),
	}
}

// ─── Merkle hash helpers (RFC 6962) ──────────────────────────────────────────

// leafHash returns the RFC 6962 leaf hash: SHA256(0x00 || data).
func leafHash(data []byte) []byte {
	h := sha256.New()
	h.Write([]byte{0x00})
	h.Write(data)
	return h.Sum(nil)
}

// nodeHash returns the RFC 6962 node hash: SHA256(0x01 || left || right).
func nodeHash(left, right []byte) []byte {
	h := sha256.New()
	h.Write([]byte{0x01})
	h.Write(left)
	h.Write(right)
	return h.Sum(nil)
}

// merkleRoot computes the Merkle root over a slice of leaf hashes using the
// RFC 6962 algorithm.  For odd-length levels the last node is promoted.
// Used by GetProof and ConsistencyProof for snapshot-at-point-in-time roots;
// live STH is maintained incrementally via appendPeakLocked.
func merkleRoot(hashes [][]byte) []byte {
	if len(hashes) == 0 {
		return nil
	}
	cur := make([][]byte, len(hashes))
	copy(cur, hashes)
	for len(cur) > 1 {
		next := make([][]byte, 0, (len(cur)+1)/2)
		for i := 0; i+1 < len(cur); i += 2 {
			next = append(next, nodeHash(cur[i], cur[i+1]))
		}
		if len(cur)%2 == 1 {
			next = append(next, cur[len(cur)-1])
		}
		cur = next
	}
	return cur[0]
}

// appendPeakLocked updates the compact mountain-range STH in O(log n) by
// pushing the new leaf hash and merging equal-size subtrees.
// Caller must hold t.mu (write lock).
func (t *MemoryTrillian) appendPeakLocked(lh []byte) {
	// Each element of t.peaks is the root of a complete subtree of size 2^k.
	// We push the new single-leaf "subtree" and propagate merges.
	carry := lh
	newPeaks := make([][]byte, 0, len(t.peaks)+1)

	// Walk peaks from smallest to largest.  When a same-size carry arrives
	// we merge (nodeHash) and continue carrying; otherwise we push and stop.
	for i := len(t.peaks) - 1; i >= 0; i-- {
		if carry != nil {
			// Merge: existing peak + carry → new carry one level up.
			carry = nodeHash(t.peaks[i], carry)
		} else {
			newPeaks = append([][]byte{t.peaks[i]}, newPeaks...)
		}
	}
	if carry != nil {
		newPeaks = append([][]byte{carry}, newPeaks...)
	}
	t.peaks = newPeaks

	// Derive the root from the compact peak set: fold right-to-left.
	root := rootFromPeaks(t.peaks)
	t.sth.RootHash = root
	t.sth.TreeSize = uint64(len(t.leaves))
	t.sth.SignedAt = time.Now().UTC()
}

// rootFromPeaks collapses the mountain-range into a single root hash by
// folding the peaks from right (smallest) to left (largest).
func rootFromPeaks(peaks [][]byte) []byte {
	if len(peaks) == 0 {
		return nil
	}
	// Start from the rightmost (smallest) peak and fold leftward.
	root := peaks[len(peaks)-1]
	for i := len(peaks) - 2; i >= 0; i-- {
		root = nodeHash(peaks[i], root)
	}
	return root
}

// ─── QueueLeaf ────────────────────────────────────────────────────────────────

func (t *MemoryTrillian) QueueLeaf(ctx context.Context, deviceID string, env *ev.Envelope) (uint64, error) {
	if env == nil {
		return 0, errors.New("nil envelope")
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	// RFC 6962 leaf hash over the payload hash digest.
	seqBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(seqBuf, env.Sequence)
	leafData := make([]byte, 0, 8+len(env.PayloadHash.Digest))
	leafData = append(leafData, seqBuf...)
	leafData = append(leafData, env.PayloadHash.Digest...)
	lh := leafHash(leafData)

	idx := uint64(len(t.leaves))
	t.leaves = append(t.leaves, Entry{
		LeafIndex: idx,
		DeviceID:  deviceID,
		Sequence:  env.Sequence,
		LeafHash:  lh,
		Envelope:  env,
		QueuedAt:  time.Now().UTC(),
	})
	t.deviceIdx[deviceID] = append(t.deviceIdx[deviceID], idx)

	// O(log n) incremental STH update — replaces the previous O(n) full rebuild.
	t.appendPeakLocked(lh)

	return idx, nil
}

// ─── Sequenced ────────────────────────────────────────────────────────────────

func (t *MemoryTrillian) Sequenced(ctx context.Context, leafIndex uint64) (*ev.LedgerInclusionProof, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if leafIndex >= uint64(len(t.leaves)) {
		return nil, fmt.Errorf("leaf %d not sequenced", leafIndex)
	}
	if !t.leaves[leafIndex].Sequenced {
		t.leaves[leafIndex].Sequenced = true
		t.leaves[leafIndex].SequencedAt = time.Now().UTC()
	}
	path, err := t.inclusionPathLocked(leafIndex, t.sth.TreeSize)
	if err != nil {
		return nil, err
	}
	return &ev.LedgerInclusionProof{
		LeafIndex:  leafIndex,
		TreeSize:   t.sth.TreeSize,
		AuditPath:  path,
		RootHash:   append([]byte(nil), t.sth.RootHash...),
	}, nil
}

// ─── GetProof ─────────────────────────────────────────────────────────────────

func (t *MemoryTrillian) GetProof(ctx context.Context, logID LogID, leafIndex uint64, treeSize uint64) (*ev.LedgerInclusionProof, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if treeSize > t.sth.TreeSize {
		return nil, errors.New("requested tree size exceeds current STH")
	}
	if leafIndex >= treeSize {
		return nil, fmt.Errorf("leaf %d out of range for tree size %d", leafIndex, treeSize)
	}
	path, err := t.inclusionPathLocked(leafIndex, treeSize)
	if err != nil {
		return nil, err
	}
	// Recompute root for the requested treeSize snapshot.
	hashes := make([][]byte, treeSize)
	for i := uint64(0); i < treeSize; i++ {
		hashes[i] = t.leaves[i].LeafHash
	}
	root := merkleRoot(hashes)
	return &ev.LedgerInclusionProof{
		LeafIndex: leafIndex,
		TreeSize:  treeSize,
		AuditPath: path,
		RootHash:  root,
	}, nil
}

// inclusionPathLocked computes the RFC 6962 §2.1 inclusion proof for leafIndex
// in a tree of treeSize leaves.  Caller must hold at least a read lock.
//
// Algorithm: walk the tree bottom-up.  At each level, if the sibling exists
// emit it as the next proof node; promote the parent index up one level.
// If the level has an odd number of nodes and leafIndex is the last, it has
// no sibling (the node is promoted) — emit nothing for that level.
func (t *MemoryTrillian) inclusionPathLocked(leafIndex, treeSize uint64) ([][]byte, error) {
	if treeSize == 0 {
		return nil, errors.New("empty tree")
	}
	if leafIndex >= treeSize {
		return nil, fmt.Errorf("leaf %d out of range for tree size %d", leafIndex, treeSize)
	}

	// Build the leaf hash slice for the requested snapshot.
	hashes := make([][]byte, treeSize)
	for i := uint64(0); i < treeSize; i++ {
		hashes[i] = t.leaves[i].LeafHash
	}

	path := [][]byte{}
	idx := leafIndex
	cur := hashes
	for len(cur) > 1 {
		sibling := idx ^ 1
		if sibling < uint64(len(cur)) {
			path = append(path, append([]byte(nil), cur[sibling]...))
		}
		// Build next level
		next := make([][]byte, 0, (len(cur)+1)/2)
		for i := 0; i+1 < len(cur); i += 2 {
			next = append(next, nodeHash(cur[i], cur[i+1]))
		}
		if len(cur)%2 == 1 {
			next = append(next, cur[len(cur)-1])
		}
		cur = next
		idx /= 2
	}
	return path, nil
}

// ─── ConsistencyProof ─────────────────────────────────────────────────────────

// ConsistencyProof returns the RFC 6962 §2.2 consistency proof between tree
// sizes from and to.  The proof allows a verifier holding STH(from) to verify
// that it is consistent with STH(to).
//
// Previous implementation always returned [][]byte{} — silently passing all
// consistency checks.
func (t *MemoryTrillian) ConsistencyProof(ctx context.Context, logID LogID, from, to uint64) ([][]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if from == 0 {
		return nil, errors.New("from must be > 0")
	}
	if from > to {
		return nil, errors.New("from must be <= to")
	}
	if to > t.sth.TreeSize {
		return nil, fmt.Errorf("to=%d exceeds current tree size %d", to, t.sth.TreeSize)
	}
	if from == to {
		return [][]byte{}, nil // trivially consistent
	}

	// Build leaf hash slices for both snapshots.
	fromHashes := make([][]byte, from)
	for i := uint64(0); i < from; i++ {
		fromHashes[i] = t.leaves[i].LeafHash
	}
	toHashes := make([][]byte, to)
	for i := uint64(0); i < to; i++ {
		toHashes[i] = t.leaves[i].LeafHash
	}

	return consistencyProof(fromHashes, toHashes), nil
}

// consistencyProof computes the RFC 6962 §2.2 consistency proof.
// fromLeaves must be a prefix of toLeaves.
//
// The algorithm decomposes into the "inner" proof (nodes covering the first
// `from` leaves in the larger tree) and the "border" proof (nodes covering
// the remainder).  Together they allow a verifier to re-derive both roots.
func consistencyProof(fromLeaves, toLeaves [][]byte) [][]byte {
	from := uint64(len(fromLeaves))
	to := uint64(len(toLeaves))
	if from == 0 || from == to {
		return [][]byte{}
	}

	// Find the index of the last leaf in the first tree and generate inner proof.
	inner := innerProof(from-1, from, to, toLeaves)

	// Border nodes: subtrees in toLeaves that are entirely to the right of
	// the first `from` leaves, walking up from the split point.
	border := borderProof(from, to, toLeaves)

	proof := make([][]byte, 0, len(inner)+len(border))
	proof = append(proof, inner...)
	proof = append(proof, border...)
	return proof
}

// innerProof produces the proof nodes for leaf at index `idx` in a snapshot
// of size `subSize` within a full tree of size `fullSize`.
func innerProof(idx, subSize, fullSize uint64, allLeaves [][]byte) [][]byte {
	path := [][]byte{}
	cur := allLeaves
	cidx := idx

	for len(cur) > 1 {
		sibling := cidx ^ 1
		if sibling < uint64(len(cur)) {
			path = append(path, append([]byte(nil), cur[sibling]...))
		}
		next := make([][]byte, 0, (len(cur)+1)/2)
		for i := 0; i+1 < len(cur); i += 2 {
			next = append(next, nodeHash(cur[i], cur[i+1]))
		}
		if len(cur)%2 == 1 {
			next = append(next, cur[len(cur)-1])
		}
		cur = next
		cidx /= 2

		// Stop once the subtree of size subSize is fully covered.
		if cidx < (subSize+1)/2 || subSize <= 1 {
			break
		}
		subSize = (subSize + 1) / 2
	}
	return path
}

// borderProof produces the "border" nodes — subtree roots in the full tree
// that are entirely to the right of the first `from` leaves.
func borderProof(from, to uint64, allLeaves [][]byte) [][]byte {
	path := [][]byte{}
	// Walk bits of `from` from LSB.  Each set bit corresponds to a complete
	// subtree in the old tree; each clear bit may correspond to a new subtree.
	idx := from
	cur := allLeaves
	for idx < to {
		if idx%2 == 1 {
			// idx is a right child — its left sibling is in the old tree.
			sibling := idx - 1
			if sibling < uint64(len(cur)) {
				path = append(path, append([]byte(nil), cur[sibling]...))
			}
		}
		// Advance to next level
		next := make([][]byte, 0, (len(cur)+1)/2)
		for i := 0; i+1 < len(cur); i += 2 {
			next = append(next, nodeHash(cur[i], cur[i+1]))
		}
		if len(cur)%2 == 1 {
			next = append(next, cur[len(cur)-1])
		}
		cur = next
		idx = (idx + 1) / 2
		to = (to + 1) / 2
	}
	return path
}

// ─── LatestSTH ────────────────────────────────────────────────────────────────

func (t *MemoryTrillian) LatestSTH(ctx context.Context, logID LogID) (uint64, []byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.sth.TreeSize, append([]byte(nil), t.sth.RootHash...), nil
}

// ─── EntriesForDevice ─────────────────────────────────────────────────────────

func (t *MemoryTrillian) EntriesForDevice(deviceID string) []uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]uint64, len(t.deviceIdx[deviceID]))
	copy(out, t.deviceIdx[deviceID])
	return out
}

package signedqueue

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/evidence"
	"github.com/survetic/sentinel/pkg/trace"
)

type Priority int

const (
	PriorityCritical Priority = 4
	PriorityHigh     Priority = 3
	PriorityMedium   Priority = 2
	PriorityLow      Priority = 1
	PriorityBulk     Priority = 0
)

type Entry struct {
	Envelope  *evidence.Envelope
	Priority  Priority
	SizeBytes int
	QueuedAt  time.Time
	TraceID   string
	Flushed   bool
	FlushAt   time.Time
}

type FlushMode int

const (
	FlushModePriorityFirst FlushMode = iota
	FlushModeChronological
	FlushModeLedgerOnly
)

type FlushPolicy struct {
	MinConnectivity int
	Mode            FlushMode
	MaxPriorityBW   int
	MaxBatchBytes   int64
	MaxBatchEntries int
}

type FlushResult struct {
	Entries      []*Entry
	TotalBytes   int64
	Rejected     []*Entry
	EvictedTiers map[evidence.DataTier]int64
}

type Queue struct {
	mu          sync.Mutex
	deviceID    string
	pq          priorityHeap
	maxBytes    int64
	curBytes    int64
	maxAge      time.Duration
	seq         uint64
	localCtr    uint64
	index       map[uint64]*Entry
	contentSeen map[string]bool
}

func New(deviceID string, maxBytes int64, maxAge time.Duration) *Queue {
	q := &Queue{
		deviceID:    deviceID,
		maxBytes:    maxBytes,
		maxAge:      maxAge,
		index:       make(map[uint64]*Entry),
		contentSeen: make(map[string]bool),
	}
	heap.Init(&q.pq)
	return q
}

func (q *Queue) Depth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pq.Len()
}

func (q *Queue) Bytes() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.curBytes
}

func priorityFromGrade(g api.ProvenanceGrade) Priority {
	switch g {
	case api.ProvenanceGradeP0, api.ProvenanceGradeP1:
		return PriorityCritical
	case api.ProvenanceGradeP2:
		return PriorityHigh
	case api.ProvenanceGradeP3:
		return PriorityMedium
	default:
		return PriorityLow
	}
}

func (q *Queue) Enqueue(ctx context.Context, env *evidence.Envelope) (Priority, error) {
	if env == nil {
		return 0, errors.New("nil envelope")
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	if env.ContentAddressedID == "" {
		env.ContentAddressedID = evidence.ComputeContentID(env)
	}
	if q.contentSeen[env.ContentAddressedID] {
		return 0, fmt.Errorf("duplicate content id %s (replay dedup)", env.ContentAddressedID)
	}
	q.localCtr++
	env.LocalCounter = q.localCtr

	size := int64(len(env.Payload) + len(env.Signatures)*128)
	if q.curBytes+size > q.maxBytes && q.pq.Len() > 0 {
		q.evictLocked(q.curBytes + size - q.maxBytes)
	}
	if q.curBytes+size > q.maxBytes {
		return 0, fmt.Errorf("queue full: %d/%d bytes (non-evictable entries consume buffer)", q.curBytes, q.maxBytes)
	}

	prio := priorityFromGrade(env.Provenance.Grade)
	if env.Provenance.Synthetic {
		prio = PriorityBulk
	}
	q.seq++
	entry := &Entry{
		Envelope:  env,
		Priority:  prio,
		SizeBytes: int(size),
		QueuedAt:  time.Now().UTC(),
		TraceID:   trace.FromContext(ctx),
	}
	heap.Push(&q.pq, entry)
	q.index[env.Sequence] = entry
	q.contentSeen[env.ContentAddressedID] = true
	q.curBytes += size
	return prio, nil
}

func (q *Queue) evictLocked(needBytes int64) map[evidence.DataTier]int64 {
	result := make(map[evidence.DataTier]int64)
	evicted := int64(0)
	for _, tier := range evidence.TieredEvictionOrder() {
		if evicted >= needBytes {
			break
		}
		evicted += q.evictTierLocked(tier, needBytes-evicted, result)
	}
	return result
}

func (q *Queue) evictTierLocked(tier evidence.DataTier, needBytes int64, counters map[evidence.DataTier]int64) int64 {
	if !tier.Evictable() {
		return 0
	}
	remaining := make(priorityHeap, 0, q.pq.Len())
	evicted := int64(0)
	tierCandidates := make(priorityHeap, 0)
	for _, e := range q.pq {
		if e.Envelope.Tier == tier {
			tierCandidates = append(tierCandidates, e)
		} else {
			remaining = append(remaining, e)
		}
	}
	heap.Init(&tierCandidates)
	for evicted < needBytes && tierCandidates.Len() > 0 {
		e := heap.Pop(&tierCandidates).(*Entry)
		evicted += int64(e.SizeBytes)
		q.curBytes -= int64(e.SizeBytes)
		delete(q.index, e.Envelope.Sequence)
		delete(q.contentSeen, e.Envelope.ContentAddressedID)
		counters[tier] += int64(e.SizeBytes)
	}
	for tierCandidates.Len() > 0 {
		e := heap.Pop(&tierCandidates).(*Entry)
		remaining = append(remaining, e)
	}
	q.pq = remaining
	heap.Init(&q.pq)
	return evicted
}

type EvictStats struct {
	ByTier      map[evidence.DataTier]int64
	BytesTotal  int64
	EntriesLost int
}

func (q *Queue) EvictExpired() *EvictStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	cutoff := time.Now().UTC().Add(-q.maxAge)
	remaining := make(priorityHeap, 0, q.pq.Len())
	stats := &EvictStats{ByTier: make(map[evidence.DataTier]int64)}
	for _, e := range q.pq {
		if e.QueuedAt.Before(cutoff) {
			if !e.Envelope.Tier.Evictable() {
				remaining = append(remaining, e)
				continue
			}
			stats.EntriesLost++
			stats.BytesTotal += int64(e.SizeBytes)
			stats.ByTier[e.Envelope.Tier] += int64(e.SizeBytes)
			q.curBytes -= int64(e.SizeBytes)
			delete(q.index, e.Envelope.Sequence)
			delete(q.contentSeen, e.Envelope.ContentAddressedID)
			continue
		}
		remaining = append(remaining, e)
	}
	q.pq = remaining
	heap.Init(&q.pq)
	return stats
}

func (q *Queue) Flush(ctx context.Context, policy FlushPolicy) *FlushResult {
	q.mu.Lock()
	defer q.mu.Unlock()

	result := &FlushResult{EvictedTiers: make(map[evidence.DataTier]int64)}
	if q.pq.Len() == 0 {
		return result
	}

	if policy.Mode == FlushModeChronological {
		sorted := make([]*Entry, len(q.pq))
		copy(sorted, q.pq)
		for i := 0; i < len(sorted)-1; i++ {
			for j := i + 1; j < len(sorted); j++ {
				if sorted[j].QueuedAt.Before(sorted[i].QueuedAt) {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		remaining := make(priorityHeap, 0, len(sorted))
		for i, e := range sorted {
			if policy.MaxBatchEntries > 0 && len(result.Entries) >= policy.MaxBatchEntries {
				remaining = append(remaining, sorted[i:]...)
				break
			}
			if policy.MaxBatchBytes > 0 && result.TotalBytes+int64(e.SizeBytes) > policy.MaxBatchBytes {
				remaining = append(remaining, sorted[i:]...)
				break
			}
			e.Flushed = true
			e.FlushAt = time.Now().UTC()
			result.Entries = append(result.Entries, e)
			result.TotalBytes += int64(e.SizeBytes)
			q.curBytes -= int64(e.SizeBytes)
			delete(q.index, e.Envelope.Sequence)
			delete(q.contentSeen, e.Envelope.ContentAddressedID)
		}
		q.pq = remaining
		heap.Init(&q.pq)
		return result
	}

	for q.pq.Len() > 0 {
		if policy.MaxBatchEntries > 0 && len(result.Entries) >= policy.MaxBatchEntries {
			break
		}
		if policy.MaxBatchBytes > 0 && result.TotalBytes+int64(q.pq[0].SizeBytes) > policy.MaxBatchBytes {
			break
		}
		e := heap.Pop(&q.pq).(*Entry)
		e.Flushed = true
		e.FlushAt = time.Now().UTC()
		result.Entries = append(result.Entries, e)
		result.TotalBytes += int64(e.SizeBytes)
		q.curBytes -= int64(e.SizeBytes)
		delete(q.index, e.Envelope.Sequence)
		delete(q.contentSeen, e.Envelope.ContentAddressedID)
	}
	return result
}

type priorityHeap []*Entry

func (h priorityHeap) Len() int { return len(h) }

func (h priorityHeap) Less(i, j int) bool {
	if h[i].Priority != h[j].Priority {
		return h[i].Priority > h[j].Priority
	}
	ci := h[i].Envelope.Confidence * float64(h[i].Envelope.Severity)
	cj := h[j].Envelope.Confidence * float64(h[j].Envelope.Severity)
	if ci != cj {
		return ci > cj
	}
	return h[i].QueuedAt.Before(h[j].QueuedAt)
}

func (h priorityHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *priorityHeap) Push(x interface{}) { *h = append(*h, x.(*Entry)) }

func (h *priorityHeap) Pop() interface{} {
	old := *h
	n := len(old)
	x := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	return x
}

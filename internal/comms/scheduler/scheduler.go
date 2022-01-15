package scheduler

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/survetic/sentinel/internal/comms/transport"
)

const (
	PriorityP1ImmediateMetadata = 5 // P1 -> event metadata immediately
	PriorityP2CompressedEv     = 4 // P2 -> compressed evidence
	PriorityP3Thumbnails       = 3 // P3 -> thumbnails
	PriorityP4FullResEvidence  = 2 // P4 -> full-resolution evidence
	PriorityP5RoutineTelemetry = 1 // P5 -> routine telemetry
)

type Item struct {
	ID        string
	Priority  int
	SizeBytes int
	Deadline  time.Time
	Category  string
	Data      []byte
}

type ScheduleResult struct {
	Items   []*Item
	Bytes   int64
	Dropped []*Item
}

type Scheduler struct {
	mu           sync.Mutex
	abstractor   transport.Abstractor
	maxBytes     int64
	maxLatency   time.Duration
	priorityBuck map[string]int
}

func New(a transport.Abstractor, maxBytes int64, maxLatency time.Duration) *Scheduler {
	return &Scheduler{
		abstractor: a,
		maxBytes:   maxBytes,
		maxLatency: maxLatency,
		priorityBuck: map[string]int{
			"p1_metadata":  PriorityP1ImmediateMetadata,
			"p2_compressed": PriorityP2CompressedEv,
			"p3_thumbnails": PriorityP3Thumbnails,
			"p4_full_res":  PriorityP4FullResEvidence,
			"p5_telemetry": PriorityP5RoutineTelemetry,
		},
	}
}

func (s *Scheduler) Schedule(ctx context.Context, items []*Item) *ScheduleResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	best, err := s.abstractor.Best(ctx)
	result := &ScheduleResult{}
	avail := s.maxBytes
	if err == nil {
		if st, err := best.Status(ctx); err == nil {
			avail = int64(float64(s.maxBytes) * min(1.0, st.UplinkBPS/1e7))
		}
	}

	sorted := make([]*Item, len(items))
	copy(sorted, items)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Priority != sorted[j].Priority {
			return sorted[i].Priority > sorted[j].Priority
		}
		return sorted[i].Deadline.Before(sorted[j].Deadline)
	})

	for _, it := range sorted {
		if result.Bytes+int64(it.SizeBytes) > avail {
			result.Dropped = append(result.Dropped, it)
			continue
		}
		result.Items = append(result.Items, it)
		result.Bytes += int64(it.SizeBytes)
	}
	return result
}

func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

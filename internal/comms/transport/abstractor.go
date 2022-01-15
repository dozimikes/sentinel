package transport

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

type TransportKind string

const (
	KindFiber     TransportKind = "fiber"
	KindEthernet  TransportKind = "ethernet"
	KindLTE       TransportKind = "lte"
	Kind5G        TransportKind = "5g"
	KindTactical  TransportKind = "tactical_rf"
	KindSATCOM    TransportKind = "satcom"
	KindOffline   TransportKind = "offline"
	KindStoreFwd  TransportKind = "store_and_forward"
)

type LinkStatus struct {
	Kind         TransportKind
	Available    bool
	UplinkBPS    float64
	DownlinkBPS  float64
	LatencyMS    float64
	PacketLossPct float64
	LastCheck    time.Time
}

type Transport interface {
	Kind() TransportKind
	Status(ctx context.Context) (LinkStatus, error)
	Send(ctx context.Context, data []byte) (int, error)
	Receive(ctx context.Context) ([]byte, error)
	Close() error
}

type Abstractor interface {
	Register(t Transport)
	Best(ctx context.Context) (Transport, error)
	ListStatus(ctx context.Context) map[TransportKind]LinkStatus
	SendViaBest(ctx context.Context, data []byte) (TransportKind, int, error)
}

type MemoryAbstractor struct {
	mu         sync.RWMutex
	transports map[TransportKind]Transport
	preference []TransportKind
}

func NewMemoryAbstractor(pref []TransportKind) *MemoryAbstractor {
	if len(pref) == 0 {
		pref = []TransportKind{KindFiber, KindEthernet, Kind5G, KindLTE, KindTactical, KindSATCOM}
	}
	return &MemoryAbstractor{
		transports: make(map[TransportKind]Transport),
		preference: pref,
	}
}

func (a *MemoryAbstractor) Register(t Transport) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.transports[t.Kind()] = t
}

func (a *MemoryAbstractor) Best(ctx context.Context) (Transport, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, k := range a.preference {
		t, ok := a.transports[k]
		if !ok {
			continue
		}
		st, err := t.Status(ctx)
		if err == nil && st.Available {
			return t, nil
		}
	}
	return nil, errors.New("no transport available")
}

func (a *MemoryAbstractor) ListStatus(ctx context.Context) map[TransportKind]LinkStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make(map[TransportKind]LinkStatus, len(a.transports))
	for k, t := range a.transports {
		if st, err := t.Status(ctx); err == nil {
			out[k] = st
		}
	}
	return out
}

func (a *MemoryAbstractor) SendViaBest(ctx context.Context, data []byte) (TransportKind, int, error) {
	t, err := a.Best(ctx)
	if err != nil {
		return KindOffline, 0, err
	}
	n, err := t.Send(ctx, data)
	return t.Kind(), n, err
}

type MemoryTransport struct {
	kind   TransportKind
	status LinkStatus
	mu     sync.Mutex
	readQ  chan []byte
}

func NewMemoryTransport(kind TransportKind, upbps float64, lossPct float64) *MemoryTransport {
	t := &MemoryTransport{
		kind: kind,
		status: LinkStatus{
			Kind:         kind,
			Available:    true,
			UplinkBPS:    upbps,
			DownlinkBPS:  upbps,
			PacketLossPct: lossPct,
			LastCheck:    time.Now().UTC(),
		},
		readQ: make(chan []byte, 64),
	}
	return t
}

func (t *MemoryTransport) Kind() TransportKind { return t.kind }

func (t *MemoryTransport) Status(ctx context.Context) (LinkStatus, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.status.LastCheck = time.Now().UTC()
	return t.status, nil
}

func (t *MemoryTransport) SetAvailable(v bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.status.Available = v
}

func (t *MemoryTransport) Send(ctx context.Context, data []byte) (int, error) {
	select {
	case t.readQ <- append([]byte(nil), data...):
		return len(data), nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (t *MemoryTransport) Receive(ctx context.Context) ([]byte, error) {
	select {
	case b := <-t.readQ:
		return b, nil
	case <-ctx.Done():
		return nil, io.EOF
	}
}

func (t *MemoryTransport) Close() error { close(t.readQ); return nil }

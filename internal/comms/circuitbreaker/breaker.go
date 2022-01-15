// Package circuitbreaker provides a thread-safe per-upstream circuit breaker
// for use in the SENTINEL analyst API gateway.
//
// States:
//
//	CLOSED   — normal operation; requests pass through.
//	OPEN     — upstream is unhealthy; requests fail immediately without a
//	           network call, preventing cascade failures.
//	HALF_OPEN — probe window; a limited number of trial requests are allowed.
//	            Success → CLOSED; failure → OPEN (with reset backoff).
package circuitbreaker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// ErrCircuitOpen is returned when the circuit is OPEN and the request is
// rejected without being forwarded to the upstream.
var ErrCircuitOpen = errors.New("circuit breaker open: upstream unavailable")

// State represents the circuit state.
type State int

const (
	StateClosed   State = iota // normal — requests pass through
	StateOpen                  // tripped — requests fail fast
	StateHalfOpen              // probe — limited trial requests
)

func (s State) String() string {
	switch s {
	case StateClosed:
		return "CLOSED"
	case StateOpen:
		return "OPEN"
	case StateHalfOpen:
		return "HALF_OPEN"
	default:
		return "UNKNOWN"
	}
}

// Config holds tuning parameters for a Breaker.
type Config struct {
	// FailureThreshold is the number of consecutive failures that trip the
	// circuit from CLOSED → OPEN. Default: 5.
	FailureThreshold int

	// SuccessThreshold is the number of consecutive successes in HALF_OPEN
	// state required to close the circuit. Default: 2.
	SuccessThreshold int

	// OpenTimeout is how long the circuit stays OPEN before moving to
	// HALF_OPEN to probe the upstream. Default: 10s.
	OpenTimeout time.Duration

	// MaxHalfOpenRequests is the maximum concurrent requests allowed in
	// HALF_OPEN state. Default: 1.
	MaxHalfOpenRequests int

	// Upstream name used in error messages and metrics labels.
	Name string
}

func (c *Config) applyDefaults() {
	if c.FailureThreshold <= 0 {
		c.FailureThreshold = 5
	}
	if c.SuccessThreshold <= 0 {
		c.SuccessThreshold = 2
	}
	if c.OpenTimeout <= 0 {
		c.OpenTimeout = 10 * time.Second
	}
	if c.MaxHalfOpenRequests <= 0 {
		c.MaxHalfOpenRequests = 1
	}
	if c.Name == "" {
		c.Name = "upstream"
	}
}

// Breaker is a single-upstream circuit breaker. It is safe for concurrent use.
type Breaker struct {
	mu  sync.Mutex
	cfg Config

	state            State
	failures         int
	successes        int
	halfOpenInFlight int
	openedAt         time.Time
}

// New creates a Breaker with the given Config.
func New(cfg Config) *Breaker {
	cfg.applyDefaults()
	return &Breaker{cfg: cfg, state: StateClosed}
}

// Allow reports whether the circuit permits a request to proceed.
// It returns ErrCircuitOpen if the circuit is OPEN (or HALF_OPEN at capacity).
// The caller must call RecordSuccess or RecordFailure after each attempt.
func (b *Breaker) Allow() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateClosed:
		return nil

	case StateOpen:
		if time.Since(b.openedAt) >= b.cfg.OpenTimeout {
			b.toHalfOpen()
			// Allow the first probe through.
			b.halfOpenInFlight++
			return nil
		}
		return fmt.Errorf("%w: %s (retry after %s)",
			ErrCircuitOpen, b.cfg.Name,
			(b.cfg.OpenTimeout - time.Since(b.openedAt)).Round(time.Millisecond))

	case StateHalfOpen:
		if b.halfOpenInFlight < b.cfg.MaxHalfOpenRequests {
			b.halfOpenInFlight++
			return nil
		}
		return fmt.Errorf("%w: %s (half-open probe in progress)", ErrCircuitOpen, b.cfg.Name)
	}
	return nil
}

// RecordSuccess records a successful upstream call.
func (b *Breaker) RecordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.failures = 0
	if b.state == StateHalfOpen {
		b.halfOpenInFlight--
		b.successes++
		if b.successes >= b.cfg.SuccessThreshold {
			b.toClosed()
		}
	}
}

// RecordFailure records a failed upstream call.
func (b *Breaker) RecordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.successes = 0
	if b.state == StateHalfOpen {
		b.halfOpenInFlight--
		b.toOpen()
		return
	}
	b.failures++
	if b.failures >= b.cfg.FailureThreshold {
		b.toOpen()
	}
}

// State returns the current circuit state. Safe for concurrent use.
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// Stats returns a snapshot of the breaker's counters for observability.
func (b *Breaker) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Stats{
		Name:      b.cfg.Name,
		State:     b.state,
		Failures:  b.failures,
		Successes: b.successes,
		OpenedAt:  b.openedAt,
	}
}

// Stats is a point-in-time snapshot of a Breaker.
type Stats struct {
	Name      string
	State     State
	Failures  int
	Successes int
	OpenedAt  time.Time
}

func (b *Breaker) toClosed() {
	b.state = StateClosed
	b.failures = 0
	b.successes = 0
	b.halfOpenInFlight = 0
}

func (b *Breaker) toOpen() {
	b.state = StateOpen
	b.openedAt = time.Now()
	b.halfOpenInFlight = 0
	b.successes = 0
}

func (b *Breaker) toHalfOpen() {
	b.state = StateHalfOpen
	b.successes = 0
	b.halfOpenInFlight = 0
}

// ──────────────────────────────────────────────────────────────────────────────
// HTTP round-tripper wrapper
// ──────────────────────────────────────────────────────────────────────────────

// Transport wraps an http.RoundTripper with circuit-breaker protection.
// It counts 5xx responses and transport-level errors as failures.
type Transport struct {
	breaker *Breaker
	next    http.RoundTripper
}

// NewTransport returns an http.RoundTripper that applies cb to every request.
// next defaults to http.DefaultTransport when nil.
func NewTransport(cb *Breaker, next http.RoundTripper) *Transport {
	if next == nil {
		next = http.DefaultTransport
	}
	return &Transport{breaker: cb, next: next}
}

// RoundTrip implements http.RoundTripper. It checks the circuit before
// forwarding the request and records the result afterwards.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.breaker.Allow(); err != nil {
		// Synthesise a 503 response so callers get a real http.Response.
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Status:     "503 Circuit Open",
			Header:     make(http.Header),
			Body:       http.NoBody,
			Request:    req,
		}, nil
	}

	resp, err := t.next.RoundTrip(req)
	if err != nil {
		t.breaker.RecordFailure()
		return nil, err
	}

	// Treat 5xx as failures; everything else (including 4xx) as success from
	// the circuit-breaker perspective — client errors don't indicate upstream
	// health problems.
	if resp.StatusCode >= http.StatusInternalServerError {
		t.breaker.RecordFailure()
	} else {
		t.breaker.RecordSuccess()
	}
	return resp, nil
}

// ──────────────────────────────────────────────────────────────────────────────
// Registry — manages one breaker per named upstream
// ──────────────────────────────────────────────────────────────────────────────

// Registry holds a map of named Breakers and creates them on first access.
type Registry struct {
	mu       sync.Mutex
	breakers map[string]*Breaker
	defaults Config
}

// NewRegistry returns a Registry with the given default Config applied to each
// new Breaker it creates. Individual fields can be zero-valued; defaults apply.
func NewRegistry(defaults Config) *Registry {
	return &Registry{
		breakers: make(map[string]*Breaker),
		defaults: defaults,
	}
}

// Get returns the Breaker for name, creating it with default config if needed.
func (r *Registry) Get(name string) *Breaker {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b, ok := r.breakers[name]; ok {
		return b
	}
	cfg := r.defaults
	cfg.Name = name
	b := New(cfg)
	r.breakers[name] = b
	return b
}

// Middleware returns an http.Handler that applies the named circuit breaker
// before calling next. The circuit is selected by the upstream name passed in
// the request context (or falls back to name).
func (r *Registry) Middleware(name string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b := r.Get(name)
		if err := b.Allow(); err != nil {
			http.Error(w, fmt.Sprintf("upstream unavailable: %v", err), http.StatusServiceUnavailable)
			return
		}

		// Wrap the ResponseWriter to capture the status code.
		rw := &statusCapture{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rw, req)

		if rw.code >= http.StatusInternalServerError {
			b.RecordFailure()
		} else {
			b.RecordSuccess()
		}
	})
}

// StatusHandler returns an http.HandlerFunc that renders the state of all
// registered breakers as a JSON response — useful for the /healthz endpoint.
func (r *Registry) StatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		r.mu.Lock()
		stats := make([]Stats, 0, len(r.breakers))
		for _, b := range r.breakers {
			stats = append(stats, b.Stats())
		}
		r.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		allClosed := true
		for _, s := range stats {
			if s.State != StateClosed {
				allClosed = false
				break
			}
		}
		if !allClosed {
			w.WriteHeader(http.StatusServiceUnavailable)
		}

		// Manual JSON to avoid importing encoding/json (keeps this package lean).
		fmt.Fprint(w, `{"circuit_breakers":[`)
		for i, s := range stats {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"name":%q,"state":%q,"failures":%d,"successes":%d}`,
				s.Name, s.State, s.Failures, s.Successes)
		}
		fmt.Fprint(w, `]}`)
	}
}

// AllHealthy returns true if all registered breakers are in CLOSED state.
func (r *Registry) AllHealthy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range r.breakers {
		if b.State() != StateClosed {
			return false
		}
	}
	return true
}

// Probe runs a health-check function for ctx against a named breaker.
// If probe() returns a non-nil error, RecordFailure is called; otherwise
// RecordSuccess.  This lets background goroutines drive the circuit state
// without making real HTTP requests.
func (r *Registry) Probe(ctx context.Context, name string, probe func(context.Context) error) {
	b := r.Get(name)
	if err := b.Allow(); err != nil {
		return // already open; skip the probe
	}
	if err := probe(ctx); err != nil {
		b.RecordFailure()
	} else {
		b.RecordSuccess()
	}
}

// statusCapture wraps http.ResponseWriter to capture the HTTP status code.
type statusCapture struct {
	http.ResponseWriter
	code int
}

func (s *statusCapture) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

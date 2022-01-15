package main

// circuitbreaker.go — integrates the circuit-breaker registry into the
// analyst-api gateway.  Each upstream (Python AI service) gets its own
// Breaker.  The breaker drives both the reverse proxy transport and the
// /healthz response.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/survetic/sentinel/internal/comms/circuitbreaker"
	mx "github.com/survetic/sentinel/internal/maxar"
)

const (
	upstreamPythonAI = "python-ai"
	upstreamMaxar    = "maxar-vantor-hub"
)

// newBreakerRegistry builds the global circuit-breaker registry for all
// upstream services used by the analyst-api gateway.
func newBreakerRegistry() *circuitbreaker.Registry {
	return circuitbreaker.NewRegistry(circuitbreaker.Config{
		FailureThreshold:    5,
		SuccessThreshold:    2,
		OpenTimeout:         10 * time.Second,
		MaxHalfOpenRequests: 1,
	})
}

// guardedProxy returns an http.HandlerFunc that protects a reverse-proxy
// handler behind a named circuit breaker.
// If the circuit is OPEN the request is short-circuited with HTTP 503.
// The status code of every upstream response drives the breaker state.
func guardedProxy(reg *circuitbreaker.Registry, name string, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b := reg.Get(name)
		if err := b.Allow(); err != nil {
			log.Printf("[circuit-breaker] OPEN upstream=%s path=%s", name, r.URL.Path)
			http.Error(w,
				fmt.Sprintf(`{"error":"upstream_unavailable","upstream":%q,"detail":%q}`, name, err.Error()),
				http.StatusServiceUnavailable,
			)
			return
		}

		rw := &cbResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)

		if rw.status >= http.StatusInternalServerError {
			b.RecordFailure()
			log.Printf("[circuit-breaker] failure recorded upstream=%s status=%d", name, rw.status)
		} else {
			b.RecordSuccess()
		}
	}
}

// guardedHandler returns an http.HandlerFunc that protects a Go-native
// handler behind a named circuit breaker. Unlike guardedProxy (for reverse
// proxy handlers), this wraps any HandlerFunc and records 5xx responses as
// failures against the breaker.
func guardedHandler(reg *circuitbreaker.Registry, name string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b := reg.Get(name)
		if err := b.Allow(); err != nil {
			log.Printf("[circuit-breaker] OPEN upstream=%s path=%s", name, r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			http.Error(w,
				fmt.Sprintf(`{"error":"upstream_unavailable","upstream":%q,"detail":%q}`, name, err.Error()),
				http.StatusServiceUnavailable,
			)
			return
		}

		rw := &cbResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)

		if rw.status >= http.StatusInternalServerError {
			b.RecordFailure()
			log.Printf("[circuit-breaker] failure recorded upstream=%s status=%d", name, rw.status)
		} else {
			b.RecordSuccess()
		}
	}
}

// startBreakerProbes launches background goroutines that perform periodic
// health checks against each upstream and drive their breaker states.
// This detects upstream recovery even when no analyst is actively requesting.
func startBreakerProbes(ctx context.Context, reg *circuitbreaker.Registry, pythonAIURL string, maxarClient *mx.Client) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		client := &http.Client{Timeout: 3 * time.Second}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reg.Probe(ctx, upstreamPythonAI, func(ctx context.Context) error {
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, pythonAIURL+"/healthz", nil)
					if err != nil {
						return err
					}
					resp, err := client.Do(req)
					if err != nil {
						return err
					}
					defer resp.Body.Close()
					if resp.StatusCode >= http.StatusInternalServerError {
						return fmt.Errorf("upstream health check returned %d", resp.StatusCode)
					}
					return nil
				})
			}
		}
	}()

	if maxarClient != nil {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					reg.Probe(ctx, upstreamMaxar, func(ctx context.Context) error {
						sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
						defer cancel()
						req := &mx.DiscoveryRequest{
							Collections: []string{mx.CollectionArchiveImagery},
							BBox: &mx.BBox{
								MinLon: -0.5, MinLat: 51.25,
								MaxLon: 0.5, MaxLat: 51.75,
							},
							Limit: 1,
						}
						_, err := maxarClient.Search(sctx, req)
						if err != nil {
							return fmt.Errorf("maxar probe search failed: %w", err)
						}
						return nil
					})
				}
			}
		}()
	}
}

// cbResponseWriter wraps http.ResponseWriter to capture the status code so
// the circuit-breaker record* calls can be made after the handler returns.
type cbResponseWriter struct {
	http.ResponseWriter
	status int
}

func (c *cbResponseWriter) WriteHeader(code int) {
	c.status = code
	c.ResponseWriter.WriteHeader(code)
}

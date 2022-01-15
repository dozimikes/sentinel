package main

// mtls.go — configures mutual TLS for the Go gateway → Python AI service
// reverse proxy transport.
//
// When SENTINEL_MTLS_ENABLED=true the proxy uses a client certificate issued
// by the SENTINEL PKI to authenticate to the Python AI service.  The Python
// service should be configured with the same CA to verify the client cert.
//
// Environment variables:
//
//	SENTINEL_MTLS_ENABLED    — "true" to enable mTLS; default false
//	SENTINEL_MTLS_CERT_FILE  — path to PEM-encoded client certificate
//	SENTINEL_MTLS_KEY_FILE   — path to PEM-encoded client private key
//	SENTINEL_MTLS_CA_FILE    — path to PEM-encoded CA certificate for server verification
//	SENTINEL_TLS_SKIP_VERIFY — "true" to skip server cert verification (dev only)

import (
	"crypto/tls"
	"crypto/x509"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/survetic/sentinel/internal/comms/circuitbreaker"
)

// buildProxyTransport returns an *http.Transport configured for:
//   - mTLS client cert (if SENTINEL_MTLS_ENABLED=true and cert files are present)
//   - Custom CA pool (if SENTINEL_MTLS_CA_FILE is set)
//   - Standard connection pool settings tuned for reverse-proxy use
//
// Falls back to plain HTTP transport if mTLS is not configured, so
// development deployments work without any TLS configuration.
func buildProxyTransport() http.RoundTripper {
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
	}

	mtlsEnabled := os.Getenv("SENTINEL_MTLS_ENABLED") == "true"
	skipVerify := os.Getenv("SENTINEL_TLS_SKIP_VERIFY") == "true"

	if skipVerify {
		tlsCfg.InsecureSkipVerify = true //nolint:gosec // explicit developer opt-in only
		log.Println("[mtls] WARNING: TLS server certificate verification is DISABLED (dev mode)")
	}

	// Custom CA pool for verifying the Python AI server certificate.
	if caFile := os.Getenv("SENTINEL_MTLS_CA_FILE"); caFile != "" {
		caPEM, err := os.ReadFile(caFile)
		if err != nil {
			log.Printf("[mtls] WARNING: cannot read CA file %s: %v — using system CA pool", caFile, err)
		} else {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(caPEM) {
				log.Printf("[mtls] WARNING: CA file %s contained no valid certificates", caFile)
			} else {
				tlsCfg.RootCAs = pool
				log.Printf("[mtls] custom CA pool loaded from %s", caFile)
			}
		}
	}

	// Client certificate for mutual TLS.
	if mtlsEnabled {
		certFile := os.Getenv("SENTINEL_MTLS_CERT_FILE")
		keyFile := os.Getenv("SENTINEL_MTLS_KEY_FILE")
		if certFile == "" || keyFile == "" {
			log.Println("[mtls] WARNING: SENTINEL_MTLS_ENABLED=true but CERT_FILE or KEY_FILE not set — client cert not loaded")
		} else {
			cert, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				log.Printf("[mtls] WARNING: cannot load client cert %s / %s: %v", certFile, keyFile, err)
			} else {
				tlsCfg.Certificates = []tls.Certificate{cert}
				log.Printf("[mtls] client certificate loaded (mTLS enabled)")
			}
		}
	}

	return &http.Transport{
		TLSClientConfig:       tlsCfg,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// proxyHTTPClient returns an *http.Client using the mTLS-aware transport
// wrapped in the circuit-breaker transport.
func proxyHTTPClient(reg *circuitbreaker.Registry, upstreamName string) *http.Client {
	base := buildProxyTransport()
	cbTransport := circuitbreaker.NewTransport(reg.Get(upstreamName), base)
	return &http.Client{
		Transport: cbTransport,
		Timeout:   30 * time.Second,
	}
}

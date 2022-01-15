// Package vault provides a HashiCorp Vault client for SENTINEL key management.
//
// Architecture diagram component: KEY MANAGEMENT (Vault)
//   - Dynamic secrets
//   - Rotation (30d)
//   - Encryption as a service
//
// This client wraps the Vault HTTP API directly (no external SDK dependency)
// so it compiles on air-gapped edge nodes where only the Go stdlib is available.
// In production, replace the HTTP transport with a mTLS-authenticated client
// backed by the device leaf certificate from internal/trust/pki.
//
// Supported Vault backends:
//   - Transit (encrypt/decrypt/sign/verify)  — encryption as a service
//   - KV v2  (static and rotating secrets)   — JWT secret, DB credentials
//   - PKI    (dynamic certificate issuance)  — leaf cert auto-renewal
//
// Offline fallback: when Vault is unreachable the client serves cached secrets
// from an in-memory store populated on last successful connection.  Cached
// values are intentionally short-lived (configurable, default 5 minutes) to
// limit the blast radius of a compromised cache.
package vault

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ─── Configuration ────────────────────────────────────────────────────────────

// Config holds Vault client configuration.
type Config struct {
	// Address is the Vault server URL, e.g. "https://vault.sentinel.local:8200".
	Address string
	// Token is the Vault token for authentication.
	// In production use AppRole or Kubernetes auth instead.
	Token string
	// CACert is the PEM-encoded CA certificate for Vault TLS verification.
	// Leave empty to use the system CA pool.
	CACert []byte
	// Namespace is the Vault namespace (Enterprise only; leave empty for OSS).
	Namespace string
	// TransitMount is the mount path for the Transit secrets engine.
	TransitMount string
	// KVMount is the mount path for the KV v2 secrets engine.
	KVMount string
	// PKIMount is the mount path for the PKI secrets engine.
	PKIMount string
	// CacheTTL is how long cached secrets remain valid when Vault is offline.
	CacheTTL time.Duration
	// RotationInterval is how often the client proactively re-fetches rotating secrets.
	RotationInterval time.Duration
	// KeyRotationDays is the target key rotation period in days.
	KeyRotationDays int
}

// DefaultConfig returns a development-safe default configuration.
func DefaultConfig() Config {
	return Config{
		Address:          "https://127.0.0.1:8200",
		TransitMount:     "transit",
		KVMount:          "secret",
		PKIMount:         "pki",
		CacheTTL:         5 * time.Minute,
		RotationInterval: 30 * time.Minute,
		KeyRotationDays:  30,
	}
}

// ─── Encryption-as-a-service types ───────────────────────────────────────────

// TransitEncryptResult is the output of Encrypt.
type TransitEncryptResult struct {
	Ciphertext string // vault:v<N>:base64...
	KeyVersion int
}

// TransitDecryptResult is the output of Decrypt.
type TransitDecryptResult struct {
	Plaintext []byte
}

// TransitSignResult is the output of Sign.
type TransitSignResult struct {
	Signature  string // vault:v<N>:base64...
	KeyVersion int
}

// TransitVerifyResult is the output of Verify.
type TransitVerifyResult struct {
	Valid bool
}

// ─── PKI types ────────────────────────────────────────────────────────────────

// CertificateResult holds a dynamically issued leaf certificate.
type CertificateResult struct {
	Certificate string // PEM
	PrivateKey  string // PEM
	CAChain     []string
	SerialNumber string
	Expiry      time.Time
}

// ─── Secret ───────────────────────────────────────────────────────────────────

// Secret is a named key→value map read from KV v2.
type Secret struct {
	Data      map[string]string
	Version   int
	CreatedAt time.Time
	FetchedAt time.Time
}

// ─── Client ───────────────────────────────────────────────────────────────────

// Client is the Vault API client with an in-memory offline cache.
type Client struct {
	cfg    Config
	http   *http.Client
	mu     sync.RWMutex
	cache  map[string]*cachedSecret // path → cached value
	online bool
}

type cachedSecret struct {
	value     interface{}
	expiresAt time.Time
}

// New creates a Vault client.  Does not connect immediately — connection is
// lazy on the first API call.
func New(cfg Config) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("vault address required")
	}
	if cfg.CacheTTL == 0 {
		cfg.CacheTTL = 5 * time.Minute
	}
	if cfg.RotationInterval == 0 {
		cfg.RotationInterval = 30 * time.Minute
	}
	if cfg.TransitMount == "" {
		cfg.TransitMount = "transit"
	}
	if cfg.KVMount == "" {
		cfg.KVMount = "secret"
	}
	if cfg.PKIMount == "" {
		cfg.PKIMount = "pki"
	}

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13}
	if len(cfg.CACert) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(cfg.CACert) {
			return nil, errors.New("vault: failed to parse CA certificate")
		}
		tlsCfg.RootCAs = pool
	}

	transport := &http.Transport{TLSClientConfig: tlsCfg}
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
	}

	return &Client{
		cfg:   cfg,
		http:  httpClient,
		cache: make(map[string]*cachedSecret),
	}, nil
}

// ─── Health ───────────────────────────────────────────────────────────────────

// Health checks whether Vault is reachable and unsealed.
func (c *Client) Health(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodGet, "/v1/sys/health", nil)
	if err != nil {
		c.mu.Lock()
		c.online = false
		c.mu.Unlock()
		return fmt.Errorf("vault health: %w", err)
	}
	defer resp.Body.Close()
	// 200 = initialized, unsealed, active
	// 429 = standby (still healthy for reads)
	if resp.StatusCode != 200 && resp.StatusCode != 429 {
		c.mu.Lock()
		c.online = false
		c.mu.Unlock()
		return fmt.Errorf("vault health returned %d", resp.StatusCode)
	}
	c.mu.Lock()
	c.online = true
	c.mu.Unlock()
	return nil
}

// IsOnline returns true if the last health check succeeded.
func (c *Client) IsOnline() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.online
}

// ─── KV v2 — static and rotating secrets ─────────────────────────────────────

// ReadSecret reads a secret from the KV v2 mount.
// Returns a cached value if Vault is unreachable and the cache is still valid.
func (c *Client) ReadSecret(ctx context.Context, path string) (*Secret, error) {
	cacheKey := "kv:" + path

	// Try live read first
	apiPath := fmt.Sprintf("/v1/%s/data/%s", c.cfg.KVMount, path)
	resp, err := c.do(ctx, http.MethodGet, apiPath, nil)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			var body struct {
				Data struct {
					Data     map[string]interface{} `json:"data"`
					Metadata struct {
						Version    int    `json:"version"`
						CreatedTime string `json:"created_time"`
					} `json:"metadata"`
				} `json:"data"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				return nil, fmt.Errorf("vault kv decode: %w", err)
			}
			data := make(map[string]string, len(body.Data.Data))
			for k, v := range body.Data.Data {
				if s, ok := v.(string); ok {
					data[k] = s
				}
			}
			secret := &Secret{
				Data:      data,
				Version:   body.Data.Metadata.Version,
				FetchedAt: time.Now().UTC(),
			}
			c.setCache(cacheKey, secret)
			return secret, nil
		}
	}

	// Fall back to cache
	if cached, ok := c.getCache(cacheKey); ok {
		if s, ok := cached.(*Secret); ok {
			return s, nil
		}
	}
	return nil, fmt.Errorf("vault: secret %s unavailable and not in cache", path)
}

// WriteSecret writes key-value pairs to the KV v2 mount.
func (c *Client) WriteSecret(ctx context.Context, path string, data map[string]string) error {
	payload := map[string]interface{}{"data": data}
	apiPath := fmt.Sprintf("/v1/%s/data/%s", c.cfg.KVMount, path)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return fmt.Errorf("vault write: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 204 {
		return fmt.Errorf("vault write returned %d", resp.StatusCode)
	}
	return nil
}

// ─── Transit — encryption as a service ───────────────────────────────────────

// Encrypt encrypts plaintext using the Transit engine key named keyName.
// Returns vault ciphertext in the form "vault:v<N>:<base64>".
func (c *Client) Encrypt(ctx context.Context, keyName string, plaintext []byte) (*TransitEncryptResult, error) {
	encoded := base64.StdEncoding.EncodeToString(plaintext)
	payload := map[string]interface{}{"plaintext": encoded}
	apiPath := fmt.Sprintf("/v1/%s/encrypt/%s", c.cfg.TransitMount, keyName)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return nil, fmt.Errorf("vault encrypt: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Ciphertext string `json:"ciphertext"`
			KeyVersion int    `json:"key_version"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("vault encrypt decode: %w", err)
	}
	return &TransitEncryptResult{
		Ciphertext: body.Data.Ciphertext,
		KeyVersion: body.Data.KeyVersion,
	}, nil
}

// Decrypt decrypts a vault ciphertext using the Transit engine.
func (c *Client) Decrypt(ctx context.Context, keyName, ciphertext string) (*TransitDecryptResult, error) {
	payload := map[string]interface{}{"ciphertext": ciphertext}
	apiPath := fmt.Sprintf("/v1/%s/decrypt/%s", c.cfg.TransitMount, keyName)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return nil, fmt.Errorf("vault decrypt: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Plaintext string `json:"plaintext"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("vault decrypt decode: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(body.Data.Plaintext)
	if err != nil {
		return nil, fmt.Errorf("vault decrypt base64: %w", err)
	}
	return &TransitDecryptResult{Plaintext: raw}, nil
}

// Sign produces a Transit-backed cryptographic signature over data.
func (c *Client) Sign(ctx context.Context, keyName string, data []byte) (*TransitSignResult, error) {
	encoded := base64.StdEncoding.EncodeToString(data)
	payload := map[string]interface{}{
		"input":               encoded,
		"marshaling_algorithm": "jws",
		"hash_algorithm":      "sha2-256",
		"prehashed":           false,
	}
	apiPath := fmt.Sprintf("/v1/%s/sign/%s", c.cfg.TransitMount, keyName)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return nil, fmt.Errorf("vault sign: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Signature  string `json:"signature"`
			KeyVersion int    `json:"key_version"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("vault sign decode: %w", err)
	}
	return &TransitSignResult{
		Signature:  body.Data.Signature,
		KeyVersion: body.Data.KeyVersion,
	}, nil
}

// Verify verifies a Transit signature against data.
func (c *Client) Verify(ctx context.Context, keyName string, data []byte, signature string) (*TransitVerifyResult, error) {
	encoded := base64.StdEncoding.EncodeToString(data)
	payload := map[string]interface{}{
		"input":               encoded,
		"signature":           signature,
		"hash_algorithm":      "sha2-256",
		"marshaling_algorithm": "jws",
	}
	apiPath := fmt.Sprintf("/v1/%s/verify/%s", c.cfg.TransitMount, keyName)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return nil, fmt.Errorf("vault verify: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Valid bool `json:"valid"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("vault verify decode: %w", err)
	}
	return &TransitVerifyResult{Valid: body.Data.Valid}, nil
}

// RotateKey triggers rotation of the Transit key named keyName.
// After rotation, new encryptions use the new key version; old ciphertexts
// remain decryptable until rewrapped or the minimum decryption version is raised.
func (c *Client) RotateKey(ctx context.Context, keyName string) error {
	apiPath := fmt.Sprintf("/v1/%s/keys/%s/rotate", c.cfg.TransitMount, keyName)
	resp, err := c.do(ctx, http.MethodPost, apiPath, nil)
	if err != nil {
		return fmt.Errorf("vault rotate key: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 204 {
		return fmt.Errorf("vault rotate key returned %d", resp.StatusCode)
	}
	return nil
}

// CreateKey creates a named Transit key of the given type.
// Common types: "ed25519", "ecdsa-p256", "aes256-gcm96", "rsa-2048".
func (c *Client) CreateKey(ctx context.Context, keyName, keyType string) error {
	payload := map[string]interface{}{
		"type":       keyType,
		"exportable": false,
		"derived":    false,
	}
	apiPath := fmt.Sprintf("/v1/%s/keys/%s", c.cfg.TransitMount, keyName)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return fmt.Errorf("vault create key: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 204 {
		return fmt.Errorf("vault create key returned %d", resp.StatusCode)
	}
	return nil
}

// ─── PKI — dynamic certificate issuance ──────────────────────────────────────

// IssueCertificate requests a leaf certificate from the Vault PKI engine.
// commonName should be the device ID or operator callsign.
// ttl is the requested certificate lifetime (e.g. "24h", "90d").
func (c *Client) IssueCertificate(ctx context.Context, role, commonName, ttl string, altNames []string) (*CertificateResult, error) {
	payload := map[string]interface{}{
		"common_name": commonName,
		"ttl":         ttl,
	}
	if len(altNames) > 0 {
		payload["alt_names"] = strings.Join(altNames, ",")
	}
	apiPath := fmt.Sprintf("/v1/%s/issue/%s", c.cfg.PKIMount, role)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return nil, fmt.Errorf("vault issue cert: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Certificate  string   `json:"certificate"`
			PrivateKey   string   `json:"private_key"`
			CAChain      []string `json:"ca_chain"`
			SerialNumber string   `json:"serial_number"`
			Expiration   int64    `json:"expiration"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("vault cert decode: %w", err)
	}
	return &CertificateResult{
		Certificate:  body.Data.Certificate,
		PrivateKey:   body.Data.PrivateKey,
		CAChain:      body.Data.CAChain,
		SerialNumber: body.Data.SerialNumber,
		Expiry:       time.Unix(body.Data.Expiration, 0).UTC(),
	}, nil
}

// RevokeCertificate revokes a certificate by serial number.
func (c *Client) RevokeCertificate(ctx context.Context, serialNumber string) error {
	payload := map[string]interface{}{"serial_number": serialNumber}
	apiPath := fmt.Sprintf("/v1/%s/revoke", c.cfg.PKIMount)
	resp, err := c.do(ctx, http.MethodPost, apiPath, payload)
	if err != nil {
		return fmt.Errorf("vault revoke: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 204 {
		return fmt.Errorf("vault revoke returned %d", resp.StatusCode)
	}
	return nil
}

// ─── Key rotation scheduler ───────────────────────────────────────────────────

// StartRotationLoop launches a background goroutine that periodically rotates
// the given Transit keys.  The loop stops when ctx is cancelled.
func (c *Client) StartRotationLoop(ctx context.Context, keyNames []string) {
	go func() {
		ticker := time.NewTicker(c.cfg.RotationInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for _, name := range keyNames {
					if err := c.RotateKey(ctx, name); err != nil {
						// Non-fatal — log but continue
						_ = err
					}
				}
			}
		}
	}()
}

// ─── HTTP helpers ─────────────────────────────────────────────────────────────

func (c *Client) do(ctx context.Context, method, path string, body interface{}) (*http.Response, error) {
	url := strings.TrimRight(c.cfg.Address, "/") + path
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Vault-Token", c.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", c.cfg.Namespace)
	}
	return c.http.Do(req)
}

// ─── Cache helpers ────────────────────────────────────────────────────────────

func (c *Client) setCache(key string, value interface{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache[key] = &cachedSecret{
		value:     value,
		expiresAt: time.Now().Add(c.cfg.CacheTTL),
	}
}

func (c *Client) getCache(key string) (interface{}, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.cache[key]
	if !ok || time.Now().After(e.expiresAt) {
		return nil, false
	}
	return e.value, true
}

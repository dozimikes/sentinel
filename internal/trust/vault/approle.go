// approle.go adds AppRole (and Kubernetes Service Account) authentication
// to the SENTINEL Vault client.
//
// In production workloads the Vault token should never be hardcoded.  This
// file provides:
//
//  1. AppRoleAuth.Login() — exchanges RoleID + SecretID for a Vault token
//     and auto-renews it before expiry.
//
//  2. KubernetesAuth.Login() — presents the pod's service account JWT to
//     the vault/auth/kubernetes endpoint and obtains a scoped token.
//
//  3. Client.AuthenticateAppRole() / Client.AuthenticateKubernetes() —
//     convenience methods that call the above and store the resulting token.
//
// Renewal:
//
//	Both auth methods start a background goroutine that renews the token
//	at half its TTL, so the client is always authenticated without
//	requiring a restart.
package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// ─── AppRole Auth ─────────────────────────────────────────────────────────────

// AppRoleCredentials holds the RoleID and SecretID for Vault AppRole auth.
type AppRoleCredentials struct {
	// RoleID is the non-secret role identifier (safe to store in config).
	RoleID string
	// SecretID is the dynamic secret injected at runtime (e.g. via Vault Agent).
	SecretID string
	// Mount is the AppRole auth mount path.  Defaults to "approle".
	Mount string
}

// AppRoleAuthFromEnv reads AppRole credentials from standard environment variables:
//
//	VAULT_ROLE_ID    — the role identifier
//	VAULT_SECRET_ID  — the dynamic secret
//	VAULT_APPROLE_MOUNT — mount path (default: "approle")
func AppRoleAuthFromEnv() AppRoleCredentials {
	mount := os.Getenv("VAULT_APPROLE_MOUNT")
	if mount == "" {
		mount = "approle"
	}
	return AppRoleCredentials{
		RoleID:   os.Getenv("VAULT_ROLE_ID"),
		SecretID: os.Getenv("VAULT_SECRET_ID"),
		Mount:    mount,
	}
}

// authResponse is the minimal structure returned by Vault auth endpoints.
type authResponse struct {
	Auth struct {
		ClientToken   string `json:"client_token"`
		LeaseDuration int    `json:"lease_duration"` // seconds
		Renewable     bool   `json:"renewable"`
	} `json:"auth"`
	Errors []string `json:"errors"`
}

// AuthenticateAppRole logs in using AppRole credentials and stores the
// resulting Vault token on the client.  It also starts a background renewal
// goroutine that renews the token at half its TTL.
func (c *Client) AuthenticateAppRole(ctx context.Context, creds AppRoleCredentials) error {
	if creds.RoleID == "" || creds.SecretID == "" {
		return errors.New("vault approle: RoleID and SecretID are required")
	}
	if creds.Mount == "" {
		creds.Mount = "approle"
	}

	token, ttl, renewable, err := c.loginAppRole(ctx, creds)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.cfg.Token = token
	c.online = true
	c.mu.Unlock()

	if renewable && ttl > 0 {
		go c.renewalLoop(ctx, token, ttl)
	}
	return nil
}

func (c *Client) loginAppRole(ctx context.Context, creds AppRoleCredentials) (token string, ttl int, renewable bool, err error) {
	path := fmt.Sprintf("/v1/auth/%s/login", creds.Mount)
	payload := map[string]interface{}{
		"role_id":   creds.RoleID,
		"secret_id": creds.SecretID,
	}
	resp, reqErr := c.do(ctx, http.MethodPost, path, payload)
	if reqErr != nil {
		return "", 0, false, fmt.Errorf("vault approle login: %w", reqErr)
	}
	defer resp.Body.Close()

	var ar authResponse
	if decErr := json.NewDecoder(resp.Body).Decode(&ar); decErr != nil {
		return "", 0, false, fmt.Errorf("vault approle decode: %w", decErr)
	}
	if len(ar.Errors) > 0 {
		return "", 0, false, fmt.Errorf("vault approle login: %s", strings.Join(ar.Errors, "; "))
	}
	if ar.Auth.ClientToken == "" {
		return "", 0, false, errors.New("vault approle: empty client_token in response")
	}
	return ar.Auth.ClientToken, ar.Auth.LeaseDuration, ar.Auth.Renewable, nil
}

// ─── Kubernetes Auth ──────────────────────────────────────────────────────────

// KubernetesCredentials holds the Kubernetes service account JWT and the
// Vault role to authenticate against.
type KubernetesCredentials struct {
	// JWT is the pod's service account token, typically from
	// /var/run/secrets/kubernetes.io/serviceaccount/token.
	JWT string
	// Role is the Vault Kubernetes auth role name.
	Role string
	// Mount is the Kubernetes auth mount path.  Defaults to "kubernetes".
	Mount string
}

// KubernetesAuthFromEnv reads K8s credentials from standard paths:
//
//	VAULT_K8S_ROLE   — Vault Kubernetes auth role
//	VAULT_K8S_MOUNT  — mount path (default: "kubernetes")
//	JWT read from /var/run/secrets/kubernetes.io/serviceaccount/token
func KubernetesAuthFromEnv() (KubernetesCredentials, error) {
	jwtPath := "/var/run/secrets/kubernetes.io/serviceaccount/token"
	jwtBytes, err := os.ReadFile(jwtPath)
	if err != nil {
		return KubernetesCredentials{}, fmt.Errorf("k8s auth: read jwt %s: %w", jwtPath, err)
	}
	mount := os.Getenv("VAULT_K8S_MOUNT")
	if mount == "" {
		mount = "kubernetes"
	}
	role := os.Getenv("VAULT_K8S_ROLE")
	if role == "" {
		return KubernetesCredentials{}, errors.New("k8s auth: VAULT_K8S_ROLE is unset")
	}
	return KubernetesCredentials{
		JWT:   strings.TrimSpace(string(jwtBytes)),
		Role:  role,
		Mount: mount,
	}, nil
}

// AuthenticateKubernetes logs in using the pod's service account JWT and
// stores the resulting Vault token.  Starts a renewal goroutine.
func (c *Client) AuthenticateKubernetes(ctx context.Context, creds KubernetesCredentials) error {
	if creds.JWT == "" || creds.Role == "" {
		return errors.New("vault k8s auth: JWT and Role are required")
	}
	if creds.Mount == "" {
		creds.Mount = "kubernetes"
	}

	path := fmt.Sprintf("/v1/auth/%s/login", creds.Mount)
	payload := map[string]interface{}{
		"jwt":  creds.JWT,
		"role": creds.Role,
	}
	resp, err := c.do(ctx, http.MethodPost, path, payload)
	if err != nil {
		return fmt.Errorf("vault k8s login: %w", err)
	}
	defer resp.Body.Close()

	var ar authResponse
	if err := json.NewDecoder(resp.Body).Decode(&ar); err != nil {
		return fmt.Errorf("vault k8s decode: %w", err)
	}
	if len(ar.Errors) > 0 {
		return fmt.Errorf("vault k8s login: %s", strings.Join(ar.Errors, "; "))
	}
	if ar.Auth.ClientToken == "" {
		return errors.New("vault k8s: empty client_token")
	}

	c.mu.Lock()
	c.cfg.Token = ar.Auth.ClientToken
	c.online = true
	c.mu.Unlock()

	if ar.Auth.Renewable && ar.Auth.LeaseDuration > 0 {
		go c.renewalLoop(ctx, ar.Auth.ClientToken, ar.Auth.LeaseDuration)
	}
	return nil
}

// ─── Token renewal ────────────────────────────────────────────────────────────

// renewalLoop renews the given token at half its TTL until ctx is cancelled.
func (c *Client) renewalLoop(ctx context.Context, token string, ttlSecs int) {
	// Renew at 50% of TTL to give headroom.
	interval := time.Duration(ttlSecs/2) * time.Second
	if interval < 10*time.Second {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			newTTL, err := c.renewToken(ctx, token)
			if err != nil {
				// Renewal failed — log and continue; the token may still be valid.
				continue
			}
			if newTTL > 0 {
				// Update interval for the new TTL.
				ticker.Reset(time.Duration(newTTL/2) * time.Second)
			}
		}
	}
}

type renewResponse struct {
	Auth struct {
		LeaseDuration int  `json:"lease_duration"`
		Renewable     bool `json:"renewable"`
	} `json:"auth"`
}

// renewToken asks Vault to renew the given token and returns the new TTL.
func (c *Client) renewToken(ctx context.Context, token string) (int, error) {
	payload := map[string]interface{}{"token": token, "increment": 0}
	resp, err := c.do(ctx, http.MethodPost, "/v1/auth/token/renew", payload)
	if err != nil {
		return 0, fmt.Errorf("vault renew: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("vault renew failed: %s", string(body))
	}
	var rr renewResponse
	if err := json.NewDecoder(resp.Body).Decode(&rr); err != nil {
		return 0, fmt.Errorf("vault renew decode: %w", err)
	}
	return rr.Auth.LeaseDuration, nil
}

// ─── ClientFromEnv ────────────────────────────────────────────────────────────

var (
	defaultClientOnce sync.Once
	defaultClient     *Client
)

// ClientFromEnv returns a singleton Vault client configured from environment
// variables.  Authentication is attempted in this order:
//
//  1. AppRole  (VAULT_ROLE_ID + VAULT_SECRET_ID)
//  2. Kubernetes service account  (running inside a pod)
//  3. Static token  (VAULT_TOKEN)
//
// Returns nil if Vault is not configured (VAULT_ADDR is unset).
func ClientFromEnv(ctx context.Context) *Client {
	addr := os.Getenv("VAULT_ADDR")
	if addr == "" {
		return nil
	}

	defaultClientOnce.Do(func() {
		cfg := DefaultConfig()
		cfg.Address = addr

		c, err := New(cfg)
		if err != nil {
			return
		}

		// Try AppRole first.
		appCreds := AppRoleAuthFromEnv()
		if appCreds.RoleID != "" && appCreds.SecretID != "" {
			if err := c.AuthenticateAppRole(ctx, appCreds); err == nil {
				defaultClient = c
				return
			}
		}

		// Try Kubernetes SA JWT.
		k8sCreds, err := KubernetesAuthFromEnv()
		if err == nil {
			if err := c.AuthenticateKubernetes(ctx, k8sCreds); err == nil {
				defaultClient = c
				return
			}
		}

		// Fall back to static VAULT_TOKEN.
		if tok := os.Getenv("VAULT_TOKEN"); tok != "" {
			c.cfg.Token = tok
			defaultClient = c
		}
	})
	return defaultClient
}

package maxar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var (
	ErrClientNotConfigured = errors.New("maxar client not configured (nil)")
)

type AuthMode int

const (
	AuthModeBearer AuthMode = iota
	AuthModeAPIKey
)

const (
	retryDefaultMaxAttempts = 4
	retryDefaultBaseDelay   = 500 * time.Millisecond
	retryDefaultMaxDelay    = 8 * time.Second
)

type Client struct {
	mu sync.RWMutex

	baseURL    string
	tokenURL   string
	httpClient *http.Client

	authMode AuthMode

	bearerToken string
	tokenExpiry time.Time

	username string
	password string

	apiKey string

	userAgent string

	retryMaxAttempts int
	retryBaseDelay   time.Duration
	retryMaxDelay    time.Duration
}

type ClientOption func(*Client)

func WithBaseURL(u string) ClientOption {
	return func(c *Client) { c.baseURL = u }
}

func WithTokenURL(u string) ClientOption {
	return func(c *Client) { c.tokenURL = u }
}

func WithHTTPClient(h *http.Client) ClientOption {
	return func(c *Client) { c.httpClient = h }
}

func WithUserAgent(ua string) ClientOption {
	return func(c *Client) { c.userAgent = ua }
}

func WithBearerAuth(username, password string) ClientOption {
	return func(c *Client) {
		c.authMode = AuthModeBearer
		c.username = username
		c.password = password
	}
}

func WithAPIKeyAuth(key string) ClientOption {
	return func(c *Client) {
		c.authMode = AuthModeAPIKey
		c.apiKey = key
	}
}

func WithRetryPolicy(maxAttempts int, baseDelay, maxDelay time.Duration) ClientOption {
	return func(c *Client) {
		if maxAttempts > 0 {
			c.retryMaxAttempts = maxAttempts
		}
		if baseDelay > 0 {
			c.retryBaseDelay = baseDelay
		}
		if maxDelay > 0 {
			c.retryMaxDelay = maxDelay
		}
	}
}

func NewClient(opts ...ClientOption) (*Client, error) {
	c := &Client{
		baseURL:   DefaultBaseURL,
		tokenURL:  DefaultTokenURL,
		authMode:  AuthModeAPIKey,
		userAgent: "sentinel-maxar-client/1.0",
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		retryMaxAttempts: retryDefaultMaxAttempts,
		retryBaseDelay:   retryDefaultBaseDelay,
		retryMaxDelay:    retryDefaultMaxDelay,
	}
	for _, o := range opts {
		o(c)
	}
	if c.authMode == AuthModeBearer && (c.username == "" || c.password == "") {
		return nil, errors.New("maxar: bearer auth requires username and password")
	}
	if c.authMode == AuthModeAPIKey && c.apiKey == "" {
		return nil, errors.New("maxar: api-key auth requires non-empty api key")
	}
	return c, nil
}

func (c *Client) BaseURL() string { return c.baseURL }
func (c *Client) AuthModeLabel() string {
	switch c.authMode {
	case AuthModeBearer:
		return "bearer"
	case AuthModeAPIKey:
		return "api-key"
	default:
		return "unknown"
	}
}

// Do is the original generic request interface used by the discovery SDK.
// Kept for backward compatibility; new code should prefer do() + typed helpers.
func (c *Client) Do(ctx context.Context, method, path string, body, out interface{}) (*http.Response, error) {
	if err := c.ensureAuth(ctx); err != nil {
		return nil, fmt.Errorf("maxar auth: %w", err)
	}
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal body: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.applyAuth(req)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("http do: %w", err)
	}
	defer func() {
		if out == nil {
			resp.Body.Close()
		}
	}()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, fmt.Errorf("maxar %s %s: status %d: %s", method, path, resp.StatusCode, string(b))
	}
	if out != nil {
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp, fmt.Errorf("decode response: %w", err)
		}
	}
	return resp, nil
}

// do executes an *http.Request with exponential backoff + retry.
// Precondition: request should already be fully constructed with auth headers
// applied (or call doAfterAuth instead).
func (c *Client) do(req *http.Request) (*http.Response, error) {
	return c.doWithRetry(req)
}

// doWithRetry is the core retry engine. Handles:
//   - Transport-level errors (connection refused, TLS errors, etc.)
//   - 429 Too Many Requests (honors Retry-After header)
//   - 502 Bad Gateway / 503 Service Unavailable / 504 Gateway Timeout
//   - Retry-After header on any status
//   - Exponential backoff: base * 2^attempt (capped at retryMaxDelay)
func (c *Client) doWithRetry(req *http.Request) (*http.Response, error) {
	maxAttempts := c.retryMaxAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var (
		lastErr    error
		lastResp   *http.Response
		attemptNum = 0
	)
	for attempt := 0; attempt < maxAttempts; attempt++ {
		attemptNum = attempt
		bodyBytes := []byte(nil)
		if req.Body != nil && req.GetBody != nil {
			rc, err := req.GetBody()
			if err != nil {
				return nil, fmt.Errorf("get body for retry: %w", err)
			}
			bodyBytes, err = io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
		}

		ctx := req.Context()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			if attempt == maxAttempts-1 {
				return nil, lastErr
			}
			// Reconstruct body if needed before retry.
			if req.Body != nil && req.GetBody != nil {
				rc, _ := req.GetBody()
				if rc != nil {
					req.Body = rc
				} else if len(bodyBytes) > 0 {
					req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
				}
			}
			if !c.sleepBackoff(ctx, attempt, 0) {
				return nil, lastErr
			}
			continue
		}

		if resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			lastResp = resp
			lastErr = fmt.Errorf("status %d", resp.StatusCode)
			retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastErr = fmt.Errorf("status %d: %s", resp.StatusCode, truncateBytes(body, 300))
			if attempt == maxAttempts-1 {
				return resp, fmt.Errorf("max retries (%d) exceeded: %w", attemptNum+1, lastErr)
			}
			// Reconstruct body
			if req.Body != nil && req.GetBody != nil {
				rc, gerr := req.GetBody()
				if gerr == nil && rc != nil {
					req.Body = rc
				} else if len(bodyBytes) > 0 {
					req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
				}
			}
			if !c.sleepBackoff(ctx, attempt, retryAfter) {
				return nil, lastErr
			}
			continue
		}

		return resp, nil
	}
	if lastResp != nil {
		return lastResp, lastErr
	}
	return nil, fmt.Errorf("max retries (%d) exceeded: %w", attemptNum+1, lastErr)
}

func (c *Client) sleepBackoff(ctx context.Context, attempt int, retryAfter time.Duration) bool {
	var delay time.Duration
	if retryAfter > 0 {
		delay = retryAfter
	} else {
		expBase := float64(c.retryBaseDelay) * math.Pow(2.0, float64(attempt))
		delay = time.Duration(expBase)
		if delay > c.retryMaxDelay {
			delay = c.retryMaxDelay
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := time.Parse(time.RFC1123, v); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}

// newAuthRequest constructs a new *http.Request with auth applied (bearer/api-key).
// Auth is refreshed lazily inside ensureAuth for bearer mode.
func (c *Client) newAuthRequest(ctx context.Context, method, urlStr string, body []byte) (*http.Request, error) {
	if err := c.ensureAuth(ctx); err != nil {
		return nil, fmt.Errorf("ensure auth: %w", err)
	}
	var rdr io.Reader
	if len(body) > 0 {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, urlStr, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	c.applyAuth(req)
	return req, nil
}

// getJSON is the canonical typed GET helper for JSON endpoints.
func (c *Client) getJSON(ctx context.Context, apiPath string, out interface{}) error {
	req, err := c.newAuthRequest(ctx, http.MethodGet, c.baseURL+apiPath, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return readHTTPError(resp, "GET "+apiPath)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode GET %s: %w", apiPath, err)
		}
	}
	return nil
}

// readHTTPError converts a non-2xx HTTP response to a descriptive error,
// preserving up to ~512 bytes of the response body for diagnostics.
func readHTTPError(resp *http.Response, context string) error {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: status %d (body unreadable: %w)", context, resp.StatusCode, err)
	}
	bodyStr := truncateBytes(body, 512)
	return fmt.Errorf("%s: status %d: %s", context, resp.StatusCode, bodyStr)
}

func truncateBytes(b []byte, max int) string {
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + fmt.Sprintf(" …[+%d bytes truncated]", len(b)-max)
}

func (c *Client) applyAuth(req *http.Request) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	switch c.authMode {
	case AuthModeBearer:
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	case AuthModeAPIKey:
		req.Header.Set("maxar-api-key", c.apiKey)
	}
}

func (c *Client) ensureAuth(ctx context.Context) error {
	if c.authMode != AuthModeBearer {
		return nil
	}
	c.mu.RLock()
	valid := c.bearerToken != "" && time.Now().Add(60*time.Second).Before(c.tokenExpiry)
	c.mu.RUnlock()
	if valid {
		return nil
	}
	return c.refreshBearerToken(ctx)
}

func (c *Client) refreshBearerToken(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	form := fmt.Sprintf(
		"grant_type=password&username=%s&password=%s&client_id=mgp",
		urlEscape(c.username), urlEscape(c.password),
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, bytes.NewBufferString(form))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("token endpoint status %d: %s", resp.StatusCode, string(b))
	}

	var tok TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return fmt.Errorf("decode token: %w", err)
	}
	if tok.AccessToken == "" {
		return errors.New("empty access token in response")
	}
	c.bearerToken = tok.AccessToken
	expSec := tok.ExpiresIn
	if expSec <= 0 {
		expSec = 300
	}
	c.tokenExpiry = time.Now().Add(time.Duration(expSec) * time.Second)
	return nil
}

func urlEscape(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isAlphaNum(c) && c != '-' && c != '_' && c != '.' && c != '~' {
			buf := make([]byte, 0, 3*len(s))
			for j := 0; j < len(s); j++ {
				cc := s[j]
				if isAlphaNum(cc) || cc == '-' || cc == '_' || cc == '.' || cc == '~' {
					buf = append(buf, cc)
				} else {
					buf = append(buf, '%')
					buf = append(buf, "0123456789ABCDEF"[cc>>4])
					buf = append(buf, "0123456789ABCDEF"[cc&0xF])
				}
			}
			return string(buf)
		}
	}
	return s
}

func isAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

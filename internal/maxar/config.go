package maxar

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	vaultclient "github.com/survetic/sentinel/internal/trust/vault"
)

const (
	EnvMaxarUsername = "MAXAR_USERNAME"
	EnvMaxarPassword = "MAXAR_PASSWORD"
	EnvMaxarAPIKey   = "MAXAR_API_KEY"
	EnvMaxarBaseURL  = "MAXAR_BASE_URL"
	EnvMaxarTokenURL = "MAXAR_TOKEN_URL"

	VaultKeyUsername = "username"
	VaultKeyPassword = "password"
	VaultKeyAPIKey   = "api_key"
	VaultKeyBaseURL  = "base_url"
	VaultKeyTokenURL = "token_url"
)

type SecretSource int

const (
	SourceNone SecretSource = iota
	SourceEnv
	SourceVault
)

func (s SecretSource) String() string {
	switch s {
	case SourceEnv:
		return "env"
	case SourceVault:
		return "vault"
	default:
		return "none"
	}
}

type ResolvedConfig struct {
	BaseURL   string
	TokenURL  string
	AuthMode  AuthMode
	Username  string
	Password  string
	APIKey    string
	Source    SecretSource
	VaultPath string
}

func NewClientFromEnv() (*Client, error) {
	cfg, err := ResolveFromEnv()
	if err != nil {
		return nil, err
	}
	return buildClientFromConfig(cfg)
}

func NewClientFromVault(ctx context.Context, vc *vaultclient.Client, vaultPath string) (*Client, ResolvedConfig, error) {
	cfg, err := ResolveFromVault(ctx, vc, vaultPath)
	if err != nil {
		return nil, ResolvedConfig{}, err
	}
	c, err := buildClientFromConfig(cfg)
	if err != nil {
		return nil, cfg, err
	}
	return c, cfg, nil
}

func NewClientFromEnvOrVault(ctx context.Context, vc *vaultclient.Client, vaultPath string) (*Client, ResolvedConfig, error) {
	if vaultPath == "" {
		vaultPath = strings.TrimPrefix(VaultSecretMountPath, "secret/data/")
	}

	cfg, envErr := ResolveFromEnv()
	if envErr == nil {
		c, err := buildClientFromConfig(cfg)
		if err != nil {
			return nil, cfg, err
		}
		return c, cfg, nil
	}

	if vc == nil {
		return nil, ResolvedConfig{}, fmt.Errorf("maxar: env incomplete (%v); vault client not provided for fallback", envErr)
	}

	cfg, vaultErr := ResolveFromVault(ctx, vc, vaultPath)
	if vaultErr != nil {
		return nil, ResolvedConfig{}, fmt.Errorf("maxar: env failed (%v); vault fallback also failed (%w)", envErr, vaultErr)
	}

	c, err := buildClientFromConfig(cfg)
	if err != nil {
		return nil, cfg, err
	}
	return c, cfg, nil
}

func ResolveFromEnv() (ResolvedConfig, error) {
	baseURL := os.Getenv(EnvMaxarBaseURL)
	tokenURL := os.Getenv(EnvMaxarTokenURL)
	username := strings.TrimSpace(os.Getenv(EnvMaxarUsername))
	password := strings.TrimSpace(os.Getenv(EnvMaxarPassword))
	apiKey := strings.TrimSpace(os.Getenv(EnvMaxarAPIKey))

	cfg := ResolvedConfig{
		BaseURL:  baseURL,
		TokenURL: tokenURL,
		Source:   SourceEnv,
	}

	hasBearer := username != "" && password != ""
	hasKey := apiKey != ""

	switch {
	case hasBearer:
		cfg.AuthMode = AuthModeBearer
		cfg.Username = username
		cfg.Password = password
	case hasKey:
		cfg.AuthMode = AuthModeAPIKey
		cfg.APIKey = apiKey
	default:
		return ResolvedConfig{}, errors.New("maxar: configure either MAXAR_USERNAME+MAXAR_PASSWORD (bearer) or MAXAR_API_KEY (api-key)")
	}

	return cfg, nil
}

func ResolveFromVault(ctx context.Context, vc *vaultclient.Client, vaultPath string) (ResolvedConfig, error) {
	if vc == nil {
		return ResolvedConfig{}, errors.New("maxar: vault client required for vault resolution")
	}
	if vaultPath == "" {
		vaultPath = strings.TrimPrefix(VaultSecretMountPath, "secret/data/")
	}

	ctx2, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	secret, err := vc.ReadSecret(ctx2, vaultPath)
	if err != nil {
		return ResolvedConfig{}, fmt.Errorf("maxar: vault read %s: %w", vaultPath, err)
	}

	data := secret.Data
	cfg := ResolvedConfig{
		BaseURL:   data[VaultKeyBaseURL],
		TokenURL:  data[VaultKeyTokenURL],
		Source:    SourceVault,
		VaultPath: vaultPath,
	}

	username := strings.TrimSpace(data[VaultKeyUsername])
	password := strings.TrimSpace(data[VaultKeyPassword])
	apiKey := strings.TrimSpace(data[VaultKeyAPIKey])

	hasBearer := username != "" && password != ""
	hasKey := apiKey != ""

	switch {
	case hasBearer:
		cfg.AuthMode = AuthModeBearer
		cfg.Username = username
		cfg.Password = password
	case hasKey:
		cfg.AuthMode = AuthModeAPIKey
		cfg.APIKey = apiKey
	default:
		return ResolvedConfig{}, fmt.Errorf("maxar: vault path %s missing both bearer (username/password) and api_key fields", vaultPath)
	}

	return cfg, nil
}

func buildClientFromConfig(cfg ResolvedConfig) (*Client, error) {
	var opts []ClientOption
	if cfg.BaseURL != "" {
		opts = append(opts, WithBaseURL(cfg.BaseURL))
	}
	if cfg.TokenURL != "" {
		opts = append(opts, WithTokenURL(cfg.TokenURL))
	}
	switch cfg.AuthMode {
	case AuthModeBearer:
		opts = append(opts, WithBearerAuth(cfg.Username, cfg.Password))
	case AuthModeAPIKey:
		opts = append(opts, WithAPIKeyAuth(cfg.APIKey))
	}
	return NewClient(opts...)
}

func IsConfigured() bool {
	u := strings.TrimSpace(os.Getenv(EnvMaxarUsername))
	p := strings.TrimSpace(os.Getenv(EnvMaxarPassword))
	k := strings.TrimSpace(os.Getenv(EnvMaxarAPIKey))
	return (u != "" && p != "") || k != ""
}

func IsConfiguredWithVault(ctx context.Context, vc *vaultclient.Client, vaultPath string) (bool, SecretSource) {
	if IsConfigured() {
		return true, SourceEnv
	}
	if vc == nil {
		return false, SourceNone
	}
	if _, err := ResolveFromVault(ctx, vc, vaultPath); err == nil {
		return true, SourceVault
	}
	return false, SourceNone
}

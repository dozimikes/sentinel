// Package auth implements JWT-based authentication and RBAC authorisation.
package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claims is the JWT payload used for BOTH access and refresh tokens.
// Embedding the full user identity in the refresh token means the server can
// issue a new access token without a database round-trip on every refresh.
type Claims struct {
	UserID   int64  `json:"uid"`
	Username string `json:"sub"`
	Role     string `json:"role"`
	// TokenKind distinguishes access tokens from refresh tokens so the server
	// can reject a refresh token presented as an access token and vice-versa.
	TokenKind string `json:"kind"` // "access" | "refresh"
	jwt.RegisteredClaims
}

const (
	kindAccess  = "access"
	kindRefresh = "refresh"
)

// TokenPair holds an access token and its accompanying refresh token.
type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// JWTService handles token issuance and validation.
type JWTService struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
}

// NewJWTService creates a JWTService. secret must be at least 32 bytes.
func NewJWTService(secret string, accessTTL, refreshTTL time.Duration) (*JWTService, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("jwt: secret must be at least 32 bytes, got %d", len(secret))
	}
	return &JWTService{
		secret:     []byte(secret),
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
	}, nil
}

// IssueTokenPair mints a new access + refresh token pair.
func (s *JWTService) IssueTokenPair(userID int64, username, role string) (*TokenPair, error) {
	now := time.Now()

	access, err := s.sign(Claims{
		UserID:    userID,
		Username:  username,
		Role:      role,
		TokenKind: kindAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.accessTTL)),
			Issuer:    "sentinel-cctv",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("jwt: sign access token: %w", err)
	}

	refresh, err := s.sign(Claims{
		UserID:    userID,
		Username:  username,
		Role:      role,
		TokenKind: kindRefresh,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.refreshTTL)),
			Issuer:    "sentinel-cctv",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("jwt: sign refresh token: %w", err)
	}

	return &TokenPair{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAt:    now.Add(s.accessTTL),
	}, nil
}

// Validate parses and validates an access token.
// Returns an error if the token is a refresh token — callers must not
// accept refresh tokens as authentication credentials.
func (s *JWTService) Validate(tokenStr string) (*Claims, error) {
	claims, err := s.parse(tokenStr)
	if err != nil {
		return nil, err
	}
	if claims.TokenKind != kindAccess {
		return nil, fmt.Errorf("jwt: token kind %q is not an access token", claims.TokenKind)
	}
	return claims, nil
}

// ValidateRefresh parses and validates a refresh token.
// Returns the full Claims so the caller can issue a new access token without
// a database round-trip.
func (s *JWTService) ValidateRefresh(tokenStr string) (*Claims, error) {
	claims, err := s.parse(tokenStr)
	if err != nil {
		return nil, err
	}
	if claims.TokenKind != kindRefresh {
		return nil, fmt.Errorf("jwt: token kind %q is not a refresh token", claims.TokenKind)
	}
	return claims, nil
}

// RefreshAccessToken validates a refresh token and issues a new access token
// (with the same TTL), without touching the database.
func (s *JWTService) RefreshAccessToken(refreshToken string) (*TokenPair, error) {
	claims, err := s.ValidateRefresh(refreshToken)
	if err != nil {
		return nil, fmt.Errorf("jwt: refresh: %w", err)
	}
	return s.IssueTokenPair(claims.UserID, claims.Username, claims.Role)
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func (s *JWTService) sign(claims Claims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}

func (s *JWTService) parse(tokenStr string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(
		tokenStr,
		&Claims{},
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("jwt: unexpected signing method %v", t.Header["alg"])
			}
			return s.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil {
		return nil, fmt.Errorf("jwt: parse: %w", err)
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("jwt: invalid token")
	}
	return claims, nil
}

// ---------------------------------------------------------------------------
// Context helpers
// ---------------------------------------------------------------------------

type contextKey string

const claimsKey contextKey = "jwt_claims"

// WithClaims stores claims in the request context.
func WithClaims(ctx context.Context, claims *Claims) context.Context {
	return context.WithValue(ctx, claimsKey, claims)
}

// ClaimsFromContext retrieves claims from the request context.
func ClaimsFromContext(ctx context.Context) *Claims {
	c, _ := ctx.Value(claimsKey).(*Claims)
	return c
}

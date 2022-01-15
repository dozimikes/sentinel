package auth

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
)

var (
	JWTSecretKey = []byte("NIGERIA_COMMAND_SECURE_KEY_2026_PRODUCTION")

	ErrExpiredToken     = errors.New("token has expired")
	ErrUnauthorizedRole = errors.New("insufficient tactical clearance")
	ErrInvalidSignature = errors.New("cryptographic signature mismatch")
)

type TacticalRole string

const (
	RoleCommander TacticalRole = "ROLE_COMMANDER"
	RoleOperator  TacticalRole = "ROLE_OPERATOR"
	RoleSensor    TacticalRole = "ROLE_SENSOR_NODE"
)

// TacticalClaims defines authenticated metadata within token payload
type TacticalClaims struct {
	OperatorID string       `json:"operator_id"`
	Role       TacticalRole `json:"role"`
	Clearance  int          `json:"clearance_level"` // 1-5 tactical rating
	jwt.RegisteredClaims
}

// GenerateToken creates an authenticated JWT for tactical command operators
func GenerateToken(operatorID string, role TacticalRole, clearance int, ttl time.Duration) (string, error) {
	claims := TacticalClaims{
		OperatorID: operatorID,
		Role:       role,
		Clearance:  clearance,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "sentinel.command.ng",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(JWTSecretKey)
}

// ValidateToken parses and cryptographically verifies token integrity
func ValidateToken(tokenString string) (*TacticalClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &TacticalClaims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing algorithm: %v", t.Header["alg"])
		}
		return JWTSecretKey, nil
	})

	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*TacticalClaims); ok && token.Valid {
		return claims, nil
	}

	return nil, ErrInvalidSignature
}

// WSAuthUpgrader configures websocket upgrades with subprotocol negotiation
var WSAuthUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Configurable for command origin lockdown
	},
	Subprotocols: []string{"jwt"},
}

// AuthenticateWSConnection extracts and verifies JWT from headers, subprotocols, or query parameters
func AuthenticateWSConnection(w http.ResponseWriter, r *http.Request) (*websocket.Conn, *TacticalClaims, error) {
	var rawToken string

	// 1. Check Subprotocols: Sec-WebSocket-Protocol (jwt, <token>)
	protocols := websocket.Subprotocols(r)
	for i, proto := range protocols {
		if proto == "jwt" && i+1 < len(protocols) {
			rawToken = protocols[i+1]
			break
		}
	}

	// 2. Query parameter fallback: ?token=<token>
	if rawToken == "" {
		rawToken = r.URL.Query().Get("token")
	}

	// 3. Authorization Bearer header fallback
	if rawToken == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			rawToken = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if rawToken == "" {
		http.Error(w, "Missing authentication token", http.StatusUnauthorized)
		return nil, nil, errors.New("no auth token provided")
	}

	claims, err := ValidateToken(rawToken)
	if err != nil {
		http.Error(w, "Invalid or expired tactical credentials", http.StatusForbidden)
		return nil, nil, err
	}

	// Upgrade protocol with matching selected subprotocol
	conn, err := WSAuthUpgrader.Upgrade(w, r, http.Header{
		"Sec-WebSocket-Protocol": []string{"jwt"},
	})
	if err != nil {
		return nil, nil, err
	}

	return conn, claims, nil
}

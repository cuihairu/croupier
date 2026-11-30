package jwtutil

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

// MachineTokenType is the tokenType claim value for restricted machine identities. It separates
// machine JWTs from admin JWTs (Claims, no such field) under the same HMAC secret: machine tokens
// can only be used at registered machine endpoints, not as admin identities.
const MachineTokenType = "agent-sync"

// MachineTokenHeader is the dedicated request header the Agent puller uses to send
// restricted machine identity tokens. It is kept separate from the admin Authorization: Bearer
// header so the two token types cannot impersonate each other.
const MachineTokenHeader = "X-Croupier-Agent-Token"

// machineIdentityKey is the request-context key for machine identity. An unexported
// key type avoids collisions with string keys.
type machineIdentityKeyType struct{}

var machineIdentityKey = machineIdentityKeyType{}

// WithMachineIdentity puts the machine identity into the request context (called after middleware auth succeeds).
func WithMachineIdentity(ctx context.Context, claims *MachineClaims) context.Context {
	return context.WithValue(ctx, machineIdentityKey, claims)
}

// MachineIdentityFrom retrieves the machine identity from the request context; returns false
// when there is no machine identity (admin/public).
func MachineIdentityFrom(ctx context.Context) (*MachineClaims, bool) {
	claims, ok := ctx.Value(machineIdentityKey).(*MachineClaims)
	return claims, ok
}

// MachineClaims is the JWT claim set for Agent restricted machine identities: bound to a single agentID and
// its scope (gameId|env). It is signed with the same HMAC secret as admin JWTs, but tokenType
// discrimination + path allowlist prevent machine tokens from reaching the admin plane.
type MachineClaims struct {
	TokenType string `json:"tokenType"`
	AgentID   string `json:"agentId"`
	GameID    string `json:"gameId"`
	Env       string `json:"env"`
	jwt.RegisteredClaims
}

// SignMachine issues a restricted machine identity token. ttl<=0 defaults to 30 days; a zero
// issuedAt defaults to the current UTC time. The returned token is bound to agentID and scope
// (gameID|env) and can only access registered machine endpoints.
func SignMachine(secret, agentID, gameID, env string, ttl time.Duration, issuedAt time.Time) (string, error) {
	if secret == "" {
		return "", errors.New("jwt secret is empty")
	}
	if agentID == "" {
		return "", errors.New("agent id is required")
	}
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}
	if issuedAt.IsZero() {
		issuedAt = time.Now().UTC()
	}
	claims := MachineClaims{
		TokenType: MachineTokenType,
		AgentID:   agentID,
		GameID:    gameID,
		Env:       env,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   agentID,
			IssuedAt:  jwt.NewNumericDate(issuedAt),
			ExpiresAt: jwt.NewNumericDate(issuedAt.Add(ttl)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// ParseMachine validates and parses a restricted machine identity token. Only HS256 signatures with
// tokenType=="agent-sync" are accepted (admin JWTs lack the field and fail here).
func ParseMachine(tokenStr, secret string) (*MachineClaims, error) {
	if secret == "" {
		return nil, errors.New("jwt secret is empty")
	}
	claims := &MachineClaims{}
	parsed, err := parseWithClaims(tokenStr, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %T", token.Method)
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	if !parsed.Valid {
		return nil, errors.New("invalid token")
	}
	if claims.TokenType != MachineTokenType {
		return nil, errors.New("not a machine token")
	}
	if claims.AgentID == "" {
		return nil, errors.New("machine token missing agent id")
	}
	return claims, nil
}

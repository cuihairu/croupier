package jwtutil

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

// Claims represents the JWT claims we issue/parse.
type Claims struct {
	Username string   `json:"username"`
	Roles    []string `json:"roles"`
	AdminID  uint     `json:"adminId"`
	// TokenVersion corresponds to admins.token_version; the middleware rejects a mismatch,
	// so changing the password, disabling the account, or logging out immediately invalidates
	// old tokens. Old tokens (without this field) parse as 0, matching the initial DB version 0.
	TokenVersion int `json:"tokenVersion"`
	// TokenType declares the token purpose (AUD-052): "" = existing access (legacy tokens have no
	// such field, parsing as empty with unchanged behavior - staged compatibility), "access" = short-lived access,
	// "refresh" = refresh token. Refresh tokens must not be used as API access credentials; Parse rejects them.
	TokenType string `json:"typ,omitempty"`
	jwt.RegisteredClaims
}

// tokenTTL is the 24h access token issued by the legacy path (Sign): existing
// clients without refresh tokens (Flutter mobile, old web sessions) behave exactly as before AUD-052.
const tokenTTL = 24 * time.Hour

// AccessTokenTTL is the access token lifetime for sessions with refresh tokens enabled:
// short-lived + refresh rotation, shrinking the leak window from 24h to 2h.
const AccessTokenTTL = 2 * time.Hour

// RefreshTokenTTL is the absolute lifetime of a refresh token; a token issued on exchange gets its
// own 7-day window (rolling reset), with no sliding renewal - long-idle sessions expire naturally.
const RefreshTokenTTL = 7 * 24 * time.Hour

const (
	// TokenTypeAccess is written into newly issued access tokens; on the parsing side the empty
	// string is equivalent to "access" (legacy tokens carry no typ field).
	TokenTypeAccess = "access"
	// TokenTypeRefresh marks refresh tokens; allowed only on the /auth/refresh exchange path.
	TokenTypeRefresh = "refresh"
)

// ErrRefreshTokenRejected means a refresh token was used on an API access path (Authorization
// Bearer). The refresh token surface is only /auth/refresh; the middleware rejects via Parse uniformly.
var ErrRefreshTokenRejected = errors.New("refresh token cannot be used as access token")

// parseWithClaims is the injection seam for JWT parsing (production implementation is jwt.ParseWithClaims).
// golang-jwt/v4 always sets token.Valid = true when validation passes (err == nil), so the
// "!parsed.Valid && err == nil" branch in Parse is reachable only via test injection.
var parseWithClaims = jwt.ParseWithClaims

// Sign issues a JWT for the provided user/roles using the shared secret.
// tokenVersion should take the current admins.token_version value at signing time.
//
// Since AUD-052, Sign is the legacy signing path: a 24h single token, no typ claim, so existing
// clients without refresh tokens (login requests without useRefresh) behave completely unchanged.
func Sign(secret string, username string, roles []string, adminID uint, tokenVersion int, issuedAt time.Time) (string, error) {
	return signClaims(secret, Claims{
		Username:     username,
		Roles:        roles,
		AdminID:      adminID,
		TokenVersion: tokenVersion,
	}, tokenTTL, issuedAt)
}

// SignAccess issues a short-lived access token (typ=access, 2h) for sessions
// that opted into refresh rotation (AUD-052).
func SignAccess(secret string, username string, roles []string, adminID uint, tokenVersion int, issuedAt time.Time) (string, error) {
	return signClaims(secret, Claims{
		Username:     username,
		Roles:        roles,
		AdminID:      adminID,
		TokenVersion: tokenVersion,
		TokenType:    TokenTypeAccess,
	}, AccessTokenTTL, issuedAt)
}

// SignRefresh issues a refresh token (typ=refresh, 7d, AUD-052). Refresh tokens carry
// no roles: the latest roles are reloaded from the admins row on exchange, avoiding stale authorization
// being rolled forward. jti is 16 random bytes: NumericDate has only second precision, so two
// signings for the same account within one second (login + immediate exchange) would produce byte-identical
// tokens without jti - colliding with the unique hash index, and the two "different" tokens would actually be the same, breaking one-time semantics.
func SignRefresh(secret string, username string, adminID uint, tokenVersion int, issuedAt time.Time) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate refresh jti: %w", err)
	}
	return signClaims(secret, Claims{
		Username:     username,
		AdminID:      adminID,
		TokenVersion: tokenVersion,
		TokenType:    TokenTypeRefresh,
		RegisteredClaims: jwt.RegisteredClaims{
			ID: hex.EncodeToString(buf),
		},
	}, RefreshTokenTTL, issuedAt)
}

// signClaims is the unified signing entry: same HMAC secret, same Claims struct, differing only in TTL
// and typ; RegisteredClaims fields preset in claims (such as the refresh token's jti) are preserved.
func signClaims(secret string, claims Claims, ttl time.Duration, issuedAt time.Time) (string, error) {
	if secret == "" {
		return "", errors.New("jwt secret is empty")
	}
	if issuedAt.IsZero() {
		issuedAt = time.Now().UTC()
	}
	if claims.Subject == "" {
		claims.Subject = claims.Username
	}
	claims.IssuedAt = jwt.NewNumericDate(issuedAt)
	claims.ExpiresAt = jwt.NewNumericDate(issuedAt.Add(ttl))
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// Parse validates and parses a JWT returning our structured claims.
// Refresh tokens are rejected here: every auth middleware and WebSocket upgrade path goes through Parse,
// so typ=refresh tokens cannot serve as access credentials (AUD-052 permission-surface tightening).
func Parse(tokenStr, secret string) (*Claims, error) {
	claims, err := parseRaw(tokenStr, secret)
	if err != nil {
		return nil, err
	}
	if claims.TokenType == TokenTypeRefresh {
		return nil, ErrRefreshTokenRejected
	}
	return claims, nil
}

// ParseRefresh parses a refresh token, rejecting anything that is not one
// (access/legacy tokens sent to the exchange endpoint are rejected the same way; both directions are closed off).
func ParseRefresh(tokenStr, secret string) (*Claims, error) {
	claims, err := parseRaw(tokenStr, secret)
	if err != nil {
		return nil, err
	}
	if claims.TokenType != TokenTypeRefresh {
		return nil, errors.New("token is not a refresh token")
	}
	return claims, nil
}

func parseRaw(tokenStr, secret string) (*Claims, error) {
	if secret == "" {
		return nil, errors.New("jwt secret is empty")
	}

	claims := &Claims{}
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
	return claims, nil
}

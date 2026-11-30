package jwtutil

// AUD-052 token-type tests for refresh token rotation:
// - TTL and typ claims of SignAccess / SignRefresh
// - Parse (unified entry point of the API access path) rejects typ=refresh, allows legacy (no typ)
//   and typ=access
// - ParseRefresh (exchange endpoint only) rejects access/legacy tokens in reverse
// Permission surface sealed both ways: refresh tokens cannot buy API access, access tokens cannot enter the exchange endpoint.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignAccessClaimsAndTTL(t *testing.T) {
	secret := "aud052-access-secret"
	issuedAt := time.Now().UTC().Add(-time.Minute)

	token, err := SignAccess(secret, "alice", []string{"admin"}, 42, 3, issuedAt)
	require.NoError(t, err)
	claims, err := Parse(token, secret)
	require.NoError(t, err)
	assert.Equal(t, "alice", claims.Username)
	assert.Equal(t, []string{"admin"}, claims.Roles)
	assert.Equal(t, uint(42), claims.AdminID)
	assert.Equal(t, 3, claims.TokenVersion)
	assert.Equal(t, TokenTypeAccess, claims.TokenType)
	// TTL ~= AccessTokenTTL (2h): second-level clock quantization error is allowed.
	span := claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time)
	assert.Equal(t, AccessTokenTTL, span)
}

func TestSignRefreshClaimsAndTTL(t *testing.T) {
	secret := "aud052-refresh-secret"
	issuedAt := time.Now().UTC().Add(-time.Minute)

	token, err := SignRefresh(secret, "alice", 42, 3, issuedAt)
	require.NoError(t, err)
	claims, err := ParseRefresh(token, secret)
	require.NoError(t, err)
	assert.Equal(t, "alice", claims.Username)
	assert.Equal(t, uint(42), claims.AdminID)
	assert.Equal(t, TokenTypeRefresh, claims.TokenType)
	// Refresh tokens carry no roles: the latest roles are reloaded from the admins row at exchange time.
	assert.Empty(t, claims.Roles)
	span := claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time)
	assert.Equal(t, RefreshTokenTTL, span)
}

// The access path rejects refresh tokens: all middleware/auth paths go through Parse, which rejects
// typ=refresh unconditionally (the landing point of AUD-052 permission-surface tightening).
func TestParseRejectsRefreshToken(t *testing.T) {
	secret := "aud052-cross-secret"
	refresh, err := SignRefresh(secret, "alice", 42, 0, time.Now())
	require.NoError(t, err)

	_, err = Parse(refresh, secret)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRefreshTokenRejected)
}

// Both legacy (Sign, no typ) and typ=access tokens are allowed on the access path:
// existing clients and new access tokens stay compatible.
func TestParseAcceptsLegacyAndAccessTokens(t *testing.T) {
	secret := "aud052-legacy-secret"

	legacy, err := Sign(secret, "alice", []string{"admin"}, 42, 0, time.Now())
	require.NoError(t, err)
	claims, err := Parse(legacy, secret)
	require.NoError(t, err)
	assert.Empty(t, claims.TokenType)

	access, err := SignAccess(secret, "alice", nil, 42, 0, time.Now())
	require.NoError(t, err)
	_, err = Parse(access, secret)
	require.NoError(t, err)
}

// The exchange endpoint rejects in reverse: access and legacy tokens cannot be used as refresh tokens.
func TestParseRefreshRejectsAccessAndLegacyTokens(t *testing.T) {
	secret := "aud052-reverse-secret"

	access, err := SignAccess(secret, "alice", nil, 42, 0, time.Now())
	require.NoError(t, err)
	_, err = ParseRefresh(access, secret)
	assert.Error(t, err, "access token must not be exchangeable as refresh token")

	legacy, err := Sign(secret, "alice", nil, 42, 0, time.Now())
	require.NoError(t, err)
	_, err = ParseRefresh(legacy, secret)
	assert.Error(t, err, "legacy token must not be exchangeable as refresh token")
}

// Two issuances within the same second (login + immediate exchange) must not produce identical tokens: NumericDate only
// has second-level precision, so the random jti guarantees byte-level uniqueness (prerequisite for the hash unique index + one-time semantics).
func TestSignRefreshUniqueWithinSameSecond(t *testing.T) {
	secret := "aud052-jti-secret"
	issuedAt := time.Now().UTC()

	a, err := SignRefresh(secret, "alice", 42, 0, issuedAt)
	require.NoError(t, err)
	b, err := SignRefresh(secret, "alice", 42, 0, issuedAt)
	require.NoError(t, err)
	assert.NotEqual(t, a, b, "同秒签发的两枚刷新令牌必须字节级不同")

	claims, err := ParseRefresh(a, secret)
	require.NoError(t, err)
	assert.NotEmpty(t, claims.ID, "刷新令牌必须带 jti")
}

package jwtutil

// Additional tests for machine_token.go: both arms of the machine identity context key,
// SignMachine's zero-issuedAt fallback arm, and ParseMachine's rejection arms for empty
// secret / non-HMAC signing method / invalid flag (seam injection; golang-jwt/v4 always sets
// Valid=true on successful validation) / missing agentId.
//
// Honest skips: none.

import (
	"context"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMachineIdentityContextRoundTrip(t *testing.T) {
	// No machine identity -> false
	_, ok := MachineIdentityFrom(context.Background())
	assert.False(t, ok)

	claims := &MachineClaims{TokenType: MachineTokenType, AgentID: "agent-ctx"}
	ctx := WithMachineIdentity(context.Background(), claims)
	got, ok := MachineIdentityFrom(ctx)
	require.True(t, ok)
	require.Same(t, claims, got)
}

// Zero issuedAt -> current UTC; ttl<=0 -> default 30 days.
func TestSignMachineZeroIssuedAtFallsBackToNow(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	token, err := SignMachine("secret", "agent-1", "game", "prod", 0, time.Time{})
	require.NoError(t, err)

	claims, err := ParseMachine(token, "secret")
	require.NoError(t, err)
	require.NotNil(t, claims.IssuedAt)
	require.False(t, claims.IssuedAt.Time.Before(before))
	require.True(t, claims.IssuedAt.Time.Equal(claims.ExpiresAt.Add(-30*24*time.Hour)))
}

func TestParseMachineRejectionArms(t *testing.T) {
	// Empty secret
	_, err := ParseMachine("token", "")
	require.EqualError(t, err, "jwt secret is empty")

	// Non-HMAC signing method (alg=none)
	noneToken := jwt.NewWithClaims(jwt.SigningMethodNone, &MachineClaims{
		TokenType: MachineTokenType, AgentID: "agent-1",
	})
	noneStr, err := noneToken.SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)
	_, err = ParseMachine(noneStr, "secret")
	require.ErrorContains(t, err, "unexpected signing method")

	// tokenType is machine but agentId is missing (SignMachine rejects an empty agentID,
	// so the claims must be built by hand)
	noAgent := jwt.NewWithClaims(jwt.SigningMethodHS256, &MachineClaims{
		TokenType: MachineTokenType,
	})
	noAgentStr, err := noAgent.SignedString([]byte("secret"))
	require.NoError(t, err)
	_, err = ParseMachine(noAgentStr, "secret")
	require.EqualError(t, err, "machine token missing agent id")
}

// golang-jwt/v4 always sets token.Valid = true when validation succeeds (err == nil),
// so ParseMachine's "!parsed.Valid" branch is only reachable via seam injection (same as Parse).
func TestParseMachine_InvalidTokenFlagWithoutError(t *testing.T) {
	orig := parseWithClaims
	parseWithClaims = func(tokenString string, claims jwt.Claims, keyFunc jwt.Keyfunc, options ...jwt.ParserOption) (*jwt.Token, error) {
		return &jwt.Token{Raw: tokenString, Claims: claims, Valid: false}, nil
	}
	t.Cleanup(func() { parseWithClaims = orig })

	_, err := ParseMachine("header.payload.signature", "secret")
	require.Error(t, err, "invalid token flag must surface as error")
	assert.Equal(t, "invalid token", err.Error())
}

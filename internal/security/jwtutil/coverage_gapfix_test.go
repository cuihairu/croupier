package jwtutil

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// When golang-jwt/v4 validation passes (err == nil) it always sets token.Valid = true, so
// Parse's "!parsed.Valid" branch is only reachable by injecting (nil-error, invalid) via the seam.
func TestParse_InvalidTokenFlagWithoutError(t *testing.T) {
	orig := parseWithClaims
	parseWithClaims = func(tokenString string, claims jwt.Claims, keyFunc jwt.Keyfunc, options ...jwt.ParserOption) (*jwt.Token, error) {
		return &jwt.Token{Raw: tokenString, Claims: claims, Valid: false}, nil
	}
	t.Cleanup(func() { parseWithClaims = orig })

	claims, err := Parse("header.payload.signature", "secret")
	require.Error(t, err, "invalid token flag must surface as error")
	assert.Nil(t, claims)
	assert.Equal(t, "invalid token", err.Error())
}

// After the seam is restored, Parse must regain its real signing/verification behavior.
func TestParse_SeamRestoredAfterInjection(t *testing.T) {
	orig := parseWithClaims
	parseWithClaims = func(tokenString string, claims jwt.Claims, keyFunc jwt.Keyfunc, options ...jwt.ParserOption) (*jwt.Token, error) {
		return &jwt.Token{Raw: tokenString, Claims: claims, Valid: false}, nil
	}
	t.Cleanup(func() { parseWithClaims = orig })

	if _, err := Parse("whatever", "secret"); err == nil {
		t.Fatal("injected seam should fail parse")
	}

	parseWithClaims = orig

	token, err := Sign("secret", "u", []string{"admin"}, 1, 1, time.Now())
	require.NoError(t, err)
	claims, err := Parse(token, "secret")
	require.NoError(t, err)
	assert.Equal(t, "u", claims.Username)
}

// Real-path sanity: a bad token / wrong secret still errors via the jwt library (non-seam path).
func TestParse_RealLibraryErrorsUntouched(t *testing.T) {
	_, err := Parse("not-a-jwt", "secret")
	require.Error(t, err)

	token, err := Sign("secret-a", "u", []string{"admin"}, 1, 0, time.Now())
	require.NoError(t, err)
	_, err = Parse(token, "secret-b")
	require.Error(t, err, "wrong secret must fail signature verification")
}

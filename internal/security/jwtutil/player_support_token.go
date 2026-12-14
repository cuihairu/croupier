package jwtutil

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

// AUD-041 (player-ticket identity, accepted 2026-12-15): the game-issued
// player-support token. The game server signs this short-lived HS256 token
// after its own player login; croupier only verifies it. This is NOT platform
// player authentication — the token proves "the game vouches for this player,
// recently", and is scoped exclusively to the public support-ticket surface.
const (
	// PlayerSupportAudience is the aud claim every support token must carry,
	// so a support token cannot be replayed as an admin/agent credential and
	// other token families cannot be replayed here either.
	PlayerSupportAudience = "support"
	// PlayerSupportMaxTTL bounds the token's lifetime to 15 minutes.
	PlayerSupportMaxTTL = 15 * time.Minute
	// PlayerSupportTokenHeader is the dedicated request header, kept separate
	// from the admin Authorization: Bearer channel.
	PlayerSupportTokenHeader = "X-Player-Support-Token"
)

// PlayerSupportClaims is the JWT claim set of a player-support token.
// PlayerID/GameID/Env identify the player and its scope; KeyID selects the
// secret version during rotation (current + previous both verify).
type PlayerSupportClaims struct {
	PlayerID string `json:"playerId"`
	GameID   string `json:"gameId"`
	Env      string `json:"env"`
	KeyID    int    `json:"kid"`
	jwt.RegisteredClaims
}

// SignPlayerSupport issues a player-support token. The game server calls its
// own equivalent after player login (the claims shape is the contract; any
// HS256 JWT library works). ttl<=0 defaults to the 15-minute maximum, and
// longer values are clamped to it. issuedAt zero means now (UTC).
func SignPlayerSupport(secret, playerID, gameID, env string, keyID int, ttl time.Duration, issuedAt time.Time) (string, error) {
	if secret == "" {
		return "", errors.New("player support secret is empty")
	}
	if playerID == "" || gameID == "" || env == "" {
		return "", errors.New("playerId/gameId/env are required")
	}
	if ttl <= 0 || ttl > PlayerSupportMaxTTL {
		ttl = PlayerSupportMaxTTL
	}
	if issuedAt.IsZero() {
		issuedAt = time.Now().UTC()
	}
	claims := PlayerSupportClaims{
		PlayerID: playerID,
		GameID:   gameID,
		Env:      env,
		KeyID:    keyID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   playerID,
			Audience:  jwt.ClaimStrings{PlayerSupportAudience},
			IssuedAt:  jwt.NewNumericDate(issuedAt),
			ExpiresAt: jwt.NewNumericDate(issuedAt.Add(ttl)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// ParsePlayerSupport verifies a player-support token against the given secret
// versions (current first, then previous during the rotation overlap). Only
// HS256 signatures with aud="support" and a non-empty playerId/gameId/env are
// accepted; expired or wrongly-signed tokens return an error.
func ParsePlayerSupport(tokenStr string, secrets ...string) (*PlayerSupportClaims, error) {
	var lastErr error
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		claims, err := parsePlayerSupportWith(tokenStr, secret)
		if err == nil {
			return claims, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no player support secret configured")
	}
	return nil, lastErr
}

// ParsePlayerSupportUnverified decodes the claims WITHOUT verifying the
// signature or expiry. Its only purpose is to route a request to the right
// game's secret registry; the returned claims must never be trusted for
// identity until ParsePlayerSupport succeeds.
func ParsePlayerSupportUnverified(tokenStr string) (*PlayerSupportClaims, error) {
	claims := &PlayerSupportClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(tokenStr, claims); err != nil {
		return nil, err
	}
	return claims, nil
}

func parsePlayerSupportWith(tokenStr, secret string) (*PlayerSupportClaims, error) {
	if secret == "" {
		return nil, errors.New("player support secret is empty")
	}
	claims := &PlayerSupportClaims{}
	parsed, err := parseWithClaims(tokenStr, claims, func(token *jwt.Token) (interface{}, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method (HS256 required)")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	if !parsed.Valid {
		return nil, errors.New("invalid player support token")
	}
	// Audience gate: only aud="support" is accepted on this surface.
	if !claims.VerifyAudience(PlayerSupportAudience, true) {
		return nil, errors.New("player support token has wrong audience")
	}
	if claims.PlayerID == "" || claims.GameID == "" || claims.Env == "" {
		return nil, errors.New("player support token missing playerId/gameId/env")
	}
	return claims, nil
}

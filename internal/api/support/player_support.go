package support

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
)

// AUD-041 player-support-token gate (accepted 2026-12-15).
//
// Both public support-ticket endpoints require a game-issued HS256
// player-support token. Identity comes from the token claims only: the
// submitted playerId (body or query) is never an identity source, and a
// query gameId/env that conflicts with the claims is refused with 403.
// There is no anonymous ticket path in v1.

// playerSupportToken extracts the token from the dedicated header or the
// Authorization: Bearer channel (SDK convenience).
func playerSupportToken(c *gin.Context) string {
	if v := strings.TrimSpace(c.GetHeader(jwtutil.PlayerSupportTokenHeader)); v != "" {
		return v
	}
	auth := strings.TrimSpace(c.GetHeader("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[len("bearer "):])
	}
	return ""
}

// resolvePlayerSupport verifies the token against the game's registered
// secret versions and enforces that any explicitly submitted scope matches
// the claims. Returns the verified claims or a 401/403 CodeError.
func (h *PlayerHandler) resolvePlayerSupport(c *gin.Context) (*jwtutil.PlayerSupportClaims, error) {
	token := playerSupportToken(c)
	if token == "" {
		return nil, errorx.NewUnauthorized("需要 player-support-token")
	}
	if h.svcCtx == nil || h.svcCtx.GameModel == nil {
		return nil, errorx.NewUnauthorized("player-support-token 校验未配置")
	}

	// First decode without a secret to learn which game signed it, then verify
	// with that game's registered secret versions. An unverifiable token is a
	// 401, never a 500.
	claims, err := jwtutil.ParsePlayerSupportUnverified(token)
	if err != nil || claims.GameID == "" || claims.PlayerID == "" {
		return nil, errorx.NewUnauthorized("player-support-token 无效")
	}
	game, err := h.svcCtx.GameModel.FindByGameIDString(c.Request.Context(), claims.GameID)
	if err != nil || game == nil {
		return nil, errorx.NewUnauthorized("player-support-token 对应的游戏不存在")
	}
	if strings.TrimSpace(game.SupportSecret) == "" && strings.TrimSpace(game.SupportSecretPrevious) == "" {
		return nil, errorx.NewUnauthorized("该游戏未配置 player-support-token 签发密钥")
	}

	verified, err := jwtutil.ParsePlayerSupport(token, game.SupportSecret, game.SupportSecretPrevious)
	if err != nil {
		return nil, errorx.NewUnauthorized("player-support-token 无效或已过期")
	}

	// Scope binding: an explicit query scope must match the claims, so a token
	// for game A cannot be used against game B's endpoint (A5).
	if g := strings.TrimSpace(c.Query("gameId")); g != "" && !strings.EqualFold(g, verified.GameID) {
		return nil, errorx.NewForbidden("gameId 与 player-support-token 不一致")
	}
	if e := strings.TrimSpace(c.Query("env")); e != "" && !strings.EqualFold(e, verified.Env) {
		return nil, errorx.NewForbidden("env 与 player-support-token 不一致")
	}
	return verified, nil
}

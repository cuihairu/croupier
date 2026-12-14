package game

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/logic/utils"
)

// AUD-041 player-support-token secret registry (accepted 2026-12-15).
//
// The per-game HS256 secret is registered through the admin API and is
// write-only: the model columns carry json:"-", and the read endpoints expose
// only `configured` / `version` / `hasPrevious`. Setting a new secret rotates
// the current one into the previous slot so in-flight tokens keep verifying
// until they expire (at most two active versions).

type SupportSecretSetRequest struct {
	ID     string `uri:"id"`
	Secret string `json:"secret"`
}

type SupportSecretStatus struct {
	Configured  bool `json:"configured"`
	Version     int  `json:"version"`
	HasPrevious bool `json:"hasPrevious"`
}

// SetSupportSecret registers or rotates the game's player-support secret.
func (s *Service) SetSupportSecret(ctx context.Context, req *SupportSecretSetRequest) (*SupportSecretStatus, error) {
	if _, _, err := utils.RequireAnyPermission(ctx, s.svcCtx, "无权配置客服密钥", "admin:all", "games:manage", "games:write"); err != nil {
		return nil, err
	}
	secret := strings.TrimSpace(req.Secret)
	if secret == "" {
		return nil, errorx.NewBadRequest("secret 不能为空")
	}
	if len(secret) < 16 {
		return nil, errorx.NewBadRequest("secret 至少 16 个字符")
	}

	id, err := s.resolveGameID(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	g, err := s.svcCtx.GameModel.FindOne(ctx, id)
	if err != nil {
		return nil, err
	}

	version := g.SupportSecretVersion
	if version < 1 {
		version = 1
	}
	updates := map[string]interface{}{
		"support_secret":          secret,
		"support_secret_previous": g.SupportSecret,
	}
	if strings.TrimSpace(g.SupportSecret) != "" {
		version++
	}
	updates["support_secret_version"] = version
	if err := s.svcCtx.GameModel.Update(ctx, id, updates); err != nil {
		return nil, err
	}
	return &SupportSecretStatus{Configured: true, Version: version, HasPrevious: strings.TrimSpace(g.SupportSecret) != ""}, nil
}

// SupportSecretStatus returns only the registration state, never the secret.
func (s *Service) SupportSecretStatus(ctx context.Context, id string) (*SupportSecretStatus, error) {
	if _, _, err := utils.RequireAnyPermission(ctx, s.svcCtx, "无权查看客服密钥状态", "admin:all", "games:read", "games:manage", "games:write"); err != nil {
		return nil, err
	}
	gid, err := s.resolveGameID(ctx, id)
	if err != nil {
		return nil, err
	}
	g, err := s.svcCtx.GameModel.FindOne(ctx, gid)
	if err != nil {
		return nil, err
	}
	version := g.SupportSecretVersion
	if version < 1 {
		version = 1
	}
	return &SupportSecretStatus{
		Configured:  strings.TrimSpace(g.SupportSecret) != "",
		Version:     version,
		HasPrevious: strings.TrimSpace(g.SupportSecretPrevious) != "",
	}, nil
}

// SetSupportSecret handles PUT /games/:id/support-secret.
func (h *Handler) SetSupportSecret(c *gin.Context) {
	var req SupportSecretSetRequest
	_ = c.ShouldBindUri(&req)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	resp, err := h.service.SetSupportSecret(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// SupportSecretStatus handles GET /games/:id/support-secret.
func (h *Handler) SupportSecretStatus(c *gin.Context) {
	resp, err := h.service.SupportSecretStatus(c.Request.Context(), c.Param("id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

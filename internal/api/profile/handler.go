package profile

import (
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{
		service: service,
	}
}

// GetProfile fetches the current user's profile
func (h *Handler) GetProfile(c *gin.Context) {
	username := c.GetString("username")
	if username == "" {
		response.Unauthorized(c, "未授权")
		return
	}

	resp, err := h.service.GetProfile(c.Request.Context(), username)
	if err != nil {
		response.InternalServerError(c, err.Error())
		return
	}

	response.Success(c, resp)
}

// GetGames fetches the current user's game list
func (h *Handler) GetGames(c *gin.Context) {
	username := c.GetString("username")
	if username == "" {
		response.Unauthorized(c, "未授权")
		return
	}

	resp, err := h.service.GetUserGames(c.Request.Context(), username)
	if err != nil {
		response.InternalServerError(c, err.Error())
		return
	}

	response.Success(c, resp)
}

// GetNotificationChannels reports the real availability of each notification
// channel along with the user's preferences
// （GET /api/v1/profile/notification-channels）。
func (h *Handler) GetNotificationChannels(c *gin.Context) {
	username := c.GetString("username")
	if username == "" {
		response.Unauthorized(c, "未授权")
		return
	}
	// No error path: returns an empty list instead of 500 when the account is missing.
	response.Success(c, h.service.GetNotificationChannels(c.Request.Context(), username))
}

// UpdateProfile updates the current user's profile
func (h *Handler) UpdateProfile(c *gin.Context) {
	username := c.GetString("username")
	if username == "" {
		response.Unauthorized(c, "未授权")
		return
	}

	var req ProfileUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "参数错误: "+err.Error())
		return
	}

	resp, err := h.service.UpdateProfile(c.Request.Context(), username, &req)
	if err != nil {
		response.InternalServerError(c, err.Error())
		return
	}

	response.Success(c, resp)
}

// ChangePassword changes the current user's password
func (h *Handler) ChangePassword(c *gin.Context) {
	username := c.GetString("username")
	if username == "" {
		response.Unauthorized(c, "未授权")
		return
	}

	var req ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "参数错误: "+err.Error())
		return
	}

	resp, err := h.service.ChangePassword(c.Request.Context(), username, &req)
	if err != nil {
		response.InternalServerError(c, err.Error())
		return
	}

	response.Success(c, resp)
}

// GetPermissions fetches the current user's permission list
func (h *Handler) GetPermissions(c *gin.Context) {
	username := c.GetString("username")
	if username == "" {
		response.Unauthorized(c, "未授权")
		return
	}

	resp, err := h.service.GetPermissions(c.Request.Context(), username)
	if err != nil {
		response.InternalServerError(c, err.Error())
		return
	}

	response.Success(c, resp)
}

// UpdateScope persists the current game/environment selection
func (h *Handler) UpdateScope(c *gin.Context) {
	adminID := c.GetUint("adminID")
	if adminID == 0 {
		response.Unauthorized(c, "未授权")
		return
	}

	var req ScopeUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "参数错误: "+err.Error())
		return
	}

	if err := h.service.UpdateScope(c.Request.Context(), adminID, req.GameID, req.Env); err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, ScopeUpdateResponse{Ok: true})
}

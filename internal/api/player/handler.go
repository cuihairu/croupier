package player

import (
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// List handles the request to list players
func (h *Handler) List(c *gin.Context) {
	var req PlayersListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.List(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Create handles the request to create a new player
func (h *Handler) Create(c *gin.Context) {
	var req PlayerCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Create(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Detail handles the request to get player details
func (h *Handler) Detail(c *gin.Context) {
	var req PlayerDetailRequest
	_ = c.ShouldBindUri(&req) // uri fields are all string and none is required: binding never fails, keep the fill semantics

	resp, err := h.service.Detail(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Update handles the request to update a player
func (h *Handler) Update(c *gin.Context) {
	var req PlayerUpdateRequest
	_ = c.ShouldBindUri(&req) // uri fields are all string and none is required: binding never fails, keep the fill semantics
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Update(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Delete handles the request to delete a player
func (h *Handler) Delete(c *gin.Context) {
	var req PlayerDeleteRequest
	_ = c.ShouldBindUri(&req) // uri fields are all string and none is required: binding never fails, keep the fill semantics

	if err := h.service.Delete(c.Request.Context(), &req); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"message": "操作成功"})
}

// Balance handles the request to adjust player balance
func (h *Handler) Balance(c *gin.Context) {
	var req PlayerBalanceRequest
	_ = c.ShouldBindUri(&req) // uri fields are all string and none is required: binding never fails, keep the fill semantics
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Balance(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

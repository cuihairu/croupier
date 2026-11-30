package page

import (
	"errors"
	"io"

	"github.com/cuihairu/croupier/internal/common/requestbind"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/gin-gonic/gin"
)

// Test-injection seam: defaults match production behavior exactly; this only
// lets tests inject *PageNotFoundError to exercise the handler's NotFound
// branch (the real service.Versions/VersionDetail paths never return that error
// type).
var (
	serviceVersionsFn      = (*Service).Versions
	serviceVersionDetailFn = (*Service).VersionDetail
)

// Handler handles Page API requests.
type Handler struct {
	service *Service
}

// NewHandler creates a new Page Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// ListDrafts handles GET /api/v1/pages
func (h *Handler) ListDrafts(c *gin.Context) {
	// Filter parameters must actually be bound (OPEN-ISSUES #13/#30): previously req
	// never received the query, so the dto's resourceKey/status did nothing and
	// values the frontend sent were silently ignored. BindQueryCompat is the same as
	// resource-catalog List: binding always succeeds (string fields without binding
	// constraints), with a reflection fallback to guard against form tag drift (lesson from #5).
	var req PageDraftListRequest
	_ = requestbind.BindQueryCompat(c, &req)

	resp, err := h.service.ListDrafts(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Resources handles GET /api/v1/pages/resources — server-side aggregation of
// resources referenced by pages in scope (#13 filter dropdown options); the
// static segment takes priority over /:pageKey matching.
func (h *Handler) Resources(c *gin.Context) {
	resp, err := h.service.Resources(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// GetDraft handles GET /api/v1/pages/:pageKey
func (h *Handler) GetDraft(c *gin.Context) {
	var req PageDraftRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.GetDraft(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// SetMenu handles PUT /api/v1/pages/:pageKey/menu — attaches/detaches the
// page/menu association (menuId null or 0 means detach).
func (h *Handler) SetMenu(c *gin.Context) {
	var req PageMenuUpdateRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	resp, err := h.service.SetPageMenu(c.Request.Context(), &req)
	if err != nil {
		// AUD-047: like the other handlers, a missing page is presented as 404, not an opaque 500.
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// SaveDraft handles PUT /api/v1/pages/:pageKey
func (h *Handler) SaveDraft(c *gin.Context) {
	var req PageSaveRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.SaveDraft(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// RegenerateDraft handles POST /api/v1/pages/:pageKey/regenerate
func (h *Handler) RegenerateDraft(c *gin.Context) {
	var req PageRegenerateRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.RegenerateDraft(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// SyncSelectors handles POST /api/v1/pages/:pageKey/sync-selectors
func (h *Handler) SyncSelectors(c *gin.Context) {
	var req PageSyncSelectorsRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.SyncSelectors(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// RebuildProposals handles POST /api/v1/pages/proposals/rebuild
func (h *Handler) RebuildProposals(c *gin.Context) {
	resp, err := h.service.RebuildAllProposals(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Validate handles POST /api/v1/pages/:pageKey/validate
func (h *Handler) Validate(c *gin.Context) {
	var req PageValidateRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Validate(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Preview handles POST /api/v1/pages/:pageKey/preview
func (h *Handler) Preview(c *gin.Context) {
	var req PagePreviewRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Preview(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Publish handles POST /api/v1/pages/:pageKey/publish
func (h *Handler) Publish(c *gin.Context) {
	var req PagePublishRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Publish(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Unpublish handles POST /api/v1/pages/:pageKey/unpublish
func (h *Handler) Unpublish(c *gin.Context) {
	var req PageUnpublishRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Unpublish(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Versions handles GET /api/v1/pages/:pageKey/versions
func (h *Handler) Versions(c *gin.Context) {
	var req PageVersionsRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	// limit/offset come from the query string and must be bound separately
	if err := c.ShouldBindQuery(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := serviceVersionsFn(h.service, c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// VersionDetail handles GET /api/v1/pages/:pageKey/versions/:versionId
func (h *Handler) VersionDetail(c *gin.Context) {
	var req PageVersionDetailRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := serviceVersionDetailFn(h.service, c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// Rollback handles POST /api/v1/pages/:pageKey/rollback
func (h *Handler) Rollback(c *gin.Context) {
	var req PageRollbackRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	resp, err := h.service.Rollback(c.Request.Context(), &req)
	if err != nil {
		var notFound *PageNotFoundError
		if errors.As(err, &notFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// BulkPublish handles one-click publish of all ready/basic proposals.
func (h *Handler) BulkPublish(c *gin.Context) {
	resp, err := h.service.BulkPublish(c.Request.Context(), &PageBulkRequest{})
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// BulkUnpublish handles one-click unpublish of all published pages.
func (h *Handler) BulkUnpublish(c *gin.Context) {
	resp, err := h.service.BulkUnpublish(c.Request.Context(), &PageBulkRequest{})
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// BulkRepublish handles one-click republish of the contract-change queue.
// The body may be empty (in which case all stale published pages in scope are
// processed), so an empty request body yielding io.EOF is tolerated.
func (h *Handler) BulkRepublish(c *gin.Context) {
	req := &PageBulkRepublishRequest{}
	if err := c.ShouldBindJSON(req); err != nil && !errors.Is(err, io.EOF) {
		response.Error(c, err)
		return
	}
	resp, err := h.service.BulkRepublish(c.Request.Context(), req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// BulkSyncSelectors handles batch selector sync of the contract-change queue
// (draft only). The body may be empty (in which case all pages in scope with
// contract changes are processed), so an empty request body yielding io.EOF is
// tolerated.
func (h *Handler) BulkSyncSelectors(c *gin.Context) {
	req := &PageBulkSyncSelectorsRequest{}
	if err := c.ShouldBindJSON(req); err != nil && !errors.Is(err, io.EOF) {
		response.Error(c, err)
		return
	}
	resp, err := h.service.BulkSyncSelectors(c.Request.Context(), req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// SeedDemoData handles demo data seeding (Terms/published pages/registration warnings).
func (h *Handler) SeedDemoData(c *gin.Context) {
	resp, err := h.service.SeedDemoData(c.Request.Context(), &PageSeedDemoRequest{})
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

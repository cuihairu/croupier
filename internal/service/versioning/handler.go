package versioning

import (
	"strings"

	"github.com/cuihairu/croupier/internal/common/requestbind"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
)

// Handler provides HTTP handlers for Versioning API.
type Handler struct {
	service *Service
}

// NewHandler creates a new handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// GetChangeChain handles GET /api/versioning/pages/:pageKey/chain
func (h *Handler) GetChangeChain(c *gin.Context) {
	var req GetChangeChainRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.GetChangeChain(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// Diff handles GET /api/versioning/pages/:pageKey/diff
func (h *Handler) Diff(c *gin.Context) {
	var req DiffRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := requestbind.BindQueryCompat(c, &req); err != nil {
		response.Error(c, err)
		return
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.Diff(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// Merge handles POST /api/versioning/pages/:pageKey/merge
func (h *Handler) Merge(c *gin.Context) {
	var req MergeRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.Merge(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// RollbackDraft handles POST /api/versioning/pages/:pageKey/rollback-draft
func (h *Handler) RollbackDraft(c *gin.Context) {
	var req RollbackRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.RollbackDraft(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// RollbackPublish handles POST /api/versioning/pages/:pageKey/rollback-publish
func (h *Handler) RollbackPublish(c *gin.Context) {
	var req RollbackRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.RollbackPublish(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// RegenerateProposal handles POST /api/versioning/pages/:pageKey/regenerate
func (h *Handler) RegenerateProposal(c *gin.Context) {
	var req RegenerateProposalRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	// body is optional (Force is the only optional field): the frontend
	// "regenerate" button sends no body, and an empty body must not fail with EOF.
	if c.Request.Body != nil && c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.Error(c, err)
			return
		}
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.RegenerateProposal(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// Republish handles POST /api/versioning/pages/:pageKey/republish
func (h *Handler) Republish(c *gin.Context) {
	var req RepublishRequest
	if err := c.ShouldBindUri(&req); err != nil {
		response.Error(c, err)
		return
	}
	// body is optional (Reason is the only optional field): an empty body does not fail with EOF
	if c.Request.Body != nil && c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.Error(c, err)
			return
		}
	}

	// Get scope from context
	gameID, env := getScope(c)
	req.GameID = gameID
	req.Env = env

	resp, err := h.service.Republish(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, resp)
}

// getScope extracts game_id and env from context.
func getScope(c *gin.Context) (string, string) {
	scope := svc.GameScopeFromContext(c.Request.Context())
	return scope.GameID, scope.Env
}

// CreateCompositePageRequest creates a composite page proposal.
type CreateCompositePageRequest struct {
	PageKey  string                            `json:"pageKey"`
	Sections []service.CompositeSectionRequest `json:"sections"`
	// ComponentTemplates is the page-level template snapshot (U11 update
	// reminder): the key+digest registered when the editor instantiates
	// templates, passed through verbatim into PageSpec for read-back comparison.
	ComponentTemplates []spec.ComponentTemplateUsage `json:"componentTemplates,omitempty"`
}

// CreateCompositePage handles POST /versioning/pages/composite: aggregates 2+
// resources to generate a composite page proposal (entering ProposalInbox,
// taking effect after being accepted and published).
// With publish grading (T10) pages.publishReview=auto, published=true means
// the page was published directly after saving; a non-empty publishError means
// auto publish was rejected by the quality gate or failed, and the proposal
// is kept so the manual accept chain can retry.
func (h *Handler) CreateCompositePage(c *gin.Context) {
	var req CreateCompositePageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	gameID, env := getScope(c)
	outcome, err := h.service.CreateCompositePage(c.Request.Context(), gameID, env, req.PageKey, req.Sections, req.ComponentTemplates)
	if err != nil {
		response.Error(c, err)
		return
	}
	proposal := outcome.Proposal
	body := gin.H{
		"proposalKey": proposal.ProposalKey,
		"pageKey":     proposal.PageKey,
		"pageType":    proposal.PageType,
		"quality":     proposal.Quality,
		"published":   outcome.Published,
	}
	if outcome.PublishError != "" {
		body["publishError"] = outcome.PublishError
	}
	response.Success(c, body)
}

// PreviewCompositePage handles POST /versioning/pages/composite/preview:
// it generates the composite page PageSpec through the same generation chain
// as the save entry point, but **does not persist it** - no proposal/draft/
// audit is produced. The editor preview thereby consumes a spec that is
// field-by-field identical to the published artifact, instead of the client
// assembling its own (section columns/rows, binding allocation, and selector
// validation are all decided by the server generation chain; a client-side
// replica would drift). The response pageSpec is a full GeneratedPageSpec,
// including quality and diagnostics, so the preview pane can show generation
// quality and warnings in place.
func (h *Handler) PreviewCompositePage(c *gin.Context) {
	var req CreateCompositePageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	gameID, env := getScope(c)
	generated, err := h.service.PreviewCompositePage(c.Request.Context(), gameID, env, req.PageKey, req.Sections, req.ComponentTemplates)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{
		"pageKey":  generated.PageKey,
		"pageSpec": generated,
	})
}

// DeletePage handles DELETE /versioning/pages/:pageKey: cleans up draft/
// published/proposal artifacts (cleanup of deprecated page schemas, such as
// old tab-style composite pages).
func (h *Handler) DeletePage(c *gin.Context) {
	pageKey := strings.TrimSpace(c.Param("pageKey"))
	if pageKey == "" {
		response.BadRequest(c, "pageKey is required")
		return
	}
	gameID, env := getScope(c)
	if err := h.service.DeletePage(c.Request.Context(), gameID, env, pageKey); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": pageKey})
}

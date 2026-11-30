// Probe sampling policy panel delivery (review profile §13.3 C): reads and
// writes the game DB config_versions key probe.policy (namespace=ops, same key
// as the wire pull side's internal/server handleProbePolicyConfig). Validation
// shares its source of truth with agent apply — core/healthprobe.ParseProbePolicy
// (the publish precheck blocks "agent-will-reject" bad versions before
// publishing); a successful publish ≠ effective on the agent, whose truth is
// the agent-side pull behavior (configsync 30s polling + hot follow on the next
// probe round). Rollback does not rewrite history: it takes the target version
// content and publishes a new version.
package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// probePolicyConfigKey is the policy's fixed key in config_versions (the wire
// pull side's internal/server constant has the same name; both sides matching
// keys is the wire contract).
const probePolicyConfigKey = "probe.policy"

// ProbePolicyGetResponse holds the current published state of the policy.
// Version=0 means this scope has never been published (content is empty) —
// agent semantics treat this as "keep local config interval".
type ProbePolicyGetResponse struct {
	Key       string `json:"key"`
	Version   int    `json:"version"`
	Content   string `json:"content"`
	Namespace string `json:"namespace,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	CreatedBy string `json:"createdBy,omitempty"`
}

// ProbePolicyPutRequest publishes a new policy version (full content, not an
// incremental patch). BaseVersion is the optimistic-lock baseline: if someone
// else publishes first during the window, the request is rejected with 409;
// 0=disabled (the rollback endpoint does not use the lock — its content comes
// from the server, not a stale editing state).
type ProbePolicyPutRequest struct {
	Content     string `json:"content"`
	Message     string `json:"message,omitempty"`
	BaseVersion int    `json:"baseVersion,omitempty"`
}

// ProbePolicyPutResponse is the publish result (new version number).
type ProbePolicyPutResponse struct {
	Version int `json:"version"`
}

// ProbePolicyValidateRequest is the dry-run validation (publish precheck, not
// persisted): ParseProbePolicy, the same validation truth as agent apply.
type ProbePolicyValidateRequest struct {
	Content string `json:"content"`
}

// ProbePolicyValidateResponse returns an effect preview when validation passes
// (editor-surface view; failures take 422, and the error text is the same
// sentence agent apply would report).
type ProbePolicyValidateResponse struct {
	Valid        bool   `json:"valid"`
	BaseInterval string `json:"baseInterval"`
	Targets      int    `json:"targets"`
	Windows      int    `json:"windows"`
	Events       int    `json:"events"`
	AutoBoostOn  bool   `json:"autoBoostOn"`
}

// ProbePolicyRollbackRequest republishes using a historical version's content
// (the version log is immutable; a rollback is itself a new publish and does
// not rewrite history).
type ProbePolicyRollbackRequest struct {
	Version int    `json:"version"`
	Message string `json:"message,omitempty"`
}

// ProbePolicyVersionItem is a version history entry (no content: content is
// echoed only by the latest GET).
type ProbePolicyVersionItem struct {
	Version   int    `json:"version"`
	Message   string `json:"message,omitempty"`
	CreatedBy string `json:"createdBy,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

// ProbePolicyGet handles GET /api/v1/ops/probe/policy.
func (h *Handler) ProbePolicyGet(c *gin.Context) {
	resp, err := h.service.ProbePolicyGet(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// ProbePolicyPut handles PUT /api/v1/ops/probe/policy.
func (h *Handler) ProbePolicyPut(c *gin.Context) {
	var req ProbePolicyPutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	resp, err := h.service.ProbePolicyPut(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// ProbePolicyValidate handles POST /api/v1/ops/probe/policy/validate.
// No scope dependency (pure content validation); failure semantics match
// publishing (422 + the same error text).
func (h *Handler) ProbePolicyValidate(c *gin.Context) {
	var req ProbePolicyValidateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	resp, err := h.service.ProbePolicyValidate(&req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// ProbePolicyRollback handles POST /api/v1/ops/probe/policy/rollback.
func (h *Handler) ProbePolicyRollback(c *gin.Context) {
	var req ProbePolicyRollbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	resp, err := h.service.ProbePolicyRollback(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// ProbePolicyVersionsGet handles GET /api/v1/ops/probe/policy/versions.
func (h *Handler) ProbePolicyVersionsGet(c *gin.Context) {
	resp, err := h.service.ProbePolicyVersionsGet(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

// ProbePolicyGet returns the latest published policy version for the current
// scope (top-bar game/env).
func (s *Service) ProbePolicyGet(ctx context.Context) (*ProbePolicyGetResponse, error) {
	scope := svc.GameScopeFromContext(ctx)
	empty := &ProbePolicyGetResponse{Key: probePolicyConfigKey}
	rec, err := s.svcCtx.ConfigVersionModel.FindLatestByScope(ctx, probePolicyConfigKey, scope.GameID, scope.Env)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return empty, nil
		}
		return nil, err
	}
	return &ProbePolicyGetResponse{
		Key:       rec.Key,
		Version:   rec.Version,
		Content:   rec.Value,
		Namespace: rec.Namespace,
		UpdatedAt: rec.UpdatedAt.Format("2006-01-02 15:04:05"),
		CreatedBy: rec.CreatedBy,
	}, nil
}

// ProbePolicyPut validates then publishes a new version (namespace=ops,
// version increments; baseVersion>0 enables the optimistic lock against
// concurrent lost updates).
func (s *Service) ProbePolicyPut(ctx context.Context, req *ProbePolicyPutRequest) (*ProbePolicyPutResponse, error) {
	if req == nil || strings.TrimSpace(req.Content) == "" {
		return nil, errorx.NewValidationError("probe policy content is required")
	}
	return s.publishProbePolicy(ctx, strings.TrimSpace(req.Content), strings.TrimSpace(req.Message), req.BaseVersion)
}

// ProbePolicyValidate is the publish precheck dry-run: ParseProbePolicy (the
// same validation truth as agent apply). Not persisted, no scope dependency.
// Without this step, a semantically bad version would "publish successfully"
// while every agent's apply rejects it and stays on last-good — the precheck
// moves the interception point to before publishing.
func (s *Service) ProbePolicyValidate(req *ProbePolicyValidateRequest) (*ProbePolicyValidateResponse, error) {
	content := ""
	if req != nil {
		content = strings.TrimSpace(req.Content)
	}
	p, err := healthprobe.ParseProbePolicy(content)
	if err != nil {
		return nil, errorx.NewValidationError(err.Error())
	}
	return &ProbePolicyValidateResponse{
		Valid:        true,
		BaseInterval: p.BaseInterval().String(),
		Targets:      len(p.Targets),
		Windows:      len(p.Windows),
		Events:       len(p.Events),
		AutoBoostOn:  p.AutoBoostEnabled(),
	}, nil
}

// publishProbePolicy validates then persists with an incremented version (the
// shared path for publish and rollback). The game/env scope must be non-empty:
// agents carry their scope at registration, so a publish into an empty env
// would never be pulled — better to reject at publish time.
func (s *Service) publishProbePolicy(ctx context.Context, content, message string, baseVersion int) (*ProbePolicyPutResponse, error) {
	scope := svc.GameScopeFromContext(ctx)
	if scope.GameID == "" || scope.Env == "" {
		return nil, errorx.NewValidationError("probe policy requires game and env scope")
	}
	if _, err := healthprobe.ParseProbePolicy(content); err != nil {
		return nil, errorx.NewValidationError(err.Error())
	}
	rec, err := s.svcCtx.ConfigVersionModel.CreateWithMeta(ctx, model.ConfigVersionPayload{
		Key:         probePolicyConfigKey,
		Content:     content,
		Format:      "json",
		GameID:      scope.GameID,
		Env:         scope.Env,
		Namespace:   model.ConfigNamespaceOps,
		Message:     message,
		BaseVersion: baseVersion,
	}, captureGatesAuthor(ctx))
	if err != nil {
		if errors.Is(err, model.ErrConfigVersionConflict) {
			return nil, errorx.NewConflict(err.Error())
		}
		return nil, err
	}
	return &ProbePolicyPutResponse{Version: rec.Version}, nil
}

// ProbePolicyRollback republishes using a historical version's content: that
// content is re-validated against current rules — validation rules may evolve
// across versions, so rolling back to content the current rules would reject
// must fail explicitly.
func (s *Service) ProbePolicyRollback(ctx context.Context, req *ProbePolicyRollbackRequest) (*ProbePolicyPutResponse, error) {
	if req == nil || req.Version <= 0 {
		return nil, errorx.NewValidationError("probe policy rollback version is required")
	}
	scope := svc.GameScopeFromContext(ctx)
	if scope.GameID == "" || scope.Env == "" {
		return nil, errorx.NewValidationError("probe policy requires game and env scope")
	}
	rec, err := s.svcCtx.ConfigVersionModel.FindByScope(ctx, probePolicyConfigKey, req.Version, scope.GameID, scope.Env)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errorx.NewNotFound(fmt.Sprintf("probe policy version %d not found in scope %s/%s", req.Version, scope.GameID, scope.Env))
		}
		return nil, err
	}
	content := strings.TrimSpace(rec.Value)
	message := fmt.Sprintf("rollback from version %d", req.Version)
	if extra := strings.TrimSpace(req.Message); extra != "" {
		message = fmt.Sprintf("%s: %s", message, extra)
	}
	// baseVersion=0: the rollback target is an explicit version number and the
	// content comes from server history rather than a stale editing state, so
	// the optimistic lock does not apply.
	return s.publishProbePolicy(ctx, content, message, 0)
}

// ProbePolicyVersionsGet returns the version history for the current scope
// (newest first). Unpublished scopes get an empty array rather than 404 — an
// empty history is the norm, not an error.
func (s *Service) ProbePolicyVersionsGet(ctx context.Context) ([]ProbePolicyVersionItem, error) {
	scope := svc.GameScopeFromContext(ctx)
	if scope.GameID == "" || scope.Env == "" {
		return nil, errorx.NewValidationError("probe policy requires game and env scope")
	}
	recs, err := s.svcCtx.ConfigVersionModel.ListByScope(ctx, probePolicyConfigKey, scope.GameID, scope.Env)
	if err != nil {
		return nil, err
	}
	items := make([]ProbePolicyVersionItem, 0, len(recs))
	for _, rec := range recs {
		items = append(items, ProbePolicyVersionItem{
			Version:   rec.Version,
			Message:   rec.Message,
			CreatedBy: rec.CreatedBy,
			UpdatedAt: rec.UpdatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return items, nil
}

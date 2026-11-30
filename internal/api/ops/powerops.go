package ops

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/powerops"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

// ============================================================================
// Remote power management (OPS power ops) HTTP surface.
//
// Contract: when powerops.enabled=false the orchestrator is not wired up
// (svcCtx.Powerops=nil) and every endpoint honestly reports 503
// powerops_not_configured. Submit chain: POST /ops/power creates a pending
// request + approval record (self-approval is rejected by the approval
// service; approved force_off goes through an OTP step-up) → after approval,
// POST /ops/power/:id/resume executes → per-machine results are written back
// to power_request_targets. Rejection goes through POST
// /ops/power/:id/reject; query GET /ops/power/:id (pending requests lazily
// sync the approval rejection state).
//
// action=status is the exception (PWR-005, design §5): a read-only query
// needing only identity and target permission; POST /ops/power returns
// synchronously with 200 + a terminal-state request + per-machine results,
// no approval record, no executing/verifying (mutating actions still go
// through the approval chain above).
//
// The machine list hangs off the existing nodes.meta (power sub-object:
// provider/bmcAddr/bmcPort/mac/cloudRef/agentId), written by PUT
// /ops/nodes/:nodeId/power-config; no new table.
// ============================================================================

// OpsPowerSubmitRequest is the POST /ops/power input (contract keys in
// lowerCamelCase).
type OpsPowerSubmitRequest struct {
	// NodeIDs target machines (nodes.node_id; power info must already be
	// registered in power-config).
	NodeIDs []string `json:"nodeIds"`
	// Action power_on / power_off / force_off / reboot / status.
	Action string `json:"action"`
	// Reason why the request was made (goes into approval metadata for audit
	// traceability).
	Reason string `json:"reason"`
	// GameID/Env optional audit context (power operations themselves are not
	// game-scoped).
	GameID string `json:"gameId"`
	Env    string `json:"env"`
}

// OpsPowerListRequest is the GET /ops/power query (limit optional, default 50).
type OpsPowerListRequest struct {
	Limit int `form:"limit"`
}

// OpsPowerRequestResponse is a single-request response (the request row is the
// business payload directly).
type OpsPowerRequestResponse struct {
	Request *model.PowerRequest `json:"request"`
}

// OpsPowerRequestsResponse is the request list.
type OpsPowerRequestsResponse struct {
	Requests []*model.PowerRequest `json:"requests"`
}

// OpsPowerTargetsResponse holds per-machine execution results.
type OpsPowerTargetsResponse struct {
	Targets []*model.PowerRequestTarget `json:"targets"`
}

// OpsPowerConfigRequest is the PUT /ops/nodes/:nodeId/power-config input: the
// machine's power info (provider is required; the rest are optional per the
// provider's semantics — ipmi needs bmcAddr, wol needs mac, cloud needs
// cloudRef, agent needs agentId).
type OpsPowerConfigRequest struct {
	Provider string `json:"provider"`
	BmcAddr  string `json:"bmcAddr"`
	BmcPort  int    `json:"bmcPort"`
	MAC      string `json:"mac"`
	CloudRef string `json:"cloudRef"`
	AgentID  string `json:"agentId"`
}

// errPoweropsNotConfigured is a server-side wiring error (503), distinct from
// client 4xx.
var errPoweropsNotConfigured = &errorx.CodeError{Code: http.StatusServiceUnavailable, Message: "电源管理未配置", StableCode: "powerops_not_configured"}

// powerOrchestrator returns the wired orchestrator; an unwired one returns the
// 503 sentinel error.
func (s *Service) powerOrchestrator() (*powerops.Orchestrator, error) {
	if s.svcCtx == nil || s.svcCtx.Powerops == nil {
		return nil, errPoweropsNotConfigured
	}
	return s.svcCtx.Powerops, nil
}

// requirePowerPermission is power-domain operation authorization (AUD-017):
// the permission catalog (configs/permissions.json) has no power/hardware
// management keys, so only the superadmin domain admin:all is accepted
// (HasAdminRole passthrough, or roles explicitly granted admin:all). A valid
// game/env scope is not hardware-management permission — previously,
// authentication plus GameDBMiddleware alone could modify global node BMC
// config.
func (s *Service) requirePowerPermission(ctx context.Context) error {
	if s.svcCtx == nil {
		return errorx.NewInternalError("电源管理服务未初始化")
	}
	_, _, err := utils.RequireAnyPermission(ctx, s.svcCtx, "无权操作电源管理", "admin:all")
	return err
}

// powerResolver queries nodes.meta.power directly via svcCtx.DB (same-source
// resolution as the wiring side).
func (s *Service) powerResolver() powerops.MachineResolver {
	return svc.NodePowerResolver{DB: s.svcCtx.DB}
}

// mapPowerError maps orchestrator errors to API contract status codes.
func mapPowerError(err error) error {
	switch {
	case errors.Is(err, powerops.ErrInvalidSubmit):
		return errorx.NewValidationErrorWithDetails(err.Error(), nil)
	case errors.Is(err, powerops.ErrRequestNotFound):
		return errorx.NewNotFound(err.Error())
	case errors.Is(err, powerops.ErrRequestNotPending),
		errors.Is(err, powerops.ErrRequestNotApproved),
		errors.Is(err, powerops.ErrApprovalLinkMissing):
		return errorx.NewConflictWithCode("power_state_conflict", err.Error(), nil)
	}
	return err
}

// ============================================================================
// Service methods (handlers call through these; this layer only maps DTOs and
// lazily syncs approvals)
// ============================================================================

// OpsPowerSubmit submits a power request (non-blocking: persists pending +
// creates the approval record and returns immediately).
//
// action=status takes the read-only query path (PWR-005, design §5): only
// identity and target permission required, no approval record, no
// executing/verifying; one status query returns the terminal-state request and
// per-machine results directly (non-empty targets is the query snapshot);
// mutating actions still go through the approval chain, with empty targets.
func (s *Service) OpsPowerSubmit(ctx context.Context, req *OpsPowerSubmitRequest, requestedBy string) (*model.PowerRequest, []*model.PowerRequestTarget, error) {
	if err := s.requirePowerPermission(ctx); err != nil {
		return nil, nil, err
	}
	orch, err := s.powerOrchestrator()
	if err != nil {
		return nil, nil, err
	}
	action := powerops.Action(strings.TrimSpace(req.Action))
	input := powerops.SubmitInput{
		NodeIDs:     req.NodeIDs,
		Action:      action,
		Reason:      req.Reason,
		RequestedBy: requestedBy,
		GameID:      req.GameID,
		Env:         req.Env,
	}
	if action == powerops.ActionStatus {
		out, targets, err := orch.QueryStatus(ctx, s.powerResolver(), input)
		if err != nil {
			return nil, nil, mapPowerError(err)
		}
		recordOpsAudit(ctx, s.svcCtx, audit.EventPowerRequest, out.RequestID, "done", map[string]interface{}{
			"action":  out.Action,
			"targets": out.Total,
			"query":   true,
		})
		return out, targets, nil
	}
	out, err := orch.Submit(ctx, s.powerResolver(), input)
	if err != nil {
		return nil, nil, mapPowerError(err)
	}
	recordOpsAudit(ctx, s.svcCtx, audit.EventPowerRequest, out.RequestID, "pending", map[string]interface{}{
		"action":     out.Action,
		"targets":    out.Total,
		"approvalId": out.ApprovalID,
	})
	return out, nil, nil
}

// OpsPowerResume continues after approval (non-blocking: background execution
// + verification loop).
// Not approved / not pending returns 409 (resource-state conflict, not a
// client input error).
func (s *Service) OpsPowerResume(ctx context.Context, requestID string) (*model.PowerRequest, error) {
	if err := s.requirePowerPermission(ctx); err != nil {
		return nil, err
	}
	orch, err := s.powerOrchestrator()
	if err != nil {
		return nil, err
	}
	req, err := orch.ResumeAsync(ctx, strings.TrimSpace(requestID))
	if err != nil {
		return nil, mapPowerError(err)
	}
	return req, nil
}

// OpsPowerReject rejects a pending request (the manual exit of the two-person
// rule: once the approval record is rejected, the request side is
// synchronously marked rejected and can no longer execute).
func (s *Service) OpsPowerReject(ctx context.Context, requestID string) (*model.PowerRequest, error) {
	if err := s.requirePowerPermission(ctx); err != nil {
		return nil, err
	}
	orch, err := s.powerOrchestrator()
	if err != nil {
		return nil, err
	}
	req, err := orch.Reject(ctx, strings.TrimSpace(requestID))
	if err != nil {
		return nil, mapPowerError(err)
	}
	recordOpsAudit(ctx, s.svcCtx, audit.EventPowerReject, req.RequestID, "rejected", map[string]interface{}{
		"action": req.Action,
	})
	return req, nil
}

// OpsPowerGet fetches a single request (with per-machine results). Pending
// requests lazily sync approval rejection: documents already rejected in the
// approval service are marked rejected here (no polling dependency, converges
// on read).
func (s *Service) OpsPowerGet(ctx context.Context, requestID string) (*model.PowerRequest, []*model.PowerRequestTarget, error) {
	if err := s.requirePowerPermission(ctx); err != nil {
		return nil, nil, err
	}
	orch, err := s.powerOrchestrator()
	if err != nil {
		return nil, nil, err
	}
	requestID = strings.TrimSpace(requestID)
	req, err := orch.Store.Get(requestID)
	if err != nil {
		return nil, nil, err
	}
	if req == nil {
		return nil, nil, errorx.NewNotFound("powerops: request not found: " + requestID)
	}
	s.syncRejectedFromApproval(ctx, orch, req)
	targets, err := orch.Store.Targets(requestID)
	if err != nil {
		return nil, nil, err
	}
	return req, targets, nil
}

// OpsPowerList lists requests (limit<=0 falls back to the default 50).
func (s *Service) OpsPowerList(ctx context.Context, limit int) ([]*model.PowerRequest, error) {
	if err := s.requirePowerPermission(ctx); err != nil {
		return nil, err
	}
	orch, err := s.powerOrchestrator()
	if err != nil {
		return nil, err
	}
	return orch.Store.List(limit)
}

// syncRejectedFromApproval lazily syncs an approval record's rejected state
// into the request row (ApprovalsStore is queried only when pending and an
// approval is linked; any query error does not affect the read path and only
// skips the sync — converges on read, no polling dependency).
func (s *Service) syncRejectedFromApproval(ctx context.Context, orch *powerops.Orchestrator, req *model.PowerRequest) {
	if req.State != powerops.StatePending || req.ApprovalID == "" || s.svcCtx.ApprovalsStore == nil {
		return
	}
	approval, err := s.svcCtx.ApprovalsStore.Get(req.ApprovalID)
	if err != nil || approval == nil || approval.State != "rejected" {
		return
	}
	if _, err := orch.Reject(ctx, req.RequestID); err == nil {
		if refreshed, err := orch.Store.Get(req.RequestID); err == nil && refreshed != nil {
			*req = *refreshed
		}
	}
}

// OpsPowerConfigPut writes a machine's power info (nodes.meta.power
// sub-object; read-modify-write merge, does not overwrite other meta keys).
// Unwired domain reports 503; missing node reports 404.
func (s *Service) OpsPowerConfigPut(ctx context.Context, nodeID string, req *OpsPowerConfigRequest) error {
	if err := s.requirePowerPermission(ctx); err != nil {
		return err
	}
	if _, err := s.powerOrchestrator(); err != nil {
		return err
	}
	if s.svcCtx.NodeModel == nil {
		return errorx.NewInternalError("node model unavailable")
	}
	nodeID = strings.TrimSpace(nodeID)
	node, err := s.svcCtx.NodeModel.FindByNodeID(ctx, nodeID)
	if err != nil {
		return errorx.NewNotFound("node not found: " + nodeID)
	}
	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		return errorx.NewValidationErrorWithDetails("provider is required", nil)
	}
	switch provider {
	case powerops.ProviderIPMI, powerops.ProviderWOL, powerops.ProviderCloud, powerops.ProviderAgent:
	default:
		return errorx.NewValidationErrorWithDetails("unknown provider: "+provider, nil)
	}
	if node.Meta == nil {
		node.Meta = datatypes.JSONMap{}
	}
	node.Meta["power"] = svc.MachineToMeta(powerops.Machine{
		NodeID:   nodeID,
		Provider: provider,
		BmcAddr:  strings.TrimSpace(req.BmcAddr),
		BmcPort:  req.BmcPort,
		MAC:      strings.TrimSpace(req.MAC),
		CloudRef: strings.TrimSpace(req.CloudRef),
		AgentID:  strings.TrimSpace(req.AgentID),
	})
	if err := s.svcCtx.NodeModel.UpdateMeta(ctx, nodeID, map[string]interface{}{"meta": node.Meta}); err != nil {
		return err
	}
	recordOpsAudit(ctx, s.svcCtx, audit.EventPowerConfigUpdate, nodeID, "success", map[string]interface{}{
		"provider": provider,
	})
	return nil
}

// ============================================================================
// Handler
// ============================================================================

// PowerSubmit POST /ops/power. Mutating actions return 202 accepted (pending +
// approval record); status is a read-only query (PWR-005) — synchronous 200
// with the terminal-state request + per-machine results, no approval record.
func (h *Handler) PowerSubmit(c *gin.Context) {
	var req OpsPowerSubmitRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	req2, targets, err := h.service.OpsPowerSubmit(c.Request.Context(), &req, c.GetString("username"))
	if err != nil {
		response.Error(c, err)
		return
	}
	if powerops.Action(strings.TrimSpace(req.Action)) == powerops.ActionStatus {
		response.Success(c, gin.H{"request": req2, "targets": targets})
		return
	}
	response.Accepted(c, OpsPowerRequestResponse{Request: req2})
}

// PowerResume POST /ops/power/:requestId/resume。
func (h *Handler) PowerResume(c *gin.Context) {
	req, err := h.service.OpsPowerResume(c.Request.Context(), c.Param("requestId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Accepted(c, OpsPowerRequestResponse{Request: req})
}

// PowerReject POST /ops/power/:requestId/reject。
func (h *Handler) PowerReject(c *gin.Context) {
	req, err := h.service.OpsPowerReject(c.Request.Context(), c.Param("requestId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsPowerRequestResponse{Request: req})
}

// PowerGet GET /ops/power/:requestId。
func (h *Handler) PowerGet(c *gin.Context) {
	req, targets, err := h.service.OpsPowerGet(c.Request.Context(), c.Param("requestId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"request": req, "targets": targets})
}

// PowerList GET /ops/power。
func (h *Handler) PowerList(c *gin.Context) {
	var req OpsPowerListRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	requests, err := h.service.OpsPowerList(c.Request.Context(), req.Limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsPowerRequestsResponse{Requests: requests})
}

// PowerConfigPut PUT /ops/nodes/:nodeId/power-config。
func (h *Handler) PowerConfigPut(c *gin.Context) {
	var req OpsPowerConfigRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	if err := h.service.OpsPowerConfigPut(c.Request.Context(), c.Param("nodeId"), &req); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"status": "ok"})
}

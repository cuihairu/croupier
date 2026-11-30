package ops

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/provision"
	"github.com/cuihairu/croupier/internal/tasks"
	"github.com/gin-gonic/gin"
)

// ============================================================================
// Cloud provisioning engine (OPS-001) HTTP surface.
//
// Contract: when provision.enabled=false the engine is not wired up
// (svcCtx.Provision=nil); every endpoint honestly reports 503
// provision_not_configured and never pretends to be enabled. The bootstrap
// token is never taken from client input — it comes from the env var
// referenced by the server config's BootstrapTokenEnv (read at submit time,
// so the token can rotate); the hub address comes from config. A missing
// value for either means incomplete server-side wiring and reports 503
// (not a client input error).
// ============================================================================

// OpsProvisionSpec is an instance spec (contract keys in lowerCamelCase).
type OpsProvisionSpec struct {
	InstanceType string `json:"instanceType"`
	Image        string `json:"image"`
	DiskSizeGB   int    `json:"diskSizeGB"`
}

// OpsProvisionSubmitRequest is the POST /ops/provision input.
type OpsProvisionSubmitRequest struct {
	Provider       string            `json:"provider"`
	Region         string            `json:"region"`
	Count          int               `json:"count"`
	Spec           OpsProvisionSpec  `json:"spec"`
	GameID         string            `json:"gameId"`
	Env            string            `json:"env"`
	Policy         string            `json:"policy"`
	Labels         map[string]string `json:"labels"`
	CloudInitExtra string            `json:"cloudInitExtra"`
}

// OpsProvisionListRequest is the GET /ops/provision query (limit optional, default 50).
type OpsProvisionListRequest struct {
	Limit int `form:"limit"`
}

// OpsProvisionRunResponse is a single-run response (run is the business payload directly).
type OpsProvisionRunResponse struct {
	Run *provision.Run `json:"run"`
}

// OpsProvisionRunsResponse is the run list.
type OpsProvisionRunsResponse struct {
	Runs []*provision.Run `json:"runs"`
}

// provisionNotConfigured / provisionTokenNotConfigured / provisionHubNotConfigured
// are server-side wiring errors (503), distinct from client 4xx (contract
// error semantics).
var (
	errProvisionNotConfigured    = &errorx.CodeError{Code: http.StatusServiceUnavailable, Message: "供给引擎未配置", StableCode: "provision_not_configured"}
	errProvisionTokenMissing     = &errorx.CodeError{Code: http.StatusServiceUnavailable, Message: "供给引擎缺少 bootstrap token（未设置环境变量）", StableCode: "provision_token_not_configured"}
	errProvisionHubNotConfigured = &errorx.CodeError{Code: http.StatusServiceUnavailable, Message: "供给引擎缺少 hub 地址（provision.hubAddr 未配置）", StableCode: "provision_hub_not_configured"}
	// errProvisionDestroyProtected / errProvisionTasksInflight /
	// errProvisionAgentsNotDrained are destroy-guard rejections (OPS-002
	// conservative scale-down and drain): resource-state conflicts 409, not
	// client input errors.
	errProvisionDestroyProtected = &errorx.CodeError{Code: http.StatusConflict, Message: "供给运行已开启数据盘护栏，禁止自动销毁", StableCode: "provision_destroy_protected"}
	errProvisionTasksInflight    = &errorx.CodeError{Code: http.StatusConflict, Message: "目标机仍有在途任务，须先排水", StableCode: "provision_tasks_inflight"}
	errProvisionAgentsNotDrained = &errorx.CodeError{Code: http.StatusConflict, Message: "目标机 agent 未排空，禁止销毁", StableCode: "provision_agents_not_drained"}
	errProvisionLoadUnverifiable = &errorx.CodeError{Code: http.StatusInternalServerError, Message: "无法校验目标机负载（数据源未就绪）", StableCode: "provision_load_unverifiable"}
)

// provisionOrchestrator returns the wired engine; an unwired engine returns
// the 503 sentinel error.
func (s *Service) provisionOrchestrator() (*provision.Orchestrator, error) {
	if s.svcCtx == nil || s.svcCtx.Provision == nil {
		return nil, errProvisionNotConfigured
	}
	return s.svcCtx.Provision, nil
}

// provisionServerParams assembles the request's sensitive/topology parameters
// from server config.
func (s *Service) provisionServerParams(req *provision.Request) error {
	cfg := s.svcCtx.Config.Provision
	req.HubAddr = strings.TrimSpace(cfg.HubAddr)
	if req.HubAddr == "" {
		return errProvisionHubNotConfigured
	}
	token := strings.TrimSpace(os.Getenv(cfg.EffectiveBootstrapTokenEnv()))
	if token == "" {
		return errProvisionTokenMissing
	}
	req.BootstrapToken = token
	return nil
}

// ============================================================================
// Service methods (handlers call through these; orchestration lives in the
// ops/provision package, this layer only maps DTOs)
// ============================================================================

// OpsProvisionSubmit submits a scale-out request (non-blocking: direct runs in
// the background, ticket creates the approval record and returns pending
// immediately). Validation failure returns 422 (semantically invalid but
// well-formed).
func (s *Service) OpsProvisionSubmit(ctx context.Context, req *OpsProvisionSubmitRequest, requestedBy string) (*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	// Scope-restricted users must not provision cloud resources for
	// unauthorized games/envs (the body's gameId/env is compared against the
	// authenticated scope, fail-closed).
	if err := enforceRequestScope(ctx, req.GameID, req.Env); err != nil {
		return nil, err
	}
	p := &provision.Request{
		Provider:       provision.Provider(strings.TrimSpace(req.Provider)),
		Region:         strings.TrimSpace(req.Region),
		Count:          req.Count,
		GameID:         req.GameID,
		Env:            req.Env,
		Policy:         provision.PolicyMode(req.Policy),
		Labels:         req.Labels,
		CloudInitExtra: req.CloudInitExtra,
		RequestedBy:    requestedBy,
	}
	if req.Spec.InstanceType != "" {
		p.Spec = provision.Spec{
			InstanceType: req.Spec.InstanceType,
			Image:        req.Spec.Image,
			DiskSizeGB:   req.Spec.DiskSizeGB,
		}
	}
	// Network-level approval dual mode (OPS-003): workflow forces ticket
	// (clients cannot bypass approval with direct); with auto the client may
	// explicitly choose ticket or default to direct.
	if s.svcCtx.Config.Provision.EffectiveApproval() == config.ProvisionApprovalWorkflow {
		p.Policy = provision.PolicyTicket
	}
	if err := s.provisionServerParams(p); err != nil {
		return nil, err
	}
	if _, err := provision.Validate(p); err != nil {
		return nil, errorx.NewValidationErrorWithDetails(err.Error(), nil)
	}
	return orch.SubmitAsync(ctx, p)
}

// OpsProvisionResume continues after approval (non-blocking: apply runs to
// completion in the background). Not approved / not pending returns 409
// (resource-state conflict, not a client input error).
func (s *Service) OpsProvisionResume(ctx context.Context, runID string) (*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	run, err := orch.ResumeAsync(ctx, strings.TrimSpace(runID))
	if err != nil {
		if errors.Is(err, provision.ErrRunNotPending) || errors.Is(err, provision.ErrRunNotApproved) {
			return nil, errorx.NewConflictWithCode("provision_state_conflict", err.Error(), nil)
		}
		return nil, err
	}
	return run, nil
}

// OpsProvisionGet fetches a single run.
func (s *Service) OpsProvisionGet(ctx context.Context, runID string) (*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	return orch.Store.Get(ctx, strings.TrimSpace(runID))
}

// OpsProvisionList lists runs (limit<=0 falls back to the default 50).
func (s *Service) OpsProvisionList(ctx context.Context, limit int) ([]*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	return orch.Store.List(ctx, limit)
}

// OpsProvisionDestroy destroys a run's resources (synchronous terraform
// destroy primitive; no follow-up registration phase, usually completes in
// minutes, so it does not go async).
//
// OPS-002 scale-down and drain guards (conservative first pass): three gates
// before destroy —
//  1. Data-disk guard: reject when run.DestroyProtected=true (persisted marker
//     forbidding automatic destroy);
//  2. Destroy only when idle: reject while the run's targets still have
//     in-flight tasks (drain first);
//  3. Drain gate: all online agent sessions of the run must be drained
//     (otherwise new tasks can still route to the targets and race with
//     destroy; offline sessions have no routing and do not count).
//
// Destroy uses the same Terraform state (Orchestrator.Destroy reuses
// WorkDir/main.tf) to prevent drift. Success writes audit provision.destroy.
func (s *Service) OpsProvisionDestroy(ctx context.Context, runID string) (*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	runID = strings.TrimSpace(runID)
	run, err := orch.Store.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	// Network-level approval dual mode (OPS-003): in workflow mode destroy goes
	// through a request (create → approve → execute) and this endpoint returns
	// destroy_pending (no immediate destroy); in auto mode it executes directly.
	if s.svcCtx.Config.Provision.EffectiveApproval() == config.ProvisionApprovalWorkflow {
		return s.requestDestroy(ctx, orch, run)
	}
	if err := s.provisionDestroyGuards(ctx, run); err != nil {
		return nil, err
	}
	if err := orch.Destroy(ctx, runID); err != nil {
		return nil, err
	}
	recordOpsAudit(ctx, s.svcCtx, audit.EventProvisionDestroy, runID, "success", map[string]interface{}{
		"provider":  string(run.Request.Provider),
		"agents":    run.AgentIDs,
		"protected": run.DestroyProtected,
	})
	return orch.Store.Get(ctx, runID)
}

// requestDestroy is the workflow-mode destroy request entry: run must be
// adopted; it creates the approval record and advances to destroy_pending
// (destroy must be approved before execution).
func (s *Service) requestDestroy(ctx context.Context, orch *provision.Orchestrator, run *provision.Run) (*provision.Run, error) {
	// Pre-gates: guard/drain/in-flight tasks are validated at request time
	// (not repeated at post-approval execution).
	if err := s.provisionDestroyGuards(ctx, run); err != nil {
		return nil, err
	}
	requested, err := orch.RequestDestroy(ctx, run.ID)
	if err != nil {
		if errors.Is(err, provision.ErrRunNotDestroyPending) {
			return nil, errorx.NewConflictWithCode("provision_state_conflict", err.Error(), nil)
		}
		return nil, err
	}
	recordOpsAudit(ctx, s.svcCtx, audit.EventProvisionDestroyRequest, run.ID, "success", map[string]interface{}{
		"provider": string(run.Request.Provider),
		"agents":   run.AgentIDs,
	})
	return requested, nil
}

// OpsProvisionDestroyResume executes after workflow-mode destroy approval
// (synchronous terraform destroy primitive; not approved / not destroy_pending
// returns 409).
func (s *Service) OpsProvisionDestroyResume(ctx context.Context, runID string) (*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	run, err := orch.DestroyResume(ctx, strings.TrimSpace(runID))
	if err != nil {
		if errors.Is(err, provision.ErrRunNotDestroyPending) || errors.Is(err, provision.ErrRunNotApproved) {
			return nil, errorx.NewConflictWithCode("provision_state_conflict", err.Error(), nil)
		}
		return nil, err
	}
	recordOpsAudit(ctx, s.svcCtx, audit.EventProvisionDestroy, run.ID, "success", map[string]interface{}{
		"provider": string(run.Request.Provider),
		"agents":   run.AgentIDs,
	})
	return run, nil
}

// provisionDestroyGuards is the three pre-destroy gates (see
// OpsProvisionDestroy). The order is the ops handling order: guard → drain
// (in-memory gate, stops new routing) → in-flight tasks (wait for zero).
// The in-flight task count resolves to the per-game DB via the game scope
// context (task_runs lives in the game DB); with an empty RegistryStore there
// are no online sessions to check (drain gate always passes, load gate still
// applies).
func (s *Service) provisionDestroyGuards(ctx context.Context, run *provision.Run) error {
	if run.DestroyProtected {
		return errProvisionDestroyProtected
	}
	// Drain gate (before the in-flight check: undrained machines keep receiving
	// new tasks, so waiting for in-flight to hit zero is pointless).
	if s.svcCtx != nil && s.svcCtx.RegistryStore != nil && len(run.AgentIDs) > 0 {
		store := s.svcCtx.RegistryStore
		store.Mu().RLock()
		sessions := store.AgentsUnsafe()
		for _, id := range run.AgentIDs {
			if sess, ok := sessions[id]; ok && sess != nil && !sess.Draining {
				store.Mu().RUnlock()
				return &errorx.CodeError{
					Code:       http.StatusConflict,
					Message:    fmt.Sprintf("目标机 agent %s 未排空，禁止销毁", id),
					StableCode: "provision_agents_not_drained",
				}
			}
		}
		store.Mu().RUnlock()
	}
	// Destroy only when idle (conservative drain): reject while targets still
	// have in-flight tasks.
	if len(run.AgentIDs) > 0 {
		if s.svcCtx == nil || s.svcCtx.DB == nil {
			return errProvisionLoadUnverifiable
		}
		taskCtx := s.svcCtx.GameScopeContext(run.Request.GameID, run.Request.Env)
		active, err := model.NewTaskRunModel(s.svcCtx.DB).CountActiveByAgents(taskCtx, run.AgentIDs, tasks.ReapableStatuses())
		if err != nil {
			return errProvisionLoadUnverifiable
		}
		if active > 0 {
			return &errorx.CodeError{
				Code:       http.StatusConflict,
				Message:    fmt.Sprintf("目标机仍有 %d 个在途任务，须先排水", active),
				StableCode: "provision_tasks_inflight",
			}
		}
	}
	return nil
}

// OpsProvisionProtection sets/clears a run's data-disk guard (OPS-002
// persisted marker forbidding automatic destroy). Only adopted runs can be
// guarded (destroyed/failed/post-destroy runs cannot change it again);
// success writes audit provision.protect / provision.unprotect.
func (s *Service) OpsProvisionProtection(ctx context.Context, runID string, protected bool) (*provision.Run, error) {
	orch, err := s.provisionOrchestrator()
	if err != nil {
		return nil, err
	}
	runID = strings.TrimSpace(runID)
	run, err := orch.Store.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.State != provision.StateAdopted {
		return nil, &errorx.CodeError{
			Code:       http.StatusConflict,
			Message:    fmt.Sprintf("供给运行状态 %s 不允许修改护栏", run.State),
			StableCode: "provision_state_conflict",
		}
	}
	run.DestroyProtected = protected
	run.UpdatedAt = time.Now()
	if err := orch.Store.Update(ctx, run); err != nil {
		return nil, err
	}
	event := audit.EventProvisionUnprotect
	if protected {
		event = audit.EventProvisionProtect
	}
	recordOpsAudit(ctx, s.svcCtx, event, runID, "success", map[string]interface{}{
		"provider":  string(run.Request.Provider),
		"protected": protected,
	})
	return run, nil
}

// ============================================================================
// Handler
// ============================================================================

// ProvisionSubmit POST /ops/provision。
func (h *Handler) ProvisionSubmit(c *gin.Context) {
	var req OpsProvisionSubmitRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	run, err := h.service.OpsProvisionSubmit(c.Request.Context(), &req, c.GetString("username"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Accepted(c, OpsProvisionRunResponse{Run: run})
}

// ProvisionResume POST /ops/provision/:runId/resume。
func (h *Handler) ProvisionResume(c *gin.Context) {
	run, err := h.service.OpsProvisionResume(c.Request.Context(), c.Param("runId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Accepted(c, OpsProvisionRunResponse{Run: run})
}

// ProvisionGet GET /ops/provision/:runId。
func (h *Handler) ProvisionGet(c *gin.Context) {
	run, err := h.service.OpsProvisionGet(c.Request.Context(), c.Param("runId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsProvisionRunResponse{Run: run})
}

// ProvisionList GET /ops/provision。
func (h *Handler) ProvisionList(c *gin.Context) {
	var req OpsProvisionListRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	runs, err := h.service.OpsProvisionList(c.Request.Context(), req.Limit)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsProvisionRunsResponse{Runs: runs})
}

// ProvisionDestroy DELETE /ops/provision/:runId。
func (h *Handler) ProvisionDestroy(c *gin.Context) {
	run, err := h.service.OpsProvisionDestroy(c.Request.Context(), c.Param("runId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsProvisionRunResponse{Run: run})
}

// ProvisionDestroyResume POST /ops/provision/:runId/destroy (OPS-003 approval
// dual mode workflow: runs the terraform destroy primitive after destroy
// approval).
func (h *Handler) ProvisionDestroyResume(c *gin.Context) {
	run, err := h.service.OpsProvisionDestroyResume(c.Request.Context(), c.Param("runId"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsProvisionRunResponse{Run: run})
}

// OpsProvisionProtectionRequest is the PUT /ops/provision/:runId/protection
// input.
type OpsProvisionProtectionRequest struct {
	// DestroyProtected true=enable the data-disk guard (forbids automatic
	// destroy), false=clear it.
	DestroyProtected bool `json:"destroyProtected"`
}

// ProvisionProtection PUT /ops/provision/:runId/protection (OPS-002 data-disk
// guard: persisted marker forbidding automatic destroy).
func (h *Handler) ProvisionProtection(c *gin.Context) {
	var req OpsProvisionProtectionRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	run, err := h.service.OpsProvisionProtection(c.Request.Context(), c.Param("runId"), req.DestroyProtected)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, OpsProvisionRunResponse{Run: run})
}

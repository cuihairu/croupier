package console

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/api/function"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/freshness"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	logicutils "github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	contractsvc "github.com/cuihairu/croupier/internal/service"
	notify "github.com/cuihairu/croupier/internal/service/notify"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/telemetry"
	"github.com/cuihairu/croupier/internal/validation"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
)

func (s *Service) ExecuteBinding(ctx context.Context, req *ConsoleExecuteBindingRequest) (resp *ConsoleExecuteBindingResponse, err error) {
	if err := s.requireConsoleExecute(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	pp, err := s.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, gameID, env, req.PageKey)
	if err != nil {
		return nil, ErrPageNotFound(req.PageKey)
	}
	published := parsePublishedPageSpec(*pp)
	if published == nil {
		return nil, ErrPageNotFound(req.PageKey)
	}

	result, replayed, err := s.executeBindingFromSnapshot(ctx, gameID, env, *published, req.BindingID, req.Context, governanceValidated, runtimeAPIPublishedExecute, req.IdempotencyKey)
	return &ConsoleExecuteBindingResponse{Result: result, Replayed: replayed}, err
}

// ExecuteDraftCompositeBinding is the draft preview execution entry point
// (consumed by the editor's "real preview"): the request body mirrors the
// composite page preview endpoint, the server rebuilds the draft spec through
// the same generation chain as the create entry point, runs publish-grade
// validation, then dispatches execution through the exact same gates as a
// published page (permission, executor bound, binding freshness, contract
// permission, schema validation, approval gate). Drafts never enter the
// console — this lets a draft safely run the full execution chain before
// publishing while keeping approvals and action confirmation; artifacts are
// not persisted (no proposal/draft/publish), and audit marks the draft origin.
func (s *Service) ExecuteDraftCompositeBinding(ctx context.Context, req *ConsoleDraftCompositeExecuteRequest) (resp *ConsoleExecuteBindingResponse, err error) {
	if err := s.requireConsoleExecute(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	pageKey := strings.TrimSpace(req.PageKey)
	bindingID := strings.TrimSpace(req.BindingID)
	if pageKey == "" {
		return nil, errorx.NewValidationError("pageKey is required")
	}
	if bindingID == "" {
		return nil, errorx.NewValidationError("bindingId is required")
	}

	// Shares the same generation chain as the preview/create entry points
	// (read-only, nothing persisted): section contract resolution, binding
	// assignment, static section interleaving, template snapshot passthrough,
	// publish-grade selector validation.
	generated, contracts, err := contractsvc.NewContractService(s.svcCtx.DB).BuildCompositePageSpec(ctx, gameID, env, pageKey, req.Sections, req.ComponentTemplates)
	if err != nil {
		return nil, err
	}
	// Non-empty publish-grade diagnostics (selector validation) mean the draft
	// does not meet publish conditions — reject before execution, otherwise
	// payload evaluation fails downstream with incomplete selectors and an
	// unlocatable error message.
	if issues := specErrorDiagnostics(generated.Diagnostics); len(issues) > 0 {
		return nil, errorx.NewValidationErrorWithDetails("draft page fails publish validation", specDiagnosticDetails(issues))
	}

	// Contract snapshots are projected from contracts already resolved by the
	// generation chain (sharing CanonicalDigest semantics with the publish path).
	snapshots, err := buildDraftBindingContracts(generated.PageSpec.Bindings, contractsvc.FunctionSpecsFromContracts(contracts))
	if err != nil {
		return nil, err
	}
	draft := spec.PublishedPageSpec{
		PageSpec:              generated.PageSpec,
		GameID:                gameID,
		Env:                   env,
		RendererSchemaVersion: rendererSchemaVersion,
		BindingContracts:      snapshots,
	}
	result, replayed, err := s.executeBindingFromSnapshot(ctx, gameID, env, draft, bindingID, req.Context, governanceDraft, runtimeAPIDraftExecute, req.IdempotencyKey)
	return &ConsoleExecuteBindingResponse{Result: result, Replayed: replayed}, err
}

// executeBindingFromSnapshot is the binding execution core: gates, payload
// construction, idempotency claim, approval gate, FunctionInvoke and execution
// logging are shared between published snapshots and draft previews (the
// snapshot is resolved by the caller; the core does not distinguish origins —
// origin differences only show up in governance/runtimeAPI markers).
// When idemKey is non-empty, server-side idempotency is enabled (D4 safe
// retry): a completed key replays the stored result (replayed=true), an
// in-progress key within the window is rejected as unknown-outcome, key misuse
// with different content is rejected; an empty key keeps behavior identical to
// the existing chain without idempotency.
func (s *Service) executeBindingFromSnapshot(
	ctx context.Context,
	gameID string,
	env string,
	page spec.PublishedPageSpec,
	bindingID string,
	execCtx ConsoleBindingExecutionContext,
	governance string,
	runtimeAPI string,
	idemKey string,
) (result spec.PageExecutionResult, replayed bool, err error) {
	executeStartedAt := time.Now()

	binding, ok := findBinding(page.Bindings, bindingID)
	if !ok {
		return spec.PageExecutionResult{}, false, errorx.NewNotFound("page binding not found")
	}
	contract, ok := findContract(page.BindingContracts, bindingID)
	if !ok {
		return spec.PageExecutionResult{}, false, errorx.NewValidationError("binding contract snapshot missing")
	}
	functions, err := loadPublishedFunctionSpecs(ctx, s.svcCtx)
	if err != nil {
		return spec.PageExecutionResult{}, false, err
	}
	requestID := uuid.NewString()
	actor := currentActor(ctx)
	var target string
	var payload json.RawMessage
	// executed marks that the side-effect chain was entered (set after a
	// successful claim; decides whether the idempotency result is written back);
	// replayed marks this return as an idempotent replay — the same action is
	// truly executed only once, and a replay does not duplicate audit or
	// execution logs (one execution record per action).
	var executed bool
	var idemClaimed bool
	ctx, finishSpan := s.startPageExecuteSpan(ctx, gameID, env, page, binding, contract, requestID, actor, runtimeAPI)
	defer func() {
		finishSpan(err, result, target)
		if !replayed {
			s.auditPageExecute(ctx, gameID, env, page, binding, contract, requestID, target, result, err, time.Since(executeStartedAt).Milliseconds(), governance, runtimeAPI)
			// Execution log (R2): approval-kind executions are not logged
			// (the approval record already carries the Payload)
			if s.svcCtx.ExecutionLogWriter != nil && result.Kind != spec.PageExecutionKindApproval {
				status := executionlog.StatusOK
				var respBody interface{}
				if err != nil {
					status = executionlog.StatusFail
					respBody = map[string]string{"error": err.Error()}
				} else if len(result.Data) > 0 {
					respBody = json.RawMessage(result.Data)
				}
				s.svcCtx.ExecutionLogWriter.Log(executionlog.Entry{
					GameID:     gameID,
					Env:        env,
					Source:     executionlog.SourcePage,
					FunctionID: contract.FunctionID,
					PageKey:    page.PageKey,
					BindingID:  bindingID,
					Actor:      actor,
					Status:     status,
					DurationMs: time.Since(executeStartedAt).Milliseconds(),
					TraceID:    result.TraceID,
					Request:    payload,
					Response:   respBody,
				})
			}
		}
		// Only write the idempotency result back when the side-effect chain
		// returns successfully; on failure it stays running — whether the
		// side effect happened is undecidable, so retries with the same key
		// are rejected within the claim window and reclaimed for a rerun
		// once the window expires.
		if executed && idemClaimed && err == nil {
			s.completeExecuteIdempotency(ctx, gameID, env, page.PageKey, bindingID, idemKey, result)
		}
	}()

	// Inner FunctionInvoke no longer logs separately (page source record
	// already covers it)
	ctx = executionlog.WithSkipContext(ctx)
	// T8/D2 execution boundary precedes freshness: when unbound (uploaded
	// material not bound to a runtime), schema staleness is irrelevant — a
	// missing executor is the more fundamental block, and the semantics are
	// mutually exclusive (full function deregistration goes through
	// binding_function_missing and never reaches this branch).
	if err := s.ensureExecutorBound(binding, functions); err != nil {
		return spec.PageExecutionResult{}, false, err
	}
	if err := s.ensureBindingFresh(binding, contract, functions); err != nil {
		return spec.PageExecutionResult{}, false, err
	}
	if err := s.enforcePublishedBindingGovernance(ctx, contract); err != nil {
		return spec.PageExecutionResult{}, false, err
	}

	payload, err = buildBindingPayloadFromSelectors(binding, execCtx)
	if err != nil {
		return spec.PageExecutionResult{}, false, err
	}
	if err := validateBindingExecutePayload(payload, binding, functions); err != nil {
		return spec.PageExecutionResult{}, false, err
	}
	mode := ""
	if binding.Execution.Mode == spec.PageExecutionModeTask {
		mode = "async"
	}
	metadata := bindingExecutionMetadata(page, binding, contract, requestID, governance, runtimeAPI)

	// D4 server-side idempotency claim: after all gates and payload validation
	// pass, before the side effect is dispatched. Not enabled without a key;
	// the chain behaves exactly as before.
	if idemKey != "" {
		claimed, replayResult, cerr := s.claimExecuteIdempotency(ctx, gameID, env, page, binding, contract, bindingID, payload, actor, idemKey)
		if cerr != nil {
			return spec.PageExecutionResult{}, false, cerr
		}
		if replayResult != nil {
			return *replayResult, true, nil
		}
		idemClaimed = claimed
	}
	executed = true

	if contract.Approval.Required {
		approvalID, err := s.createPageApproval(ctx, gameID, env, binding, contract, payload, mode, metadata)
		if err != nil {
			return spec.PageExecutionResult{}, false, err
		}
		return spec.PageExecutionResult{
			Kind:       spec.PageExecutionKindApproval,
			RequestID:  requestID,
			TraceID:    telemetry.TraceIDFromContext(ctx),
			ApprovalID: approvalID,
		}, false, nil
	}

	functionResp, err := function.NewService(s.svcCtx).FunctionInvoke(ctx, &function.FunctionInvokeRequest{
		ID:       binding.FunctionID,
		Payload:  payload,
		GameID:   gameID,
		Env:      env,
		Mode:     mode,
		Metadata: metadata,
	})
	if err != nil {
		return spec.PageExecutionResult{}, false, err
	}
	target = pageExecutionTarget(functionResp)

	// Tech-debt cleanup: buildExecutionResult is a pure constructor (none of
	// its four exits has an error path); the signature was tightened to drop
	// the error return and the unreachable err branch was removed.
	return buildExecutionResult(ctx, requestID, functionResp), false, nil
}

// claimExecuteIdempotency atomically claims the idempotency key and decides
// how this request is handled:
//
//   - claimed=true: this request wins the right to execute (fresh claim or a
//     reclaimed expired leftover row); after the side-effect chain succeeds,
//     completeExecuteIdempotency writes the result back under the same scope;
//   - replayResult != nil: the key already completed, return the stored result
//     (the caller marks replayed, does not re-dispatch side effects, and does
//     not duplicate audit or execution logs);
//   - non-nil err: the same key is still in progress within the window
//     (unknown outcome, 409 idempotency_key_in_use), or the same key was used
//     with different request content (409 idempotency_key_reused).
//
// The request content fingerprint is (page key, page version, bindingId,
// functionId, payload) — payload is derived purely from binding selectors over
// the renderer context, so repeated submissions with the same context are
// byte-identical.
func (s *Service) claimExecuteIdempotency(
	ctx context.Context,
	gameID, env string,
	page spec.PublishedPageSpec,
	binding spec.PageFunctionBinding,
	contract spec.BindingContractSnapshot,
	bindingID string,
	payload json.RawMessage,
	actor string,
	idemKey string,
) (bool, *spec.PageExecutionResult, error) {
	requestHash := pageExecuteIdempotencyHash(
		page.PageKey, strconv.Itoa(page.Version), bindingID, contract.FunctionID, string(payload),
	)
	claims := model.NewPageExecuteIdempotencyModel(s.svcCtx.DB)
	rec, owner, err := claims.Begin(ctx, gameID, env, page.PageKey, bindingID, idemKey, requestHash, actor, contract.FunctionID)
	if err != nil {
		return false, nil, fmt.Errorf("page execute idempotency claim: %w", err)
	}
	if owner || rec == nil {
		return true, nil, nil
	}
	if rec.RequestHash != requestHash {
		return false, nil, errorx.NewConflictWithCode("idempotency_key_reused",
			"幂等键已用于不同请求内容：请更换 Idempotency-Key 后重试",
			map[string]any{"idempotencyKey": idemKey})
	}
	if rec.Status == model.PageExecuteIdempotencyCompleted {
		var stored spec.PageExecutionResult
		if err := json.Unmarshal([]byte(rec.Result), &stored); err != nil {
			return false, nil, fmt.Errorf("page execute idempotency stored result unreadable: %w", err)
		}
		return false, &stored, nil
	}
	return false, nil, errorx.NewConflictWithCode("idempotency_key_in_use",
		"执行仍在进行中，结果未知：请稍后用同一请求重试，服务端将返回落地结果",
		map[string]any{"idempotencyKey": idemKey})
}

// completeExecuteIdempotency writes the idempotency result back under the
// claim scope after the side-effect chain returns successfully. Failure does
// not block the execution return: an unwritten result only affects future
// replays of the same key (it stays running and is reclaimed for a rerun by a
// same-key request once the claim window expires); the current result is
// unaffected.
func (s *Service) completeExecuteIdempotency(ctx context.Context, gameID, env, pageKey, bindingID, idemKey string, result spec.PageExecutionResult) {
	raw, err := json.Marshal(result)
	if err != nil {
		slog.Warn("page execute idempotency: marshal result failed", "idempotencyKey", idemKey, "error", err)
		return
	}
	if err := model.NewPageExecuteIdempotencyModel(s.svcCtx.DB).Complete(ctx, gameID, env, pageKey, bindingID, idemKey, model.JSON(raw)); err != nil {
		slog.Warn("page execute idempotency: complete failed", "idempotencyKey", idemKey, "error", err)
	}
}

// buildDraftBindingContracts freezes binding contract snapshots for draft
// preview execution (sharing CanonicalDigest semantics with the publish path
// so the two ends of freshness evaluation compare digests consistently).
func buildDraftBindingContracts(bindings []spec.PageFunctionBinding, functions map[string]spec.FunctionSpec) ([]spec.BindingContractSnapshot, error) {
	out := make([]spec.BindingContractSnapshot, 0, len(bindings))
	for _, binding := range bindings {
		fn, ok := functions[strings.TrimSpace(binding.FunctionID)]
		if !ok {
			return nil, errorx.NewValidationError("bound function does not exist: " + binding.FunctionID)
		}
		out = append(out, spec.BindingContractSnapshot{
			BindingID:             strings.TrimSpace(binding.ID),
			FunctionID:            strings.TrimSpace(binding.FunctionID),
			FunctionVersion:       strings.TrimSpace(fn.Version),
			InputSchemaDigest:     freshness.CanonicalDigest(fn.InputSchema),
			OutputSchemaDigest:    freshness.CanonicalDigest(fn.OutputSchema),
			Risk:                  fn.Risk,
			Permission:            strings.TrimSpace(fn.Permission),
			Approval:              fn.Approval,
			ExecutionMode:         binding.Execution.Mode,
			RendererSchemaVersion: rendererSchemaVersion,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BindingID < out[j].BindingID })
	return out, nil
}

// ensureExecutorBound T8/D2 execution boundary: when the contract pointed to
// by the binding is unbound (uploaded material not bound to a runtime
// executor), block with a structured 409 executor_unbound — the frontend
// renders an "unbound executor" empty state and guides the operator to bind;
// silent failure or fake-data fallback is forbidden. bound and legacy-default
// (normalized to bound by the projection layer) are unaffected; a function
// that does not exist at all is expressed by ensureBindingFresh's
// binding_function_missing and is not duplicated here.
func (s *Service) ensureExecutorBound(binding spec.PageFunctionBinding, functions map[string]spec.FunctionSpec) error {
	if fn, ok := functions[binding.FunctionID]; ok && fn.ExecutionState == spec.ExecutionStateUnbound {
		return errorx.NewConflictWithCode("executor_unbound",
			"函数尚未绑定运行时执行器，执行已被阻断；请先注册同名函数或在 OpenAPI Sources 完成绑定",
			map[string]any{
				"bindingId":  binding.ID,
				"functionId": binding.FunctionID,
			})
	}
	return nil
}

func (s *Service) ensureBindingFresh(binding spec.PageFunctionBinding, contract spec.BindingContractSnapshot, functions map[string]spec.FunctionSpec) error {
	diags := freshness.EvaluateBinding(binding, contract, functions)
	if len(diags) > 0 {
		return errorx.NewConflictWithCode("binding_stale",
			"页面绑定的函数契约已变化，执行已被阻断；请审阅变更并发布新版本",
			map[string]any{
				"bindingId":  binding.ID,
				"functionId": binding.FunctionID,
				"statuses":   bindingFreshnessStatuses(diags),
			})
	}
	return nil
}

func (s *Service) enforcePublishedBindingGovernance(ctx context.Context, contract spec.BindingContractSnapshot) error {
	permission := strings.TrimSpace(contract.Permission)
	if permission == "" {
		return nil
	}
	_, _, err := logicutils.RequireAnyPermission(ctx, s.svcCtx, "无权执行该页面操作", "admin:all", permission)
	return err
}

func bindingExecutionMetadata(
	page spec.PublishedPageSpec,
	binding spec.PageFunctionBinding,
	contract spec.BindingContractSnapshot,
	requestID string,
	governance string,
	runtimeAPI string,
) map[string]string {
	metadata := map[string]string{
		"page_key":                 page.PageKey,
		"page_category":            page.Category.Key,
		"publish_version":          strconv.Itoa(page.Version),
		"renderer_schema_version":  page.RendererSchemaVersion,
		"base_proposal_key":        page.BaseProposalKey,
		"function_digest":          page.FunctionDigest,
		"semantics_digest":         page.SemanticsDigest,
		"generator_version":        page.GeneratorVersion,
		"binding_id":               binding.ID,
		"binding_usage":            string(binding.Usage),
		"page_request_id":          requestID,
		"page_runtime_api":         runtimeAPI,
		"pageSnapshotGovernance":   governance,
		"function_id":              binding.FunctionID,
		"snapshot_function_id":     contract.FunctionID,
		"snapshot_function_ver":    contract.FunctionVersion,
		"snapshot_execution_mode":  string(contract.ExecutionMode),
		"snapshot_risk":            string(contract.Risk),
		"snapshot_permission":      contract.Permission,
		"snapshot_approval":        strconv.FormatBool(contract.Approval.Required),
		"snapshot_approval_policy": contract.Approval.PolicyKey,
	}
	for key, value := range metadata {
		if strings.TrimSpace(value) == "" {
			delete(metadata, key)
		}
	}
	if page.BaseProposalVersion > 0 {
		metadata["base_proposal_version"] = strconv.Itoa(page.BaseProposalVersion)
	}
	return metadata
}

func (s *Service) createPageApproval(
	ctx context.Context,
	gameID string,
	env string,
	binding spec.PageFunctionBinding,
	contract spec.BindingContractSnapshot,
	payload json.RawMessage,
	mode string,
	metadata map[string]string,
) (string, error) {
	if s == nil || s.svcCtx == nil || s.svcCtx.ApprovalsStore == nil {
		return "", errorx.NewConflict("approval store unavailable")
	}
	functionID := strings.TrimSpace(firstNonEmpty(contract.FunctionID, binding.FunctionID))
	if functionID == "" {
		return "", errorx.NewValidationError("approval binding function is required")
	}
	approvalID := fmt.Sprintf("page_%s_%s", sanitizeApprovalID(functionID), strings.ReplaceAll(uuid.NewString(), "-", ""))
	approval := &approvals.Approval{
		ID:         approvalID,
		State:      "pending",
		FunctionID: functionID,
		GameID:     strings.TrimSpace(gameID),
		Env:        strings.TrimSpace(env),
		Actor:      currentActor(ctx),
		Mode:       strings.TrimSpace(mode),
		Payload:    []byte(payload),
		Metadata:   cloneStringMap(metadata),
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}
	if _, err := s.svcCtx.ApprovalsStore.Create(approval); err != nil {
		return "", fmt.Errorf("failed to create page approval: %w", err)
	}
	// Notify admins with approval permission (silently skipped when no channel
	// is configured); the requester also receives the submission notification.
	if s.svcCtx.NotifyService != nil {
		recipients := approvalRecipients(ctx, s.svcCtx)
		if approval.Actor != "" {
			seen := make(map[string]struct{}, len(recipients)+1)
			for _, r := range recipients {
				seen[r] = struct{}{}
			}
			if _, ok := seen[approval.Actor]; !ok {
				recipients = append(recipients, approval.Actor)
			}
		}
		s.svcCtx.NotifyService.Dispatch(ctx, notify.Event{
			Type:       "approval.created",
			Title:      "新的页面发布审批",
			Message:    "用户 " + approval.Actor + " 提交了页面发布审批，等待处理。",
			Recipients: recipients,
			Priority:   "normal",
			Data: map[string]interface{}{
				"approvalId": approval.ID,
				"gameId":     approval.GameID,
				"env":        approval.Env,
			},
		})
	}
	return approvalID, nil
}

// approvalRecipients lists approval notification recipients (admin role usernames).
func approvalRecipients(ctx context.Context, svcCtx *svc.ServiceContext) []string {
	if svcCtx.AdminModel == nil {
		return nil
	}
	active := 1
	admins, _, err := svcCtx.AdminModel.List(ctx, model.ListAdminsOptions{Role: "admin", Status: &active, Page: 1, PageSize: 200})
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(admins))
	for i := range admins {
		if admins[i].Username != "" {
			out = append(out, admins[i].Username)
		}
	}
	return out
}

// validateBindingExecutePayload shares its verdict engine and unknown-field
// policy with the direct function invoke path (SUI-016): a missing schema
// passes through; a schema that cannot be enforced and a payload that is not
// valid JSON are rejected as schema/payload defects; contract violations
// return the structured 422 the PageSpec protocol documents.
func validateBindingExecutePayload(payload json.RawMessage, binding spec.PageFunctionBinding, functions map[string]spec.FunctionSpec) error {
	fn, ok := functions[strings.TrimSpace(binding.FunctionID)]
	if !ok || len(fn.InputSchema) == 0 {
		return nil
	}
	var schema any
	if err := json.Unmarshal([]byte(fn.InputSchema), &schema); err != nil {
		return errorx.NewValidationErrorWithDetails("binding input schema cannot be enforced", map[string]string{
			"bindingId":  binding.ID,
			"functionId": binding.FunctionID,
			"schema":     "inputSchema",
			"error":      err.Error(),
		})
	}
	verdict, err := validation.ValidateJSONSchemaVerdict(schema, payload)
	if err != nil {
		return errorx.NewValidationErrorWithDetails("binding input schema cannot be enforced", map[string]string{
			"bindingId":  binding.ID,
			"functionId": binding.FunctionID,
			"schema":     "inputSchema",
			"error":      err.Error(),
		})
	}
	if verdict.HasViolations() {
		return errorx.NewValidationErrorWithDetails("binding payload does not match input schema", map[string]string{
			"bindingId":  binding.ID,
			"functionId": binding.FunctionID,
			"schema":     "inputSchema",
			"error":      strings.Join(verdict.AllMessages(), "; "),
		})
	}
	return nil
}

func buildBindingPayloadFromSelectors(binding spec.PageFunctionBinding, execCtx ConsoleBindingExecutionContext) (json.RawMessage, error) {
	if binding.Selectors == nil {
		return nil, errorx.NewValidationError("binding selectors are required for console execution")
	}
	payload := map[string]json.RawMessage{}
	for _, assignment := range binding.Selectors.Input.Assignments {
		value, found, err := resolveSelectorValue(assignment.Source, execCtx)
		if err != nil {
			return nil, err
		}
		if !found {
			if assignment.Source.Kind == spec.SourceSelection {
				return nil, selectionNotProvidedError(binding, assignment)
			}
			continue
		}
		if err := setJSONPointerValue(payload, assignment.Target, value); err != nil {
			return nil, errorx.NewValidationErrorWithDetails("binding selector target is invalid", map[string]string{
				"bindingId": binding.ID,
				"target":    assignment.Target,
				"error":     err.Error(),
			})
		}
	}
	// Tech-debt cleanup: payload values all come from validRawJSON-validated
	// output, pointer subtrees of valid JSON (getJSONPointerValue), or Marshal
	// output; marshaling map[string]json.RawMessage always succeeds, so the
	// unreachable err branch was removed.
	raw, _ := json.Marshal(payload)
	return json.RawMessage(raw), nil
}

// selectionNotProvidedError refuses a binding whose selection source has no
// value in the execution context. Without it the assignment is skipped, the
// function runs with a missing argument (for {"ids":[...]} that became
// {"ids":[]}) and reports a misleading success: demo-game's ban.batch_unban
// answered lifted=0 success=true, or lifted the whole active set when the
// function treats a missing list as "all". An empty selection has its own
// context already, so "absent" must never be read as a caller choice.
func selectionNotProvidedError(binding spec.PageFunctionBinding, assignment spec.InputAssignment) error {
	return errorx.NewValidationErrorWithDetails("binding selection was not provided in the execution context", map[string]string{
		"bindingId":  binding.ID,
		"functionId": binding.FunctionID,
		"target":     assignment.Target,
		"path":       assignment.Source.Path,
	})
}

func resolveSelectorValue(source spec.ValueSource, execCtx ConsoleBindingExecutionContext) (json.RawMessage, bool, error) {
	if t := source.Transform; t != nil {
		switch t.Type {
		case spec.TransformPick, spec.TransformRename, spec.TransformDefault:
		default:
			return nil, false, errorx.NewValidationError("binding selector transform is not supported: " + string(t.Type))
		}
	}
	resolved, found, err := resolveSourceValue(source, execCtx)
	if err != nil {
		return nil, false, err
	}
	if t := source.Transform; t != nil {
		switch t.Type {
		case spec.TransformRename:
			return applyRenameTransform(resolved, found, t)
		case spec.TransformDefault:
			if !found || isNullRawJSON(resolved) {
				// Fallback values may come from legacy data written directly to
				// the DB or bypassing spec validation: invalid JSON is caught
				// here as a semantic 422 instead of surfacing later as a 500
				// from the final Marshal. Missing or empty values are returned
				// as-is (validDefaultParams guards at the spec validation layer).
				raw, ok := t.Params["value"]
				if ok && len(raw) > 0 && !json.Valid(raw) {
					return nil, false, errorx.NewValidationError("default transform value is not valid JSON")
				}
				return t.Params["value"], true, nil
			}
		}
	}
	return resolved, found, nil
}

// resolveSourceValue is the transform-free half of resolveSelectorValue: the
// raw value for the source kind (U8 split so transforms can wrap it).
func resolveSourceValue(source spec.ValueSource, execCtx ConsoleBindingExecutionContext) (json.RawMessage, bool, error) {
	switch source.Kind {
	case spec.SourceLiteral:
		if len(source.Value) == 0 {
			return json.RawMessage("null"), true, nil
		}
		raw, err := validRawJSON(source.Value, "literal")
		return raw, err == nil, err
	case spec.SourceForm:
		return valueFromRawContext(execCtx.Form, source.Path, "form")
	case spec.SourceRow:
		return valueFromRawContext(execCtx.Row, source.Path, "row")
	case spec.SourceSelection:
		if source.Transform != nil && source.Transform.Type == spec.TransformPick {
			return pickSelectionValues(execCtx.Selection, source.Path)
		}
		return valueFromRawContext(execCtx.Selection, source.Path, "selection")
	case spec.SourceDetail:
		return valueFromRawContext(execCtx.Detail, source.Path, "detail")
	case spec.SourcePageState:
		key := strings.TrimSpace(source.Key)
		if key == "" {
			return nil, false, errorx.NewValidationError("page_state selector key is required")
		}
		if execCtx.PageState == nil {
			return nil, false, nil
		}
		raw, ok := execCtx.PageState[key]
		if !ok {
			return nil, false, nil
		}
		return valueFromRawContext(raw, source.Path, "page_state."+key)
	default:
		return nil, false, errorx.NewValidationError("unsupported binding selector source: " + string(source.Kind))
	}
}

// applyRenameTransform maps field names of the source object (or every element
// of a selection array) onto the target vocabulary. The output keeps only
// mapped fields — a controlled whitelist (U8).
func applyRenameTransform(resolved json.RawMessage, found bool, t *spec.TransformSpec) (json.RawMessage, bool, error) {
	if !found || len(resolved) == 0 {
		return nil, false, nil
	}
	// Tech-debt cleanup: a non-empty resolved guarantees validRawJSON never
	// takes its empty-value shortcut (that branch was removed when the
	// signature was tightened); found is always a synonym for err==nil.
	raw, err := validRawJSON(resolved, "rename source")
	if err != nil {
		return nil, false, err
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, false, errorx.NewBadRequest("rename transform source must be valid JSON")
	}
	renameOne := func(obj map[string]any) map[string]any {
		out := make(map[string]any, len(t.Params))
		for from, rawTo := range t.Params {
			var to string
			if err := json.Unmarshal(rawTo, &to); err != nil {
				continue
			}
			if v, exists := obj[from]; exists {
				out[to] = v
			}
		}
		return out
	}
	switch typed := value.(type) {
	case map[string]any:
		// Tech-debt cleanup: renameOne's inputs and outputs are all Unmarshal
		// products (values in the JSON-representable domain), so re-marshaling
		// always succeeds and the unreachable err branch was removed (same
		// below).
		out, _ := json.Marshal(renameOne(typed))
		return out, true, nil
	case []any:
		mapped := make([]any, 0, len(typed))
		for _, item := range typed {
			obj, isObj := item.(map[string]any)
			if !isObj {
				return nil, false, errorx.NewValidationError("rename transform requires object rows in selection")
			}
			mapped = append(mapped, renameOne(obj))
		}
		out, _ := json.Marshal(mapped)
		return out, true, nil
	default:
		return nil, false, errorx.NewValidationError("rename transform requires an object or selection source")
	}
}

// buildExecutionResult classifies the function invoke response into a page
// execution result (sync/task/approval).
// Tech-debt cleanup: pure constructor, none of its four exits has an error
// path; the error return value was removed with the tightened signature.
func buildExecutionResult(ctx context.Context, requestID string, resp *function.FunctionInvokeResponse) spec.PageExecutionResult {
	if strings.TrimSpace(requestID) == "" {
		requestID = uuid.NewString()
	}
	traceID := telemetry.TraceIDFromContext(ctx)
	if resp == nil {
		return spec.PageExecutionResult{
			Kind:      spec.PageExecutionKindSync,
			RequestID: requestID,
			TraceID:   traceID,
		}
	}
	if resp.ApprovalRequired {
		return spec.PageExecutionResult{
			Kind:       spec.PageExecutionKindApproval,
			RequestID:  requestID,
			TraceID:    traceID,
			ApprovalID: resp.ApprovalID,
		}
	}
	if resp.TaskId != "" {
		return spec.PageExecutionResult{
			Kind:      spec.PageExecutionKindTask,
			RequestID: requestID,
			TraceID:   traceID,
			TaskID:    resp.TaskId,
		}
	}
	return spec.PageExecutionResult{
		Kind:      spec.PageExecutionKindSync,
		RequestID: requestID,
		TraceID:   traceID,
		Data:      resp.Result,
	}
}

func (s *Service) startPageExecuteSpan(
	ctx context.Context,
	gameID string,
	env string,
	page spec.PublishedPageSpec,
	binding spec.PageFunctionBinding,
	contract spec.BindingContractSnapshot,
	requestID string,
	actor string,
	runtimeAPI string,
) (context.Context, func(error, spec.PageExecutionResult, string)) {
	if s == nil || s.svcCtx == nil || s.svcCtx.Telemetry == nil {
		return ctx, func(error, spec.PageExecutionResult, string) {}
	}
	startedAt := time.Now()
	nextCtx, span := s.svcCtx.Telemetry.StartSpan(ctx, "page.binding.execute",
		attribute.String("request.id", requestID),
		attribute.String("game.id", gameID),
		attribute.String("game.env", env),
		attribute.String("actor", actor),
		attribute.String("page.runtime_api", runtimeAPI),
		attribute.String("page.key", page.PageKey),
		attribute.Int("page.publish_version", page.Version),
		attribute.String("page.base_proposal_key", strings.TrimSpace(page.BaseProposalKey)),
		attribute.Int("page.base_proposal_version", page.BaseProposalVersion),
		attribute.String("page.function_digest", strings.TrimSpace(page.FunctionDigest)),
		attribute.String("page.semantics_digest", strings.TrimSpace(page.SemanticsDigest)),
		attribute.String("page.generator_version", strings.TrimSpace(page.GeneratorVersion)),
		attribute.String("page.binding_id", binding.ID),
		attribute.String("function.id", binding.FunctionID),
		attribute.String("page.binding_usage", string(binding.Usage)),
		attribute.String("page.execution_mode", string(binding.Execution.Mode)),
		attribute.String("page.snapshot_risk", string(contract.Risk)),
		attribute.String("page.snapshot_permission", strings.TrimSpace(contract.Permission)),
		attribute.Bool("page.snapshot_approval_required", contract.Approval.Required),
		attribute.String("page.snapshot_approval_policy", strings.TrimSpace(contract.Approval.PolicyKey)),
	)
	return nextCtx, func(err error, result spec.PageExecutionResult, target string) {
		attrs := []attribute.KeyValue{
			attribute.String("trace_id", telemetry.TraceIDFromContext(nextCtx)),
			attribute.String("page.result_kind", string(result.Kind)),
		}
		if target != "" {
			attrs = append(attrs, attribute.String("target", target))
		}
		if result.TaskID != "" {
			attrs = append(attrs, attribute.String("task.id", result.TaskID))
		}
		if result.ApprovalID != "" {
			attrs = append(attrs, attribute.String("approval.id", result.ApprovalID))
		}
		s.svcCtx.Telemetry.EndSpan(span, startedAt, err, attrs...)
	}
}

func (s *Service) auditPageExecute(
	ctx context.Context,
	gameID string,
	env string,
	page spec.PublishedPageSpec,
	binding spec.PageFunctionBinding,
	contract spec.BindingContractSnapshot,
	requestID string,
	target string,
	result spec.PageExecutionResult,
	executeErr error,
	elapsedMs int64,
	governance string,
	runtimeAPI string,
) {
	if s == nil || s.svcCtx == nil || s.svcCtx.AuditService == nil {
		return
	}
	actor := currentActor(ctx)
	outcome := "success"
	errorMessage := ""
	if executeErr != nil {
		outcome = "failure"
		errorMessage = executeErr.Error()
	}
	traceID := result.TraceID
	if traceID == "" {
		traceID = telemetry.TraceIDFromContext(ctx)
	}
	details := map[string]interface{}{
		"request_id":                 requestID,
		"traceId":                    traceID,
		"gameId":                     gameID,
		"env":                        env,
		"page_key":                   page.PageKey,
		"page_runtime_api":           runtimeAPI,
		"page_snapshot_governance":   governance,
		"publish_version":            page.Version,
		"base_proposal_key":          strings.TrimSpace(page.BaseProposalKey),
		"base_proposal_version":      page.BaseProposalVersion,
		"function_digest":            strings.TrimSpace(page.FunctionDigest),
		"semantics_digest":           strings.TrimSpace(page.SemanticsDigest),
		"generator_version":          strings.TrimSpace(page.GeneratorVersion),
		"binding_id":                 binding.ID,
		"binding_usage":              string(binding.Usage),
		"function_id":                binding.FunctionID,
		"target":                     target,
		"execution_mode":             string(binding.Execution.Mode),
		"snapshot_risk":              string(contract.Risk),
		"snapshot_permission":        strings.TrimSpace(contract.Permission),
		"snapshot_approval_required": contract.Approval.Required,
		"snapshot_approval_policy":   strings.TrimSpace(contract.Approval.PolicyKey),
		"result_kind":                string(result.Kind),
		"elapsed_ms":                 elapsedMs,
		"taskId":                     result.TaskID,
		"approvalId":                 result.ApprovalID,
		"diagnostic_count":           len(result.Diagnostics),
	}
	_, err := s.svcCtx.AuditService.Log(ctx, audit.EventPageExecute,
		audit.WithActorID(actor, "user", actor),
		audit.WithResource(audit.ResourceInfo{
			Type:        "page",
			ID:          page.PageKey,
			Name:        page.PageKey,
			GameID:      gameID,
			Environment: env,
			Metadata: map[string]string{
				"binding_id":  binding.ID,
				"function_id": binding.FunctionID,
				"target":      target,
				"risk":        string(contract.Risk),
				"permission":  strings.TrimSpace(contract.Permission),
			},
		}),
		audit.WithDetails(details),
		audit.WithContext(audit.AuditContext{
			RequestID: requestID,
			TraceID:   traceID,
			Service:   "console",
			Tags: map[string]string{
				"page_key":    page.PageKey,
				"binding_id":  binding.ID,
				"function_id": binding.FunctionID,
				"target":      target,
			},
		}),
		audit.WithOutcome(outcome, errorMessage),
	)
	if err != nil {
		s.svcCtx.AuditService.ReportWriteGap(ctx, audit.EventPageExecute, err)
	}
}

func pageExecutionTarget(resp *function.FunctionInvokeResponse) string {
	if resp == nil {
		return ""
	}
	if agentID := strings.TrimSpace(resp.ExecutionMetadata["agentId"]); agentID != "" {
		return agentID
	}
	if resp.Broadcast != nil {
		targets := make([]string, 0, len(resp.Broadcast.Results))
		for _, item := range resp.Broadcast.Results {
			agentID := strings.TrimSpace(item.AgentID)
			if agentID != "" {
				targets = append(targets, agentID)
			}
		}
		if len(targets) > 0 {
			sort.Strings(targets)
			return strings.Join(targets, ",")
		}
	}
	return ""
}

func currentActor(ctx context.Context) string {
	actor, err := logicutils.CurrentUsername(ctx)
	if err != nil {
		return "unknown"
	}
	return actor
}

func findBinding(bindings []spec.PageFunctionBinding, bindingID string) (spec.PageFunctionBinding, bool) {
	for _, binding := range bindings {
		if binding.ID == bindingID {
			return binding, true
		}
	}
	return spec.PageFunctionBinding{}, false
}

func findContract(contracts []spec.BindingContractSnapshot, bindingID string) (spec.BindingContractSnapshot, bool) {
	for _, contract := range contracts {
		if contract.BindingID == bindingID {
			return contract, true
		}
	}
	return spec.BindingContractSnapshot{}, false
}

func loadPublishedFunctionSpecs(ctx context.Context, svcCtx *svc.ServiceContext) (map[string]spec.FunctionSpec, error) {
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.DB == nil {
		return nil, errorx.NewInternalError("function contract database is not initialized")
	}
	return contractsvc.FunctionSpecsByScope(ctx, model.NewFunctionContractModel(svcCtx.DB), gameID, env)
}

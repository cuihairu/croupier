package functioninvoke

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	"github.com/cuihairu/croupier/internal/platform/functioncontract"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

// Invoke is the single execution chain for function invocation (moved
// line-by-line from internal/api/function functionInvoke, semantics
// unchanged): scope follows the middleware-resolved value in ctx →
// routing-semantics pre-validation → disable interception → allocation gate →
// telemetry → policy approval/audit → input contract validation → dispatch →
// audit and execution trail.
func Invoke(ctx context.Context, svcCtx *svc.ServiceContext, req *Request) (*Response, error) {
	scope, err := svc.CurrentScope(ctx)
	if err != nil {
		return nil, errorx.NewBadRequest("游戏环境 scope 缺失")
	}
	// Scope is resolved and authorized by middleware. Request body values are
	// ignored so they can never redirect an invocation to another agent scope.
	req.GameID = scope.GameID
	req.Env = scope.Env
	// Routing-semantics pre-validation (400-level): targeted without
	// targetServiceId / hash without hashKey / broadcast combined with async are
	// client errors and must be intercepted before policy and dispatch rather
	// than silently falling back to lb or silently going async.
	if err := ValidateInvokeRoute(req); err != nil {
		return nil, err
	}
	startedAt := time.Now()
	var spanErr error
	if svcCtx != nil && svcCtx.Telemetry != nil {
		nextCtx, span := svcCtx.Telemetry.StartSpan(ctx, "function.invoke",
			attribute.String("function.id", req.ID),
			attribute.String("function.mode", strings.TrimSpace(req.Mode)),
			attribute.String("function.route", strings.TrimSpace(req.Route)),
			attribute.String("game.id", strings.TrimSpace(req.GameID)),
			attribute.String("game.env", strings.TrimSpace(req.Env)),
		)
		// Reflow bridge: function invocation is the core business event of the
		// analytics pipeline (T12 gap #4 — the bridge existed but the sender was
		// never wired up, so events never reached ClickHouse)
		svcCtx.Telemetry.BridgeFunctionCall(nextCtx, "function.call",
			attribute.String("function.id", req.ID),
			attribute.String("function.mode", strings.TrimSpace(req.Mode)),
			attribute.String("function.route", strings.TrimSpace(req.Route)),
			attribute.String("game.id", strings.TrimSpace(req.GameID)),
			attribute.String("game.env", strings.TrimSpace(req.Env)),
		)
		defer func() {
			eventType := "function.call.success"
			completionAttrs := []attribute.KeyValue{
				attribute.String("function.id", req.ID),
				attribute.String("game.id", strings.TrimSpace(req.GameID)),
				attribute.String("game.env", strings.TrimSpace(req.Env)),
			}
			if spanErr != nil {
				eventType = "function.call.error"
				completionAttrs = append(completionAttrs, attribute.String("error.message", spanErr.Error()))
			}
			svcCtx.Telemetry.BridgeFunctionCall(nextCtx, eventType, completionAttrs...)
			svcCtx.Telemetry.EndSpan(span, startedAt, spanErr)
		}()
		ctx = nextCtx
	}

	// Execution admission (ARCH-024 unified governance): disable/allocation/
	// subject/policy approval/input contract/audit verdict converge into
	// Govern, sharing one chain with /tasks Start and schedule triggers.
	governed, err := Govern(ctx, svcCtx, req, Subject{Kind: SubjectHuman})
	if err != nil {
		spanErr = err
		return nil, err
	}
	if governed.ApprovalRequired {
		return &Response{
			TaskId:            "",
			ApprovalID:        governed.ApprovalID,
			ApprovalRequired:  true,
			ApprovalWorkflow:  governed.ApprovalWorkflow,
			Result:            nil,
			TraceID:           telemetry.TraceIDFromContext(ctx),
			ExecutionMetadata: CloneMetadata(req.Metadata),
		}, nil
	}
	admin := governed.Admin
	roleNames := governed.RoleNames
	functionPolicy := governed.FunctionPolicy

	// D1/D2/D3: functions declaring the durable idempotency capability register
	// a business operation credential before dispatch. Registration failure is
	// fail-closed (capability/fingerprint/storage faults must not leave side
	// effects unguarded); a replay hitting the same credential continues
	// dispatch (game-side dedup is the integrator's responsibility per its
	// capability declaration).
	var actor string
	if admin != nil {
		actor = admin.Username
	}
	operation, err := beginDurableOperation(ctx, svcCtx, req, actor)
	if err != nil {
		spanErr = err
		return nil, err
	}
	if operation != nil {
		// operationId is written back into the request when generated on the
		// platform side, so Response/audit read it from the same source.
		req.OperationID = operation.operationID
	}

	payload := InvokePayload(req)

	metadata := map[string]string{
		"async": "false",
	}
	for key, value := range req.Metadata {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		metadata[key] = value
	}
	if req.Mode == "async" {
		metadata["async"] = "true"
	}
	// Synchronous invocation budget (ms) → conventional key timeout_ms: the
	// contract declaration is the upper bound; an explicit caller value must
	// not exceed the contract (declaration is the contract); if neither
	// exists, nothing is injected (each layer keeps its global default).
	if req.Mode != "async" {
		if effective := EffectiveTimeoutMs(ctx, svcCtx, req); effective > 0 {
			metadata["timeoutMs"] = strconv.Itoa(effective)
		}
	}
	if gameID := strings.TrimSpace(req.GameID); gameID != "" {
		metadata["gameId"] = gameID
	}
	if env := strings.TrimSpace(req.Env); env != "" {
		metadata["env"] = env
	}
	if route := strings.TrimSpace(req.Route); route != "" {
		metadata["route"] = route
	}
	if targetServiceID := strings.TrimSpace(req.TargetServiceID); targetServiceID != "" {
		metadata["targetServiceId"] = targetServiceID
	}
	if hashKey := strings.TrimSpace(req.HashKey); hashKey != "" {
		metadata["hashKey"] = hashKey
	}
	// D1: operationId is delivered to the game side via metadata; the game uses
	// it for persistent dedup (D3).
	if operation != nil {
		metadata["operationId"] = operation.operationID
	}

	// Record the operator
	if admin != nil {
		metadata["actor"] = admin.Username
	}
	metadata = telemetry.InjectContext(ctx, metadata)

	var result *Response
	var invokeErr error

	if req.Mode == "async" {
		taskResp, err := svcCtx.Dispatcher.StartTaskRequest(ctx, utils.BuildInvokeRequest(req.ID, payload, metadata))
		if err != nil {
			invokeErr = err
		} else {
			result = &Response{
				TaskId:            taskResp.GetTaskId(),
				Result:            nil,
				TraceID:           telemetry.TraceIDFromContext(ctx),
				ExecutionMetadata: CloneMetadata(metadata),
			}
		}
	} else if strings.EqualFold(strings.TrimSpace(req.Route), "broadcast") {
		broadcast, err := svcCtx.Dispatcher.InvokeBroadcast(ctx, utils.BuildInvokeRequest(req.ID, payload, metadata))
		if err != nil {
			invokeErr = err
		} else {
			result = BuildBroadcastResponse(broadcast)
			result.TraceID = telemetry.TraceIDFromContext(ctx)
			result.ExecutionMetadata = CloneMetadata(metadata)
		}
	} else {
		resp, err := svcCtx.Dispatcher.InvokeRequest(ctx, utils.BuildInvokeRequest(req.ID, payload, metadata))
		if err != nil {
			invokeErr = err
		} else {
			result = &Response{
				TraceID:           telemetry.TraceIDFromContext(ctx),
				ExecutionMetadata: CloneMetadata(metadata),
			}
			if resp != nil && len(resp.GetPayload()) > 0 {
				result.Result = RawJSONFromBytes(resp.GetPayload())
			}
		}
	}

	// D3/D4: after dispatch returns, finalize the credential as envelope/unknown
	// and surface the credential view on the Response. A failed finalize write
	// does not rewrite the invocation result semantics (side effects are backed
	// by the credential row and the D4 scan), but the credential view is
	// surfaced as unknown — never claim a terminal state.
	var errOperationID, errOutcome string
	if operation != nil {
		outcome, finalizeErr := finalizeDurableOperation(ctx, operation, result, invokeErr)
		if finalizeErr != nil {
			outcome = model.BizOpOutcomeUnknown
		}
		if invokeErr != nil {
			// Error responses must carry the credential view: clients replay via
			// operationId (R3) or query for convergence (D4).
			errOperationID, errOutcome = operation.operationID, outcome
		} else if result != nil {
			result.OperationID = operation.operationID
			result.Outcome = outcome
		}
	}

	// Audit logging: log function invocation if policy requires audit
	if svcCtx.AuditService != nil && functionPolicy != nil && functionPolicy.RequireAudit {
		invokeDurationMs := time.Since(startedAt).Milliseconds()
		AuditFunctionInvoke(ctx, svcCtx, req.ID, admin, roleNames, functionPolicy, invokeErr, invokeDurationMs)
	}

	// Execution trail (R1): payload-level request/response persisted
	// asynchronously (decoupled from require_audit); internal invokes bound to
	// page execution are covered by the page-source record and skipped here to
	// avoid double writes
	if svcCtx.ExecutionLogWriter != nil && !executionlog.Skipped(ctx) {
		invokeDurationMs := time.Since(startedAt).Milliseconds()
		var actor string
		if admin != nil {
			actor = admin.Username
		}
		status := executionlog.StatusOK
		var responseBody interface{}
		if invokeErr != nil {
			status = executionlog.StatusFail
			responseBody = map[string]string{"error": invokeErr.Error()}
		} else if result != nil && len(result.Result) > 0 {
			responseBody = json.RawMessage(result.Result)
		}
		scope := svc.GameScopeFromContext(ctx)
		svcCtx.ExecutionLogWriter.Log(executionlog.Entry{
			GameID:     scope.GameID,
			Env:        scope.Env,
			Source:     executionlog.SourceInvoke,
			FunctionID: req.ID,
			Actor:      actor,
			Route:      strings.TrimSpace(req.Route),
			Status:     status,
			DurationMs: invokeDurationMs,
			TraceID:    telemetry.TraceIDFromContext(ctx),
			Request:    json.RawMessage(payload),
			Response:   responseBody,
		})
	}

	if invokeErr != nil {
		spanErr = invokeErr
		return &Response{
			TaskId:      "",
			Result:      nil,
			TraceID:     telemetry.TraceIDFromContext(ctx),
			OperationID: errOperationID,
			Outcome:     errOutcome,
		}, invokeErr
	}

	return result, nil
}

// ValidateInvokeInput validates the payload against the function descriptor's
// inputSchema before dispatch. It passes through when there is no descriptor
// or the schema does not compile; a compilable contract runs full JSON Schema
// validation so the HTTP API and the logic entry do not interpret the same
// contract differently.
func ValidateInvokeInput(ctx context.Context, svcCtx *svc.ServiceContext, req *Request, payload []byte) error {
	if svcCtx == nil || svcCtx.FunctionModel == nil {
		return nil
	}
	functionID := strings.TrimSpace(req.ID)
	if functionID == "" {
		return nil
	}
	descs, err := svcCtx.FunctionModel.ListDescriptors(ctx, functionID)
	if err != nil {
		// ARCH-027: a contract read failure must not be treated as "no schema"
		// and skip validation. Only legacy functions that truly have no descriptor
		// (err==nil with zero rows) may skip; a query failure is rejected
		// fail-closed (a storage failure is semantically a 500, not a reason to
		// feed a bad request to the executor).
		return fmt.Errorf("读取函数输入契约失败（fail-closed）: %w", err)
	}
	if len(descs) == 0 {
		// Legacy function truly has no schema: nothing to validate, keep allowing it.
		return nil
	}
	return functioncontract.ValidateInput(descs[0].Input, payload) // ListDescriptors is ordered by version descending; take the latest contract
}

// ValidateInvokeRoute enforces routing semantics before policy and dispatch.
// Both production entries (HTTP and the logic thin shell) share this gate so
// targeted calls can never silently fall back to load balancing.
func ValidateInvokeRoute(req *Request) error {
	if req == nil {
		return errorx.NewBadRequest("invoke request is required")
	}

	route := strings.ToLower(strings.TrimSpace(req.Route))
	if route == "" {
		route = "lb"
	}
	switch route {
	case "lb":
	case "targeted":
		if strings.TrimSpace(req.TargetServiceID) == "" {
			return errorx.NewBadRequest("target_service_id is required for route=targeted")
		}
	case "hash":
		if strings.TrimSpace(req.HashKey) == "" {
			return errorx.NewBadRequest("hash_key is required for route=hash")
		}
	case "broadcast":
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		if mode == "async" || mode == "task" || mode == "start_task" {
			return errorx.NewBadRequest("route=broadcast is only supported for synchronous invoke")
		}
	default:
		return errorx.NewBadRequest("invalid route " + route)
	}
	req.Route = route
	return nil
}

func CloneMetadata(metadata map[string]string) map[string]string {
	if len(metadata) == 0 {
		return nil
	}
	out := make(map[string]string, len(metadata))
	for key, value := range metadata {
		out[key] = value
	}
	return out
}

func IsApprovedContinuation(metadata map[string]string) bool {
	if metadata == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(metadata["approvalBypass"]), "approved")
}

// IsPageSnapshotGoverned reports whether the invocation is governed by a page
// snapshot (page-level gates already ran; the function-level policy approval
// gate must be skipped to avoid a second approval). Two governance sources:
//   - "validated": published page snapshot (approval continuation re-reads the
//     snapshot version to check freshness);
//   - "draft": draft preview execution (page has no snapshot; approval
//     continuation checks freshness by contract version).
func IsPageSnapshotGoverned(metadata map[string]string) bool {
	if metadata == nil {
		return false
	}
	governance := strings.TrimSpace(metadata["pageSnapshotGovernance"])
	return strings.EqualFold(governance, "validated") || strings.EqualFold(governance, "draft")
}

// EffectiveTimeoutMs computes the injected budget for a synchronous call:
//
//	explicit = req.TimeoutMs (explicit caller declaration)
//	declared = contract FunctionContract.TimeoutMs (function contract declaration)
//
// Semantics (declaration is the contract): an explicit value must not exceed
// the contract upper bound → effective = min(explicit, declared) (both
// present); contract only → declared; explicit only → explicit; neither → 0
// (nothing injected; each layer keeps its global default). A contract read
// failure is treated as undeclared (a query problem must not block the call —
// the timeout budget is an optimization, not an admission requirement).
func EffectiveTimeoutMs(ctx context.Context, svcCtx *svc.ServiceContext, req *Request) int {
	explicit := req.TimeoutMs
	if explicit < 0 {
		explicit = 0
	}
	declared := DeclaredTimeoutMs(ctx, svcCtx, req)
	switch {
	case declared > 0 && explicit > 0:
		return min(explicit, declared)
	case declared > 0:
		return declared
	default:
		return explicit
	}
}

// DeclaredTimeoutMs reads the synchronous budget (ms) declared by the
// function contract; no contract / no declaration / read failure → 0.
func DeclaredTimeoutMs(ctx context.Context, svcCtx *svc.ServiceContext, req *Request) int {
	if svcCtx == nil || svcCtx.DB == nil {
		return 0
	}
	gameID := strings.TrimSpace(req.GameID)
	env := strings.TrimSpace(req.Env)
	if gameID == "" || env == "" {
		return 0
	}
	contract, err := model.NewFunctionContractModel(svcCtx.DB).
		FindByScopeAndFunctionID(ctx, gameID, env, strings.TrimSpace(req.ID))
	if err != nil || contract == nil {
		return 0
	}
	return int(contract.TimeoutMs)
}

// InvokePayload picks the invocation payload: payload first, then params,
// empty object as the fallback.
func InvokePayload(req *Request) []byte {
	if req == nil {
		return []byte("null")
	}
	if len(req.Payload) > 0 {
		return append([]byte(nil), req.Payload...)
	}
	if len(req.Params) > 0 {
		return append([]byte(nil), req.Params...)
	}
	return []byte("{}")
}

// BuildBroadcastResponse aggregates per-agent outcomes from a broadcast
// invocation. The legacy Result field is populated with the first successful
// response so existing clients that don't know about Broadcast keep working.
func BuildBroadcastResponse(b *dispatch.BroadcastInvocation) *Response {
	if b == nil {
		return &Response{Broadcast: &BroadcastResult{}}
	}

	out := &Response{
		Broadcast: &BroadcastResult{
			Total:   b.Total,
			Success: len(b.Successes),
			Failure: len(b.Failures),
			Results: make([]BroadcastAgentItem, 0, b.Total),
		},
	}

	for _, s := range b.Successes {
		item := BroadcastAgentItem{AgentID: s.AgentID}
		if s.Response != nil && len(s.Response.GetPayload()) > 0 {
			item.Result = RawJSONFromBytes(s.Response.GetPayload())
			if out.Result == nil {
				out.Result = item.Result
			}
		}
		out.Broadcast.Results = append(out.Broadcast.Results, item)
	}

	for _, f := range b.Failures {
		out.Broadcast.Results = append(out.Broadcast.Results, BroadcastAgentItem{
			AgentID: f.AgentID,
			Error:   f.Err.Error(),
		})
	}

	return out
}

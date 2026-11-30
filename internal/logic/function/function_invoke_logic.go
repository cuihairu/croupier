package function

import (
	"context"
	"strings"

	"github.com/cuihairu/croupier/internal/logic/utils"
	functioninvoke "github.com/cuihairu/croupier/internal/platform/functioninvoke"
	"github.com/cuihairu/croupier/internal/svc"
)

// FunctionInvokeLogic is the thin shell of the historical logic-side invoke entry point.
//
// 2026-10-22 consolidation: the function-invoke execution chain lives solely in
// internal/platform/functioninvoke (the same implementation as the production
// internal/api/function HTTP entry; scope, disable, assignment, policy approval, audit
// and execution trail share one source). This type no longer holds any bypass execution
// implementation and only adapts DTOs and forwards; per-entry behavioral differences:
//   - scope: the programmatic entry receives (gameId, env) explicitly from the caller and
//     authorizes them via RequireGameEnvScope before forwarding (equivalent to the
//     resolve+authorize GameDBMiddleware performs on the HTTP side), then enters the
//     unified execution chain with the ctx scope; request-body values no longer
//     participate in routing separately;
//   - disable/assignment/approval/audit/trail: fully inherited from the unified execution
//     chain; the old implementation's no-approval direct-execution bypass is gone; mode
//     semantics follow the production entry (only async goes through tasks; task/start_task
//     dispatch synchronously).
type FunctionInvokeLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Invoke function (thin-shell forwarding)
func NewFunctionInvokeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FunctionInvokeLogic {
	return &FunctionInvokeLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FunctionInvokeLogic) FunctionInvoke(req *FunctionInvokeRequest) (*FunctionInvokeResponse, error) {
	if req == nil {
		req = &FunctionInvokeRequest{}
	}
	functionID, err := utils.ValidateFunctionID(req.ID)
	if err != nil {
		return nil, err
	}

	gameID := strings.TrimSpace(req.GameID)
	env := strings.TrimSpace(req.Env)

	// Entry scope authorization (the same gate GameDBMiddleware performs on the HTTP side).
	admin, roles, err := utils.LoadCurrentAdmin(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	roleNames := utils.RoleNamesFromModels(roles)
	if err := utils.RequireGameEnvScope(l.ctx, l.svcCtx, admin.ID, roleNames, gameID, env); err != nil {
		return nil, err
	}

	// The programmatic entry enters the unified execution chain with an explicit scope (equivalent to the trusted scope resolved by the middleware).
	ctx := svc.WithGameScope(l.ctx, svc.GameScope{GameID: gameID, Env: env})
	resp, err := functioninvoke.Invoke(ctx, l.svcCtx, &functioninvoke.Request{
		ID:              functionID,
		Params:          req.Params,
		Payload:         req.Payload,
		GameID:          gameID,
		Env:             env,
		Mode:            req.Mode,
		Route:           req.Route,
		TargetServiceID: req.TargetServiceID,
		HashKey:         req.HashKey,
		Metadata:        req.Metadata,
		OperationID:     req.OperationID,
	})
	if err != nil {
		return nil, err
	}
	return functionInvokeResponseFromUnified(resp), nil
}

func functionInvokeResponseFromUnified(resp *functioninvoke.Response) *FunctionInvokeResponse {
	if resp == nil {
		return nil
	}
	out := &FunctionInvokeResponse{
		Result:           resp.Result,
		TaskId:           resp.TaskId,
		ApprovalID:       resp.ApprovalID,
		ApprovalRequired: resp.ApprovalRequired,
		ApprovalWorkflow: resp.ApprovalWorkflow,
		OperationID:      resp.OperationID,
		Outcome:          resp.Outcome,
	}
	if resp.Broadcast != nil {
		items := make([]BroadcastAgentItem, 0, len(resp.Broadcast.Results))
		for _, item := range resp.Broadcast.Results {
			items = append(items, BroadcastAgentItem{AgentID: item.AgentID, Result: item.Result, Error: item.Error})
		}
		out.Broadcast = &BroadcastResult{
			Total:   resp.Broadcast.Total,
			Success: resp.Broadcast.Success,
			Failure: resp.Broadcast.Failure,
			Results: items,
		}
		// Same as the old behavior: the first successful response is mirrored into Result, for callers that only read Result.
		out.Result = resp.Result
	}
	return out
}

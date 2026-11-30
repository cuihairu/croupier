package main

import (
	"context"
	"fmt"

	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/telemetry"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// meshForwarder adapts Dispatcher's HA forwarding: it translates calls
// targeting agents held by remote instances into ForwardedInvoke frames and
// sends them to the owner over the interconnect mesh. Caller context
// (username/roles/adminId/game/env/traceId) is passed through for audit on
// the owner side. All three call kinds (invoke/start_task/cancel_task)
// share one frame format, with Kind mapped from MsgID.
type meshForwarder struct {
	mesh *cluster.MeshInterconnect
}

func newMeshForwarder(mesh *cluster.MeshInterconnect) *meshForwarder {
	return &meshForwarder{mesh: mesh}
}

func (f *meshForwarder) Forward(ctx context.Context, call *dispatch.RemoteCall) ([]byte, error) {
	req := &cluster.ForwardedInvoke{
		AgentID:        call.AgentID,
		FunctionID:     call.FunctionID,
		Payload:        call.Payload,
		Metadata:       call.Metadata,
		IdempotencyKey: call.IdempotencyKey,
		TaskID:         call.TaskID,
		Caller:         callerFromContext(ctx, call.Metadata),
	}
	switch call.MsgID {
	case protocol.MsgStartTaskRequest:
		req.Kind = cluster.ForwardKindStartTask
	case protocol.MsgCancelTaskRequest:
		req.Kind = cluster.ForwardKindCancel
	}
	res, err := f.mesh.Forward(ctx, call.AgentID, req)
	if err != nil {
		// Unreachable-class errors (no route/dial failure/hop limit exceeded) flag the call for retry with another candidate.
		return nil, fmt.Errorf("mesh forward: %w", err)
	}
	if res.NotOwner {
		return nil, fmt.Errorf("mesh forward: owner changed: %s", res.Error)
	}
	if !res.OK {
		return nil, fmt.Errorf("remote invoke failed: %s", res.Error)
	}
	return res.Payload, nil
}

// callerFromContext builds a CallerContext from the call-chain ctx and call
// metadata. On HTTP paths the identity is injected into the request ctx by
// svc.AuthMiddleware (string keys username/roles/adminID, uint key adminID);
// ctx from background dispatches such as the scheduler has no identity, so
// those fields are left empty (same semantics as background-task auditing
// on the local path). TraceID comes from the telemetry ctx (the dispatch
// layer has already called ExtractContext and started a span).
func callerFromContext(ctx context.Context, metadata map[string]string) cluster.CallerContext {
	caller := cluster.CallerContext{
		GameID: metadata["gameId"],
		Env:    metadata["env"],
	}
	if ctx == nil {
		return caller
	}
	if v, ok := ctx.Value("username").(string); ok {
		caller.Username = v
	}
	if v, ok := ctx.Value("roles").([]string); ok {
		caller.Roles = v
	}
	if v, ok := ctx.Value("adminID").(uint); ok {
		caller.AdminID = v
	}
	caller.TraceID = telemetry.TraceIDFromContext(ctx)
	return caller
}

var _ dispatch.RemoteForwarder = (*meshForwarder)(nil)

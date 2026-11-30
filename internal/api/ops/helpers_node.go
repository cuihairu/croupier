package ops

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

func opsNodes(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodesRequest) (*OpsNodesResponse, error) {
	// The global scope (X-Game-ID/X-Env headers, injected by GameDBMiddleware)
	// determines node visibility: switching game/env filters the list accordingly.
	scope := svc.GameScopeFromContext(ctx)
	gameID := strings.TrimSpace(scope.GameID)
	env := strings.TrimSpace(scope.Env)
	return &OpsNodesResponse{
		Nodes: listNodes(ctx, svcCtx, gameID, env, ""),
	}, nil
}

func opsNodeCommands(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodeCommandsRequest) (*OpsNodeCommandsResponse, error) {
	// Return available commands for the node
	commands := []NodeCommand{
		{Name: "drain", Description: "Drain node from accepting new functions"},
		{Name: "undrain", Description: "Allow node to accept new functions"},
		{Name: "restart", Description: "Restart the node agent"},
	}

	return &OpsNodeCommandsResponse{
		Commands: commands,
	}, nil
}

func opsNodeDrain(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodeCommandsRequest) (*OpsNodeDrainResponse, error) {
	nodeID := strings.TrimSpace(req.NodeId)
	if nodeID == "" {
		return nil, errorx.NewBadRequest("nodeId is required")
	}
	// Cross-scope action rejected (AGENT-001): drain is a node-level write action
	// and must use the same scope semantics as list/detail — fail closed when the
	// node is not in the current request scope (injected via X-Game-ID/X-Env),
	// preventing an A-scope admin from acting on a B-scope node.
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, nodeID); err != nil {
		return nil, err
	}

	// Verify node exists and get connection
	if svcCtx.AgentSessionResolver == nil {
		return nil, errors.New("session resolver unavailable")
	}

	caller, ok := svcCtx.AgentSessionResolver.ResolveAgentConn(nodeID)
	if !ok {
		return nil, errorx.NewNotFound("node not found or no active connection: " + nodeID)
	}

	// Install the registry routing gate first: the dispatcher's agentCanInvoke
	// stops dispatching new requests to this node from this point (wire contract:
	// drain halts new routing before waiting for in-flight calls), not after the
	// agent ACK.
	if svcCtx.RegistryStore != nil {
		svcCtx.RegistryStore.SetAgentDraining(nodeID, true)
	}

	// Send drain command to agent via TCP. The ACK is returned by the agent when
	// in-flight calls reach zero or the grace window expires (caller.Call waits
	// synchronously, at most one grace window).
	drainBody, err := proto.Marshal(&sdkv1.ProviderDrainRequest{})
	if err != nil {
		return nil, fmt.Errorf("marshal ProviderDrainRequest: %w", err)
	}
	_, _, err = caller.Call(ctx, protocol.MsgProviderDrainRequest, drainBody)
	if err != nil {
		slog.Warn("failed to send drain command to agent", "agent_id", nodeID, "error", err)
		// Continue anyway - record the drain state
	}

	// Record drain state in OpsStateStore (transient node state only) and
	// persist the audit trail in audit_records.
	if svcCtx.OpsStateStore != nil {
		_, _ = svcCtx.OpsStateStore.Update(func(state *svc.OpsState) {
			if state.Nodes.Drained == nil {
				state.Nodes.Drained = make(map[string]time.Time)
			}
			state.Nodes.Drained[nodeID] = time.Now()
			state.Nodes.UpdatedAt = time.Now()
		})
	}
	recordOpsAudit(ctx, svcCtx, audit.EventNodeDrain, nodeID, "success", nil)

	return &OpsNodeDrainResponse{
		NodeId: nodeID,
		Status: "draining",
	}, nil
}

func opsNodeMeta(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodeMetaRequest) (*OpsNodeMetaResponse, error) {
	store := svcCtx.RegistryStore
	if store == nil {
		return nil, errors.New("registry store unavailable")
	}

	store.Mu().RLock()
	var found *registry.AgentSession
	for _, sess := range store.AgentsUnsafe() {
		if sess != nil && sess.AgentID == req.NodeID {
			found = sess
			break
		}
	}
	labels := map[string]string{}
	if found != nil {
		for k, v := range found.Labels {
			labels[k] = v
		}
	}
	store.Mu().RUnlock()

	// On a miss, return 404 per contract (previously a bare errors.New was mapped
	// by response.Error to 500 internal_error — the second cause of /nodes/:id/meta
	// always returning 500 in production).
	if found == nil {
		return nil, errorx.NewNotFound("node not found: " + req.NodeID)
	}
	// Cross-scope read rejected (AGENT-001): meta uses the same scope semantics
	// as list/detail, failing closed when the node is outside the current request
	// scope (same semantics as requireAgentScope for agent endpoints).
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.NodeID); err != nil {
		return nil, err
	}

	return &OpsNodeMetaResponse{Labels: labels}, nil
}

// opsNodeDetail: single-node detail. Same source and filtering as the
// GET /ops/nodes list (including scope-header visibility semantics); returns
// the full Node on an id match; a miss returns 404 per contract.
func opsNodeDetail(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodeDetailRequest) (*OpsNodeDetailResponse, error) {
	nodeID := strings.TrimSpace(req.NodeID)
	if nodeID == "" {
		return nil, errorx.NewBadRequest("nodeId is required")
	}
	// Same scope semantics as opsNodes: detail visibility follows the list after a game/env switch.
	scope := svc.GameScopeFromContext(ctx)
	for _, node := range listNodes(ctx, svcCtx, strings.TrimSpace(scope.GameID), strings.TrimSpace(scope.Env), "") {
		if node.Id == nodeID {
			return &OpsNodeDetailResponse{Node: node}, nil
		}
	}
	return nil, errorx.NewNotFound("node not found: " + nodeID)
}

func opsNodeRestart(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodeCommandsRequest) (*OpsNodeRestartResponse, error) {
	nodeID := strings.TrimSpace(req.NodeId)
	if nodeID == "" {
		return nil, errorx.NewBadRequest("nodeId is required")
	}
	// Cross-scope action rejected (AGENT-001): restart uses the same fail-closed semantics as drain.
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, nodeID); err != nil {
		return nil, err
	}

	// Verify node exists and get connection
	if svcCtx.AgentSessionResolver == nil {
		return nil, errors.New("session resolver unavailable")
	}

	caller, ok := svcCtx.AgentSessionResolver.ResolveAgentConn(nodeID)
	if !ok {
		return nil, errorx.NewNotFound("node not found or no active connection: " + nodeID)
	}

	// Send restart command to agent via TCP
	_, _, err := caller.Call(ctx, protocol.MsgRestartProcessRequest, []byte(`{}`))
	if err != nil {
		slog.Warn("failed to send restart command to agent", "agent_id", nodeID, "error", err)
		// Continue anyway - record the restart
	}

	recordOpsAudit(ctx, svcCtx, audit.EventNodeRestart, nodeID, "initiated", nil)

	return &OpsNodeRestartResponse{
		NodeId: nodeID,
		Status: "restarting",
	}, nil
}

func opsNodeUndrain(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsNodeCommandsRequest) (*OpsNodeUndrainResponse, error) {
	nodeID := strings.TrimSpace(req.NodeId)
	if nodeID == "" {
		return nil, errorx.NewBadRequest("nodeId is required")
	}
	// Cross-scope action rejected (AGENT-001): undrain uses the same fail-closed semantics as drain.
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, nodeID); err != nil {
		return nil, err
	}

	// Verify node exists and get connection
	if svcCtx.AgentSessionResolver == nil {
		return nil, errors.New("session resolver unavailable")
	}

	caller, ok := svcCtx.AgentSessionResolver.ResolveAgentConn(nodeID)
	if !ok {
		return nil, errorx.NewNotFound("node not found or no active connection: " + nodeID)
	}

	// Clear the registry routing gate first: even if the downstream undrain fails,
	// server-side scheduling resumes immediately (the agent-side draining flag is a
	// tightening measure while the connection is alive; failing to clear it only
	// affects that node's local fallback rejection, not server dispatch resumption).
	if svcCtx.RegistryStore != nil {
		svcCtx.RegistryStore.SetAgentDraining(nodeID, false)
	}

	// Send undrain command to agent via TCP (reason sentinel: agent clears its
	// ProviderSession draining marks; see protocol.ProviderDrainReasonUndrain).
	undrainPayload, err := proto.Marshal(&sdkv1.ProviderDrainRequest{
		Reason: protocol.ProviderDrainReasonUndrain,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal ProviderDrainRequest: %w", err)
	}
	_, _, err = caller.Call(ctx, protocol.MsgProviderDrainRequest, undrainPayload)
	if err != nil {
		slog.Warn("failed to send undrain command to agent", "agent_id", nodeID, "error", err)
		// Continue anyway - record the undrain
	}

	// Clear drain state (transient) and persist the audit trail.
	if svcCtx.OpsStateStore != nil {
		_, _ = svcCtx.OpsStateStore.Update(func(state *svc.OpsState) {
			if state.Nodes.Drained != nil {
				delete(state.Nodes.Drained, nodeID)
			}
			state.Nodes.UpdatedAt = time.Now()
		})
	}
	recordOpsAudit(ctx, svcCtx, audit.EventNodeUndrain, nodeID, "success", nil)

	return &OpsNodeUndrainResponse{
		NodeId: nodeID,
		Status: "active",
	}, nil
}

// Health and maintenance implementations

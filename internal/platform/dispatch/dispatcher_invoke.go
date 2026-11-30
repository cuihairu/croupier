package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/telemetry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
)

func (d *Dispatcher) Invoke(ctx context.Context, functionID string, payload []byte) ([]byte, error) {
	resp, err := d.InvokeRequest(ctx, &sdkv1.InvokeRequest{
		FunctionId: functionID,
		Payload:    payload,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetPayload(), nil
}

// InvokeRequest forwards a fully populated InvokeRequest to a live agent.
func (d *Dispatcher) InvokeRequest(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.InvokeResponse, error) {
	if req == nil || req.GetFunctionId() == "" {
		return nil, fmt.Errorf("function id is required")
	}
	// Caller-declared synchronous-call budget (metadata["timeoutMs"],
	// milliseconds): effective range [1s, invokeTimeout], clamped when out of
	// bounds. Go contexts take the min of deadlines — tightening here means
	// the inner callAgent's invokeTimeout only acts as an upper bound.
	if budget := requestTimeoutBudget(req.GetMetadata()); budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	ctx = telemetry.ExtractContext(ctx, req.Metadata)
	ctx, span := dispatchTracer().Start(ctx, "function.dispatch.invoke",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("function.id", req.GetFunctionId())),
	)
	defer span.End()

	// Original metadata: cloned and injected on each retry so the previous
	// attempt's agent_id/trace does not leak into the next candidate (the
	// forwarding path is rebuilt from the original surface).
	origMeta := map[string]string{}
	for k, v := range req.GetMetadata() {
		origMeta[k] = v
	}
	// targeted/hash routing semantically pins a single target; switching
	// candidates on failure would break stickiness — failover exists only on
	// the default lb path. Key names match the writer (the API layer injects
	// targetServiceId/hashKey; pickAgentWithRouting reads the same pair).
	routePinned := strings.TrimSpace(origMeta["targetServiceId"]) != "" ||
		strings.TrimSpace(origMeta["hashKey"]) != ""

	tried := map[string]bool{}
	maxAttempts := 1
	if !routePinned {
		maxAttempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		agent, err := d.pickAgentWithRouting(ctx, req.GetFunctionId(), origMeta, tried)
		if err != nil {
			if lastErr != nil {
				// Exhausted failover is fundamentally the retryable
				// "no available agent" state and should map to 503
				// service_unavailable (consistent with the first attempt's
				// noLiveAgentError) rather than a plain error landing as 500.
				// The cause chain keeps errAgentUnreachable so the
				// "candidates may be swapped" semantics survive; the message
				// carries lastErr to preserve troubleshooting context
				// (session not found / forwarding failure reason).
				return nil, apperrors.Newf(apperrors.ErrCodeServiceUnavailable, "invoke",
					fmt.Errorf("%w: failover exhausted", lastErr),
					"failover exhausted: %v (last error: %v)", err, lastErr)
			}
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return nil, err
		}
		tried[agent.AgentID] = true
		span.SetAttributes(attribute.String("agent.id", agent.AgentID))

		resp, err := d.invokeOnPickedAgent(ctx, span, agent, req, origMeta)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !errors.Is(err, errAgentUnreachable) {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return nil, err
		}
		// This agent is unreachable (no local connection and forwarding
		// failed / no route) → try the next candidate.
	}
	span.RecordError(lastErr)
	span.SetStatus(codes.Error, lastErr.Error())
	return nil, lastErr
}

// invokeOnPickedAgent executes one invoke attempt against the selected agent.
func (d *Dispatcher) invokeOnPickedAgent(ctx context.Context, span trace.Span, agent *reg.AgentSession, req *sdkv1.InvokeRequest, origMeta map[string]string) (*sdkv1.InvokeResponse, error) {
	if d.healthTracker != nil {
		d.healthTracker.IncrementConnections(agent.AgentID)
		defer d.healthTracker.DecrementConnections(agent.AgentID)
	}

	// Reset in place and re-inject: keep the map identity of req.Metadata
	// unchanged — callers (console/audit) still read the same map after the
	// call to get agent_id; replacing it with a new instance would leave
	// them reading empty values.
	if req.Metadata == nil {
		req.Metadata = map[string]string{}
	}
	meta := req.Metadata
	for k := range meta {
		delete(meta, k)
	}
	for k, v := range origMeta {
		meta[k] = v
	}
	meta["agentId"] = agent.AgentID
	// telemetry.InjectContext injects in place and returns the same map for
	// non-nil input (meta is guaranteed non-nil above); it never returns nil,
	// so the nil-fallback branch was dead code and has been removed.
	req.Metadata = telemetry.InjectContext(ctx, meta)

	reqBytes, err := proto.Marshal(req)
	if err != nil {
		if d.healthTracker != nil {
			d.healthTracker.RecordFailure(agent.AgentID)
		}
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	respBytes, err := d.callAgentRouted(ctx, agent.AgentID, protocol.MsgInvokeRequest, req, reqBytes)
	if err != nil {
		if d.healthTracker != nil {
			d.healthTracker.RecordFailure(agent.AgentID)
		}
		return nil, err
	}

	resp := &sdkv1.InvokeResponse{}
	if err := proto.Unmarshal(respBytes, resp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}
	if d.healthTracker != nil {
		d.healthTracker.RecordSuccess(agent.AgentID)
	}
	return resp, nil
}

// callAgent sends a request to an Agent via its established TCP session.
func (d *Dispatcher) callAgent(ctx context.Context, agentID string, msgID uint32, reqBody []byte) ([]byte, error) {
	if d.sessionResolver == nil {
		return nil, fmt.Errorf("session resolver not configured: %w", errAgentUnreachable)
	}

	caller, ok := d.sessionResolver.ResolveAgentConn(agentID)
	if !ok {
		return nil, fmt.Errorf("agent %s session not found: %w", agentID, errAgentUnreachable)
	}

	callCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		// Apply the global default only when no caller/contract declared a
		// budget — a declared budget (the ctx deadline, clamped by
		// requestTimeoutBudget to [1s,60s]) is authoritative and must not be
		// tightened by the default (a declared 30s contract should not be cut
		// off by a 15s default).
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, d.invokeTimeout)
		defer cancel()
	}

	_, respBody, err := caller.Call(callCtx, msgID, reqBody)
	return respBody, err
}

// requestTimeoutBudget parses metadata["timeoutMs"] (the caller-declared
// budget for one synchronous call, milliseconds). Valid range [1s, 60s]:
// values below 1s are raised to 1s (guards against 0/negative values
// instantly expiring), above 60s are capped at 60s (the synchronous channel
// limit; longer work should use async tasks). Garbage/missing values return
// 0 (= no tightening; fall back to the invokeTimeout global default).
func requestTimeoutBudget(meta map[string]string) time.Duration {
	raw := strings.TrimSpace(meta["timeoutMs"])
	if raw == "" {
		return 0
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 {
		return 0
	}
	if ms < 1000 {
		ms = 1000
	}
	if ms > 60000 {
		ms = 60000
	}
	return time.Duration(ms) * time.Millisecond
}

// callAgentRouted layers HA forwarding on top of the local call: when this
// instance has no session for the agent locally, the request is forwarded
// via remoteForwarder to the instance holding the connection (the one-hop
// limit is enforced on the mesh side; the owner-side InvokeRequestOnAgent
// does not go through this method, avoiding loops). Shared by invoke and
// start_task (distinguished by msgID; req carries the full
// function/payload/metadata semantics).
func (d *Dispatcher) callAgentRouted(ctx context.Context, agentID string, msgID uint32, req *sdkv1.InvokeRequest, reqBytes []byte) ([]byte, error) {
	respBytes, err := d.callAgent(ctx, agentID, msgID, reqBytes)
	if err == nil || !errors.Is(err, errAgentUnreachable) {
		return respBytes, err
	}
	d.mu.RLock()
	fwd := d.remoteForwarder
	d.mu.RUnlock()
	if fwd == nil {
		return nil, err
	}
	fwdMeta := map[string]string{}
	for k, v := range req.GetMetadata() {
		fwdMeta[k] = v
	}
	// The forwarding path rebuilds its routing/tracing context; locally
	// injected markers are not carried over. taskId stays in metadata and
	// travels in the frame to the owner — the caller has already created the
	// task_runs row, and the owner-side StartTaskOnAgent reuses the same ID
	// when rebuilding the InvokeRequest.
	delete(fwdMeta, "agentId")
	respBytes, ferr := fwd.Forward(ctx, &RemoteCall{
		MsgID:          msgID,
		AgentID:        agentID,
		FunctionID:     req.GetFunctionId(),
		Payload:        req.GetPayload(),
		Metadata:       fwdMeta,
		IdempotencyKey: req.GetIdempotencyKey(),
	})
	if ferr != nil {
		return nil, fmt.Errorf("forward to owner of %s: %v: %w", agentID, ferr, errAgentUnreachable)
	}
	return respBytes, nil
}

// InvokeRequestOnAgent calls a specific agent directly (used by the cluster
// forwarding owner path).
//
// Unlike InvokeRequest: it skips agent selection (the forwarded request
// already names its target — the owner resolved by the originator from the
// shared directory is us) and goes straight to the local connection. Returns
// the raw response bytes (relayed verbatim by the forwarding protocol).
func (d *Dispatcher) InvokeRequestOnAgent(ctx context.Context, agentID string, req *sdkv1.InvokeRequest) ([]byte, error) {
	if req == nil || strings.TrimSpace(agentID) == "" {
		return nil, fmt.Errorf("agent id is required")
	}
	reqBytes, err := proto.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	if d.healthTracker != nil {
		d.healthTracker.IncrementConnections(agentID)
		defer d.healthTracker.DecrementConnections(agentID)
	}
	respBytes, err := d.callAgent(ctx, agentID, protocol.MsgInvokeRequest, reqBytes)
	if err != nil {
		if d.healthTracker != nil {
			d.healthTracker.RecordFailure(agentID)
		}
		return nil, err
	}
	if d.healthTracker != nil {
		d.healthTracker.RecordSuccess(agentID)
	}
	return respBytes, nil
}

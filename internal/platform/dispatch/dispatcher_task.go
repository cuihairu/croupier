package dispatch

import (
	"context"
	"errors"
	"fmt"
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

func (d *Dispatcher) StartTask(ctx context.Context, functionID string, payload []byte) (string, error) {
	resp, err := d.StartTaskRequest(ctx, &sdkv1.InvokeRequest{
		FunctionId: functionID,
		Payload:    payload,
	})
	if err != nil {
		return "", err
	}
	return resp.GetTaskId(), nil
}

// StartTaskRequest forwards a structured InvokeRequest to the agent StartTask RPC.
func (d *Dispatcher) StartTaskRequest(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
	if req == nil || req.GetFunctionId() == "" {
		return nil, fmt.Errorf("function id is required")
	}
	ctx = telemetry.ExtractContext(ctx, req.Metadata)
	ctx, span := dispatchTracer().Start(ctx, "function.dispatch.task",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("function.id", req.GetFunctionId())),
	)
	defer span.End()

	// Original metadata: cloned and re-injected on every retry (same as
	// InvokeRequest) so the previous attempt's agentId/taskId/trace does not
	// leak into the next candidate (the forwarding path is rebuilt from the
	// original surface).
	origMeta := map[string]string{}
	for k, v := range req.GetMetadata() {
		origMeta[k] = v
	}
	// targeted/hash routing semantically pins a single target; switching
	// candidates on failure would break stickiness — failover exists only on
	// the default lb path. Key names match the API-layer writer.
	routePinned := strings.TrimSpace(origMeta["targetServiceId"]) != "" ||
		strings.TrimSpace(origMeta["hashKey"]) != ""

	tried := map[string]bool{}
	maxAttempts := 1
	if !routePinned {
		maxAttempts = 3
	}
	d.mu.RLock()
	writer := d.taskRunWriter
	d.mu.RUnlock()

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		agent, err := d.pickAgentWithRouting(ctx, req.GetFunctionId(), origMeta, tried)
		if err != nil {
			if lastErr != nil {
				// Exhausted failover = the retryable "no available agent"
				// state → 503 (consistent with InvokeRequest semantics); the
				// cause chain keeps the errAgentUnreachable
				// "candidate may be swapped" semantics.
				return nil, apperrors.Newf(apperrors.ErrCodeServiceUnavailable, "start_task",
					fmt.Errorf("%w: failover exhausted", lastErr),
					"failover exhausted: %v (last error: %v)", err, lastErr)
			}
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return nil, err
		}
		tried[agent.AgentID] = true
		span.SetAttributes(attribute.String("agent.id", agent.AgentID))

		if d.healthTracker != nil {
			d.healthTracker.IncrementConnections(agent.AgentID)
		}
		resp, taskID, err := d.startTaskOnPickedAgent(ctx, span, agent, req, origMeta, writer)
		if d.healthTracker != nil {
			d.healthTracker.DecrementConnections(agent.AgentID)
		}
		if err == nil {
			if d.healthTracker != nil {
				d.healthTracker.RecordSuccess(agent.AgentID)
			}
			if rt := resp.GetTaskId(); rt != "" {
				span.SetAttributes(attribute.String("task.id", rt))
				d.registerTask(rt, agent.AgentID)
			}
			span.SetStatus(codes.Ok, "")
			return resp, nil
		}
		lastErr = err
		if d.healthTracker != nil {
			d.healthTracker.RecordFailure(agent.AgentID)
		}
		if !errors.Is(err, errAgentUnreachable) {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return nil, err
		}
		// This agent is unreachable (no local connection and forwarding
		// failed / no owner) → try the next candidate. A failed attempt's
		// task_runs row is marked failed: the task never reached the agent so
		// no event stream will advance its state (best-effort; marking
		// failed does not amplify the fault).
		if writer != nil && taskID != "" {
			_ = writer.MarkRunFailed(ctx, taskID, err.Error())
		}
	}
	span.RecordError(lastErr)
	span.SetStatus(codes.Error, lastErr.Error())
	return nil, lastErr
}

// startTaskOnPickedAgent executes one async dispatch attempt against the
// selected agent. Returns the response plus the server-side task ID of this
// attempt (empty when the run row could not be created), so the caller can
// mark the failed attempt's row.
func (d *Dispatcher) startTaskOnPickedAgent(ctx context.Context, span trace.Span, agent *reg.AgentSession, req *sdkv1.InvokeRequest, origMeta map[string]string, writer TaskRunWriter) (*sdkv1.StartTaskResponse, string, error) {
	// Reset in place and re-inject: keep the map identity of req.Metadata
	// unchanged — callers (console/audit) still read the same map after the
	// call to get agent_id/task_id; replacing it with a new instance would
	// leave them reading empty values.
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
	meta = telemetry.InjectContext(ctx, meta)

	// Generate a server-side task ID so events flowing back from the agent
	// can be matched to a task_runs row. This closes the feedback loop.
	// Each attempt gets its own ID: the caller marks a failed attempt's row
	// failed, and a successful attempt's ID travels in the frame to the owner
	// and is reused there (caller/owner share the same ID so events match).
	taskID := ""
	if writer != nil {
		taskID = generateTaskID()
		meta["taskId"] = taskID
		span.SetAttributes(attribute.String("task.id", taskID))
		gameID := origMeta["gameId"]
		env := origMeta["env"]
		actor := origMeta["actor"]
		addr := agent.Addr
		traceID := telemetry.TraceIDFromMetadata(origMeta)
		// ARCH-026: the task_runs master record must persist successfully
		// before dispatch. On write failure, return a locatable error and do
		// NOT send StartTask — otherwise the agent side executes while the
		// ledger entry is missing, the event stream cannot find the master
		// record, and the task cannot be cancelled (an untraceable orphan).
		// A DB failure is unrelated to the agent; the error is not
		// errAgentUnreachable, so the caller will not failover-retry.
		if err := writer.CreateRunWithMeta(ctx, taskID, req.GetFunctionId(), agent.AgentID, gameID, env, "dispatching", actor, addr, traceID, req.GetPayload()); err != nil {
			err = fmt.Errorf("persist task_runs row for task %s before dispatch: %w", taskID, err)
			span.RecordError(err)
			return nil, taskID, err
		}
	}
	req.Metadata = meta

	reqBytes, err := proto.Marshal(req)
	if err != nil {
		err = fmt.Errorf("marshal request: %w", err)
		span.RecordError(err)
		return nil, taskID, err
	}

	respBytes, err := d.callAgentRouted(ctx, agent.AgentID, protocol.MsgStartTaskRequest, req, reqBytes)
	if err != nil {
		span.RecordError(err)
		return nil, taskID, err
	}

	resp := &sdkv1.StartTaskResponse{}
	if err := proto.Unmarshal(respBytes, resp); err != nil {
		err = fmt.Errorf("unmarshal response: %w", err)
		span.RecordError(err)
		return nil, taskID, err
	}
	return resp, taskID, nil
}

func (d *Dispatcher) CancelTask(ctx context.Context, taskID string) error {
	agentID, err := d.taskAgentID(ctx, taskID)
	if err != nil {
		return err
	}

	req := &sdkv1.CancelTaskRequest{TaskId: taskID}
	reqBytes, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	_, err = d.callAgentRoutedCancel(ctx, agentID, taskID, reqBytes)
	if err == nil {
		d.unregisterTask(taskID)
	}

	return err
}

func (d *Dispatcher) StreamTask(ctx context.Context, taskID string) ([]*sdkv1.TaskEvent, bool, error) {
	return d.StreamTaskAfterSeq(ctx, taskID, 0)
}

// StreamTaskAfterSeq streams task events after a given sequence number.
// Returns events, whether the task is done, and any error.
func (d *Dispatcher) StreamTaskAfterSeq(ctx context.Context, taskID string, afterSeq int64) ([]*sdkv1.TaskEvent, bool, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, false, fmt.Errorf("task id is required")
	}

	d.mu.RLock()
	query := d.taskEventQuery
	d.mu.RUnlock()

	if query == nil {
		return nil, false, fmt.Errorf("task event query not configured")
	}

	records, err := query.ListEvents(ctx, taskID, afterSeq)
	if err != nil {
		return nil, false, fmt.Errorf("query events: %w", err)
	}
	events := taskEventsFromRecords(records)

	run, err := query.GetRun(ctx, taskID)
	if err != nil {
		if !errors.Is(err, ErrTaskRunNotFound) {
			return nil, false, fmt.Errorf("query task run: %w", err)
		}
		return events, false, nil
	}

	done := isTaskRunDone(run.Status)
	return events, done, nil
}

// StreamTaskRealtime forwards task events to the provided callback.
func (d *Dispatcher) StreamTaskRealtime(ctx context.Context, taskID string, fn func(*sdkv1.TaskEvent) bool) (bool, error) {
	return d.StreamTaskRealtimeAfterSeq(ctx, taskID, 0, fn)
}

// StreamTaskRealtimeAfterSeq streams task events to the callback after a given sequence number.
// Returns whether the task is done and any error.
func (d *Dispatcher) StreamTaskRealtimeAfterSeq(ctx context.Context, taskID string, afterSeq int64, fn func(*sdkv1.TaskEvent) bool) (bool, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return false, fmt.Errorf("task id is required")
	}

	d.mu.RLock()
	query := d.taskEventQuery
	d.mu.RUnlock()

	if query == nil {
		return false, fmt.Errorf("task event query not configured")
	}

	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		default:
		}

		records, err := query.ListEvents(ctx, taskID, afterSeq)
		if err != nil {
			return false, fmt.Errorf("query events: %w", err)
		}

		done := false
		run, err := query.GetRun(ctx, taskID)
		if err != nil {
			if !errors.Is(err, ErrTaskRunNotFound) {
				return false, fmt.Errorf("query task run: %w", err)
			}
		} else {
			done = isTaskRunDone(run.Status)
		}

		for _, record := range records {
			if record.Seq > afterSeq {
				afterSeq = record.Seq
			}
			evt := record.Event
			if evt == nil {
				continue
			}
			if !fn(evt) {
				return done, nil // Callback stopped streaming
			}
		}

		if done {
			return done, nil
		}

		// Wait before next poll
		time.Sleep(taskStreamPollInterval)
	}
}

var taskStreamPollInterval = 500 * time.Millisecond

func taskEventsFromRecords(records []TaskEventRecord) []*sdkv1.TaskEvent {
	events := make([]*sdkv1.TaskEvent, 0, len(records))
	for _, record := range records {
		if record.Event != nil {
			events = append(events, record.Event)
		}
	}
	return events
}

// isTaskRunDone checks if a task run status indicates completion.
func isTaskRunDone(status string) bool {
	switch strings.ToLower(status) {
	case "succeeded", "success", "done", "completed":
		return true
	case "failed", "error":
		return true
	case "cancelled", "canceled":
		return true
	case "timed_out", "timeout":
		return true
	default:
		return false
	}
}

// isTaskEventTypeDone checks if a task event type indicates completion.
func isTaskEventTypeDone(eventType string) bool {
	switch strings.ToLower(eventType) {
	case "completed", "success", "succeeded":
		return true
	case "failed", "error":
		return true
	case "cancelled", "canceled":
		return true
	default:
		return false
	}
}

// TaskAgentID exposes tracked task routing (primarily for diagnostics).
// Returns the agentID for the task.
func (d *Dispatcher) TaskAgentID(taskID string) (string, bool) {
	d.mu.RLock()
	agentID, ok := d.taskRouting[taskID]
	d.mu.RUnlock()
	return agentID, ok
}

// callAgentRoutedCancel layers HA forwarding onto CancelTask: when the
// target agent's session lives on a peer instance, the cancel is forwarded
// via remoteForwarder (kind=cancel_task, TaskID travels in the frame). The
// owner side only delivers the cancellation to the agent; routing cleanup
// (unregisterTask) stays with the caller — task routing is the caller
// instance's in-memory state.
func (d *Dispatcher) callAgentRoutedCancel(ctx context.Context, agentID, taskID string, reqBytes []byte) ([]byte, error) {
	respBytes, err := d.callAgent(ctx, agentID, protocol.MsgCancelTaskRequest, reqBytes)
	if err == nil || !errors.Is(err, errAgentUnreachable) {
		return respBytes, err
	}
	d.mu.RLock()
	fwd := d.remoteForwarder
	d.mu.RUnlock()
	if fwd == nil {
		return nil, err
	}
	respBytes, ferr := fwd.Forward(ctx, &RemoteCall{
		MsgID:   protocol.MsgCancelTaskRequest,
		AgentID: agentID,
		TaskID:  taskID,
	})
	if ferr != nil {
		return nil, fmt.Errorf("forward to owner of %s: %v: %w", agentID, ferr, errAgentUnreachable)
	}
	return respBytes, nil
}

// StartTaskOnAgent delivers an async task to a specific agent directly
// (used by the cluster forwarding owner path). Unlike StartTaskRequest: it
// skips agent selection and does **not** write task_runs or **not**
// registerTask — the run row and the server-side task ID are both created by
// the caller before dispatch (the ID arrives in metadata.taskId and the
// owner relays it verbatim to the agent); the owner only performs local
// delivery. Returns the raw response bytes (relayed verbatim by the
// forwarding protocol).
func (d *Dispatcher) StartTaskOnAgent(ctx context.Context, agentID string, req *sdkv1.InvokeRequest) ([]byte, error) {
	if req == nil || strings.TrimSpace(agentID) == "" {
		return nil, fmt.Errorf("agent id is required")
	}
	if req.Metadata == nil {
		req.Metadata = map[string]string{}
	}
	// Aligned with local StartTaskRequest: direct delivery also injects the
	// agentId marker.
	req.Metadata["agentId"] = agentID
	reqBytes, err := proto.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	if d.healthTracker != nil {
		d.healthTracker.IncrementConnections(agentID)
		defer d.healthTracker.DecrementConnections(agentID)
	}
	respBytes, err := d.callAgent(ctx, agentID, protocol.MsgStartTaskRequest, reqBytes)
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

// CancelTaskOnAgent cancels a task on a specific agent directly (cluster
// forwarding owner path). Unlike CancelTask: it does **not** look up or
// delete local task routing — routing lives in the caller instance's
// in-memory state and the caller runs unregisterTask after a successful
// cancel; the owner only delivers.
func (d *Dispatcher) CancelTaskOnAgent(ctx context.Context, agentID, taskID string) ([]byte, error) {
	if strings.TrimSpace(agentID) == "" || strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("agent id and task id are required")
	}
	reqBytes, err := proto.Marshal(&sdkv1.CancelTaskRequest{TaskId: taskID})
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	return d.callAgent(ctx, agentID, protocol.MsgCancelTaskRequest, reqBytes)
}

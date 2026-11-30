package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/core/transport"
	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// ---- C3 forwarding generalization (async/cancel/broadcast branches) fixtures ----

// stubTaskRunWriter records caller-side task_runs writes (asserts the
// caller/owner responsibility split).
type stubTaskRunWriter struct {
	runs   []string
	failed []string
}

func (w *stubTaskRunWriter) CreateRun(ctx context.Context, taskID, functionID, agentID, gameID, env, status string, inputPayload []byte) error {
	w.runs = append(w.runs, taskID)
	return nil
}

func (w *stubTaskRunWriter) CreateRunWithMeta(ctx context.Context, taskID, functionID, agentID, gameID, env, status, actor, addr, traceID string, inputPayload []byte) error {
	w.runs = append(w.runs, taskID)
	return nil
}

func (w *stubTaskRunWriter) MarkRunFailed(ctx context.Context, taskID, errMsg string) error {
	w.failed = append(w.failed, taskID)
	return nil
}

// stubTaskAgentLookup returns a fixed agentID and records lookup counts.
type stubTaskAgentLookup struct {
	agentID string
	calls   int
}

func (l *stubTaskAgentLookup) AgentForTask(ctx context.Context, taskID string) (string, error) {
	l.calls++
	return l.agentID, nil
}

// ---- async（StartTask）----

// No local session for the agent (no resolver) → completed via forwarding;
// caller duties are preserved: task_runs row write, server task ID travels
// with the frame (metadata.taskId), and registerTask lands on the caller
// instance after success.
func TestStartTask_RemoteForwardOnLocalMiss(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1") // registry has a candidate; local connection miss
	writer := &stubTaskRunWriter{}
	d.SetTaskRunWriter(writer)
	fwd := &stubRemoteForwarder{response: mustMarshal(t, &sdkv1.StartTaskResponse{TaskId: "resp-task"})}
	d.SetRemoteForwarder(fwd)

	resp, err := d.StartTaskRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("StartTaskRequest: %v", err)
	}
	if resp.GetTaskId() != "resp-task" {
		t.Fatalf("task id = %q, want resp-task", resp.GetTaskId())
	}
	if fwd.last == nil || fwd.last.MsgID != protocol.MsgStartTaskRequest {
		t.Fatalf("forward call = %+v, want MsgStartTaskRequest", fwd.last)
	}
	// The caller-generated server task ID must travel with the frame (the owner
	// reuses it when rebuilding the InvokeRequest; otherwise agent events and
	// task_runs rows mismatch).
	if fwd.last.Metadata["taskId"] == "" {
		t.Fatalf("forward metadata missing taskId: %+v", fwd.last.Metadata)
	}
	if len(writer.runs) != 1 || writer.runs[0] == "" {
		t.Fatalf("task run rows = %v, want exactly one non-empty caller-generated id", writer.runs)
	}
	// registerTask is a caller duty: after a successful forward the local routing resolves.
	if got, ok := d.TaskAgentID("resp-task"); !ok || got != "agent-1" {
		t.Fatalf("TaskAgentID(resp-task) = %q, %v; want agent-1", got, ok)
	}
}

// Owner-side targeted delivery: no task_runs write, no registerTask (both
// are caller duties); passes metadata.taskId through to the agent.
func TestStartTaskOnAgent_NoRunRowNoRouting(t *testing.T) {
	d := NewDispatcher(nil)
	caller := &fakeSessionCaller{respBody: mustMarshal(t, &sdkv1.StartTaskResponse{TaskId: "srv-task"})}
	d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{"agent-1": caller}})
	writer := &stubTaskRunWriter{}
	d.SetTaskRunWriter(writer)

	respBytes, err := d.StartTaskOnAgent(context.Background(), "agent-1", &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Metadata:   map[string]string{"taskId": "srv-task"},
	})
	if err != nil {
		t.Fatalf("StartTaskOnAgent: %v", err)
	}
	resp := &sdkv1.StartTaskResponse{}
	if err := proto.Unmarshal(respBytes, resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.GetTaskId() != "srv-task" {
		t.Fatalf("task id = %q, want srv-task", resp.GetTaskId())
	}
	if len(writer.runs) != 0 {
		t.Fatalf("owner path must not write task_runs, got %v", writer.runs)
	}
	if routings, _ := d.ListTaskRoutings(); len(routings) != 0 {
		t.Fatalf("owner path must not register task routing, got %v", routings)
	}
}

// selectiveForwarder fails forwarding for specified agents (simulating
// zombie candidates: the ownership-table row was already released → mesh no
// live owner) and succeeds for the rest.
type selectiveForwarder struct {
	failFor  map[string]bool
	response []byte
	calls    []string
}

func (s *selectiveForwarder) Forward(_ context.Context, call *RemoteCall) ([]byte, error) {
	s.calls = append(s.calls, call.AgentID)
	if s.failFor[call.AgentID] {
		return nil, fmt.Errorf("cluster: no live owner for agent: %w", errAgentUnreachable)
	}
	return s.response, nil
}

// Production-scenario regression (surfaced by the 2026-09-11 two-instance
// async verification): after an agent disconnects, its registry entry is
// still inside the ExpireAt window (a zombie local candidate) while the
// ownership-table row is already released → forwarding gets no live owner.
// StartTaskRequest must fail over to a remote candidate and retry (aligned
// with InvokeRequest semantics), and the failed attempt's task_runs row must
// be marked failed (otherwise it stays dispatching forever) — before the fix
// a single zombie pick produced a 500.
func TestStartTask_FailoverOnZombieLocalCandidate(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1") // local zombie candidate: registry not expired, no local connection
	writer := &stubTaskRunWriter{}
	d.SetTaskRunWriter(writer)
	fwd := &selectiveForwarder{
		failFor:  map[string]bool{"agent-1": true},
		response: mustMarshal(t, &sdkv1.StartTaskResponse{TaskId: "resp-task"}),
	}
	d.SetRemoteForwarder(fwd)
	// the remote directory supplies the live candidate agent-2 (triggered when
	// the local set is empty after excluding the zombie).
	d.SetRemoteAgentSource(&stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-2", "", "", "test-func"),
	}})

	resp, err := d.StartTaskRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("StartTaskRequest: %v", err)
	}
	if resp.GetTaskId() != "resp-task" {
		t.Fatalf("task id = %q", resp.GetTaskId())
	}
	if len(fwd.calls) != 2 || fwd.calls[0] != "agent-1" || fwd.calls[1] != "agent-2" {
		t.Fatalf("forward calls = %v, want [agent-1 agent-2]", fwd.calls)
	}
	// one task_runs row per attempt; the failed (zombie) round must be marked failed.
	if len(writer.runs) != 2 {
		t.Fatalf("task run rows = %v, want 2 attempts", writer.runs)
	}
	if len(writer.failed) != 1 || writer.failed[0] != writer.runs[0] {
		t.Fatalf("failed rows = %v (runs=%v), want first attempt only", writer.failed, writer.runs)
	}
	// registerTask lands on the agent of the successful round.
	if got, ok := d.TaskAgentID("resp-task"); !ok || got != "agent-2" {
		t.Fatalf("TaskAgentID(resp-task) = %q, %v; want agent-2", got, ok)
	}
}

// All candidates unreachable (local zombie + remote) → exhausted failover
// maps to 503 service_unavailable (consistent with InvokeRequest semantics),
// no longer a 500.
func TestStartTask_FailoverExhaustedMapsTo503(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1")
	d.SetTaskRunWriter(&stubTaskRunWriter{})
	fwd := &selectiveForwarder{failFor: map[string]bool{"agent-1": true, "agent-2": true}}
	d.SetRemoteForwarder(fwd)
	d.SetRemoteAgentSource(&stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-2", "", "", "test-func"),
	}})

	_, err := d.StartTaskRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err == nil {
		t.Fatal("want error on exhausted failover")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperrors.ErrCodeServiceUnavailable {
		t.Fatalf("error = %v, want AppError service_unavailable", err)
	}
	if !errors.Is(err, errAgentUnreachable) {
		t.Fatalf("error chain must keep errAgentUnreachable: %v", err)
	}
}

// ---- cancel（CancelTask）----

// Both the in-memory map and the local taskStore miss (a cross-instance
// cancel lands on a non-originating instance) → TaskAgentLookup resolves the
// agent from shared task_runs, then delivers the cancel via forwarding.
func TestCancelTask_TaskAgentLookupFallback(t *testing.T) {
	d := NewDispatcher(nil) // taskStore is an empty memory store, routing empty
	lookup := &stubTaskAgentLookup{agentID: "agent-remote"}
	d.SetTaskAgentLookup(lookup)
	fwd := &stubRemoteForwarder{response: []byte{}}
	d.SetRemoteForwarder(fwd)

	if err := d.CancelTask(context.Background(), "task-x"); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if lookup.calls != 1 {
		t.Fatalf("lookup calls = %d, want 1", lookup.calls)
	}
	if fwd.last == nil || fwd.last.AgentID != "agent-remote" {
		t.Fatalf("forward call = %+v, want agent-remote", fwd.last)
	}
	if fwd.last.MsgID != protocol.MsgCancelTaskRequest || fwd.last.TaskID != "task-x" {
		t.Fatalf("forward call = %+v, want cancel_task + task-x", fwd.last)
	}
}

// lookup not wired (single instance) and local miss → keep the "task not
// tracked" semantics.
func TestCancelTask_NoLookupStillNotTracked(t *testing.T) {
	d := NewDispatcher(nil)
	err := d.CancelTask(context.Background(), "task-ghost")
	if err == nil || !strings.Contains(err.Error(), "not tracked") {
		t.Fatalf("error = %v, want task not tracked", err)
	}
}

// ---- broadcast（local ∪ remote）----

func broadcastDispatcher(t *testing.T, fwdErr error) (*Dispatcher, *stubRemoteForwarder) {
	t.Helper()
	d := newFailoverDispatcher(t, "agent-local")
	d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{
		"agent-local": &fakeSessionCaller{respBody: []byte{}},
	}})
	d.SetRemoteAgentSource(&stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-remote", "", "", "test-func"),
	}})
	fwd := &stubRemoteForwarder{response: []byte{}, err: fwdErr}
	d.SetRemoteForwarder(fwd)
	return d, fwd
}

// broadcast semantics deliver to all live agents: the remote half must be
// merged into the candidate set (the remote is consulted even when local
// candidates exist, unlike pick's "query remote only when local is empty").
func TestInvokeBroadcast_LocalUnionRemote(t *testing.T) {
	d, fwd := broadcastDispatcher(t, nil)

	result, err := d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeBroadcast: %v", err)
	}
	if result.Total != 2 {
		t.Fatalf("total = %d, want 2 (local + remote)", result.Total)
	}
	if len(result.Successes) != 2 {
		t.Fatalf("successes = %d, want 2", len(result.Successes))
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-remote" {
		t.Fatalf("forward calls = %v, want [agent-remote]", fwd.calls)
	}
}

// The remote directory also echoes the local agent back (a race in the agent
// migration window) → dedupe by AgentID with local priority; no duplicate
// delivery.
func TestInvokeBroadcast_RemoteEchoDedup(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-local")
	d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{
		"agent-local": &fakeSessionCaller{respBody: []byte{}},
	}})
	d.SetRemoteAgentSource(&stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-local", "", "", "test-func"), // same ID as local
		remoteSession("agent-remote", "", "", "test-func"),
	}})
	fwd := &stubRemoteForwarder{response: []byte{}}
	d.SetRemoteForwarder(fwd)

	result, err := d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeBroadcast: %v", err)
	}
	if result.Total != 2 {
		t.Fatalf("total = %d, want 2 after dedup", result.Total)
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-remote" {
		t.Fatalf("forward calls = %v, want [agent-remote] only", fwd.calls)
	}
}

// Remote forwarding failure shares semantics with other agent failures: it
// lands in Failures[] and the call as a whole does not error (HTTP 200
// partial-failure semantics preserved).
func TestInvokeBroadcast_RemoteFailureLandsInFailures(t *testing.T) {
	d, _ := broadcastDispatcher(t, errors.New("owner down"))

	result, err := d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeBroadcast must not fail wholesale on remote error: %v", err)
	}
	if result.Total != 2 {
		t.Fatalf("total = %d, want 2", result.Total)
	}
	if len(result.Successes) != 1 || result.Successes[0].AgentID != "agent-local" {
		t.Fatalf("successes = %+v, want agent-local", result.Successes)
	}
	if len(result.Failures) != 1 || result.Failures[0].AgentID != "agent-remote" {
		t.Fatalf("failures = %+v, want agent-remote", result.Failures)
	}
}

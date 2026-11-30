package dispatch

import (
	"context"
	"testing"

	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// Delivery semantics regression (CR-FIX-10): a busy fast-reject is a terminal response passed
// verbatim to the caller and does not carry errAgentUnreachable — the dispatch layer must not
// automatically retry on another instance because of busy. Retrying a non-idempotent command
// (Ops/write operation) rejected on instance A against instance B is an implicit double-execution
// entry point; these two cases pin "busy does not trigger failover" as a regression contract.
//
// Busy frame shapes: Invoke → InvokeResponse{Payload: busy text}; StartTask → an empty-body response
// frame (unmarshals into an empty StartTaskResponse). Both are successfully completed protocol
// round trips and must never be classified as "agent unreachable".

const busyInvokePayload = `{"error":"inbound queue full, retry on another instance"}`

// Instance busy: the response is passed through verbatim to the caller and the next candidate is
// never tried (agent-2 must not be touched). If busy is ever classified as a failover-eligible
// error, this case will fail because fwd.calls will list two candidates.
func TestInvokeRequest_BusyResponseDoesNotFailover(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	fwd := &stubRemoteForwarder{
		response: mustMarshal(t, &sdkv1.InvokeResponse{Payload: []byte(busyInvokePayload)}),
	}
	d.SetRemoteForwarder(fwd)

	resp, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("busy response must not surface as dispatch error: %v", err)
	}
	if string(resp.GetPayload()) != busyInvokePayload {
		t.Fatalf("busy payload must pass through verbatim, got %q", string(resp.GetPayload()))
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-1" {
		t.Fatalf("forward calls = %v, want exactly [agent-1] (no cross-instance retry on busy)", fwd.calls)
	}
}

// The StartTask busy shape (empty-body response frame) is likewise returned verbatim with no
// instance switch: task dispatch is a typical non-idempotent Ops command, so retrying on another
// instance after busy can repeat side effects on the second instance.
func TestStartTaskRequest_BusyResponseDoesNotFailover(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	fwd := &stubRemoteForwarder{response: mustMarshal(t, &sdkv1.StartTaskResponse{})}
	d.SetRemoteForwarder(fwd)

	resp, err := d.StartTaskRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("busy (empty-body) response must not surface as dispatch error: %v", err)
	}
	if resp.GetTaskId() != "" {
		t.Fatalf("empty-body busy response must pass through verbatim, got task id %q", resp.GetTaskId())
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-1" {
		t.Fatalf("forward calls = %v, want exactly [agent-1] (no cross-instance retry on busy)", fwd.calls)
	}
}

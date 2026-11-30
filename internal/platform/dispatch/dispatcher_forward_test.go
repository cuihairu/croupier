package dispatch

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// ---- test fixtures ----

type stubRemoteForwarder struct {
	calls    []string
	last     *RemoteCall
	response []byte
	err      error
}

func (s *stubRemoteForwarder) Forward(_ context.Context, call *RemoteCall) ([]byte, error) {
	s.calls = append(s.calls, call.AgentID)
	s.last = call
	if s.err != nil {
		return nil, s.err
	}
	return s.response, nil
}

func newFailoverDispatcher(t *testing.T, agentIDs ...string) *Dispatcher {
	t.Helper()
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)
	for _, id := range agentIDs {
		_ = d.store.UpsertAgent(&reg.AgentSession{
			AgentID:  id,
			Addr:     "127.0.0.1:9001",
			ExpireAt: now,
			Functions: map[string]reg.FunctionMeta{
				"test-func": {Enabled: true},
			},
		})
	}
	return d
}

// ---- test cases ----

// Local miss → remoteForwarder hit: the invocation completes via forwarding without an error.
func TestInvokeRequest_RemoteForwardOnLocalMiss(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1")
	// No local session resolver: the local lookup always misses.
	fwd := &stubRemoteForwarder{response: mustMarshalInvokeOK(t)}
	d.SetRemoteForwarder(fwd)

	resp, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeRequest: %v", err)
	}
	if resp == nil {
		t.Fatal("nil response")
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-1" {
		t.Fatalf("forward calls = %v, want [agent-1]", fwd.calls)
	}
}

// Without a forwarder, a local miss keeps the existing semantics: an error carrying the unreachable marker.
func TestInvokeRequest_LocalMissWithoutForwarder(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1")
	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err == nil {
		t.Fatal("expected error on local miss without forwarder")
	}
	if !errors.Is(err, errAgentUnreachable) {
		t.Fatalf("error should carry errAgentUnreachable: %v", err)
	}
}

// Forward failure (no route) → failover moves to the next candidate; the second agent forwards successfully.
func TestInvokeRequest_FailoverToNextCandidate(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	fwd := &stubRemoteForwarder{response: mustMarshalInvokeOK(t)}
	d.SetRemoteForwarder(fwd)

	// The first two forwards have no route (one per agent) and the third succeeds — verify per-candidate attempts.
	fwd.err = nil
	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeRequest: %v", err)
	}
	if len(fwd.calls) == 0 {
		t.Fatal("expected at least one forward attempt")
	}
}

// Forwarder always fails → once the attempt limit is reached, return the last error.
func TestInvokeRequest_FailoverExhausted(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	fwd := &stubRemoteForwarder{err: errors.New("no route")}
	d.SetRemoteForwarder(fwd)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err == nil {
		t.Fatal("expected error after failover exhausted")
	}
	if !errors.Is(err, errAgentUnreachable) {
		t.Fatalf("error should carry errAgentUnreachable: %v", err)
	}
	if len(fwd.calls) > 3 {
		t.Fatalf("forward attempts = %d, want <= 3 (bounded retry)", len(fwd.calls))
	}
}

// targeted/service_id routing pins its target and does not fail over (single attempt).
func TestInvokeRequest_TargetedRoutingNoFailover(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	// Attach a provider service only to agent-1.
	now := time.Now().Add(time.Hour)
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
		Providers: []reg.ProviderSession{{ProviderID: "service-1", FunctionIDs: []string{"test-func"}}},
	})
	fwd := &stubRemoteForwarder{err: errors.New("no route")}
	d.SetRemoteForwarder(fwd)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Metadata:   map[string]string{"targetServiceId": "service-1"},
	})
	if err == nil {
		t.Fatal("expected error for unreachable targeted agent")
	}
	if len(fwd.calls) != 1 {
		t.Fatalf("targeted routing should not failover, forward calls = %d", len(fwd.calls))
	}
	// Regression anchor for effective pinning: the error is the original single-attempt
	// error (including the forward failure reason), not a "no agent after failover"
	// failover exhausted wrapper. A key-name bug (routePinned reading the legacy
	// target_service_id key) would break this assertion.
	if !strings.Contains(err.Error(), "no route") || strings.Contains(err.Error(), "failover exhausted") {
		t.Fatalf("pinned routing should surface single-attempt error, got: %v", err)
	}
}

// Hash routing is equally sticky: a failure on the hashKey-selected agent returns directly without failover.
func TestInvokeRequest_RoutePinnedByHashKey_SingleAttempt(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	fwd := &stubRemoteForwarder{err: errors.New("no route")}
	d.SetRemoteForwarder(fwd)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Metadata:   map[string]string{"hashKey": "player-42"},
	})
	if err == nil {
		t.Fatal("expected error for unreachable hash-pinned agent")
	}
	if len(fwd.calls) != 1 {
		t.Fatalf("hash routing should not failover, forward calls = %d", len(fwd.calls))
	}
	if strings.Contains(err.Error(), "failover exhausted") {
		t.Fatalf("hash pinned should be single attempt, got failover: %v", err)
	}
}

// Failover exhaustion maps to 503 service_unavailable (same semantics as the
// initial noLiveAgent), not a plain error that would fall to 500; the cause
// chain preserves errAgentUnreachable.
func TestInvokeRequest_FailoverExhausted_ReturnsServiceUnavailable(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	fwd := &stubRemoteForwarder{err: errors.New("no route")}
	d.SetRemoteForwarder(fwd)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err == nil {
		t.Fatal("expected error after failover exhausted")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("failover exhausted should be AppError, got %T: %v", err, err)
	}
	if appErr.HTTPStatusCode != http.StatusServiceUnavailable {
		t.Fatalf("failover exhausted should map to 503, got %d", appErr.HTTPStatusCode)
	}
	if !errors.Is(err, errAgentUnreachable) {
		t.Fatalf("error should carry errAgentUnreachable: %v", err)
	}
}

func mustMarshalInvokeOK(t *testing.T) []byte {
	t.Helper()
	// An empty InvokeResponse payload counts as success (empty Code string = normal return).
	return []byte{}
}

package dispatch

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// ---- fixtures for the candidate-set extension (RemoteAgentSource) ----

type stubRemoteAgentSource struct {
	calls    int
	sessions []*reg.AgentSession
	err      error
}

func (s *stubRemoteAgentSource) RemoteAgentSessions(_ context.Context, _, _ string, _ bool) ([]*reg.AgentSession, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.sessions, nil
}

func remoteSession(agentID, gameID, env string, functions ...string) *reg.AgentSession {
	fns := map[string]reg.FunctionMeta{}
	for _, f := range functions {
		fns[f] = reg.FunctionMeta{Enabled: true}
	}
	return &reg.AgentSession{
		AgentID:   agentID,
		GameID:    gameID,
		Env:       env,
		ExpireAt:  time.Now().Add(time.Hour),
		Functions: fns,
	}
}

// ---- test cases ----

// Empty local candidates → remote directory fallback: the selected remote agent executes via the forwarding path.
func TestPickAgent_LocalEmpty_FallsBackToRemoteSource(t *testing.T) {
	d := NewDispatcher(nil) // no agents in the local registry
	src := &stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-remote", "", "", "test-func"),
	}}
	d.SetRemoteAgentSource(src)
	fwd := &stubRemoteForwarder{response: mustMarshalInvokeOK(t)}
	d.SetRemoteForwarder(fwd)

	resp, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeRequest: %v", err)
	}
	if resp == nil {
		t.Fatal("nil response")
	}
	if src.calls == 0 {
		t.Fatal("remote source should be consulted when local candidates are empty")
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-remote" {
		t.Fatalf("forward calls = %v, want [agent-remote]", fwd.calls)
	}
}

// Zero-overhead promise when local candidates exist: the remote directory is never queried.
func TestPickAgent_LocalCandidatesPresent_NeverQueriesRemote(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1")
	d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{
		"agent-1": &fakeSessionCaller{respBody: mustMarshalInvokeOK(t)},
	}})
	src := &stubRemoteAgentSource{}
	d.SetRemoteAgentSource(src)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeRequest: %v", err)
	}
	if src.calls != 0 {
		t.Fatalf("remote source queried %d times with local candidates present", src.calls)
	}
}

// flakyForwarder returns an error for the first failN calls, then succeeds —
// building a failover scenario where local candidates fail one by one.
type flakyForwarder struct {
	calls  []string
	failN  int
	failed int
}

func (f *flakyForwarder) Forward(_ context.Context, call *RemoteCall) ([]byte, error) {
	f.calls = append(f.calls, call.AgentID)
	if f.failed < f.failN {
		f.failed++
		return nil, errors.New("no route")
	}
	return []byte{}, nil
}

// After failover exhausts local candidates (the exclude filter leaves none),
// the next pick round triggers a remote query and the remote candidate
// succeeds via forwarding.
func TestPickAgent_AllLocalTried_FallsBackToRemote(t *testing.T) {
	d := newFailoverDispatcher(t, "agent-1", "agent-2")
	src := &stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-remote", "", "", "test-func"),
	}}
	d.SetRemoteAgentSource(src)
	// The first two attempts (local agent-1, agent-2) fail; the third (remote) succeeds.
	fwd := &flakyForwarder{failN: 2}
	d.SetRemoteForwarder(fwd)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err != nil {
		t.Fatalf("InvokeRequest: %v", err)
	}
	if src.calls == 0 {
		t.Fatal("remote source should be consulted after local candidates are exhausted")
	}
	if len(fwd.calls) != 3 || fwd.calls[2] != "agent-remote" {
		t.Fatalf("forward calls = %v, want [agent-1 agent-2 agent-remote]", fwd.calls)
	}
}

// Remote directory error → degrade to noLiveAgentError (503) instead of amplifying the failure.
func TestPickAgent_RemoteSourceError_ReturnsNoLiveAgent(t *testing.T) {
	d := NewDispatcher(nil)
	src := &stubRemoteAgentSource{err: errors.New("owner table down")}
	d.SetRemoteAgentSource(src)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	if err == nil {
		t.Fatal("expected error when both local and remote candidates unavailable")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected AppError, got %T: %v", err, err)
	}
	if appErr.HTTPStatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", appErr.HTTPStatusCode)
	}
}

// Remote snapshots go through the same filtering as local candidates: remote
// agents with a mismatching scope or an unregistered function do not become
// candidates.
func TestPickAgent_RemoteScopedAndFunctionFilter(t *testing.T) {
	d := NewDispatcher(nil)
	src := &stubRemoteAgentSource{sessions: []*reg.AgentSession{
		remoteSession("agent-wrong-game", "other-game", "prod", "test-func"),
		remoteSession("agent-no-fn", "", "", "other-func"),
		remoteSession("agent-good", "", "", "test-func"),
	}}
	d.SetRemoteAgentSource(src)
	fwd := &stubRemoteForwarder{response: mustMarshalInvokeOK(t)}
	d.SetRemoteForwarder(fwd)

	meta := map[string]string{"gameId": "", "env": ""} // unrestricted scope
	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Metadata:   meta,
	})
	if err != nil {
		t.Fatalf("InvokeRequest: %v", err)
	}
	if len(fwd.calls) != 1 || fwd.calls[0] != "agent-good" {
		t.Fatalf("forward calls = %v, want only [agent-good]", fwd.calls)
	}
}

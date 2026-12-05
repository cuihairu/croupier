package targetref_test

import (
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/targetref"
)

type fakeSurface struct {
	candidates []targetref.Candidate
	gotFn      string
	gotGame    string
	gotEnv     string
}

func (f *fakeSurface) Candidates(functionID, gameID, env string) ([]targetref.Candidate, error) {
	f.gotFn, f.gotGame, f.gotEnv = functionID, gameID, env
	return f.candidates, nil
}

func TestResolveExecutionTargetSingle(t *testing.T) {
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-a", ProviderID: "prov-1", ServerID: "s2"},
		{AgentID: "agent-a", ProviderID: "prov-2", ServerID: "s3"},
	}}
	ref := roleRef("demo-game", "demo", "s2", "10001")
	got, err := targetref.ResolveExecutionTarget(surface, nil, "player.get", ref.Scope, ref)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.ProviderID != "prov-1" || got.ServerID != "s2" || got.AgentID != "agent-a" {
		t.Fatalf("unexpected target %+v", got)
	}
	if got.TargetServiceID != "prov-1" {
		t.Fatalf("routing key = %q, want prov-1", got.TargetServiceID)
	}
	if got.RefFingerprint != targetref.IdentityFingerprint(ref) {
		t.Fatal("fingerprint correlation missing")
	}
	if surface.gotFn != "player.get" || surface.gotGame != "demo-game" || surface.gotEnv != "demo" {
		t.Fatalf("surface queried with wrong scope: %s/%s fn=%s", surface.gotGame, surface.gotEnv, surface.gotFn)
	}
}

func TestResolveExecutionTargetAmbiguousOnTwoInstances(t *testing.T) {
	// Same business server hosted by two live provider instances: refusing is
	// the contract — a business target maps to exactly one executor.
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-a", ProviderID: "prov-1", ServerID: "s2"},
		{AgentID: "agent-b", ProviderID: "prov-2", ServerID: "s2"},
	}}
	_, err := targetref.ResolveExecutionTarget(surface, nil, "player.get", targetref.Scope{GameID: "demo-game", Env: "demo"}, roleRef("demo-game", "demo", "s2", "10001"))
	if !errors.Is(err, targetref.ErrAmbiguousTarget) {
		t.Fatalf("want ambiguous_target, got %v", err)
	}
}

func TestResolveExecutionTargetUnresolvedWhenServerAbsent(t *testing.T) {
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-a", ProviderID: "prov-1", ServerID: "s2"},
	}}
	_, err := targetref.ResolveExecutionTarget(surface, nil, "player.get", targetref.Scope{GameID: "demo-game", Env: "demo"}, roleRef("demo-game", "demo", "s9", "10001"))
	if !errors.Is(err, targetref.ErrUnresolvedTarget) {
		t.Fatalf("want unresolved_target, got %v", err)
	}
}

func TestResolveExecutionTargetRefusesCrossScope(t *testing.T) {
	// Multi-game registration: the same serverId exists in two games. Asking
	// in scope B for a reference of scope A is a refusal — never a silent
	// re-scope onto game B's identically-named server.
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-b", ProviderID: "prov-b", ServerID: "s2"},
	}}
	ref := roleRef("game-a", "prod", "s2", "10001")
	_, err := targetref.ResolveExecutionTarget(surface, nil, "player.get", targetref.Scope{GameID: "game-b", Env: "prod"}, ref)
	if !errors.Is(err, targetref.ErrCrossScopeRefusal) {
		t.Fatalf("want cross_scope_refusal, got %v", err)
	}
}

func TestResolveExecutionTargetMultiGameResolvesOwnScope(t *testing.T) {
	// Multi-game registration: both games are live; resolution within each
	// scope resolves that scope's own instance, and the scope filter (not the
	// surface) keeps the games apart.
	// game-b also serves player.get on its own s2, but Candidates is
	// scope-filtered by contract; the fake returns only game-a's candidates
	// and records the requested scope for assertion.
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-a", ProviderID: "prov-a", ServerID: "s2"},
	}}
	ref := roleRef("game-a", "prod", "s2", "10001")
	got, err := targetref.ResolveExecutionTarget(surface, nil, "player.get", ref.Scope, ref)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.ProviderID != "prov-a" || surface.gotGame != "game-a" {
		t.Fatalf("cross-game leak: target=%+v queried=%s", got, surface.gotGame)
	}
}

func TestResolveExecutionTargetAccountResolvesServerViaMappings(t *testing.T) {
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-a", ProviderID: "prov-1", ServerID: "s2"},
	}}
	accRef := targetref.Ref{
		TargetType: targetref.TargetPlayerAccount,
		Scope:      targetref.Scope{GameID: "demo-game", Env: "demo"},
		AccountID:  "acc-7",
	}
	source := mustSource(t, []targetref.Mapping{{
		Current: targetref.Ref{
			TargetType: targetref.TargetPlayerAccount,
			Scope:      accRef.Scope,
			AccountID:  "acc-7",
			ServerID:   "s2",
		},
	}})
	got, err := targetref.ResolveExecutionTarget(surface, source, "player.get", accRef.Scope, accRef)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.ServerID != "s2" {
		t.Fatalf("server from mapping = %q, want s2", got.ServerID)
	}
}

func TestResolveExecutionTargetAccountWithoutMappingIsUnresolved(t *testing.T) {
	// The load-bearing refusal: an account reference without a server and
	// without a mapping must NOT fall back to gameId/env or the host.
	surface := &fakeSurface{candidates: []targetref.Candidate{
		{AgentID: "agent-a", ProviderID: "prov-1", ServerID: "s2"},
	}}
	accRef := targetref.Ref{
		TargetType: targetref.TargetPlayerAccount,
		Scope:      targetref.Scope{GameID: "demo-game", Env: "demo"},
		AccountID:  "acc-7",
	}
	_, err := targetref.ResolveExecutionTarget(surface, nil, "player.get", accRef.Scope, accRef)
	if !errors.Is(err, targetref.ErrUnresolvedTarget) {
		t.Fatalf("want unresolved_target, got %v", err)
	}
}

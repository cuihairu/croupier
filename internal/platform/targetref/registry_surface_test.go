package targetref_test

import (
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/platform/targetref"
)

// registrySurfaceStack is the demo-game call chain under test:
//
//	game registrations -> registry.Store (the live runtime snapshot)
//	                   -> targetref.RegistrySurface (read-only adapter)
//	                   -> targetref.ResolveExecutionTarget
//
// The sessions mirror the demo-game simulated integrator shape (docs/design/
// demo-game.md): gameId "demo-game" / env "demo", functions from the player.*
// domain, providers reporting metadata "serverId". A second game registers the
// same business serverId and the same function name to exercise the
// multi-game registration resolution this task narrows GAME-008 to.
type registrySurfaceStack struct {
	store   *registry.Store
	surface *targetref.RegistrySurface
}

func newRegistrySurfaceStack(t *testing.T) *registrySurfaceStack {
	t.Helper()
	store := registry.NewStore()
	now := time.Now()
	upsert := func(agentID, gameID, env string, providers []registry.ProviderSession) {
		t.Helper()
		err := store.UpsertAgent(&registry.AgentSession{
			AgentID:   agentID,
			GameID:    gameID,
			Env:       env,
			Functions: map[string]registry.FunctionMeta{"player.get": {Enabled: true}},
			Providers: providers,
			ExpireAt:  now.Add(time.Hour),
			LastSeen:  now,
		})
		if err != nil {
			t.Fatalf("register %s: %v", agentID, err)
		}
	}

	// demo-game: agent-a hosts s2 (role server), agent-b hosts s3 without
	// serverId metadata (must stay invisible to target resolution).
	upsert("agent-a", "demo-game", "demo", []registry.ProviderSession{{
		ProviderID: "demo-a",
		GameID:     "demo-game",
		Env:        "demo",
		Metadata:   map[string]string{"serverId": "s2"},
	}})
	upsert("agent-b", "demo-game", "demo", []registry.ProviderSession{{
		ProviderID: "demo-b",
		GameID:     "demo-game",
		Env:        "demo",
		Metadata:   map[string]string{},
	}})
	// another-game: registers the SAME business serverId "s2" and the same
	// function name — the multi-game registration case.
	upsert("agent-z", "another-game", "prod", []registry.ProviderSession{{
		ProviderID: "other-a",
		GameID:     "another-game",
		Env:        "prod",
		Metadata:   map[string]string{"serverId": "s2"},
	}})

	return &registrySurfaceStack{store: store, surface: targetref.NewRegistrySurface(store)}
}

func TestRegistrySurfaceResolvesDemoGameOwnScope(t *testing.T) {
	stack := newRegistrySurfaceStack(t)
	ref := roleRef("demo-game", "demo", "s2", "10001")
	got, err := targetref.ResolveExecutionTarget(stack.surface, nil, "player.get", ref.Scope, ref)
	if err != nil {
		t.Fatalf("resolve demo-game: %v", err)
	}
	if got.ProviderID != "demo-a" || got.AgentID != "agent-a" || got.ServerID != "s2" {
		t.Fatalf("resolved the wrong instance: %+v", got)
	}
	if got.TargetServiceID != "demo-a" {
		t.Fatalf("routing key = %q, want demo-a", got.TargetServiceID)
	}
}

func TestRegistrySurfaceMultiGameIsolation(t *testing.T) {
	// The same serverId is live in both games. Resolving inside each game's
	// own scope must return that game's own instance — never the other
	// game's identically-named server.
	stack := newRegistrySurfaceStack(t)

	otherRef := roleRef("another-game", "prod", "s2", "10001")
	got, err := targetref.ResolveExecutionTarget(stack.surface, nil, "player.get", otherRef.Scope, otherRef)
	if err != nil {
		t.Fatalf("resolve another-game: %v", err)
	}
	if got.ProviderID != "other-a" || got.AgentID != "agent-z" {
		t.Fatalf("another-game resolved the wrong instance: %+v", got)
	}

	demoRef := roleRef("demo-game", "demo", "s2", "10001")
	got, err = targetref.ResolveExecutionTarget(stack.surface, nil, "player.get", demoRef.Scope, demoRef)
	if err != nil {
		t.Fatalf("resolve demo-game: %v", err)
	}
	if got.ProviderID != "demo-a" {
		t.Fatalf("demo-game resolved the wrong instance: %+v", got)
	}
}

func TestRegistrySurfaceCrossScopeRefused(t *testing.T) {
	// Asking the demo-game scope for a reference that belongs to
	// another-game is a refusal even though an identically-named live server
	// exists there.
	stack := newRegistrySurfaceStack(t)
	ref := roleRef("another-game", "prod", "s2", "10001")
	_, err := targetref.ResolveExecutionTarget(stack.surface, nil, "player.get",
		targetref.Scope{GameID: "demo-game", Env: "demo"}, ref)
	if !errors.Is(err, targetref.ErrCrossScopeRefusal) {
		t.Fatalf("want cross_scope_refusal, got %v", err)
	}
}

func TestRegistrySurfaceSkipsProvidersWithoutServerID(t *testing.T) {
	// demo-game exposes only s2 as a named business server; the metadata-less
	// provider (demo-b) must never surface as a candidate or a fallback.
	stack := newRegistrySurfaceStack(t)
	ref := roleRef("demo-game", "demo", "s3", "10001")
	_, err := targetref.ResolveExecutionTarget(stack.surface, nil, "player.get", ref.Scope, ref)
	if !errors.Is(err, targetref.ErrUnresolvedTarget) {
		t.Fatalf("want unresolved_target, got %v", err)
	}
}

func TestRegistrySurfaceAmbiguousWhenTwoInstancesHostOneServer(t *testing.T) {
	// A second demo-game instance joins s2: the business target now maps to
	// two live executors — refuse with ambiguous_target, never pick.
	stack := newRegistrySurfaceStack(t)
	now := time.Now()
	err := stack.store.UpsertAgent(&registry.AgentSession{
		AgentID:   "agent-a2",
		GameID:    "demo-game",
		Env:       "demo",
		Functions: map[string]registry.FunctionMeta{"player.get": {Enabled: true}},
		Providers: []registry.ProviderSession{{
			ProviderID: "demo-a2",
			GameID:     "demo-game",
			Env:        "demo",
			Metadata:   map[string]string{"serverId": "s2"},
		}},
		ExpireAt: now.Add(time.Hour),
		LastSeen: now,
	})
	if err != nil {
		t.Fatalf("register second instance: %v", err)
	}
	ref := roleRef("demo-game", "demo", "s2", "10001")
	_, err = targetref.ResolveExecutionTarget(stack.surface, nil, "player.get", ref.Scope, ref)
	if !errors.Is(err, targetref.ErrAmbiguousTarget) {
		t.Fatalf("want ambiguous_target, got %v", err)
	}
}

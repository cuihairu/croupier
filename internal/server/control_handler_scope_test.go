package server

import (
	"context"
	"strings"
	"testing"
	"time"

	cluster2 "github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/testdb"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	gosqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newScopeTestService(t *testing.T) *ControlService {
	t.Helper()
	return NewControlService(registry.NewStore(), nil)
}

// When an SDK/custom game server registers with a scope inconsistent with the agent -> a
// business-layer registration warning (/system/functions/warnings, dev-facing); it does not
// enter ops alerts (layering principle: ops does not watch business onboarding issues).
func TestValidateProviderScope_MismatchWritesRegistrationWarning(t *testing.T) {
	svc := newScopeTestService(t)
	req := &agentv1.RegisterRequest{AgentId: "agent-1", GameId: "demo-game", Env: "development"}
	p := &agentv1.AgentProcess{ServiceId: "svc-1", GameId: "other-game", Env: "development"}
	var warnings []string

	svc.validateProviderScope(context.Background(), req, p, &warnings)

	if len(warnings) != 1 || !strings.Contains(warnings[0], "game_id mismatch") {
		t.Fatalf("warnings = %v", warnings)
	}
	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		AgentID: "agent-1", Code: "provider_scope_mismatch",
	})
	if len(got) != 1 {
		t.Fatalf("registration warnings = %v", got)
	}
	if got[0].GameID != "demo-game" || !strings.Contains(got[0].Message, "svc-1") {
		t.Fatalf("warning = %+v", got[0])
	}

	// Re-registering the same mismatch: Upsert accumulates the count instead of adding a row.
	var w2 []string
	svc.validateProviderScope(context.Background(), req, p, &w2)
	got = svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		AgentID: "agent-1", Code: "provider_scope_mismatch",
	})
	if len(got) != 1 || got[0].Count < 2 {
		t.Fatalf("expected count>=2, got %+v", got)
	}
}

// After the provider fixes its config and re-registers consistently -> business-layer loop closes: history warnings cleared.
func TestValidateProviderScope_MatchClearsWarning(t *testing.T) {
	svc := newScopeTestService(t)
	req := &agentv1.RegisterRequest{AgentId: "agent-1", GameId: "demo-game", Env: "development"}
	bad := &agentv1.AgentProcess{ServiceId: "svc-1", GameId: "other-game", Env: "development"}
	good := &agentv1.AgentProcess{ServiceId: "svc-1", GameId: "demo-game", Env: "development"}
	var warnings []string

	svc.validateProviderScope(context.Background(), req, bad, &warnings)
	if len(svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{AgentID: "agent-1"})) != 1 {
		t.Fatal("expected warning recorded")
	}

	var w2 []string
	svc.validateProviderScope(context.Background(), req, good, &w2)
	if len(w2) != 0 {
		t.Fatalf("no warnings expected on match, got %v", w2)
	}
	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{AgentID: "agent-1"})
	if len(got) != 0 {
		t.Fatalf("warning should be cleared after fix, got %+v", got)
	}
}

// Hard cut, no compatibility: a provider that reports no scope (empty) is also a mismatch -
// the SDK must carry game_id/env explicitly (scope spec §14).
func TestValidateProviderScope_EmptyProviderScopeIsMismatch(t *testing.T) {
	svc := newScopeTestService(t)
	req := &agentv1.RegisterRequest{AgentId: "agent-1", GameId: "demo-game", Env: "development"}
	p := &agentv1.AgentProcess{ServiceId: "svc-1"}
	var warnings []string

	svc.validateProviderScope(context.Background(), req, p, &warnings)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "game_id mismatch") {
		t.Fatalf("warnings = %v", warnings)
	}
	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		AgentID: "agent-1", Code: "provider_scope_mismatch",
	})
	if len(got) != 1 || !strings.Contains(got[0].Message, "game_id mismatch") {
		t.Fatalf("registration warnings = %+v", got)
	}
}

// Heartbeat self-heal: local session lost but TCP alive -> rebuild the session from the scope
// read back from the owner table and re-Claim (zombie connections no longer succeed silently).
func TestHandleHeartbeatRequest_SelfHealsMissingSession(t *testing.T) {
	gdb, err := gorm.Open(gosqlite.Open(t.TempDir()+"/owner.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, gdb)
	if err := gdb.AutoMigrate(&cluster2.AgentOwnerRecord{}); err != nil {
		t.Fatal(err)
	}
	resolver := cluster2.NewDBOwnerResolverForSelf(gdb, time.Minute, "croupier-server")
	if err := resolver.EnsureTable(context.Background()); err != nil {
		t.Fatal(err)
	}

	svc := NewControlService(registry.NewStore(), nil)
	// Simulate this instance being the owner under croupier-server:
	if err := resolver.ClaimOwner(context.Background(), "agent-1", "demo_game", "development", "croupier-server", 10, nil); err != nil {
		t.Fatal(err)
	}
	svc.SetHeartbeatOwnerLookup(resolver)

	if _, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{AgentId: "agent-1"}); err != nil {
		t.Fatal(err)
	}

	// Session rebuilt with the scope correctly read back from the owner table.
	sess := svc.registry.AgentsUnsafe()["agent-1"]
	if sess == nil {
		t.Fatal("session not re-seeded")
	}
	if sess.GameID != "demo_game" || sess.Env != "development" {
		t.Fatalf("reseeded session = %+v", sess)
	}

	// Second heartbeat: session exists, normal renewal path (no more self-heal branch).
	hbBefore := sess.LastSeen
	time.Sleep(5 * time.Millisecond)
	if _, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{AgentId: "agent-1"}); err != nil {
		t.Fatal(err)
	}
	if !sess.LastSeen.After(hbBefore) {
		t.Fatal("normal heartbeat path should refresh LastSeen")
	}
}

// Heartbeat for an agent not owned by this instance: no self-heal (avoids cross-instance zombie revival).
func TestHandleHeartbeatRequest_ForeignClaimNoSelfHeal(t *testing.T) {
	gdb, err := gorm.Open(gosqlite.Open(t.TempDir()+"/owner.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, gdb)
	if err := gdb.AutoMigrate(&cluster2.AgentOwnerRecord{}); err != nil {
		t.Fatal(err)
	}
	resolver := cluster2.NewDBOwnerResolver(gdb, time.Minute)
	if err := resolver.EnsureTable(context.Background()); err != nil {
		t.Fatal(err)
	}

	svc := NewControlService(registry.NewStore(), nil)
	svc.SetHeartbeatOwnerLookup(resolver)

	if _, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{AgentId: "ghost"}); err != nil {
		t.Fatal(err)
	}
	if sess := svc.registry.AgentsUnsafe()["ghost"]; sess != nil {
		t.Fatalf("foreign claim must not self-heal, got %+v", sess)
	}
}

// Three-way reconciliation (agent view): the register response returns instanceId; the agent's
// self-reported owner is stored in session labels for nodes-view reconciliation.
func TestRegisterResponseCarriesInstanceID(t *testing.T) {
	svc := newScopeTestService(t)
	svc.SetClusterInstanceID("croupier-server")

	resp, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "g", Env: "e",
	}, "10.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetInstanceId() != "croupier-server" {
		t.Fatalf("instanceId = %q", resp.GetInstanceId())
	}
}

func TestHeartbeatStoresReportedOwner(t *testing.T) {
	svc := newScopeTestService(t)
	// Register first (create the session), then heartbeat carrying the self-reported owner.
	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "g", Env: "e",
	}, "10.0.0.1:12345"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{
		AgentId: "agent-1", OwnerInstanceId: "croupier-server2",
	}); err != nil {
		t.Fatal(err)
	}
	sess := svc.registry.AgentsUnsafe()["agent-1"]
	if sess == nil || sess.Labels["reportedOwner"] != "croupier-server2" {
		t.Fatalf("reportedOwner not stored: %+v", sess)
	}
}

// AGENT-001 scope isolation matrix: once an AgentID is bound to some (game_id, env),
// re-registering with a different scope must be rejected - prevents the same agent identity
// being assigned across scopes and crosstalking routing/contract materialization (same-ID
// collision). Same-scope re-registration (agent restart/reconnect) passes normally.
func TestHandleRegisterRequest_SameAgentIDCrossScopeRejected(t *testing.T) {
	svc := newScopeTestService(t)

	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "demo-game", Env: "development",
	}, "10.0.0.1:12345"); err != nil {
		t.Fatalf("first register in scope A should succeed: %v", err)
	}

	// Same ID, different env -> rejected.
	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "demo-game", Env: "production",
	}, "10.0.0.1:12346"); err == nil {
		t.Fatal("expected cross-env re-register to be rejected")
	} else if !strings.Contains(err.Error(), "already bound to game_id") {
		t.Fatalf("unexpected error = %v", err)
	}

	// Same ID, different game -> rejected.
	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "other-game", Env: "development",
	}, "10.0.0.1:12347"); err == nil {
		t.Fatal("expected cross-game re-register to be rejected")
	} else if !strings.Contains(err.Error(), "already bound to game_id") {
		t.Fatalf("unexpected error = %v", err)
	}

	// Same ID, same scope (reconnect/restart) -> passes.
	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "demo-game", Env: "development",
	}, "10.0.0.1:12348"); err != nil {
		t.Fatalf("same-scope re-register should succeed: %v", err)
	}

	// The original-scope session survives, unpolluted by cross-scope attempts.
	sess := svc.registry.AgentsUnsafe()["agent-1"]
	if sess == nil {
		t.Fatal("session missing")
	}
	if sess.GameID != "demo-game" || sess.Env != "development" {
		t.Fatalf("session scope polluted = %+v", sess)
	}
}

// 0063 review finding: the registration entry point did not limit agent_id length, while
// agent_id columns are all sized size:64; strict stores like PostgreSQL reject over-long IDs
// on write/migration. Registration must reject agent_id over 64 bytes at the entry so no store
// or the 0063 migration ever sees an unconvergably long row.
func TestHandleRegisterRequest_OverlongAgentIDRejected(t *testing.T) {
	svc := newScopeTestService(t)

	long := strings.Repeat("a", maxAgentIDLen+1)
	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: long, GameId: "g", Env: "e",
	}, "10.0.0.1:12345"); err == nil {
		t.Fatal("expected over-long agent_id registration to be rejected")
	} else if !strings.Contains(err.Error(), "agent_id too long") {
		t.Fatalf("unexpected error = %v", err)
	}

	// Exactly the 64-byte boundary is allowed.
	boundary := strings.Repeat("a", maxAgentIDLen)
	if _, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: boundary, GameId: "g", Env: "e",
	}, "10.0.0.1:12346"); err != nil {
		t.Fatalf("boundary-length agent_id should register: %v", err)
	}
}

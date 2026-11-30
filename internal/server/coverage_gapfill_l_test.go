package server

// Coverage gap fill (group L): the nil and Labels deep-copy branches of snapshotAgentSession in
// control_handler.go; the UpsertAgent failure branch of handleHeartbeatRequest self-heal reseed
// (closing the underlying sql.DB injects a deterministic error). Only new cases; no product code or existing tests changed.

import (
	"context"
	"log/slog"
	"testing"

	gsqlite "github.com/glebarez/sqlite"

	"github.com/cuihairu/croupier/internal/platform/registry"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// lCovOwnerLookup declares that this instance owns the target agent (drives the heartbeat self-heal reseed path).
type lCovOwnerLookup struct{}

func (lCovOwnerLookup) SelfOwnerScope(context.Context, string) (string, string, bool) {
	return "demo_game", "development", true
}

// TestSnapshotAgentSession_Nil: a nil session returns nil directly.
func TestSnapshotAgentSession_Nil(t *testing.T) {
	assert.Nil(t, snapshotAgentSession(nil))
}

// TestSnapshotAgentSession_DeepCopiesLabels: Labels has in-place merge semantics, so snapshots
// must deep-copy; a session without Labels keeps nil snapshot Labels.
func TestSnapshotAgentSession_DeepCopiesLabels(t *testing.T) {
	src := &registry.AgentSession{
		AgentID:   "agent-1",
		GameID:    "demo_game",
		Env:       "development",
		Labels:    map[string]string{"reportedOwner": "inst-1"},
		Functions: map[string]registry.FunctionMeta{"player.query": {OperationID: "player.query", Version: "1.0.0"}},
	}
	snap := snapshotAgentSession(src)
	require.NotNil(t, snap)

	src.Labels["reportedOwner"] = "mutated"
	assert.Equal(t, "inst-1", snap.Labels["reportedOwner"], "Labels must be deep-copied")
	assert.Equal(t, len(src.Functions), len(snap.Functions))

	plain := snapshotAgentSession(&registry.AgentSession{AgentID: "agent-2"})
	require.NotNil(t, plain)
	assert.Nil(t, plain.Labels)
}

// TestHandleHeartbeatRequest_SelfHealReseedUpsertFails: when the self-heal reseed write-back
// fails (underlying sql.DB closed, Transaction errors deterministically), only log and return an
// empty response — no internal error leaks to the agent, no half-built session is left behind.
func TestHandleHeartbeatRequest_SelfHealReseedUpsertFails(t *testing.T) {
	gdb, err := gorm.Open(gsqlite.Open(t.TempDir()+"/l_cov_reseed.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close()) // subsequent Transactions must fail: injects the UpsertAgent error

	svc := NewControlService(registry.NewStoreWithDB(gdb), nil)
	svc.SetLogger(slog.Default())
	svc.SetHeartbeatOwnerLookup(lCovOwnerLookup{})

	resp, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{AgentId: "agent-ghost"})
	require.NoError(t, err, "reseed failure must not surface as a heartbeat error")
	require.NotNil(t, resp)

	svc.registry.Mu().RLock()
	_, present := svc.registry.AgentsUnsafe()["agent-ghost"]
	svc.registry.Mu().RUnlock()
	assert.False(t, present, "failed reseed must not leave a session behind")
}

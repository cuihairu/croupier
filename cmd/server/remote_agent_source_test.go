package main

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/cluster"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ownerAgentSource contract: supplies only agents held by peer instances
// (this instance's own agents go through the local registry, no
// duplicates), scope matched plus an active snapshot row; race windows
// between the ownership and snapshot tables (owner already Released,
// missing rows) are skipped silently.

func newRemoteSourceFixture(t *testing.T) (*ownerAgentSource, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open("file::memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, reg.MigrateAgentSessions(db))
	return &ownerAgentSource{db: db, selfID: "server1"}, db
}

func ownersFunc(recs ...cluster.AgentOwnerRecord) func(context.Context) ([]cluster.AgentOwnerRecord, error) {
	return func(context.Context) ([]cluster.AgentOwnerRecord, error) { return recs, nil }
}

// Peer-held + active snapshot row → supplied; self-owned → excluded (the local registry handles it).
func TestOwnerAgentSource_ExcludesSelfOwned(t *testing.T) {
	src, db := newRemoteSourceFixture(t)
	require.NoError(t, reg.NewAgentSessionModel(db).Upsert(context.Background(), refreshDBSession("agent-peer")))
	require.NoError(t, reg.NewAgentSessionModel(db).Upsert(context.Background(), refreshDBSession("agent-self")))
	src.owners = ownersFunc(
		cluster.AgentOwnerRecord{AgentID: "agent-peer", InstanceID: "server2", GameID: "demo", Env: "prod"},
		cluster.AgentOwnerRecord{AgentID: "agent-self", InstanceID: "server1", GameID: "demo", Env: "prod"},
	)

	sessions, err := src.RemoteAgentSessions(context.Background(), "demo", "prod", true)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, "agent-peer", sessions[0].AgentID)
}

// With scoped=true, an ownership record whose scope does not match → the snapshot table is not queried.
func TestOwnerAgentSource_ScopeFilter(t *testing.T) {
	src, _ := newRemoteSourceFixture(t)
	src.owners = ownersFunc(
		cluster.AgentOwnerRecord{AgentID: "agent-peer", InstanceID: "server2", GameID: "other", Env: "prod"},
	)

	sessions, err := src.RemoteAgentSessions(context.Background(), "demo", "prod", true)
	require.NoError(t, err)
	assert.Empty(t, sessions)
}

// Alive in the ownership table but no snapshot row (the owner-already-Released race) → skipped without an error.
func TestOwnerAgentSource_MissingSnapshotRowSkipped(t *testing.T) {
	src, _ := newRemoteSourceFixture(t)
	src.owners = ownersFunc(
		cluster.AgentOwnerRecord{AgentID: "agent-ghost", InstanceID: "server2", GameID: "demo", Env: "prod"},
	)

	sessions, err := src.RemoteAgentSessions(context.Background(), "demo", "prod", true)
	require.NoError(t, err)
	assert.Empty(t, sessions)
}

// Snapshot rows restore the function registry (Functions/Providers JSON
// round-trip through persistence), so dispatcher-side
// agentCanInvoke/targeted filtering works.
func TestOwnerAgentSource_SnapshotCarriesFunctionsAndProviders(t *testing.T) {
	src, db := newRemoteSourceFixture(t)
	require.NoError(t, reg.NewAgentSessionModel(db).Upsert(context.Background(), refreshDBSession("agent-peer", "svc-1")))
	src.owners = ownersFunc(
		cluster.AgentOwnerRecord{AgentID: "agent-peer", InstanceID: "server2", GameID: "demo", Env: "prod"},
	)

	sessions, err := src.RemoteAgentSessions(context.Background(), "demo", "prod", true)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Contains(t, sessions[0].Functions, "demo.fn")
	assert.True(t, sessions[0].Functions["demo.fn"].Enabled)
	require.Len(t, sessions[0].Providers, 1)
	assert.Equal(t, "svc-1", sessions[0].Providers[0].ProviderID)
}

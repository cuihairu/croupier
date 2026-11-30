package main

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/cluster"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pruneLocalSession(agentID string, lastSeen time.Time) *reg.AgentSession {
	sess := refreshDBSession(agentID, "p1")
	sess.LastSeen = lastSeen
	sess.ExpireAt = lastSeen.Add(2 * time.Hour)
	return sess
}

func pruneHasAgent(store *reg.Store, agentID string) bool {
	store.Mu().RLock()
	defer store.Mu().RUnlock()
	_, ok := store.AgentsUnsafe()[agentID]
	return ok
}

// No owner-table row (no instance holds the connection) and LastSeen past the
// grace window -> prune.
func TestPruneOrphanSnapshots_NoOwnerStaleRemoved(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, store.UpsertAgent(pruneLocalSession("agent-dead", time.Now().Add(-6*time.Minute))))

	pruneOrphanSnapshots(svcCtx, nil)

	assert.False(t, pruneHasAgent(store, "agent-dead"),
		"归属表无行 + LastSeen 陈旧的条目必须清理（不再僵尸到 ExpireAt 24h）")
}

// Owner-table row present (some instance holds the connection) -> keep even if
// local LastSeen is stale: the owner table is the primary liveness signal, and
// a snapshot copy's LastSeen is never fresh (when the peer holds it, heartbeats
// do not update the local copy).
func TestPruneOrphanSnapshots_AliveOwnerKept(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, store.UpsertAgent(pruneLocalSession("agent-alive", time.Now().Add(-30*time.Minute))))

	pruneOrphanSnapshots(svcCtx, []cluster.AgentOwnerRecord{
		{AgentID: "agent-alive", InstanceID: "server2"},
	})

	assert.True(t, pruneHasAgent(store, "agent-alive"),
		"归属表活跃的 agent 不得因本地 LastSeen 陈旧被误删")
}

// No owner-table row but LastSeen fresh (within the grace window) -> keep:
// avoid deleting a live connection whose owner row briefly disappeared due to
// a failed Touch/DB flapping (a live connection's heartbeat refreshes the
// in-memory LastSeen directly).
func TestPruneOrphanSnapshots_FreshLastSeenKept(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, store.UpsertAgent(pruneLocalSession("agent-fresh", time.Now())))

	pruneOrphanSnapshots(svcCtx, nil)

	assert.True(t, pruneHasAgent(store, "agent-fresh"),
		"宽限窗口内的条目不得清理（归属行可能只是瞬时缺失）")
}

// refreshRemoteSnapshots full-chain reconciliation: when owners is empty (clean
// owner table), stale local entries are also pruned -- the early return no
// longer skips the pruning branch.
func TestRefreshRemoteSnapshots_OrphanPrunedViaRefresh(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, store.UpsertAgent(pruneLocalSession("agent-zombie", time.Now().Add(-10*time.Minute))))

	refreshRemoteSnapshots(context.Background(), svcCtx, &refreshOwnerFake{recs: nil}, "server1")

	assert.False(t, pruneHasAgent(store, "agent-zombie"),
		"归属表空的周期对账也要清理本地僵尸")
}

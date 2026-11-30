package registry

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pruneTestSession(agentID string, lastSeen time.Time) *AgentSession {
	return &AgentSession{
		AgentID:   agentID,
		GameID:    "demo",
		Env:       "prod",
		ExpireAt:  lastSeen.Add(2 * time.Hour),
		LastSeen:  lastSeen,
		Functions: map[string]FunctionMeta{"demo.fn": {Enabled: true}},
	}
}

// A stale entry (LastSeen earlier than notAfter) is removed successfully.
func TestRemoveAgentIfStale_StaleRemoved(t *testing.T) {
	store := NewStore()
	require.NoError(t, store.UpsertAgent(pruneTestSession("agent-x", time.Now().Add(-10*time.Minute))))

	removed := store.RemoveAgentIfStale("agent-x", time.Now())

	assert.True(t, removed)
	store.Mu().RLock()
	_, exists := store.AgentsUnsafe()["agent-x"]
	store.Mu().RUnlock()
	assert.False(t, exists, "断连清理后条目必须立即消失（不再僵尸到 ExpireAt）")
}

// A fresh entry (LastSeen refreshed by a registration/heartbeat after notAfter)
// must not be removed — guards against a race between disconnect cleanup and an
// instant reconnect registration.
func TestRemoveAgentIfStale_FreshKept(t *testing.T) {
	store := NewStore()
	fresh := time.Now()
	require.NoError(t, store.UpsertAgent(pruneTestSession("agent-x", fresh)))

	// The disconnect time is earlier than the new registration's LastSeen:
	// the registration happened after disconnect cleanup started.
	removed := store.RemoveAgentIfStale("agent-x", fresh.Add(-time.Second))

	assert.False(t, removed)
	store.Mu().RLock()
	_, exists := store.AgentsUnsafe()["agent-x"]
	store.Mu().RUnlock()
	assert.True(t, exists, "断连瞬间重连注册的新会话不得被旧连接清理误删")
}

// A missing entry / empty agentID returns false, no panic.
func TestRemoveAgentIfStale_MissingNoop(t *testing.T) {
	store := NewStore()
	assert.False(t, store.RemoveAgentIfStale("agent-missing", time.Now().Add(-time.Hour)))
	assert.False(t, store.RemoveAgentIfStale("", time.Now()))
}

// keep filter: snapshot rows outside the owning table's active set are not re-hydrated.
func TestLoadFromDBFiltered_KeepFiltersZombieRows(t *testing.T) {
	db := setupTestDB(t)
	model := NewAgentSessionModel(db)
	now := time.Now()
	require.NoError(t, model.Upsert(context.Background(), pruneTestSession("agent-alive", now)))
	require.NoError(t, model.Upsert(context.Background(), pruneTestSession("agent-dead", now)))

	store := NewStoreWithDB(db)
	alive := map[string]bool{"agent-alive": true}
	err := store.LoadFromDBFiltered(context.Background(), model, func(sess *AgentSession) bool {
		return alive[sess.AgentID]
	})
	require.NoError(t, err)

	store.Mu().RLock()
	agents := store.AgentsUnsafe()
	store.Mu().RUnlock()
	assert.NotNil(t, agents["agent-alive"], "归属表活跃的快照行必须恢复")
	assert.Nil(t, agents["agent-dead"], "归属表无行的残留快照行不得复活")
}

// keep == nil is equivalent to the existing full LoadFromDB restore (single-instance semantics unchanged).
func TestLoadFromDBFiltered_NilKeepsAll(t *testing.T) {
	db := setupTestDB(t)
	model := NewAgentSessionModel(db)
	now := time.Now()
	require.NoError(t, model.Upsert(context.Background(), pruneTestSession("agent-a", now)))
	require.NoError(t, model.Upsert(context.Background(), pruneTestSession("agent-b", now)))

	store := NewStoreWithDB(db)
	require.NoError(t, store.LoadFromDBFiltered(context.Background(), model, nil))

	store.Mu().RLock()
	count := len(store.AgentsUnsafe())
	store.Mu().RUnlock()
	assert.Equal(t, 2, count, "nil filter 全量恢复")
}

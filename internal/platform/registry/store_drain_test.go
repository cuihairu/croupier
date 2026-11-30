// ARCH-016 drain routing gate on the registry side: SetAgentDraining sets/clears
// the flag; unknown agents return false; an UpsertAgent session refresh preserves
// the drain flag (registration/heartbeat must not silently clear it).
package registry

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetAgentDraining(t *testing.T) {
	s := NewStore()
	require.NoError(t, s.UpsertAgent(&AgentSession{
		AgentID:   "a-drain",
		GameID:    "g1",
		Env:       "prod",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]FunctionMeta{"fn.x": {Enabled: true}},
	}))

	// set: registered agent → true, and the state is persisted
	assert.True(t, s.SetAgentDraining("a-drain", true))
	s.mu.RLock()
	assert.True(t, s.agents["a-drain"].Draining)
	s.mu.RUnlock()

	// clear.
	assert.True(t, s.SetAgentDraining("a-drain", false))
	s.mu.RLock()
	assert.False(t, s.agents["a-drain"].Draining)
	s.mu.RUnlock()

	// not registered → false, no side effects.
	assert.False(t, s.SetAgentDraining("ghost", true))
}

func TestUpsertAgentCarriesDrainingOver(t *testing.T) {
	s := NewStore()
	require.NoError(t, s.UpsertAgent(&AgentSession{
		AgentID:   "a-carry",
		GameID:    "g1",
		Env:       "prod",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]FunctionMeta{"fn.x": {Enabled: true}},
	}))
	require.True(t, s.SetAgentDraining("a-carry", true))

	// session refresh (heartbeat/reconnect: re-Upsert with the same AgentID, function set unchanged).
	require.NoError(t, s.UpsertAgent(&AgentSession{
		AgentID:   "a-carry",
		GameID:    "g1",
		Env:       "prod",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]FunctionMeta{"fn.x": {Enabled: true}},
	}))

	s.mu.RLock()
	defer s.mu.RUnlock()
	assert.True(t, s.agents["a-carry"].Draining, "会话刷新不得清除 drain")
}

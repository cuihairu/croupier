package dispatch

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

// Routing scope predicates: game/env must be paired, cross-scope agents must not be selected, expired agents rejected.

func TestRoutingScopeFromMetadata(t *testing.T) {
	// Empty metadata / both empty → not scoped.
	gameID, env, scoped, err := routingScopeFromMetadata(nil)
	require.NoError(t, err)
	assert.False(t, scoped)
	assert.Empty(t, gameID)

	gameID, env, scoped, err = routingScopeFromMetadata(map[string]string{"other": "x"})
	require.NoError(t, err)
	assert.False(t, scoped)

	// Only one half given → error (pairing constraint).
	_, _, scoped, err = routingScopeFromMetadata(map[string]string{"gameId": "g1"})
	require.Error(t, err)
	assert.False(t, scoped)
	assert.Contains(t, err.Error(), "together")

	_, _, scoped, err = routingScopeFromMetadata(map[string]string{"env": "prod"})
	require.Error(t, err)
	assert.False(t, scoped)

	// Paired and trimmed → scoped.
	gameID, env, scoped, err = routingScopeFromMetadata(map[string]string{
		"gameId": "  g1 ",
		"env":    " prod\t",
	})
	require.NoError(t, err)
	assert.True(t, scoped)
	assert.Equal(t, "g1", gameID)
	assert.Equal(t, "prod", env)
}

func TestAgentCanInvoke_Matrix(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	live := now.Add(time.Minute)
	dead := now.Add(-time.Second)

	base := func() *reg.AgentSession {
		return &reg.AgentSession{
			AgentID:  "a1",
			GameID:   "g1",
			Env:      "prod",
			ExpireAt: live,
			Functions: map[string]reg.FunctionMeta{
				"player.ban": {Enabled: true},
				"player.off": {Enabled: false},
			},
		}
	}

	// nil / expired → rejected.
	assert.False(t, agentCanInvoke(nil, "player.ban", now, "g1", "prod", true))
	expired := base()
	expired.ExpireAt = dead
	assert.False(t, agentCanInvoke(expired, "player.ban", now, "g1", "prod", true))

	// Scoped but crossing game / env → rejected.
	assert.False(t, agentCanInvoke(base(), "player.ban", now, "g2", "prod", true))
	assert.False(t, agentCanInvoke(base(), "player.ban", now, "g1", "dev", true))
	// Agent-side GameID with surrounding whitespace: the implementation TrimSpaces agent.GameID before comparing → a match is allowed.
	trimmed := base()
	trimmed.GameID = " g1 "
	assert.True(t, agentCanInvoke(trimmed, "player.ban", now, "g1", "prod", true))
	// Still different after trimming → rejected.
	trimmed.GameID = "g1x"
	assert.False(t, agentCanInvoke(trimmed, "player.ban", now, "g1", "prod", true))

	// Scoped and matching → allowed.
	assert.True(t, agentCanInvoke(base(), "player.ban", now, "g1", "prod", true))

	// Not scoped (global routing) ignores game/env.
	assert.True(t, agentCanInvoke(base(), "player.ban", now, "g2", "dev", false))

	// Function missing / not enabled → rejected.
	assert.False(t, agentCanInvoke(base(), "ghost.fn", now, "g1", "prod", true))
	assert.False(t, agentCanInvoke(base(), "player.off", now, "g1", "prod", true))

	// ARCH-016: draining nodes do not receive new routing (the registry routing
	// gate for ops drain); scoped and global routing are blocked alike.
	drained := base()
	drained.Draining = true
	assert.False(t, agentCanInvoke(drained, "player.ban", now, "g1", "prod", true))
	assert.False(t, agentCanInvoke(drained, "player.ban", now, "g2", "dev", false))
}

func TestFormatRoutingScope(t *testing.T) {
	assert.Empty(t, formatRoutingScope("g1", "prod", false))
	assert.Equal(t, " in game_id g1 env prod", formatRoutingScope("g1", "prod", true))
}

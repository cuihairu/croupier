// GAME-013: coverage for games.json reconciliation on existing databases (gamesSeedReconcile flag).
package svc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const reconcileGamesJSON = `{
  "defaultEnvs": [{"env": "demo", "description": "Demo env"}],
  "games": [
    {"gameId": "demo-game", "aliasName": "Demo Game", "envs": [{"env": "demo"}]},
    {"gameId": "tower_defense", "aliasName": "Tower Defense", "envs": [{"env": "demo"}]}
  ]
}`

func reconcileSvcCtx(t *testing.T, flag bool) *ServiceContext {
	t.Helper()
	svcCtx := newSvcTestContext(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "games.json"), []byte(reconcileGamesJSON), 0o644))
	svcCtx.Config.Auth.GamesConfig = filepath.Join(dir, "games.json")
	svcCtx.Config.Auth.GamesSeedReconcile = flag
	return svcCtx
}

// Flag off by default: existing databases keep first-install-only semantics; baked manifest is not backfilled.
func TestSeedBootstrapGames_ReconcileOffKeepsExistingDBUntouched(t *testing.T) {
	svcCtx := reconcileSvcCtx(t, false)
	require.NoError(t, svcCtx.GameModel.Create(context.Background(), &model.Game{
		GameID: "prod_game", Name: "prod_game", AliasName: "Prod Game",
	}))

	require.NoError(t, seedBootstrapGames(svcCtx))

	games, err := svcCtx.GameModel.ListAll(context.Background())
	require.NoError(t, err)
	require.Len(t, games, 1)
	assert.Equal(t, "prod_game", games[0].GameID)
}

// Flag on: missing baked entries are idempotently backfilled (including game_envs bindings), existing
// games are never modified; repeated runs have no side effects.
func TestSeedBootstrapGames_ReconcileBackfillsMissingEntries(t *testing.T) {
	svcCtx := reconcileSvcCtx(t, true)
	existing := &model.Game{
		GameID: "demo-game", Name: "demo-game", AliasName: "Demo Game (renamed by admin)",
	}
	require.NoError(t, svcCtx.GameModel.Create(context.Background(), existing))

	require.NoError(t, seedBootstrapGames(svcCtx))

	// Backfill missing entries.
	games, err := svcCtx.GameModel.ListAll(context.Background())
	require.NoError(t, err)
	assert.Len(t, games, 2)

	tower, err := svcCtx.GameModel.FindByGameIDString(context.Background(), "tower_defense")
	require.NoError(t, err)
	assert.Equal(t, "Tower Defense", tower.AliasName)

	// Existing entries are not overwritten.
	kept, err := svcCtx.GameModel.FindByGameIDString(context.Background(), "demo-game")
	require.NoError(t, err)
	assert.Equal(t, "Demo Game (renamed by admin)", kept.AliasName)

	// Backfilled entries carry env bindings (database-per-game routing contract).
	bindings, err := svcCtx.GameModel.ListEnvBindings(context.Background(), "tower_defense")
	require.NoError(t, err)
	require.Len(t, bindings, 1)
	assert.Equal(t, "demo", bindings[0].Env)
	assert.NotEmpty(t, bindings[0].DatabaseName)

	// Idempotence: repeated runs add nothing and return no errors.
	require.NoError(t, seedBootstrapGames(svcCtx))
	games, err = svcCtx.GameModel.ListAll(context.Background())
	require.NoError(t, err)
	assert.Len(t, games, 2)
}

// Flag on + empty database = original full-seeding path (no semantic regression).
func TestSeedBootstrapGames_ReconcileFlagWithEmptyDBSeedsAll(t *testing.T) {
	svcCtx := reconcileSvcCtx(t, true)

	require.NoError(t, seedBootstrapGames(svcCtx))

	games, err := svcCtx.GameModel.ListAll(context.Background())
	require.NoError(t, err)
	assert.Len(t, games, 2)
}

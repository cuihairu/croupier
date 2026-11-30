package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Game deletion must be a physical delete: game_id/alias_name is a physical unique index that includes soft-deleted rows,
// so a soft-delete tombstone occupies the index slot and recreating a game with the same name fails with duplicate-key 500 (verified in production:
// idx_games_game_id conflict SQLSTATE 23505; 0024/0026 soft-delete residue is the same family).
func TestGameModel_DeleteHardAllowsSameKeyRecreate(t *testing.T) {
	db := setupIsolatedDB(t)
	m := NewGameModel(db)
	ctx := context.Background()

	game := &Game{GameID: "reborn", Name: "reborn", AliasName: "重生回归"}
	require.NoError(t, m.Create(ctx, game))
	require.NoError(t, m.Delete(ctx, game.ID))

	var tombstones int64
	require.NoError(t, db.Unscoped().Model(&Game{}).Where("game_id = ?", "reborn").Count(&tombstones).Error)
	assert.Zero(t, tombstones, "删除后不得残留软删墓碑行")

	// Recreate with the same game_id + alias_name must succeed (used to return 500 duplicate-key).
	reborn := &Game{GameID: "reborn", Name: "reborn", AliasName: "重生回归"}
	require.NoError(t, m.Create(ctx, reborn))

	// The transactional delete (with binding cleanup) is also a physical delete and allows recreation.
	require.NoError(t, m.UpdateEnvsAndBindings(ctx, reborn.GameID, reborn.ID, nil, nil,
		[]GameEnvBinding{{Env: "prod", DatabaseName: "game_reborn_prod"}}))
	require.NoError(t, m.DeleteWithEnvBindings(ctx, reborn.ID, reborn.GameID))
	require.NoError(t, db.Unscoped().Model(&Game{}).Where("game_id = ?", "reborn").Count(&tombstones).Error)
	assert.Zero(t, tombstones)

	onceMore := &Game{GameID: "reborn", Name: "reborn", AliasName: "重生回归"}
	require.NoError(t, m.Create(ctx, onceMore))
}

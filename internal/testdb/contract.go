package testdb

import (
	"testing"
	"time"

	"gorm.io/gorm"
)

// BackdatePendingRemoval makes the sweeper's strict cutoff deterministic on
// coarse clocks. Never create a missing marker: the real removal path must
// already have marked exactly one contract in the requested scope.
func BackdatePendingRemoval(t testing.TB, db *gorm.DB, gameID, env, functionID string) {
	t.Helper()
	result := db.Table("function_contracts").
		Where("game_id = ? AND env = ? AND function_id = ? AND removal_pending_at IS NOT NULL AND deleted_at IS NULL", gameID, env, functionID).
		UpdateColumn("removal_pending_at", time.Now().Add(-time.Hour))
	if result.Error != nil || result.RowsAffected != 1 {
		t.Fatalf("backdate pending removal %s/%s/%s: updated %d rows, err=%v", gameID, env, functionID, result.RowsAffected, result.Error)
	}
}

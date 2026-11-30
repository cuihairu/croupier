package svc

// 0067 creates admin_refresh_tokens (AUD-052 refresh token rotation persistent state): a new table has no
// legacy constraint-name drift (lesson from 0023), CreateTable after a HasTable check; repeated runs are idempotent;
// the model column set matches the table (round-trip: all redemption/replay decision columns are readable and writable).
import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
)

func TestAdminRefreshTokenTableMigration_CreatesAndIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// First run: create the table.
	require.NoError(t, migrateAdminRefreshTokenTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.AdminRefreshToken{}))

	// Idempotent: rerunning neither errors nor drops the table.
	require.NoError(t, migrateAdminRefreshTokenTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.AdminRefreshToken{}))

	// Model round-trip: redemption/replay decision columns (token_hash unique, used_at, revoked,
	// rotated_from_id) write and read back consistently.
	m := model.NewAdminRefreshTokenModel(db)
	now := time.Now().UTC()
	row := &model.AdminRefreshToken{
		AdminID:       7,
		TokenHash:     model.HashRefreshToken("aud052-migration-token"),
		RotatedFromID: 0,
		ExpiresAt:     now.Add(7 * 24 * time.Hour),
		ClientIP:      "127.0.0.1",
		UserAgent:     "jest",
	}
	require.NoError(t, m.Create(ctx, row))
	require.NoError(t, m.MarkUsed(ctx, row.ID, now))

	got, err := m.FindByHash(ctx, model.HashRefreshToken("aud052-migration-token"))
	require.NoError(t, err)
	assert.Equal(t, uint(7), got.AdminID)
	assert.Equal(t, uint(0), got.RotatedFromID)
	require.NotNil(t, got.UsedAt)
	assert.False(t, got.Revoked)

	require.NoError(t, m.RevokeAllForAdmin(ctx, 7))
	revoked, err := m.FindByHash(ctx, model.HashRefreshToken("aud052-migration-token"))
	require.NoError(t, err)
	assert.True(t, revoked.Revoked)
}

// The migration registry must contain 0067 (guards against registerSvcMigrations omissions): after resetting the global
// registry and rerunning registerSvcMigrations, registering 0067 alone must hit "already registered"
// -- proving 67 is already in the global set (same recovery-scene pattern as 0052; runs sequentially).
func TestRegisterSvcMigrations_ContainsAdminRefreshTokens(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(adminRefreshTokenTableMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 67 already registered")
}

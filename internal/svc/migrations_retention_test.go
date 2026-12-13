package svc

// 0071 retention_cohorts.window_states/timezone/computed_at (DATA-005).
//
// The per-window state column is what lets a reader tell "immature" or
// "unavailable" from a genuine computed zero (D6). Without it the legacy
// []float64 projection silently drops non-computed windows, so a missing
// migration would make the API misreport pending cohorts as absent — the
// exact "all green, wrong numbers in production" failure this test guards.
import (
	"context"
	"testing"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
)

func TestRetentionCohortWindowStatesMigration_AddsColumnsIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing table is skipped: a fanout replay onto a database without the
	// analytics tables must not create an empty shell.
	require.NoError(t, migrateRetentionCohortWindowStates(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable("retention_cohorts"))

	// Legacy shape: migration 0001-era columns only, no window_states /
	// timezone / computed_at.
	require.NoError(t, db.Exec(`
CREATE TABLE retention_cohorts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  created_at datetime,
  updated_at datetime,
  deleted_at datetime,
  game_id text,
  env text,
  server_id text,
  cohort text,
  users integer,
  retention json,
  window_start datetime,
  window_end datetime
)`).Error)

	require.NoError(t, migrateRetentionCohortWindowStates(ctx, sqlDB))
	for _, col := range []string{"window_states", "timezone", "computed_at"} {
		assert.True(t, db.Migrator().HasColumn(&model.RetentionCohort{}, col), "column %s must exist after 0071", col)
	}

	// Idempotent: a second run must not error (HasColumn guard).
	require.NoError(t, migrateRetentionCohortWindowStates(ctx, sqlDB), "repeat run is idempotent")

	// A row written through the model after the migration round-trips the
	// new columns (the upsert path depends on them being real columns).
	row := model.RetentionCohort{
		GameID: "demo", Env: "prod", Cohort: "2026-12-01", Users: 5,
		Retention:    model.JSON(`[0.6]`),
		WindowStates: model.JSON(`[{"window":1,"state":"computed","users":5,"retained":3,"rate":0.6}]`),
		Timezone:     "UTC",
	}
	require.NoError(t, db.Create(&row).Error)
	var got model.RetentionCohort
	require.NoError(t, db.First(&got, row.ID).Error)
	assert.JSONEq(t, string(row.WindowStates), string(got.WindowStates))
	assert.Equal(t, "UTC", got.Timezone)
}

// The migration registry must contain 0071: a model change with a missing
// migration is the "all green locally, broken on deploy" family.
func TestRegisterSvcMigrations_ContainsRetentionCohortWindowStates(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(retentionCohortWindowStatesMigration())
	require.Error(t, err, "0071 must already be registered; duplicate registration must fail")
}

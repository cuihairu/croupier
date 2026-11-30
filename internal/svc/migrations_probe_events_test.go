package svc

// 0046: create the probe_events table (persistence for synthetics probe events). The regression test reproduces the
// production shape: a database past 0045 has no probe_events table (the model previously relied only on AutoMigrate,
// so dev/CI had the table and production postgres did not) -> the migration creates the table with the full column set; an existing table
// (old dev shape, payload once used the MySQL-specific `type:blob`) is left untouched, preserving
// existing rows and columns - no whole-model AutoMigrate. Dialect mapping of payload
// (pg bytea / mssql varbinary(max)) is covered by Migration Matrix integration tests;
// sqlite cannot detect dialect differences.

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
)

func TestProbeEventsTableMigration_CreatesMissingTable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m46.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.False(t, db.Migrator().HasTable(&model.ProbeEvent{}), "0046 之前的库无 probe_events")

	require.NoError(t, migrateProbeEventsTable(context.Background(), sqlDB))

	migrator := db.Migrator()
	require.True(t, migrator.HasTable(&model.ProbeEvent{}), "0046 必须建 probe_events")
	// The column set comes from model.ProbeEvent: diagnostic queries filter on kind/status/error_class,
	// payload is the only column carrying raw events; a missing column breaks both storage and the UI.
	for _, col := range []string{"ID", "CreatedAt", "AgentID", "GameID", "Env", "Kind", "Target", "Status", "LatencyMS", "ErrorClass", "TargetCategory", "Payload"} {
		require.True(t, migrator.HasColumn(&model.ProbeEvent{}, col), "缺列 %s", col)
	}

	// Verify write/read-back (Payload holds proto-serialized raw bytes; arbitrary bytes are used here to validate the mapping).
	event := model.ProbeEvent{
		AgentID: "synthetics-1", GameID: "demo", Env: "prod",
		Kind: "probe_result", Target: "https://example.com/health", Status: "up",
		Payload: []byte{0x0a, 0x02, 0x64, 0x65},
	}
	require.NoError(t, db.Create(&event).Error)
	require.NotZero(t, event.ID)
	var got model.ProbeEvent
	require.NoError(t, db.First(&got, event.ID).Error)
	require.Equal(t, event.Payload, got.Payload)
}

// Existing table is skipped: the old dev shape was created by AutoMigrate (payload was declared as blob),
// 0046 must not align it to the whole model - existing rows and extra columns must be preserved as-is.
func TestProbeEventsTableMigration_SkipsExistingTable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m46exist.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE probe_events (
		id integer primary key autoincrement,
		created_at datetime,
		agent_id text, game_id text, env text, kind text, target text,
		status text, latency_ms integer default 0, error_class text,
		payload blob,
		extra_legacy_column text)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO probe_events
		(agent_id, game_id, env, kind, status, error_class, payload, extra_legacy_column)
		VALUES ('synthetics-1', 'demo', 'prod', 'probe_result', 'down', 'conn_refused', x'0a026465', 'keep')`).Error)

	require.NoError(t, migrateProbeEventsTable(context.Background(), sqlDB))
	// An idempotent rerun changes nothing either.
	require.NoError(t, migrateProbeEventsTable(context.Background(), sqlDB))

	migrator := db.Migrator()
	require.True(t, migrator.HasColumn(&model.ProbeEvent{}, "Payload"))

	// The extra column is still present (the model has no such field, so assert the column name via pragma rather than HasColumn).
	var cols []string
	require.NoError(t, db.Raw("SELECT name FROM pragma_table_info('probe_events')").Scan(&cols).Error)
	require.Contains(t, cols, "payload")
	require.Contains(t, cols, "extra_legacy_column", "已有表不得被整模型对齐")

	var got model.ProbeEvent
	require.NoError(t, db.Where("agent_id = ?", "synthetics-1").First(&got).Error)
	require.Equal(t, []byte{0x0a, 0x02, 0x64, 0x65}, got.Payload)
	var extra []string
	require.NoError(t, db.Table("probe_events").Where("agent_id = ?", "synthetics-1").Pluck("extra_legacy_column", &extra).Error)
	require.Equal(t, []string{"keep"}, extra)
}

// 0047: add the category column to an existing table and preserve existing data; idempotently skip when a 0046-created table already has the column.
func TestProbeEventTargetCategoryMigration_AddsColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m47.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE probe_events (
		id integer primary key autoincrement,
		created_at datetime,
		agent_id text, game_id text, env text, kind text, target text,
		status text, latency_ms integer default 0, error_class text,
		payload blob)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO probe_events
		(agent_id, game_id, env, kind, status, error_class, payload)
		VALUES ('synthetics-1', 'demo', 'prod', 'probe_result', 'down', 'conn_refused', x'0a026465')`).Error)

	require.NoError(t, migrateProbeEventTargetCategory(context.Background(), sqlDB))
	require.NoError(t, migrateProbeEventTargetCategory(context.Background(), sqlDB))

	migrator := db.Migrator()
	require.True(t, migrator.HasColumn(&model.ProbeEvent{}, "TargetCategory"))

	var got model.ProbeEvent
	require.NoError(t, db.Where("agent_id = ?", "synthetics-1").First(&got).Error)
	require.Empty(t, got.TargetCategory, "historical rows must remain unclassified")

	upsert := model.ProbeEvent{AgentID: "synthetics-1", GameID: "demo", Env: "prod",
		Kind: "probe_result", Target: "payment", Status: "up", TargetCategory: "third_party"}
	require.NoError(t, db.Create(&upsert).Error)
}

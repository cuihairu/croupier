package svc

// 0044: agent_metrics_history.probe_json column (probe stats persistence,
// agent-health-recovery-review.md §13.1). The regression reproduces the legacy shape:
// a manual CREATE TABLE with only old columns (no probe_json) -> AddColumn fills it in; idempotent; missing table skips.

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

func TestAgentMetricsProbeJSONMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m44.db"), &gorm.Config{})
	require.NoError(t, err)
	// Legacy DB shape (table past the 0001 baseline): only the cpu/memory/disks columns.
	require.NoError(t, db.Exec(`CREATE TABLE agent_metrics_history (
		id integer primary key autoincrement,
		created_at datetime,
		agent_id text NOT NULL,
		timestamp datetime NOT NULL,
		cpu_json json, memory_json json, disks_json json)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO agent_metrics_history
		(created_at, agent_id, timestamp, cpu_json)
		VALUES (datetime(), 'legacy-agent', datetime(), '{"usagePercent":1.5}')`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsProbeJSON(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasColumn(&reg.AgentMetricsHistory{}, "ProbeJSON"))

	// Legacy rows kept as-is (probe_json left empty -- historical windows have no probe stats snapshot, no backfill).
	var rows int64
	require.NoError(t, db.Raw(
		`SELECT count(*) FROM agent_metrics_history WHERE probe_json IS NULL`).Scan(&rows).Error)
	require.EqualValues(t, 1, rows, "legacy row keeps NULL probe_json")

	// Idempotent.
	require.NoError(t, migrateAgentMetricsProbeJSON(context.Background(), sqlDB))
}

func TestAgentMetricsProbeJSONMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m44skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsProbeJSON(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable(&reg.AgentMetricsHistory{}))
}

// Model-side companion (registry): persistence and DB read-back rebuild are covered by the registry package's own tests
// (metrics_probe_test.go); this test only guards against column-set drift between migration and model.
func TestAgentMetricsProbeJSONMigration_RoundTripsThroughModelColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m44round.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// Legacy DB through the migration -> the column set produced by AutoMigrate from the model (including ProbeJSON) is directly readable and writable.
	require.NoError(t, migrateAgentMetricsProbeJSON(context.Background(), sqlDB))
	// dev/CI shape: migration adds the column + AutoMigrate on a fresh DB -> consistent column set (ProbeJSON model field).
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHistory{}))
	entry := reg.AgentMetricsHistory{
		AgentID:   "agent-round",
		Timestamp: time.Now(),
		ProbeJSON: []byte(`[{"target":"t1","checked":2,"failed":1}]`),
	}
	require.NoError(t, db.Create(&entry).Error)
	var back reg.AgentMetricsHistory
	require.NoError(t, db.First(&back, entry.ID).Error)
	require.Contains(t, string(back.ProbeJSON), `"target":"t1"`)
}

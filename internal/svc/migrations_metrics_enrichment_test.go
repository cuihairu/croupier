package svc

// 0051: agent_metrics_history.networks/processes/ports columns + agent_metrics_hourly
// table creation (OPS-010 node resource metrics persistence). The regression reproduces the legacy shape: a manual CREATE
// TABLE with only old columns (no three JSON faces) -> AddColumn fills them in + the aggregate table is created; idempotent; missing table skips
// (fanout replay against a DB without metrics tables neither errors nor creates empty shells).

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

func TestAgentMetricsEnrichmentMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m51.db"), &gorm.Config{})
	require.NoError(t, err)
	// Legacy DB shape (table before 0044): cpu/memory/disks/probe_json columns,
	// with no networks/processes/ports three faces.
	require.NoError(t, db.Exec(`CREATE TABLE agent_metrics_history (
		id integer primary key autoincrement,
		created_at datetime,
		agent_id text NOT NULL,
		timestamp datetime NOT NULL,
		cpu_json json, memory_json json, disks_json json, probe_json json)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO agent_metrics_history
		(created_at, agent_id, timestamp, cpu_json)
		VALUES (datetime(), 'legacy-agent', datetime(), '{"usagePercent":1.5}')`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsHistoryEnrichment(context.Background(), sqlDB))

	require.True(t, db.Migrator().HasColumn(&reg.AgentMetricsHistory{}, "NetworksJSON"))
	require.True(t, db.Migrator().HasColumn(&reg.AgentMetricsHistory{}, "ProcessesJSON"))
	require.True(t, db.Migrator().HasColumn(&reg.AgentMetricsHistory{}, "PortsJSON"))
	require.True(t, db.Migrator().HasTable(&reg.AgentMetricsHourly{}))

	// Legacy rows kept as-is (all three faces left empty -- historical windows have no such data, no backfill).
	var rows int64
	require.NoError(t, db.Raw(
		`SELECT count(*) FROM agent_metrics_history WHERE networks_json IS NULL
		 AND processes_json IS NULL AND ports_json IS NULL`).Scan(&rows).Error)
	require.EqualValues(t, 1, rows, "legacy row keeps NULL on all three faces")

	// Idempotent.
	require.NoError(t, migrateAgentMetricsHistoryEnrichment(context.Background(), sqlDB))
}

func TestAgentMetricsEnrichmentMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m51skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsHistoryEnrichment(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable(&reg.AgentMetricsHistory{}))
	require.False(t, db.Migrator().HasTable(&reg.AgentMetricsHourly{}), "no empty shell table")
}

// Model-side companion (registry): persistence and DB read-back rebuild are covered by the registry package's own tests
// (metrics_hourly_test.go + getFromDB rebuild); this test only guards against column-set drift between migration and model.
func TestAgentMetricsEnrichmentMigration_RoundTripsThroughModelColumns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m51round.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// Legacy DB through the migration -> the column set produced by AutoMigrate from the model (including all three faces) is directly readable and writable.
	require.NoError(t, migrateAgentMetricsHistoryEnrichment(context.Background(), sqlDB))
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHistory{}, &reg.AgentMetricsHourly{}))
	entry := reg.AgentMetricsHistory{
		AgentID:       "agent-round",
		NetworksJSON:  []byte(`[{"interface":"eth0","bytesSentRate":12.5}]`),
		ProcessesJSON: []byte(`[{"pid":1,"name":"init"}]`),
		PortsJSON:     []byte(`[{"port":8080,"protocol":"tcp","pid":1}]`),
	}
	require.NoError(t, db.Create(&entry).Error)
	var back reg.AgentMetricsHistory
	require.NoError(t, db.First(&back, entry.ID).Error)
	require.Contains(t, string(back.NetworksJSON), `"bytesSentRate":12.5`)
	require.Contains(t, string(back.ProcessesJSON), `"name":"init"`)
	require.Contains(t, string(back.PortsJSON), `"port":8080`)
}

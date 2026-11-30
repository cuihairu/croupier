package svc

// 0061: the (agent_id, hour_start) index on agent_metrics_hourly changes from non-unique to unique.
// The regression reproduces the legacy shape: the table exists with a non-unique idx_agent_hour + duplicate rows -> dedupe +
// swap in the unique index; idempotent; missing table skips (fanout replay against a DB without metrics tables neither errors nor creates empty shells).

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

func TestAgentMetricsHourlyUniqueIndexMigration_ExistingNonUniqueIndex(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m61.db"), &gorm.Config{})
	require.NoError(t, err)
	// Legacy shape: table created by migration 0051 (non-unique idx_agent_hour index + duplicate rows).
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))
	// AutoMigrate creates the model's current (unique) index; to reproduce the legacy shape we must first drop the unique
	// index, revert to non-unique, and then insert duplicate rows.
	if db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour") {
		require.NoError(t, db.Migrator().DropIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	}
	if db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour") {
		require.NoError(t, db.Migrator().DropIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"))
	}
	require.NoError(t, db.Exec(`CREATE INDEX idx_agent_hour ON agent_metrics_hourly (agent_id, hour_start)`).Error)

	hour := time.Now().UTC().Truncate(time.Hour)
	require.NoError(t, db.Create(&reg.AgentMetricsHourly{AgentID: "a1", HourStart: hour, SampleCount: 1}).Error)
	require.NoError(t, db.Create(&reg.AgentMetricsHourly{AgentID: "a1", HourStart: hour, SampleCount: 2}).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsHourlyUniqueIndex(context.Background(), sqlDB))

	// Duplicate rows deduplicated and the unique index created.
	var rows []reg.AgentMetricsHourly
	require.NoError(t, db.Where("agent_id = ? AND hour_start = ?", "a1", hour).Find(&rows).Error)
	require.Len(t, rows, 1, "重复 (agent, hour) 行必须去重为 1 条")
	require.True(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	require.False(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"), "旧非唯一索引必须删除")

	// Idempotent: rerunning neither errors nor drops the table.
	require.NoError(t, migrateAgentMetricsHourlyUniqueIndex(context.Background(), sqlDB))
}

func TestAgentMetricsHourlyUniqueIndexMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m61skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsHourlyUniqueIndex(context.Background(), sqlDB))
}

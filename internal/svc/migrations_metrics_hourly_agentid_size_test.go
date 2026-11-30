package svc

// 0063: on existing databases that already ran 0061, agent_metrics_hourly is converged again —
// backfill agent_id as VARCHAR(64) + deduplicate + add a unique index. Editing 0061 in place will not rerun on already-upgraded
// instances, so a new numbered migration is required (idempotent; skips missing tables; safe on fanout replay).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

func TestAgentMetricsHourlyAgentIDSizeMigration_AlreadyConvergedIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m63.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))
	// Replicate the existing shape that already ran 0061: table present with the unique index in place.
	require.True(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))

	hour := time.Now().UTC().Truncate(time.Hour)
	require.NoError(t, db.Create(&reg.AgentMetricsHourly{AgentID: "a1", HourStart: hour, SampleCount: 1}).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	// First run of 0063: no error, the unique index is kept, and no rows are lost.
	require.NoError(t, migrateAgentMetricsHourlyAgentIDSize(context.Background(), sqlDB))
	var rows []reg.AgentMetricsHourly
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.True(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	require.False(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"))

	// Idempotency: a second run is still error-free.
	require.NoError(t, migrateAgentMetricsHourlyAgentIDSize(context.Background(), sqlDB))
}

func TestAgentMetricsHourlyAgentIDSizeMigration_CollapsesDuplicates(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m63dup.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))
	// Drop the unique index to replicate the legacy shape (created by 0051 + pre-0061 form) so duplicates can be inserted.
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
	require.NoError(t, migrateAgentMetricsHourlyAgentIDSize(context.Background(), sqlDB))

	var rows []reg.AgentMetricsHourly
	require.NoError(t, db.Where("agent_id = ? AND hour_start = ?", "a1", hour).Find(&rows).Error)
	require.Len(t, rows, 1, "重复 (agent, hour) 行必须去重为 1 条")
	require.True(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	require.False(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"))
}

func TestAgentMetricsHourlyAgentIDSizeMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m63skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsHourlyAgentIDSize(context.Background(), sqlDB))
}

// 0063 review finding: when the registration entry point does not limit agent_id length, on strict databases (PostgreSQL)
// existing agent_id values over 64 bytes make the narrowing ALTER fail and block startup. The migration must not
// fail because of legacy overlong rows, and those rows must be preserved (no new ones are added once the registration entry point enforces the limit).
func TestAgentMetricsHourlyAgentIDSizeMigration_OverlongExistingRowsSurvive(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m63long.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))

	hour := time.Now().UTC().Truncate(time.Hour)
	longID := strings.Repeat("x", 100)
	require.NoError(t, db.Create(&reg.AgentMetricsHourly{AgentID: longID, HourStart: hour, SampleCount: 1}).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	// The migration must not error because of a legacy overlong agent_id.
	require.NoError(t, migrateAgentMetricsHourlyAgentIDSize(context.Background(), sqlDB))

	var rows []reg.AgentMetricsHourly
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, longID, rows[0].AgentID, "超长 agent_id 行必须保留")
}

// 0063 review finding (SQLite): AlterColumn rebuilds the table and drops the existing unique index, while deduplication and index rebuild
// run in separate transactions — a crash or index-creation failure in between leaves existing instances' hourly aggregates without a unique
// constraint, and concurrent writes can produce duplicates. The fix puts the whole convergence in one transaction: any step failing rolls everything back,
// leaving the original index and data unchanged.
func TestAgentMetricsHourlyAgentIDSizeMigration_CrashAfterDedupeRollsBack(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m63crash.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))
	// Replicate the legacy shape: drop the unique index, install the old non-unique index, and insert duplicate rows.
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

	// Inject the "table rebuilt, unique index dropped, crash before index creation" window.
	agentMetricsHourlyConvergeAfterDedupe = func() error { return errors.New("simulated crash after dedupe") }
	t.Cleanup(func() { agentMetricsHourlyConvergeAfterDedupe = nil })

	sqlDB, err := db.DB()
	require.NoError(t, err)
	err = ensureAgentMetricsHourlyConverged(context.Background(), db)
	require.Error(t, err)
	_ = sqlDB

	// Full rollback: the original non-unique index remains, no unique index was created, and duplicate rows are intact.
	require.True(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"), "崩溃后必须回滚，保留原 idx_agent_hour")
	require.False(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"), "崩溃后不得留下半成品 uidx_agent_hour")
	var rows []reg.AgentMetricsHourly
	require.NoError(t, db.Where("agent_id = ? AND hour_start = ?", "a1", hour).Find(&rows).Error)
	require.Len(t, rows, 2, "崩溃后重复行必须保留（去重未提交）")
}

// Additional 0063 review finding (implicit DDL commits on MySQL/PostgreSQL): the "full rollback" claim of a single transaction
// only holds on SQLite; ALTER/CREATE/DROP INDEX implicitly commit on MySQL/PostgreSQL.
// The fix executes in the order "create uidx_agent_hour first, then drop idx_agent_hour": at every moment
// (agent_id, hour_start) is covered by an index; if unique-index creation fails, the old index remains.
// This test uses SQLite to verify the final converged shape: idx_agent_hour dropped, uidx_agent_hour present.
func TestAgentMetricsHourlyAgentIDSizeMigration_IndexOrderRemovesLegacyOnlyAfterUniqueExists(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m63order.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))

	// Replicate the legacy shape: drop the unique index and install the old non-unique index.
	if db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour") {
		require.NoError(t, db.Migrator().DropIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	}
	if db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour") {
		require.NoError(t, db.Migrator().DropIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"))
	}
	require.NoError(t, db.Exec(`CREATE INDEX idx_agent_hour ON agent_metrics_hourly (agent_id, hour_start)`).Error)

	hour := time.Now().UTC().Truncate(time.Hour)
	require.NoError(t, db.Create(&reg.AgentMetricsHourly{AgentID: "a1", HourStart: hour, SampleCount: 1}).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAgentMetricsHourlyAgentIDSize(context.Background(), sqlDB))

	// After convergence only the unique index may remain; the old non-unique index must be deleted.
	require.True(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"),
		"收敛后唯一索引必须存在")
	require.False(t, db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"),
		"唯一索引就绪后旧非唯一索引必须删除")
}

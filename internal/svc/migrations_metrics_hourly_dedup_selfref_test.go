package svc

// MySQL/MSSQL do not allow a DELETE/UPDATE subquery to reference the target table directly
// (MySQL Error 1093). Regression: the 0061 dedup must go through a derived table to bypass this
// limit and still complete the dedup under dialect-specific semantics.

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

func TestAgentMetricsHourlyDedupSelfReferenceSafe(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m61self.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&reg.AgentMetricsHourly{}))
	// Replicates the existing shape (0051 created the table without the unique index): dropping the
	// unique index is required to insert duplicate rows.
	if db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour") {
		require.NoError(t, db.Migrator().DropIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	}
	if db.Migrator().HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour") {
		require.NoError(t, db.Migrator().DropIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"))
	}

	hour := time.Now().UTC().Truncate(time.Hour)
	for i := 0; i < 3; i++ {
		require.NoError(t, db.Create(&reg.AgentMetricsHourly{AgentID: "a1", HourStart: hour, SampleCount: i}).Error)
	}

	require.NoError(t, db.Exec(`
DELETE FROM agent_metrics_hourly
WHERE id NOT IN (
  SELECT keep_id FROM (
    SELECT MIN(id) AS keep_id FROM agent_metrics_hourly GROUP BY agent_id, hour_start
  ) AS keep_rows
)`).Error)

	var rows []reg.AgentMetricsHourly
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
}

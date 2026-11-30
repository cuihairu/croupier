package executionlog

// Coverage sweep round 16 (wt-api): closing the last 2 remaining blocks in
// retention.go PurgeBefore — the execution-phase storage-error passthrough
// wing (execution_logs table missing) and the task-phase error wing
// (task_events table missing: runs deleted, events error → partial summary
// propagated along with the error).

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

func TestRetentionPurgeBefore_ErrorWings(t *testing.T) {
	cutoff := time.Now().UTC().Add(-24 * time.Hour)

	// execution phase failure: missing table, error passed through
	db := newTestDB(t)
	seedRetentionFixtures(t, db)
	require.NoError(t, db.Migrator().DropTable(&model.ExecutionLog{}))
	_, err := NewRetention(db, RetentionConfig{}).PurgeBefore(context.Background(), cutoff, "execution")
	require.Error(t, err, "execution_logs 缺表应报错")

	// task phase failure: task_events table missing (task_runs deleted first)
	// → error still propagated
	db2 := newTestDB(t)
	seedRetentionFixtures(t, db2)
	require.NoError(t, db2.Migrator().DropTable(&model.TaskEvent{}))
	_, err = NewRetention(db2, RetentionConfig{}).PurgeBefore(context.Background(), cutoff, "all")
	require.Error(t, err, "task_events 缺表应报错")
}

package model

// AUD-058: task retention uses terminal state as the cleanup boundary —
// running, queued, and cancel-requested (finished_at IS NULL) tasks and events
// remain queryable past the created-at threshold; finished tasks judge
// retention by the settled terminal time (finished_at, stamped by every
// terminal write path); related events share their task's lifecycle.

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newTaskRetentionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&TaskRun{}, &TaskEvent{}))
	return db
}

// TestTaskRunDeleteBefore_TerminalBoundary terminal boundary: only delete rows
// whose terminal time is aged out; aged running/queued/cancel-requested tasks
// are kept; tasks whose terminal state has not aged out are kept.
func TestTaskRunDeleteBefore_TerminalBoundary(t *testing.T) {
	db := newTaskRetentionDB(t)
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -30)
	recent := now.Add(-time.Hour)
	rows := []TaskRun{
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-finished-old", Status: "succeeded", FinishedAt: &old},
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-running-old", Status: "running"},
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-queued-old", Status: "queued"},
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-cancelreq-old", Status: "cancel_requested"},
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: recent}, TaskID: "t-finished-recent", Status: "succeeded", FinishedAt: &recent},
	}
	require.NoError(t, db.Create(&rows).Error)

	deleted, err := NewTaskRunModel(db).DeleteBefore(context.Background(), now.AddDate(0, 0, -7), 1000)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)

	var ids []string
	require.NoError(t, db.Model(&TaskRun{}).Order("task_id").Pluck("task_id", &ids).Error)
	assert.Equal(t, []string{"t-cancelreq-old", "t-finished-recent", "t-queued-old", "t-running-old"}, ids)
}

// TestTaskRunDeleteBefore_ConcurrentFinishMidRetention concurrent state
// change: an aged running task reaches terminal state during the scan
// (finished_at=now), and the next cleanup judges by terminal time — the
// non-aged terminal state is not deleted by mistake.
func TestTaskRunDeleteBefore_ConcurrentFinishMidRetention(t *testing.T) {
	db := newTaskRetentionDB(t)
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -30)
	run := TaskRun{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-late-finish", Status: "running"}
	require.NoError(t, db.Create(&run).Error)
	cutoff := now.AddDate(0, 0, -7)

	// First round: still running (finished_at NULL) -> keep
	deleted, err := NewTaskRunModel(db).DeleteBefore(context.Background(), cutoff, 1000)
	require.NoError(t, err)
	assert.Equal(t, int64(0), deleted)

	// Concurrently reaches terminal: finished_at=now
	require.NoError(t, db.Model(&TaskRun{}).Where("task_id = ?", "t-late-finish").
		Update("finished_at", now).Error)

	// Second round: terminal time now is not aged out -> still kept
	deleted, err = NewTaskRunModel(db).DeleteBefore(context.Background(), cutoff, 1000)
	require.NoError(t, err)
	assert.Equal(t, int64(0), deleted)
}

// TestTaskEventDeleteBefore_FollowsTaskLifecycle related-event cleanup:
// events share their task's lifecycle — events of unfinished tasks are kept;
// events of finished tasks with aged-out terminal state are cleaned (including
// orphan events whose task row is gone); events of finished tasks whose
// terminal state has not aged out are kept.
func TestTaskEventDeleteBefore_FollowsTaskLifecycle(t *testing.T) {
	db := newTaskRetentionDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -30)
	recent := now.Add(-time.Hour)
	cutoff := now.AddDate(0, 0, -7)

	runs := []TaskRun{
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-done-expired", Status: "succeeded", FinishedAt: &old},
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-still-running", Status: "running"},
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: recent}, TaskID: "t-done-recent", Status: "succeeded", FinishedAt: &recent},
	}
	require.NoError(t, db.Create(&runs).Error)
	events := []TaskEvent{
		{TaskID: "t-done-expired", Seq: 1, Type: "progress", CreatedAt: old},
		{TaskID: "t-still-running", Seq: 1, Type: "progress", CreatedAt: old},
		{TaskID: "t-done-recent", Seq: 1, Type: "progress", CreatedAt: old},
		{TaskID: "t-orphan", Seq: 1, Type: "progress", CreatedAt: old}, // task row deleted
	}
	require.NoError(t, db.Create(&events).Error)

	// Same order as retention: clean runs first, then events (events of runs
	// deleted this round are cleaned as orphans)
	runDeleted, err := NewTaskRunModel(db).DeleteBefore(ctx, cutoff, 1000)
	require.NoError(t, err)
	assert.Equal(t, int64(1), runDeleted) // t-done-expired
	eventDeleted, err := NewTaskEventModel(db).DeleteBefore(ctx, cutoff, 1000)
	require.NoError(t, err)
	assert.Equal(t, int64(2), eventDeleted) // t-done-expired's event + t-orphan orphan

	var ids []string
	require.NoError(t, db.Model(&TaskEvent{}).Order("task_id").Pluck("task_id", &ids).Error)
	// Events of running tasks and of tasks with non-aged terminal state are
	// kept (aged ones are kept too, so they remain queryable)
	assert.Equal(t, []string{"t-done-recent", "t-still-running"}, ids)
}

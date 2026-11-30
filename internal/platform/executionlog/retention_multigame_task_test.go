package executionlog

// AUD-057: task_runs/task_events are game-scoped models; under multiGame mode
// task log records land in each game's physical database. The background Sweep
// and manual PurgeBefore must clean every scope's actual data-holding database
// and report failed scopes into RetentionSummary.FailedScopes.
// Pre-fix baseline: taskLogTablesPresent()/sweepTaskLogs only looked at the
// meta database, so historical task logs in game databases were never cleaned
// (periodic sweeps also short-circuited entirely when meta lacked the tables).

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/model"
)

// mapRouter is a multi-database router stand-in: it returns the database for
// "gameID/env"; badGame fails to resolve.
type mapRouter struct {
	badGame string
	dbs     map[string]*gorm.DB
}

func (m *mapRouter) Resolve(ctx context.Context, gameID, env string) (context.Context, *gorm.DB, error) {
	if gameID == m.badGame {
		return ctx, nil, context.DeadlineExceeded
	}
	db := m.dbs[gameID+"/"+env]
	if db == nil {
		return ctx, nil, gorm.ErrInvalidDB
	}
	// the production router.Router injects the per-game DB via ctx (callers only consume ctx)
	return dbctx.WithDB(ctx, db), db, nil
}

func seedTaskLogFixture(t *testing.T, db *gorm.DB, taskID string, ageDays int) {
	t.Helper()
	at := time.Now().UTC().AddDate(0, 0, -ageDays)
	require.NoError(t, db.Create(&model.TaskRun{
		Model:  gorm.Model{CreatedAt: at, UpdatedAt: at},
		TaskID: taskID, FunctionID: "job." + taskID, GameID: "g1", Env: "prod", Status: "success", FinishedAt: &at,
	}).Error)
	require.NoError(t, db.Create(&model.TaskEvent{
		TaskID: taskID, Seq: 1, Type: "progress", CreatedAt: at,
	}).Error)
}

func countTaskLogs(t *testing.T, db *gorm.DB) (runs, events int64) {
	t.Helper()
	require.NoError(t, db.Model(&model.TaskRun{}).Count(&runs).Error)
	require.NoError(t, db.Model(&model.TaskEvent{}).Count(&events).Error)
	return runs, events
}

// Background Sweep: meta (fallback for legacy leftovers) plus two game physical
// databases — historical tasks and events are removed, new records kept, and
// the failed scope is reported.
func TestRetentionSweepTaskLogsMultiGamePhysicalDBs(t *testing.T) {
	meta := newTestDB(t)
	seedTaskLogFixture(t, meta, "t-meta-old", 30)

	g1 := newTestDB(t)
	seedTaskLogFixture(t, g1, "t-g1-old", 30)
	seedTaskLogFixture(t, g1, "t-g1-new", 0) // new record is kept

	g2 := newTestDB(t)
	seedTaskLogFixture(t, g2, "t-g2-old", 30)

	r := NewRetention(meta, RetentionConfig{
		ExecutionLogDays: 0,
		TaskLogDays:      7,
		Router: &mapRouter{
			badGame: "gbad",
			dbs:     map[string]*gorm.DB{"g1/prod": g1, "g2/prod": g2},
		},
		GameScopes: func(ctx context.Context) ([]GameScopeRef, error) {
			return []GameScopeRef{
				{GameID: "g1", Env: "prod"},
				{GameID: "g2", Env: "prod"},
				{GameID: "gbad", Env: "prod"}, // resolve failure → failed scope
			}, nil
		},
	})
	summary := r.Sweep(context.Background())

	// meta 1 + g1 1 + g2 1 (gbad skipped on resolve failure, reported)
	assert.Equal(t, int64(3), summary.TaskRunsDeleted)
	assert.Equal(t, int64(3), summary.TaskEventsDeleted)
	assert.Equal(t, []string{"gbad/prod"}, summary.FailedScopes)

	// g1 keeps only the new record; g2 and meta are cleared
	runs, events := countTaskLogs(t, g1)
	assert.Equal(t, int64(1), runs)
	assert.Equal(t, int64(1), events)
	runs, events = countTaskLogs(t, g2)
	assert.Equal(t, int64(0), runs)
	assert.Equal(t, int64(0), events)
	runs, events = countTaskLogs(t, meta)
	assert.Equal(t, int64(0), runs)
	assert.Equal(t, int64(0), events)
}

// Manual PurgeBefore: multiGame meta (the croupier_meta shape) does not create
// the task tables — a missing table no longer short-circuits the whole cleanup;
// each game DB is cleaned. In a half-migrated DB (task_runs only), the event
// cleanup failure is recorded as a failed scope while runs are still removed.
func TestRetentionPurgeBeforeTaskScopesMultiGameMetaWithoutTaskTables(t *testing.T) {
	bare, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, bare.AutoMigrate(&model.ExecutionLog{})) // meta has no task tables

	g1 := newTestDB(t)
	seedTaskLogFixture(t, g1, "t-g1-old", 30)
	seedTaskLogFixture(t, g1, "t-g1-new", 0)

	g2 := newTestDB(t)
	seedTaskLogFixture(t, g2, "t-g2-old", 30)

	// g3 is a half-migrated DB: task_runs only — runs deletable, event errors → failed scope
	g3, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, g3.AutoMigrate(&model.TaskRun{}))
	at := time.Now().UTC().AddDate(0, 0, -30)
	require.NoError(t, g3.Create(&model.TaskRun{
		Model:  gorm.Model{CreatedAt: at, UpdatedAt: at},
		TaskID: "t-g3-old", FunctionID: "job.g3", GameID: "g3", Env: "prod", Status: "success", FinishedAt: &at,
	}).Error)

	r := NewRetention(bare, RetentionConfig{
		Router: &mapRouter{
			dbs: map[string]*gorm.DB{"g1/prod": g1, "g2/prod": g2, "g3/prod": g3},
		},
		GameScopes: func(ctx context.Context) ([]GameScopeRef, error) {
			return []GameScopeRef{
				{GameID: "g1", Env: "prod"},
				{GameID: "g2", Env: "prod"},
				{GameID: "g3", Env: "prod"},
			}, nil
		},
	})
	summary, err := r.PurgeBefore(context.Background(), time.Now().UTC().Add(-24*time.Hour), "task")
	require.NoError(t, err)

	// runs: g1 1 + g2 1 + g3 1; events: g1 1 + g2 1 (g3 missing table → failed scope)
	assert.Equal(t, int64(3), summary.TaskRunsDeleted)
	assert.Equal(t, int64(2), summary.TaskEventsDeleted)
	assert.Equal(t, []string{"g3/prod"}, summary.FailedScopes)

	// g1 keeps only the new record; g2 cleared; g3 runs cleared
	runs, events := countTaskLogs(t, g1)
	assert.Equal(t, int64(1), runs)
	assert.Equal(t, int64(1), events)
	runs, events = countTaskLogs(t, g2)
	assert.Equal(t, int64(0), runs)
	assert.Equal(t, int64(0), events)
	// g3 half-migrated DB has task_runs only, so only runs are counted
	var g3Runs int64
	require.NoError(t, g3.Model(&model.TaskRun{}).Count(&g3Runs).Error)
	assert.Equal(t, int64(0), g3Runs)
}

// Periodic Sweep does not short-circuit when meta lacks the task tables (before
// the fix the gatekeeper only looked at meta, so historical task logs in game
// databases were never cleaned).
func TestRetentionSweepTaskLogsMetaWithoutTaskTablesStillFansOut(t *testing.T) {
	bare, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, bare.AutoMigrate(&model.ExecutionLog{})) // meta has no task tables

	g1 := newTestDB(t)
	seedTaskLogFixture(t, g1, "t-g1-old", 30)

	r := NewRetention(bare, RetentionConfig{
		ExecutionLogDays: 0,
		TaskLogDays:      7,
		Router:           &mapRouter{dbs: map[string]*gorm.DB{"g1/prod": g1}},
		GameScopes: func(ctx context.Context) ([]GameScopeRef, error) {
			return []GameScopeRef{{GameID: "g1", Env: "prod"}}, nil
		},
	})
	summary := r.Sweep(context.Background())

	assert.Equal(t, int64(1), summary.TaskRunsDeleted)
	assert.Equal(t, int64(1), summary.TaskEventsDeleted)
	assert.Empty(t, summary.FailedScopes)
	runs, events := countTaskLogs(t, g1)
	assert.Equal(t, int64(0), runs)
	assert.Equal(t, int64(0), events)
}

// AUD-058: the background Sweep keeps over-age unfinished tasks and their
// events (still queryable); even after a task reaches a terminal state
// (terminal time not over-age) it is still not cleaned.
func TestRetentionSweepKeepsUnfinishedTasksAndEvents(t *testing.T) {
	db := newTestDB(t)
	at := time.Now().UTC().AddDate(0, 0, -30)
	require.NoError(t, db.Create(&model.TaskRun{
		Model:  gorm.Model{CreatedAt: at, UpdatedAt: at},
		TaskID: "t-running-old", FunctionID: "job.long", GameID: "g1", Env: "prod", Status: "running",
	}).Error)
	require.NoError(t, db.Create(&model.TaskEvent{
		TaskID: "t-running-old", Seq: 1, Type: "progress", CreatedAt: at,
	}).Error)

	r := NewRetention(db, RetentionConfig{ExecutionLogDays: 0, TaskLogDays: 7})
	summary := r.Sweep(context.Background())
	assert.Equal(t, int64(0), summary.TaskRunsDeleted)
	assert.Equal(t, int64(0), summary.TaskEventsDeleted)

	// concurrent status change: task reaches terminal state (finished_at=now, not
	// over-age) → still kept in the next round
	require.NoError(t, db.Model(&model.TaskRun{}).Where("task_id = ?", "t-running-old").
		Update("finished_at", time.Now().UTC()).Error)
	summary = r.Sweep(context.Background())
	assert.Equal(t, int64(0), summary.TaskRunsDeleted)

	runs, events := countTaskLogs(t, db)
	assert.Equal(t, int64(1), runs)
	assert.Equal(t, int64(1), events)
}

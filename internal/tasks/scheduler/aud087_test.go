// AUD-087: lookups route by the schedule's (gameID, env); query errors are not swallowed.
//
// Bug shape: triggerSchedule's lookup had no scope and the model ran it on the
// meta connection (task_runs is a game model, absent in multiGame), so it always
// reported "not found": counts never advanced or reset, and lookup errors were
// dropped ("query failed" vs "no record" indistinguishable).
//
// Fixed shape: lookups carry (GameID, Env); errors log a warning and keep the
// count (no guessing), dispatch continues, and each scope's success/failure only
// affects its own schedule's counts.
package scheduler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/model"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Lookups must carry the due schedule's own (GameID, Env): two schedules in
// different scopes due in one tick each match their own scope (no mixing).
func TestManager_AUD087_LookupRoutesByScheduleScope(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	s1 := dueSchedule(1, "30 10 * * *", "run-1", 0, 5, Slot(now))
	s2 := dueSchedule(2, "30 10 * * *", "run-2", 0, 5, Slot(now))
	s1.GameID, s1.Env = "alpha", "prod"
	s2.GameID, s2.Env = "beta", "stage"
	store.schedules = []model.TaskSchedule{s1, s2}

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		dispatches++
		return &sdkv1.StartTaskResponse{TaskId: "run-new"}, nil
	})
	NewManager(store, d).tick(now)

	assert.Equal(t, int32(2), dispatches)
	store.mu.Lock()
	defer store.mu.Unlock()
	require.Len(t, store.runLookups, 2, "每条到期计划恰一次回查")
	assert.Equal(t, runLookup{gameID: "alpha", env: "prod", taskRunID: "run-1"}, store.runLookups[0])
	assert.Equal(t, runLookup{gameID: "beta", env: "stage", taskRunID: "run-2"}, store.runLookups[1])
}

// captureSlog swaps the default slog for a buffered handler during the test so the
// scheduler's error surfacing can be asserted; t.Cleanup restores the old logger.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// Lookup query failures differ from "not found" and "non-terminal" (both neutral):
// log a warning, keep the count, and continue dispatch without blocking the loop.
func TestManager_AUD087_LookupErrorSurfacedAndNeutral(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC)

	t.Run("query error logs warn, keeps count, still dispatches", func(t *testing.T) {
		logs := captureSlog(t)
		store := newFakeStore()
		store.failRunLookup = errors.New("no such table: task_runs")
		// Count 1, threshold 2: counting a query failure pushes it to 2 and affects
		// the next dead_letter; swallowing it logs nothing. Neither must happen.
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-x", 1, 2, Slot(now))}

		var dispatches int32
		d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
			dispatches++
			return &sdkv1.StartTaskResponse{TaskId: "run-new"}, nil
		})
		NewManager(store, d).tick(now)

		assert.Equal(t, int32(1), dispatches, "回查失败不得阻塞派发（调度循环不中断）")
		updates := store.updates[1]
		require.NotEmpty(t, updates)
		assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"],
			"查库失败计数保持原值（不猜：不计失败也不清零）")
		assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)
		assert.Contains(t, logs.String(), "last run status lookup failed",
			"查库失败必须上抛（warn），不得静默吞掉")
		assert.Contains(t, logs.String(), "run-x")
	})

	t.Run("record not found is neutral and silent", func(t *testing.T) {
		logs := captureSlog(t)
		store := newFakeStore()
		// run-unknown is not in fakeStore's known list -> ("", nil): record not found.
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-unknown", 1, 5, Slot(now))}

		var dispatches int32
		d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
			dispatches++
			return &sdkv1.StartTaskResponse{TaskId: "run-new"}, nil
		})
		NewManager(store, d).tick(now)

		assert.Equal(t, int32(1), dispatches)
		updates := store.updates[1]
		require.NotEmpty(t, updates)
		assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"],
			"记录不存在：计数保持原值")
		assert.NotContains(t, logs.String(), "last run status lookup failed",
			"记录不存在是正常形态，不得告警（与查库失败可区分）")
	})

	t.Run("non-terminal last run is neutral too", func(t *testing.T) {
		logs := captureSlog(t)
		store := newFakeStore()
		// run-pending -> ("", nil): non-terminal.
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-pending", 1, 5, Slot(now))}
		NewManager(store, &fakeDispatcher{}).tick(now)

		updates := store.updates[1]
		require.NotEmpty(t, updates)
		assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"],
			"未终态：计数保持原值")
		assert.NotContains(t, logs.String(), "last run status lookup failed")
	})
}

// aud087ScopeResolver maps (gameID, env) to its own game DB (same shape as
// Router.Resolve: override injected via dbctx.WithDB).
type aud087ScopeResolver struct {
	dbs map[string]*gorm.DB // key: gameID + "/" + env
}

func (r aud087ScopeResolver) ScopeContext(ctx context.Context, gameID, env string) (context.Context, error) {
	db, ok := r.dbs[gameID+"/"+env]
	if !ok {
		return nil, errors.New("no db for scope")
	}
	return dbctx.WithDB(ctx, db), nil
}

// multiGame end-to-end: a meta DB (schedule definitions, no task_runs table)
// plus two game DBs (task_runs). The same task_id has opposite terminal states
// in the two game DBs: each schedule reads its own scope's row (alpha's failed
// advances the count, beta's succeeded resets it). The bug (meta lookup) breaks both.
func TestManager_AUD087_MultiGameRealStoreScopesIsolated(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Minute)
	newDB := func(name string) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), name+".db")), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		return db
	}
	meta := newDB("aud087_sched_meta")
	require.NoError(t, meta.AutoMigrate(&model.TaskSchedule{}, &model.TaskScheduleRunLog{}))
	gameA := newDB("aud087_sched_game_a")
	gameB := newDB("aud087_sched_game_b")
	require.NoError(t, gameA.AutoMigrate(&model.TaskRun{}))
	require.NoError(t, gameB.AutoMigrate(&model.TaskRun{}))
	// multiGame shape guard: the meta DB has no task_runs table (buggy meta lookup errors).
	require.False(t, meta.Migrator().HasTable(&model.TaskRun{}))

	store := model.NewTaskScheduleModel(meta)
	store.SetScopeResolver(aud087ScopeResolver{dbs: map[string]*gorm.DB{
		"alpha/prod": gameA, "beta/prod": gameB,
	}})
	ctx := context.Background()

	seed := func(name, gameID string) *model.TaskSchedule {
		s, err := store.Create(ctx, model.CreateScheduleInput{
			Name: name, CronExpr: "* * * * *", GameID: gameID, Env: "prod",
			FunctionID: "fn-1", FirstNext: &now,
		})
		require.NoError(t, err)
		require.NoError(t, store.UpdateSchedule(ctx, s.ID, map[string]interface{}{
			"last_run_id":          "run-shared",
			"consecutive_failures": 1,
			"max_failed_runs":      3,
		}))
		return s
	}
	schedA := seed("alpha-schedule", "alpha")
	schedB := seed("beta-schedule", "beta")

	// Same task_id, opposite terminal states: scope isolation must read each row.
	require.NoError(t, gameA.Create(&model.TaskRun{TaskID: "run-shared", FunctionID: "fn-1", Status: "failed"}).Error)
	require.NoError(t, gameB.Create(&model.TaskRun{TaskID: "run-shared", FunctionID: "fn-1", Status: "succeeded"}).Error)

	var mu sync.Mutex
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		return &sdkv1.StartTaskResponse{TaskId: "run-new"}, nil
	})
	NewManager(store, d).tick(now.Add(time.Second))

	gotA, err := store.FindByID(ctx, schedA.ID)
	require.NoError(t, err)
	gotB, err := store.FindByID(ctx, schedB.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, gotA.ConsecutiveFailures,
		"alpha 调度读到本库 failed 终态：计数 1→2（缺陷形态恒停在 1）")
	assert.Equal(t, 0, gotB.ConsecutiveFailures,
		"beta 调度读到本库 succeeded 终态：计数清零（缺陷形态恒停在 1）")
	assert.Equal(t, model.ScheduleStatusActive, gotA.Status)
	assert.Equal(t, model.ScheduleStatusActive, gotB.Status)
}

// AUD-087: schedule terminal-state readback routes to the per-game DB by the schedule's (gameID, env).
//
// multiGame form: the meta DB only has schedule definitions (task_schedules/task_schedule_run_logs
// -- created manually in multiGame deployments, same wording as the planting comment in svc/scheduler.go), task_runs only in the
// game DB (model.GameModels). The defective form queried through the model's own (meta) connection -> meta has no
// task_runs table -> always judges "DB query failed/not found": the failure count never advances (dead_letter threshold
// broken), and success never clears it. After the fix three results are distinguishable: record-not-found and not-terminal both
// ("", nil) (neutral semantics), scope-resolution failure and DB errors return error.
package model

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// aud087Scopes is an in-memory ScheduleScopeResolver (same shape as
// routerTaskScopes in cmd/server): each scope maps to its own game DB, ScopeContext is injected via
// dbctx.WithDB override -- consistent with Router.Resolve. A non-empty failOn returns an error for that scope
// (simulating a missing game_envs binding / unavailable router).
type aud087Scopes struct {
	dbs    map[string]*gorm.DB // key: gameID + "/" + env
	failOn string
}

func (r *aud087Scopes) ScopeContext(ctx context.Context, gameID, env string) (context.Context, error) {
	if r.failOn == gameID+"/"+env {
		return nil, errors.New("scope down")
	}
	db, ok := r.dbs[gameID+"/"+env]
	if !ok {
		return nil, fmt.Errorf("no db for scope %s/%s", gameID, env)
	}
	return dbctx.WithDB(ctx, db), nil
}

// setupAud087MultiGame builds the three DBs of the multiGame form: meta has only the two schedule-definition tables
// (never task_runs -- asserting the dependency of the defective form), each game DB has only task_runs.
// File DBs (cross-handle visibility is not limited by the :memory: single-connection pool; precedent tasks/store_scopes_test).
func setupAud087MultiGame(t *testing.T) (*TaskScheduleModel, *gorm.DB, map[string]*gorm.DB) {
	t.Helper()
	newDB := func(name string) *gorm.DB {
		t.Helper()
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
	meta := newDB("aud087_meta")
	require.NoError(t, meta.AutoMigrate(&TaskSchedule{}, &TaskScheduleRunLog{}))
	gameA := newDB("aud087_game_a")
	gameB := newDB("aud087_game_b")
	require.NoError(t, gameA.AutoMigrate(&TaskRun{}))
	require.NoError(t, gameB.AutoMigrate(&TaskRun{}))

	dbs := map[string]*gorm.DB{"alpha/prod": gameA, "beta/prod": gameB}
	m := NewTaskScheduleModel(meta)
	m.SetScopeResolver(&aud087Scopes{dbs: dbs})
	return m, meta, dbs
}

func aud087Run(taskID, status string) *TaskRun {
	return &TaskRun{TaskID: taskID, FunctionID: "fn-1", Status: status}
}

// The same task_id has one row in each of the two game DBs with opposite terminal states -- readback answers must each follow
// the schedule's scope (direct evidence of scope isolation), and the meta DB has no task_runs table throughout.
func TestTaskScheduleModel_AUD087_LastRunStatusRoutesByScope(t *testing.T) {
	m, meta, dbs := setupAud087MultiGame(t)
	gameA, gameB := dbs["alpha/prod"], dbs["beta/prod"]
	ctx := context.Background()

	require.NoError(t, gameA.Create(aud087Run("run-shared", "failed")).Error)
	require.NoError(t, gameB.Create(aud087Run("run-shared", "succeeded")).Error)
	require.NoError(t, gameB.Create(aud087Run("run-live", "running")).Error)

	// meta DB stays in multiGame form: no task_runs table (readback must leave meta).
	assert.False(t, meta.Migrator().HasTable(&TaskRun{}), "meta 库不应有 task_runs 表")

	// alpha schedule reads failed from the alpha DB (not beta's succeeded, and not meta).
	st, err := m.LastRunStatus(ctx, "alpha", "prod", "run-shared")
	require.NoError(t, err)
	assert.Equal(t, "failed", st, "必须读到 schedule 所属 game 库的终态")

	// beta schedule reads the same task_id and gets the opposite answer: scopes are isolated.
	st, err = m.LastRunStatus(ctx, "beta", "prod", "run-shared")
	require.NoError(t, err)
	assert.Equal(t, "succeeded", st, "同 task_id 在另一作用域必须读到自己的行")

	// not terminal -> ("", nil) (neutral, distinguishable from failure/success).
	st, err = m.LastRunStatus(ctx, "beta", "prod", "run-live")
	require.NoError(t, err)
	assert.Equal(t, "", st)

	// record not found -> ("", nil).
	st, err = m.LastRunStatus(ctx, "beta", "prod", "run-absent")
	require.NoError(t, err)
	assert.Equal(t, "", st)

	// scope resolution failure -> error (distinguishable from not-found/not-terminal), and does not affect subsequent
	// readback in other scopes (failure only affects this schedule).
	_, err = m.LastRunStatus(ctx, "gamma", "prod", "run-shared")
	require.Error(t, err, "解析不到绑定必须报错，不得静默回退 meta 恒判不存在")
	assert.Contains(t, err.Error(), "gamma")
	st, err = m.LastRunStatus(ctx, "alpha", "prod", "run-shared")
	require.NoError(t, err)
	assert.Equal(t, "failed", st, "他作用域解析失败后本作用域回查不受影响")

	// real DB query failure -> error (not ("", nil)): after closing the gameB connection pool, readback errors,
	// distinguishable from "record not found".
	sqlB, err := gameB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlB.Close())
	_, err = m.LastRunStatus(ctx, "beta", "prod", "run-live")
	require.Error(t, err, "game 库连接已关：查库失败必须以 error 返回")
}

// Single-DB mode (default dev/CI, multiple tables in one DB) behavior unchanged: without a resolver, query via the model's own connection,
// branches as before; a resolver is injected but the scope is empty (legacy rows), also falls back to its own connection.
func TestTaskScheduleModel_AUD087_SingleDBUnchanged(t *testing.T) {
	db := setupTaskSchedDB(t) // TaskSchedule + TaskScheduleRunLog + TaskRun in the same DB
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	require.NoError(t, db.Create(aud087Run("run-ok", "succeeded")).Error)
	require.NoError(t, db.Create(aud087Run("run-bad", "failed")).Error)
	require.NoError(t, db.Create(aud087Run("run-mid", "running")).Error)

	st, err := m.LastRunStatus(ctx, "demo", "prod", "run-ok")
	require.NoError(t, err)
	assert.Equal(t, "succeeded", st)
	st, err = m.LastRunStatus(ctx, "demo", "prod", "run-bad")
	require.NoError(t, err)
	assert.Equal(t, "failed", st)
	st, err = m.LastRunStatus(ctx, "demo", "prod", "run-mid")
	require.NoError(t, err)
	assert.Equal(t, "", st, "未终态 → 空")
	st, err = m.LastRunStatus(ctx, "demo", "prod", "run-absent")
	require.NoError(t, err)
	assert.Equal(t, "", st, "不存在 → 空")
	st, err = m.LastRunStatus(ctx, "demo", "prod", "")
	require.NoError(t, err)
	assert.Equal(t, "", st, "空 taskRunID 直接空，不触库")

	// resolver injected + empty gameID (legacy rows): fall back to the model's own connection, same DB reads as usual.
	m2 := NewTaskScheduleModel(db)
	m2.SetScopeResolver(&aud087Scopes{}) // empty map: any non-empty scope errors
	st, err = m2.LastRunStatus(ctx, "", "", "run-ok")
	require.NoError(t, err)
	assert.Equal(t, "succeeded", st, "空作用域回退自身连接（单库形态）")
}

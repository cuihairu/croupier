package ops

// Additional coverage for runbooks.go: the runbookStore.Delete and ListRunning
// adapter layer, early returns from seven Service orchestrators when not wired
// ("runbook store unavailable"), runbookBatchRunner create-error propagation,
// runbookDeployRunner.RollbackDeployment error propagation, and startup recovery
// via RecoverStaleRunbookRuns — nil guards and real convergence (stale running → failed).

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/batchop"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func runbookDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/rb.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.Runbook{}, &model.RunbookRun{}))
	return db
}

func TestRunbookStoreDeleteAndListRunning(t *testing.T) {
	ctx := context.Background()
	db := runbookDB(t)
	store := &runbookStore{
		runbooks: model.NewRunbookModel(db),
		runs:     model.NewRunbookRunModel(db),
	}

	require.NoError(t, store.Create(ctx, &model.Runbook{
		RunbookID: "rb1", Name: "restart", GameID: "g", Env: "e", StepsJSON: "[]",
	}))
	require.NoError(t, store.Delete(ctx, "g", "e", "rb1"))
	_, err := store.Find(ctx, "g", "e", "rb1")
	require.Error(t, err, "deleted runbook must be gone")

	// Three runs: one still running from 48h ago (stale), one fresh running (kept), one finished
	stale := time.Now().Add(-48 * time.Hour)
	require.NoError(t, store.CreateRun(ctx, &model.RunbookRun{
		RunID: "run-stale", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: stale,
	}))
	require.NoError(t, store.CreateRun(ctx, &model.RunbookRun{
		RunID: "run-fresh", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: time.Now().Add(-time.Minute),
	}))
	require.NoError(t, store.CreateRun(ctx, &model.RunbookRun{
		RunID: "run-done", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusSucceeded, StartedAt: stale,
	}))

	runs, err := store.ListRunning(ctx, time.Now().Add(-RunbookStaleRunGrace))
	require.NoError(t, err)
	require.Len(t, runs, 1, "only the stale running row qualifies")
	require.Equal(t, "run-stale", runs[0].RunID)
}

func TestRunbookServiceOrchestratorUnavailable(t *testing.T) {
	s := NewService(&svc.ServiceContext{})
	ctx := context.Background()

	_, err := s.RunbookList(ctx, "g", "e", 10)
	require.ErrorContains(t, err, "runbook store unavailable")
	_, err = s.RunbookGet(ctx, "g", "e", "rb1")
	require.ErrorContains(t, err, "runbook store unavailable")
	err = s.RunbookDelete(ctx, "g", "e", "rb1")
	require.ErrorContains(t, err, "runbook store unavailable")
	_, err = s.RunbookRun(ctx, "g", "e", "rb1", nil, "ops")
	require.ErrorContains(t, err, "runbook store unavailable")
	_, err = s.RunbookRunGet(ctx, "g", "e", "r1")
	require.ErrorContains(t, err, "runbook store unavailable")
	_, err = s.RunbookRunList(ctx, "g", "e", "rb1", 10)
	require.ErrorContains(t, err, "runbook store unavailable")
}

func TestRunbookBatchRunnerCreateError(t *testing.T) {
	// BatchOpCreate returns early when DB/registry is not wired → RunBatch propagates the error
	r := &runbookBatchRunner{service: NewService(&svc.ServiceContext{})}
	_, err := r.RunBatch(context.Background(), "g", "e", &batchop.CreateRequest{GameID: "g", Env: "e"})
	require.Error(t, err)
}

func TestRunbookDeployRunnerRollbackError(t *testing.T) {
	r := &runbookDeployRunner{service: NewService(&svc.ServiceContext{})}
	require.Error(t, r.RollbackDeployment(context.Background(), "d1", "p1"))
}

func TestRunbookStoreListRunningError(t *testing.T) {
	ctx := context.Background()
	db := runbookDB(t)
	require.NoError(t, db.Migrator().DropTable("runbook_runs"))
	store := &runbookStore{runbooks: model.NewRunbookModel(db), runs: model.NewRunbookRunModel(db)}
	_, err := store.ListRunning(ctx, time.Now())
	require.Error(t, err)
}

func TestRunbookGetDeleteSuccess(t *testing.T) {
	ctx := context.Background()
	db := runbookDB(t)
	require.NoError(t, model.NewRunbookModel(db).Create(ctx, &model.Runbook{
		RunbookID: "rb1", Name: "restart", GameID: "g", Env: "e", StepsJSON: "[]",
	}))
	s := NewService(&svc.ServiceContext{DB: db})

	got, err := s.RunbookGet(ctx, "g", "e", "rb1")
	require.NoError(t, err)
	require.Equal(t, "rb1", got.RunbookID)

	require.NoError(t, s.RunbookDelete(ctx, "g", "e", "rb1"))
	_, err = s.RunbookGet(ctx, "g", "e", "rb1")
	require.Error(t, err)
}

func TestRecoverStaleRunbookRuns(t *testing.T) {
	ctx := context.Background()

	// nil guards
	_, err := RecoverStaleRunbookRuns(ctx, nil, time.Now())
	require.ErrorContains(t, err, "runbook store unavailable")
	_, err = RecoverStaleRunbookRuns(ctx, &svc.ServiceContext{}, time.Now())
	require.ErrorContains(t, err, "runbook store unavailable")

	// Real convergence: stale running → failed
	db := runbookDB(t)
	require.NoError(t, model.NewRunbookRunModel(db).Create(ctx, &model.RunbookRun{
		RunID: "run-recover", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, CurrentStep: 2, StepsResultJSON: `[{"ok":true}]`,
		StartedAt: time.Now().Add(-48 * time.Hour),
	}))
	n, err := RecoverStaleRunbookRuns(ctx, &svc.ServiceContext{DB: db}, time.Now().Add(-RunbookStaleRunGrace))
	require.NoError(t, err)
	require.Equal(t, 1, n)

	got, err := model.NewRunbookRunModel(db).Find(ctx, "g", "e", "run-recover")
	require.NoError(t, err)
	require.Equal(t, model.RunbookRunStatusFailed, got.Status)
	require.Contains(t, got.Error, "interrupted by process restart")
}

// TestRecoverStaleRunbookRuns_WithinGraceSkippedThenReScanConverges covers AUD-025:
// startup recovery runs once and skips leftover running rows inside the grace window —
// without a rescan they would stay running forever. The test first scans at the grace
// boundary (startup time) to assert neither the in-grace leftover nor the active run is
// collected, then rescans past the grace boundary (equivalent to time advancing beyond
// the run's grace age) to assert the leftover converges to failed while the active run
// stays running.
func TestRecoverStaleRunbookRuns_WithinGraceSkippedThenReScanConverges(t *testing.T) {
	ctx := context.Background()
	db := runbookDB(t)
	svcCtx := &svc.ServiceContext{DB: db}
	now := time.Now().UTC()

	// Leftover run: 2h old at startup (within the 24h grace), so it will be skipped.
	require.NoError(t, model.NewRunbookRunModel(db).Create(ctx, &model.RunbookRun{
		RunID: "run-within-grace", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: now.Add(-2 * time.Hour),
	}))
	// Active run from another instance: just started, also within the grace window; it must never be collected.
	require.NoError(t, model.NewRunbookRunModel(db).Create(ctx, &model.RunbookRun{
		RunID: "run-fresh-active", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: now.Add(-time.Minute),
	}))

	// Scan at startup time (cutoff = now-24h): neither row is olderThan, so both are skipped.
	n, err := RecoverStaleRunbookRuns(ctx, svcCtx, now.Add(-RunbookStaleRunGrace))
	require.NoError(t, err)
	require.Equal(t, 0, n, "宽限内的遗留行不得在启动时点被误收")

	// Rescan after time advances past the grace window (cutoff = now-1h, equivalent to
	// the leftover row being over 24h old): the leftover converges, the active run stays.
	n, err = RecoverStaleRunbookRuns(ctx, svcCtx, now.Add(-time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, n, "越过宽限后必须能巡检收敛遗留行")

	stale, err := model.NewRunbookRunModel(db).Find(ctx, "g", "e", "run-within-grace")
	require.NoError(t, err)
	require.Equal(t, model.RunbookRunStatusFailed, stale.Status)

	active, err := model.NewRunbookRunModel(db).Find(ctx, "g", "e", "run-fresh-active")
	require.NoError(t, err)
	require.Equal(t, model.RunbookRunStatusRunning, active.Status, "活跃运行不得被误收")
}

// TestStartRunbookStaleRecoverySweep_ConvergesAndStops covers AUD-025's periodic rescan:
// leftover running rows past the grace window converge to failed during the background
// sweep; canceling ctx stops the sweep (no panic, no leak).
func TestStartRunbookStaleRecoverySweep_ConvergesAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := runbookDB(t)
	require.NoError(t, model.NewRunbookRunModel(db).Create(ctx, &model.RunbookRun{
		RunID: "run-stale-sweep", RunbookID: "rb1", GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: time.Now().Add(-48 * time.Hour),
	}))
	svcCtx := &svc.ServiceContext{DB: db}

	StartRunbookStaleRecoverySweep(ctx, svcCtx, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		got, err := model.NewRunbookRunModel(db).Find(ctx, "g", "e", "run-stale-sweep")
		if err != nil {
			return false
		}
		return got.Status == model.RunbookRunStatusFailed
	}, 5*time.Second, 10*time.Millisecond, "周期重扫必须把越过宽限的遗留行收敛为 failed")

	// After cancellation the sweep exits; wait another tick window to confirm no further
	// changes (here we only verify that cancellation does not panic).
	cancel()
	time.Sleep(30 * time.Millisecond)
}

// TestStartRunbookStaleRecoverySweep_Guards covers early-return guards for unwired DB /
// interval<=0 / nil input: no start, no panic.
func TestStartRunbookStaleRecoverySweep_Guards(t *testing.T) {
	var nilCtx context.Context
	StartRunbookStaleRecoverySweep(nilCtx, &svc.ServiceContext{DB: runbookDB(t)}, time.Hour)
	StartRunbookStaleRecoverySweep(context.Background(), nil, time.Hour)
	StartRunbookStaleRecoverySweep(context.Background(), &svc.ServiceContext{}, time.Hour)
	StartRunbookStaleRecoverySweep(context.Background(), &svc.ServiceContext{DB: runbookDB(t)}, 0)
	StartRunbookStaleRecoverySweep(context.Background(), &svc.ServiceContext{DB: runbookDB(t)}, -time.Minute)
}

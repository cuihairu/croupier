package executionlog

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/model"
)

func seedRetentionFixtures(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -30)
	recent := now.Add(-time.Hour)

	logs := []model.ExecutionLog{
		{GameID: "g1", Env: "prod", Source: SourceInvoke, FunctionID: "f.old", Actor: "alice", Status: StatusOK, CreatedAt: old},
		{GameID: "g1", Env: "prod", Source: SourceInvoke, FunctionID: "f.new", Actor: "alice", Status: StatusOK, CreatedAt: recent},
	}
	require.NoError(t, db.Create(&logs).Error)

	runs := []model.TaskRun{
		// AUD-058: terminal tasks need finished_at (cleanup is bounded by terminal time)
		{Model: gorm.Model{CreatedAt: old, UpdatedAt: old}, TaskID: "t-old", FunctionID: "job.old", GameID: "g1", Env: "prod", Status: "success", FinishedAt: &old},
		{Model: gorm.Model{CreatedAt: recent, UpdatedAt: recent}, TaskID: "t-new", FunctionID: "job.new", GameID: "g1", Env: "prod", Status: "success", FinishedAt: &recent},
	}
	require.NoError(t, db.Create(&runs).Error)

	events := []model.TaskEvent{
		// TaskEvent carries its own outer CreatedAt field (shadowing gorm.Model's),
		// so it must be assigned directly
		{TaskID: "t-old", Seq: 1, Type: "progress", CreatedAt: old},
		{TaskID: "t-new", Seq: 1, Type: "progress", CreatedAt: recent},
	}
	require.NoError(t, db.Create(&events).Error)
}

func TestRetentionSweepDeletesOnlyExpired(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)

	r := NewRetention(db, RetentionConfig{ExecutionLogDays: 7, TaskLogDays: 7})
	summary := r.Sweep(context.Background())
	t.Logf("summary: exec=%d runs=%d events=%d execCutoff=%v taskCutoff=%v",
		summary.ExecutionLogsDeleted, summary.TaskRunsDeleted, summary.TaskEventsDeleted,
		summary.ExecutionLogCutoff, summary.TaskLogCutoff)

	assert.Equal(t, int64(1), summary.ExecutionLogsDeleted)
	assert.Equal(t, int64(1), summary.TaskRunsDeleted)
	assert.Equal(t, int64(1), summary.TaskEventsDeleted)

	var logCount, runCount, eventCount int64
	require.NoError(t, db.Model(&model.ExecutionLog{}).Count(&logCount).Error)
	require.NoError(t, db.Model(&model.TaskRun{}).Count(&runCount).Error)
	require.NoError(t, db.Model(&model.TaskEvent{}).Count(&eventCount).Error)
	assert.Equal(t, int64(1), logCount)
	assert.Equal(t, int64(1), runCount)
	assert.Equal(t, int64(1), eventCount)

	// The surviving record is the new one
	var kept model.ExecutionLog
	require.NoError(t, db.First(&kept).Error)
	assert.Equal(t, "f.new", kept.FunctionID)
}

func TestRetentionZeroDaysKeepsEverything(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)

	// 0 = retain forever
	r := NewRetention(db, RetentionConfig{ExecutionLogDays: 0, TaskLogDays: 0})
	summary := r.Sweep(context.Background())

	assert.Equal(t, int64(0), summary.ExecutionLogsDeleted)
	assert.Equal(t, int64(0), summary.TaskRunsDeleted)
	assert.Equal(t, int64(0), summary.TaskEventsDeleted)

	var logCount, runCount int64
	require.NoError(t, db.Model(&model.ExecutionLog{}).Count(&logCount).Error)
	require.NoError(t, db.Model(&model.TaskRun{}).Count(&runCount).Error)
	assert.Equal(t, int64(2), logCount)
	assert.Equal(t, int64(2), runCount)
}

func TestConfigRetentionDefaults(t *testing.T) {
	// Unset → defaults to 7 days
	var unset config.ExecutionLogConfig
	assert.Equal(t, 7, unset.EffectiveRetentionDays())
	assert.True(t, unset.IsEnabled())

	// Explicit 0 → retain forever
	zero := 0
	explicit := config.ExecutionLogConfig{RetentionDays: &zero}
	assert.Equal(t, 0, explicit.EffectiveRetentionDays())

	seven := 7
	set := config.TaskLogConfig{RetentionDays: &seven}
	assert.Equal(t, 7, set.EffectiveRetentionDays())
}

// sweepRouter is an in-memory test double: badGame fails to resolve (the continue
// branch), noTable returns a DB missing the tables (DeleteBefore fails → the
// warn-and-continue branch), and everything else returns the given DB.
type sweepRouter struct {
	badGame string
	noTable string
	db      *gorm.DB
}

func (s *sweepRouter) Resolve(ctx context.Context, gameID, env string) (context.Context, *gorm.DB, error) {
	switch gameID {
	case s.badGame:
		return ctx, nil, context.DeadlineExceeded
	case s.noTable:
		bare, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			return ctx, nil, err
		}
		return dbctx.WithDB(ctx, bare), bare, nil
	default:
		// The production router.Router injects the per-game DB via ctx
		// (callers only consume ctx)
		return dbctx.WithDB(ctx, s.db), s.db, nil
	}
}

func TestRetentionSweepMultiGameScopes(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db) // one expired record in the meta DB

	// Separate physical game DB: carries one expired record of its own (under
	// multiGame, execution_logs are spread across game DBs and must be swept per scope)
	gameDB := newTestDB(t)
	require.NoError(t, gameDB.Create(&model.ExecutionLog{
		GameID: "g1", Env: "prod", Source: SourceInvoke,
		FunctionID: "f.game-old", Actor: "bob", Status: StatusOK,
		CreatedAt: time.Now().UTC().AddDate(0, 0, -30),
	}).Error)

	r := NewRetention(db, RetentionConfig{
		ExecutionLogDays: 7,
		Router:           &sweepRouter{badGame: "gbad", db: gameDB},
		GameScopes: func(ctx context.Context) ([]GameScopeRef, error) {
			return []GameScopeRef{
				{GameID: "g1", Env: "prod"},   // sweeps the game DB normally
				{GameID: "gbad", Env: "prod"}, // resolve fails → continue
			}, nil
		},
	})
	summary := r.Sweep(context.Background())

	// 1 from the meta DB + 1 from the g1 game DB (badGame skipped)
	assert.Equal(t, int64(2), summary.ExecutionLogsDeleted)
	var gameCount int64
	require.NoError(t, gameDB.Model(&model.ExecutionLog{}).Count(&gameCount).Error)
	assert.Equal(t, int64(0), gameCount)
}

func TestRetentionSweepGameScopesError(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)

	// GameScopes itself fails: return the meta-DB deleted count and the error
	// (no panic, no double cleanup)
	r := NewRetention(db, RetentionConfig{
		ExecutionLogDays: 7,
		Router:           &sweepRouter{db: db},
		GameScopes: func(ctx context.Context) ([]GameScopeRef, error) {
			return nil, context.DeadlineExceeded
		},
	})
	summary := r.Sweep(context.Background())
	assert.Equal(t, int64(1), summary.ExecutionLogsDeleted)
}

func TestRetentionSweepScopeDeleteFailureContinues(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)

	// noTable scope delete fails: warn and continue; does not affect the meta count
	// or the remaining scopes
	r := NewRetention(db, RetentionConfig{
		ExecutionLogDays: 7,
		Router:           &sweepRouter{noTable: "gbad", db: db},
		GameScopes: func(ctx context.Context) ([]GameScopeRef, error) {
			return []GameScopeRef{{GameID: "gbad", Env: "prod"}}, nil
		},
	})
	summary := r.Sweep(context.Background())
	assert.Equal(t, int64(1), summary.ExecutionLogsDeleted)
}

func TestRetentionSweepTaskEventFailure(t *testing.T) {
	// Only task_runs is migrated: task_events cleanup fails → returns the
	// deleted run count and the error
	bare, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, bare.AutoMigrate(&model.TaskRun{}))

	r := NewRetention(bare, RetentionConfig{TaskLogDays: 7})
	summary := r.Sweep(context.Background())
	assert.Equal(t, int64(0), summary.TaskRunsDeleted)
	assert.Equal(t, int64(0), summary.TaskEventsDeleted)
}

func TestRetentionRunPeriodicUntilCancel(t *testing.T) {
	db := newTestDBSingleConn(t)
	seedRetentionFixtures(t, db)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := NewRetention(db, RetentionConfig{
		ExecutionLogDays: 7,
		TaskLogDays:      7,
		Interval:         10 * time.Millisecond,
	})
	r.Run(ctx)
	// The backlog is swept once at startup (covers the Run + sweepLogged
	// deletion>0 logging branch)
	assert.Eventually(t, func() bool {
		var logCount, runCount, eventCount int64
		db.Model(&model.ExecutionLog{}).Count(&logCount)
		db.Model(&model.TaskRun{}).Count(&runCount)
		db.Model(&model.TaskEvent{}).Count(&eventCount)
		return logCount == 1 && runCount == 1 && eventCount == 1
	}, 2*time.Second, 10*time.Millisecond)
	cancel()
}

func TestRetentionSweepLoggedNoDeletions(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)
	r := NewRetention(db, RetentionConfig{ExecutionLogDays: 0, TaskLogDays: 0})
	// 0 = retain forever → zero deletions, taking sweepLogged's silent branch
	assert.NotPanics(t, func() { r.sweepLogged(context.Background()) })
}

// TestRetentionResolveDaysOverride covers the L3 dynamic override of
// log.retentionDays (#54): a ResolveDays return value >0 overrides the static
// config; <=0 falls back to the static config.
func TestRetentionResolveDaysOverride(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)

	// Static 0 (forever) with a dynamic override of 7 days → the 30-day-old
	// records are swept
	r := NewRetention(db, RetentionConfig{
		ExecutionLogDays: 0,
		TaskLogDays:      0,
		ResolveDays:      func() (int, int) { return 7, 7 },
	})
	summary := r.Sweep(context.Background())
	assert.Equal(t, int64(1), summary.ExecutionLogsDeleted)
	assert.Equal(t, int64(1), summary.TaskRunsDeleted)

	// Dynamic returns 0 → fall back to the static config (forever), nothing
	// more is deleted
	r2 := NewRetention(db, RetentionConfig{
		ExecutionLogDays: 0,
		TaskLogDays:      0,
		ResolveDays:      func() (int, int) { return 0, 0 },
	})
	summary2 := r2.Sweep(context.Background())
	assert.Equal(t, int64(0), summary2.ExecutionLogsDeleted+summary2.TaskRunsDeleted+summary2.TaskEventsDeleted)
}

// TestRetentionPurgeBefore covers manual purge (#54): the scope decides the
// sweep surface, the cutoff is arbitrary.
func TestRetentionPurgeBefore(t *testing.T) {
	db := newTestDB(t)
	seedRetentionFixtures(t, db)

	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	r := NewRetention(db, RetentionConfig{})

	// scope=execution only purges execution_logs (1 record 30 days old)
	s1, err := r.PurgeBefore(context.Background(), cutoff, "execution")
	require.NoError(t, err)
	assert.Equal(t, int64(1), s1.ExecutionLogsDeleted)
	assert.Equal(t, int64(0), s1.TaskRunsDeleted+s1.TaskEventsDeleted)

	// scope=task purges task_runs + task_events
	s2, err := r.PurgeBefore(context.Background(), cutoff, "task")
	require.NoError(t, err)
	assert.Equal(t, int64(1), s2.TaskRunsDeleted)
	assert.Equal(t, int64(1), s2.TaskEventsDeleted)
	assert.Equal(t, int64(0), s2.ExecutionLogsDeleted)

	// After purging, each table retains only its 1 new record
	var logCount, runCount, eventCount int64
	require.NoError(t, db.Model(&model.ExecutionLog{}).Count(&logCount).Error)
	require.NoError(t, db.Model(&model.TaskRun{}).Count(&runCount).Error)
	require.NoError(t, db.Model(&model.TaskEvent{}).Count(&eventCount).Error)
	assert.Equal(t, int64(1), logCount)
	assert.Equal(t, int64(1), runCount)
	assert.Equal(t, int64(1), eventCount)
}

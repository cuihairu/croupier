package model

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var taskSchedDBSeq int

func setupTaskSchedDB(t *testing.T) *gorm.DB {
	t.Helper()
	taskSchedDBSeq++
	db, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:tsk%d?mode=memory&cache=shared", taskSchedDBSeq)),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&TaskSchedule{}, &TaskScheduleRunLog{}, &TaskRun{}))
	return db
}

// Covers TaskScheduleModel CRUD + due scan + idempotent run logs (0 cases before).

func TestTaskScheduleCRUD(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	in := CreateScheduleInput{
		Name: "批量发信", CronExpr: "* * * * *", GameID: "demo", Env: "prod",
		FunctionID: "mail.batch", Payload: JSON(`{"k":"v"}`),
	}
	s1, err := m.Create(ctx, in)
	require.NoError(t, err)
	assert.NotZero(t, s1.ID)

	got, err := m.FindByID(ctx, s1.ID)
	require.NoError(t, err)
	assert.Equal(t, "mail.batch", got.FunctionID)

	// List filtering
	items, total, err := m.List(ctx, ListSchedulesOptions{GameID: "demo", Env: "prod"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, items, 1)

	// Update and status
	require.NoError(t, m.UpdateSchedule(ctx, s1.ID, map[string]interface{}{"cron_expr": "0 * * * *"}))
	require.NoError(t, m.SetStatus(ctx, s1.ID, "paused"))

	// FindByID missing
	_, err = m.FindByID(ctx, 999)
	assert.Error(t, err)

	// Delete
	require.NoError(t, m.Delete(ctx, s1.ID))
	_, total, _ = m.List(ctx, ListSchedulesOptions{GameID: "demo", Env: "prod"})
	assert.Zero(t, total)
}

func TestTaskScheduleValidation(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)

	_, err := m.Create(context.Background(), CreateScheduleInput{
		Name: "", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	assert.Error(t, err)

	_, err = m.Create(context.Background(), CreateScheduleInput{
		Name: "x", CronExpr: "", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	assert.Error(t, err)

	_, err = m.Create(context.Background(), CreateScheduleInput{
		Name: "x", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "",
	})
	assert.Error(t, err)
}

func TestTaskScheduleListDueAndRunLog(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	s1, err := m.Create(ctx, CreateScheduleInput{
		Name: "a", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)

	// Manually set NextTriggeredAt to the past -> due and scannable
	past := now.Add(-time.Minute)
	require.NoError(t, db.Model(&TaskSchedule{}).Where("id = ?", s1.ID).
		Update("next_triggered_at", past).Error)

	due, err := m.ListDue(ctx, now, 10)
	require.NoError(t, err)
	assert.Len(t, due, 1)

	// Run log: first creation succeeds, duplicate same-slot rejected idempotently
	slot := now.Truncate(time.Minute)
	first, err := m.CreateRunLog(ctx, &TaskScheduleRunLog{ScheduleID: s1.ID, Slot: slot, TaskRunID: "run-1", Status: "dispatched"})
	require.NoError(t, err)
	assert.True(t, first)

	has, err := m.HasRunLog(ctx, s1.ID, slot)
	require.NoError(t, err)
	assert.True(t, has)

	dup, err := m.CreateRunLog(ctx, &TaskScheduleRunLog{ScheduleID: s1.ID, Slot: slot, TaskRunID: "run-2"})
	require.NoError(t, err)
	assert.False(t, dup) // idempotent: no duplicate in the same slot

	st, err := m.LastRunStatus(ctx, "demo", "prod", "run-1")
	require.NoError(t, err)
	assert.Equal(t, "", st) // TaskRun not created -> NotFound -> empty

	// Empty taskRunID: directly empty
	st2, err := m.LastRunStatus(ctx, "demo", "prod", "")
	require.NoError(t, err)
	assert.Equal(t, "", st2)
}

// ARCH-023 R30-04: cross-slot stale-claim scan. ListStaleClaimsAfter only returns
// records with status=claimed and created_at < before — non-claimed (terminal) aren't returned,
// within-lease (recent) ones aren't, limit applies, and cursor pagination works.
func TestTaskScheduleModel_ListStaleClaimsAfter(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	s1, err := m.Create(ctx, CreateScheduleInput{
		Name: "a", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	s2, err := m.Create(ctx, CreateScheduleInput{
		Name: "b", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)

	now := time.Now().UTC().Truncate(time.Second)

	// Old claimed: s1 claimed 2 hours ago, crash leftover.
	oldSlot := now.Add(-2 * time.Hour).Truncate(time.Minute)
	ok, err := m.CreateRunLog(ctx, &TaskScheduleRunLog{ScheduleID: s1.ID, Slot: oldSlot, Status: RunLogClaimed})
	require.NoError(t, err)
	require.True(t, ok)
	// Manually age created_at (CreateRunLog fills the current time).
	require.NoError(t, db.Model(&TaskScheduleRunLog{}).Where("schedule_id = ? AND slot = ?", s1.ID, oldSlot).
		Update("created_at", now.Add(-3*time.Hour)).Error)

	// Fresh claimed (within lease): s2 just claimed, must not be returned.
	freshSlot := now.Truncate(time.Minute)
	ok, err = m.CreateRunLog(ctx, &TaskScheduleRunLog{ScheduleID: s2.ID, Slot: freshSlot, Status: RunLogClaimed})
	require.NoError(t, err)
	require.True(t, ok)

	// Terminal (dispatched) old record: s1's other old slot; must not be returned (not claimed).
	termSlot := now.Add(-4 * time.Hour).Truncate(time.Minute)
	ok, err = m.CreateRunLog(ctx, &TaskScheduleRunLog{ScheduleID: s1.ID, Slot: termSlot, Status: RunLogDispatched})
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, db.Model(&TaskScheduleRunLog{}).Where("schedule_id = ? AND slot = ?", s1.ID, termSlot).
		Update("created_at", now.Add(-5*time.Hour)).Error)

	// Window before = now - lease (lease=60s): only hits s1's old claim.
	before := now.Add(-time.Minute)
	stale, err := m.ListStaleClaimsAfter(ctx, before, 0, 100)
	require.NoError(t, err)
	require.Len(t, stale, 1, "只返回 created_at<before 且 status=claimed 的记录")
	assert.Equal(t, s1.ID, stale[0].ScheduleID)
	assert.Equal(t, oldSlot.UTC(), stale[0].Slot.UTC())
	assert.Equal(t, RunLogClaimed, stale[0].Status)

	// limit=1 still returns 1 row; limit=0 is unlimited (also 1 row).
	staleLimit, err := m.ListStaleClaimsAfter(ctx, before, 0, 1)
	require.NoError(t, err)
	assert.Len(t, staleLimit, 1)

	// Tighten window to 5 hours ago: no stale claims -> empty.
	none, err := m.ListStaleClaimsAfter(ctx, now.Add(-5*time.Hour), 0, 100)
	require.NoError(t, err)
	assert.Len(t, none, 0)

	// Cursor pagination: cursor=oldSlot excludes that row -> empty.
	afterCursor, err := m.ListStaleClaimsAfter(ctx, before, stale[0].ID, 100)
	require.NoError(t, err)
	assert.Len(t, afterCursor, 0, "cursor=已处理行 id 应排除已处理页")
}

// R30-05: UpdateRunLog's WHERE revalidates status=claimed — after another instance writes back
// dispatched (or the slot is terminal) in the claim->backfill window, a stale reclaim's indeterminate
// overwrite must be a no-op preserving the real terminal value; claimed rows still backfill normally.
func TestTaskScheduleModel_UpdateRunLog_GuardNonClaimed(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	s, err := m.Create(ctx, CreateScheduleInput{
		Name: "c", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	slot := time.Now().UTC().Truncate(time.Minute)

	// Normal path: a claimed row can be filled in (claim->dispatch).
	ok, err := m.CreateRunLog(ctx, &TaskScheduleRunLog{ScheduleID: s.ID, Slot: slot, Status: RunLogClaimed})
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, m.UpdateRunLog(ctx, s.ID, slot, "run-1", RunLogDispatched, "ok"))
	got, err := m.GetRunLog(ctx, s.ID, slot)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, RunLogDispatched, got.Status)
	assert.Equal(t, "run-1", got.TaskRunID)

	// Race: once dispatched (another instance backfilled), a stale reclaim overwrite with indeterminate must no-op.
	require.NoError(t, m.UpdateRunLog(ctx, s.ID, slot, "", RunLogIndeterminate, "claim lease expired; dispatch outcome unknown"))
	got2, err := m.GetRunLog(ctx, s.ID, slot)
	require.NoError(t, err)
	require.NotNil(t, got2)
	assert.Equal(t, RunLogDispatched, got2.Status, "非 claimed 行不得被陈旧覆写")
	assert.Equal(t, "run-1", got2.TaskRunID)
}

// AUD-088: Create always produces an active row; the first trigger time (FirstNext) must land in the
// same INSERT as the row — no window for a second UPDATE (an update failure would leave a dead row that
// ListDue can never scan).
func TestTaskScheduleCreate_FirstNextSingleInsert(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	var inserts, updates atomic.Int64
	require.NoError(t, db.Callback().Create().After("gorm:create").Register("aud088_count_insert", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "task_schedules" {
			inserts.Add(1)
		}
	}))
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("aud088_count_update", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "task_schedules" {
			updates.Add(1)
		}
	}))

	next := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Second)
	s, err := m.Create(ctx, CreateScheduleInput{
		Name: "atomic", CronExpr: "*/5 * * * *", GameID: "demo", Env: "prod",
		FunctionID: "f", FirstNext: &next,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), inserts.Load(), "task_schedules 只允许一次 INSERT")
	assert.Equal(t, int64(0), updates.Load(), "Create 不得再触发 UPDATE")

	got, err := m.FindByID(ctx, s.ID)
	require.NoError(t, err)
	assert.Equal(t, ScheduleStatusActive, got.Status)
	require.NotNil(t, got.NextTriggeredAt, "首触时间必须随 INSERT 已落库")
	assert.True(t, got.NextTriggeredAt.UTC().Equal(next), "落库值必须等于 FirstNext，got=%v want=%v", got.NextTriggeredAt, next)

	// FirstNext=nil keeps legacy behavior (NULL after row insertion, caller backfills — existing dead rows
	// converged by RepairMissingNextTrigger).
	legacy, err := m.Create(ctx, CreateScheduleInput{
		Name: "legacy", CronExpr: "* * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	gotLegacy, err := m.FindByID(ctx, legacy.ID)
	require.NoError(t, err)
	assert.Nil(t, gotLegacy.NextTriggeredAt)
}

// AUD-088 convergence: active rows with next_triggered_at NULL are reconciled and backfilled;
// paused+NULL is normal, dead_letter recovers via SetStatus recompute, healthy rows stay untouched;
// invalid-cron rows go to Unrepairable for manual handling; convergence is idempotent.
func TestTaskScheduleModel_RepairMissingNextTrigger(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	// Dead rows: active + NULL (failed legacy insert-then-update / failed seeder backfill).
	deadRow, err := m.Create(ctx, CreateScheduleInput{
		Name: "dead", CronExpr: "*/5 * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	// Healthy rows: first trigger time already landed with the INSERT.
	healthy := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	healthyRow, err := m.Create(ctx, CreateScheduleInput{
		Name: "healthy", CronExpr: "0 3 * * *", GameID: "demo", Env: "prod", FunctionID: "f", FirstNext: &healthy,
	})
	require.NoError(t, err)
	// Dead rows with invalid cron: cannot recompute, must be left for manual handling.
	brokenRow, err := m.Create(ctx, CreateScheduleInput{
		Name: "broken", CronExpr: "not-a-cron", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	// Paused rows: pausing clears the first trigger time; normal shape, must not be backfilled.
	pausedRow, err := m.Create(ctx, CreateScheduleInput{
		Name: "paused", CronExpr: "*/5 * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	require.NoError(t, db.Model(&TaskSchedule{}).Where("id = ?", pausedRow.ID).
		Updates(map[string]interface{}{"status": ScheduleStatusPaused, "next_triggered_at": nil}).Error)
	// Dead-letter rows: recovery goes via SetStatus(active) recompute, out of convergence scope.
	deadLetterRow, err := m.Create(ctx, CreateScheduleInput{
		Name: "deadletter", CronExpr: "*/5 * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)
	require.NoError(t, db.Model(&TaskSchedule{}).Where("id = ?", deadLetterRow.ID).
		Update("status", ScheduleStatusDeadLetter).Error)

	next := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	res, err := m.RepairMissingNextTrigger(ctx, func(cronExpr string) (time.Time, bool) {
		if cronExpr == "not-a-cron" {
			return time.Time{}, false
		}
		return next, true
	})
	require.NoError(t, err)
	require.Len(t, res.Repaired, 1, "只回填 active+NULL 的死行")
	assert.Equal(t, deadRow.ID, res.Repaired[0].ID)
	require.NotNil(t, res.Repaired[0].NextTriggeredAt)
	assert.True(t, res.Repaired[0].NextTriggeredAt.Equal(next))
	require.Len(t, res.Unrepairable, 1, "cron 非法的死行进 Unrepairable")
	assert.Equal(t, brokenRow.ID, res.Unrepairable[0].ID)

	// Persistence check: dead rows backfilled; all other rows unchanged.
	gotDead, err := m.FindByID(ctx, deadRow.ID)
	require.NoError(t, err)
	require.NotNil(t, gotDead.NextTriggeredAt)
	assert.True(t, gotDead.NextTriggeredAt.UTC().Equal(next))
	gotBroken, err := m.FindByID(ctx, brokenRow.ID)
	require.NoError(t, err)
	assert.Nil(t, gotBroken.NextTriggeredAt, "非法行保持原样待人工处置")
	assert.Equal(t, ScheduleStatusActive, gotBroken.Status)
	gotHealthy, err := m.FindByID(ctx, healthyRow.ID)
	require.NoError(t, err)
	require.NotNil(t, gotHealthy.NextTriggeredAt)
	assert.True(t, gotHealthy.NextTriggeredAt.UTC().Equal(healthy), "健康行首触时间不得被改写")
	gotPaused, err := m.FindByID(ctx, pausedRow.ID)
	require.NoError(t, err)
	assert.Nil(t, gotPaused.NextTriggeredAt, "暂停态 NULL 是正常形态，不得回填")
	assert.Equal(t, ScheduleStatusPaused, gotPaused.Status)
	gotDeadLetter, err := m.FindByID(ctx, deadLetterRow.ID)
	require.NoError(t, err)
	assert.Nil(t, gotDeadLetter.NextTriggeredAt, "死信行不在收敛范围")

	// Idempotence: after convergence dead rows are zero; invalid rows remain in Unrepairable.
	res2, err := m.RepairMissingNextTrigger(ctx, func(cronExpr string) (time.Time, bool) {
		if cronExpr == "not-a-cron" {
			return time.Time{}, false
		}
		return next, true
	})
	require.NoError(t, err)
	assert.Empty(t, res2.Repaired, "二次收敛不得重复回填")
	assert.Len(t, res2.Unrepairable, 1)
}

// AUD-088 race guard: the row is concurrently paused during the nextAfter window — the backfill UPDATE carries
// status=active AND next_triggered_at IS NULL and rechecks; RowsAffected=0 means race
// (not repaired), so the paused row isn't overwritten.
func TestTaskScheduleModel_RepairMissingNextTrigger_RaceGuard(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	row, err := m.Create(ctx, CreateScheduleInput{
		Name: "race", CronExpr: "*/5 * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)

	next := time.Now().UTC().Add(10 * time.Minute)
	res, err := m.RepairMissingNextTrigger(ctx, func(cronExpr string) (time.Time, bool) {
		// Simulate a concurrent pause after scanning and before backfill (pausing clearing first trigger time is by design).
		require.NoError(t, db.Model(&TaskSchedule{}).Where("id = ?", row.ID).
			Updates(map[string]interface{}{"status": ScheduleStatusPaused, "next_triggered_at": nil}).Error)
		return next, true
	})
	require.NoError(t, err)
	assert.Empty(t, res.Repaired, "并发已暂停的行不得算作 repaired")
	got, err := m.FindByID(ctx, row.ID)
	require.NoError(t, err)
	assert.Equal(t, ScheduleStatusPaused, got.Status, "回填不得覆盖并发状态变更")
	assert.Nil(t, got.NextTriggeredAt)
}

// AUD-088: if nextAfter is nil all dead rows go to Unrepairable (precedent: the seeder path allows
// no callback), with no writes.
func TestTaskScheduleModel_RepairMissingNextTrigger_NilCallback(t *testing.T) {
	db := setupTaskSchedDB(t)
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	row, err := m.Create(ctx, CreateScheduleInput{
		Name: "nil-cb", CronExpr: "*/5 * * * *", GameID: "demo", Env: "prod", FunctionID: "f",
	})
	require.NoError(t, err)

	res, err := m.RepairMissingNextTrigger(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, res.Repaired)
	require.Len(t, res.Unrepairable, 1)
	assert.Equal(t, row.ID, res.Unrepairable[0].ID)
	got, err := m.FindByID(ctx, row.ID)
	require.NoError(t, err)
	assert.Nil(t, got.NextTriggeredAt)
}

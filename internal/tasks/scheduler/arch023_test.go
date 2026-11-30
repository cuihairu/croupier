package scheduler

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── ARCH-023: claim before dispatch for scheduled triggers ────────────────────────────────────
// The old order (HasRunLog dedup -> StartTask -> backfill CreateRunLog ignoring conflicts) let both
// Managers pass dedup and dispatch, leaving only 1 unique record. The fix claims (via the CreateRunLog
// unique index) before dispatch, and a unique conflict skips dispatch.

// The claim must happen before dispatch: the dispatcher rechecks inside StartTask that the run-log exists.
func TestManager_ClaimsSlotBeforeDispatch(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}

	var claimVisible int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		if logged, _ := store.HasRunLog(ctx, 1, Slot(now)); logged {
			atomic.AddInt32(&claimVisible, 1)
		}
		return &sdkv1.StartTaskResponse{TaskId: "run-ok"}, nil
	})
	NewManager(store, d).tick(now)

	assert.Equal(t, int32(1), atomic.LoadInt32(&claimVisible),
		"ARCH-023: run-log 必须在派发前领取（claim），而非派发后补写")
	// Backfill the final values: dispatched + TaskRunID.
	for _, l := range store.runLogs {
		assert.Equal(t, "dispatched", l.Status)
		assert.Equal(t, "run-ok", l.TaskRunID)
	}
}

// A failed dispatch also finalizes the claim: StartTask fails after claim -> status=failed (no lingering claimed).
func TestManager_DispatchFailureFinalizesClaim(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	d := &fakeDispatcher{err: assert.AnError}
	NewManager(store, d).tick(now)

	for _, l := range store.runLogs {
		assert.Equal(t, "failed", l.Status)
		assert.NotEmpty(t, l.Message)
	}
}

// Two instances concurrently trigger the same slot: exactly one dispatch, all others skipped due to claim conflict.
func TestManager_ConcurrentTriggerExactlyOneDispatch(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-ok"}, nil
	})
	m := NewManager(store, d)
	ctx := context.Background()
	sched := store.schedules[0]

	const instances = 4
	var start sync.WaitGroup
	start.Add(1)
	var wg sync.WaitGroup
	for i := 0; i < instances; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start.Wait()
			m.triggerSchedule(ctx, &sched, now)
		}()
	}
	start.Done()
	wg.Wait()

	assert.Equal(t, int32(1), atomic.LoadInt32(&dispatches),
		"ARCH-023: 并发触发同一槽位必须恰好派发一次（领取令牌唯一索引兜底）")
	// The single claim record is backfilled to dispatched (not left as claimed).
	logged, err := store.HasRunLog(context.Background(), 1, Slot(now))
	require.NoError(t, err)
	assert.True(t, logged)
	for _, l := range store.runLogs {
		assert.Equal(t, "dispatched", l.Status)
	}
}

// ── ARCH-023 crash recovery: claim lease ────────────────────────────────────────

// Interrupted after claim / before dispatch: the claimer crashed and the slot remains claimed. After the
// lease expires the next instance resolves it to indeterminate (no redispatch: whether dispatch happened
// cannot be distinguished, so side-effect dedup is deferred to GAME-010); the schedule advances and the audit chain no longer stops at claimed forever.
func TestManager_CrashAfterClaimBeforeDispatch_RecoversWithoutRedispatch(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	// Simulate a crashed claimer: claimed and past the lease (CreatedAt = now - 2 x lease).
	store.seedRunLog(model.TaskScheduleRunLog{
		ScheduleID: 1, Slot: Slot(now), Status: model.RunLogClaimed,
		CreatedAt: now.Add(-2 * lease),
	})

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-again"}, nil
	})
	m := NewManager(store, d)
	m.SetClaimLease(lease)
	m.tick(now)

	assert.Equal(t, int32(0), atomic.LoadInt32(&dispatches),
		"ARCH-023: 陈旧领取恢复不重派发（重发=对派发后中断赌二次执行）")
	require.Len(t, store.runLogs, 1)
	rec := store.runLogs[fmt.Sprintf("1|%s", Slot(now).Format(time.RFC3339))]
	assert.Equal(t, model.RunLogIndeterminate, rec.Status,
		"租约过期的 claimed 必须解析为 indeterminate（派发结果未知，不得臆断失败）")
	assert.Contains(t, rec.Message, "lease expired")
	assert.Empty(t, rec.TaskRunID, "恢复不得臆造 TaskRunID（回写未落，结果未知）")
	// Schedule advances: next_triggered_at is updated (the next slot triggers as usual).
	assert.NotEmpty(t, store.updates[1], "崩溃恢复必须推进调度，不能卡死")
}

// Interrupted after dispatch / before writeback: the task may have been dispatched (actually running) but
// the writeback never landed, so the DB also shows claimed. Recovery matches the previous case: final
// state indeterminate + advance + never dispatch twice (R30-04: the two interruptions cannot be distinguished, and indeterminate is the only honest final state).
func TestManager_CrashAfterDispatchBeforeWriteback_MarksIndeterminateNoRedispatch(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	store.seedRunLog(model.TaskScheduleRunLog{
		ScheduleID: 1, Slot: Slot(now), Status: model.RunLogClaimed,
		CreatedAt: now.Add(-10 * lease),
	})

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-again"}, nil
	})
	m := NewManager(store, d)
	m.SetClaimLease(lease)
	m.tick(now)

	assert.Equal(t, int32(0), atomic.LoadInt32(&dispatches),
		"ARCH-023: 回写前中断的恢复不得重复派发（TaskRun 可能仍在运行）")
	rec := store.runLogs[fmt.Sprintf("1|%s", Slot(now).Format(time.RFC3339))]
	assert.Equal(t, model.RunLogIndeterminate, rec.Status)
	assert.Empty(t, rec.TaskRunID, "回写未落，恢复不得臆造 TaskRunID")
}

// Do not misjudge an active claim: another instance just claimed (within the lease) and is dispatching,
// so an observer must not mark it failed, or a live claim gets killed and the audit chain gets polluted.
func TestManager_ActiveClaimWithinLease_NotEvicted(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	store.seedRunLog(model.TaskScheduleRunLog{
		ScheduleID: 1, Slot: Slot(now), Status: "claimed",
		CreatedAt: now.Add(-lease / 2),
	})

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-x"}, nil
	})
	m := NewManager(store, d)
	m.SetClaimLease(lease)
	m.tick(now)

	assert.Equal(t, int32(0), atomic.LoadInt32(&dispatches))
	rec := store.runLogs[fmt.Sprintf("1|%s", Slot(now).Format(time.RFC3339))]
	assert.Equal(t, "claimed", rec.Status, "租约内的活跃领取不得被观察者改写")
}

// R30-04 cross-slot recovery gap: a stale slot left by a crashed claimer is not the current trigger slot
// (triggerSchedule's resolveStaleClaim only reads Slot(now)) and was never scanned before, so run-log stayed
// at claimed forever. The fix makes tick's unified scan (reapStaleClaims) list all stale claims by lease
// window and resolve them to indeterminate; the current slot dispatches once as usual, and stale slots never redispatch.
func TestManager_CrossSlotStaleClaim_ReapedIndeterminate(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	// Left by a crashed claimer at the old slot (08:30 != current slot 10:30): claimed and past the lease.
	oldSlot := Slot(now.Add(-2 * time.Hour))
	require.NotEqual(t, Slot(now), oldSlot, "旧槽必须与当前触发槽不同，才模拟跨槽缺口")
	store.seedRunLog(model.TaskScheduleRunLog{
		ScheduleID: 1, Slot: oldSlot, Status: model.RunLogClaimed,
		CreatedAt: now.Add(-2 * lease),
	})

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-now"}, nil
	})
	m := NewManager(store, d)
	m.SetClaimLease(lease)
	m.tick(now)

	// The current slot dispatches exactly once as usual.
	assert.Equal(t, int32(1), atomic.LoadInt32(&dispatches),
		"当前槽必须照常派发（旧槽遗留不阻塞新触发）")
	// The stale slot is resolved to indeterminate by the cross-slot scan, with no redispatch (dispatches still 1).
	oldRec := store.runLogs[fmt.Sprintf("1|%s", oldSlot.Format(time.RFC3339))]
	assert.Equal(t, model.RunLogIndeterminate, oldRec.Status,
		"跨槽陈旧领取必须解析为 indeterminate，run-log 不得永久停在 claimed")
	assert.Empty(t, oldRec.TaskRunID, "旧槽恢复不得臆造 TaskRunID")
	// The current slot is backfilled to dispatched.
	curRec := store.runLogs[fmt.Sprintf("1|%s", Slot(now).Format(time.RFC3339))]
	assert.Equal(t, model.RunLogDispatched, curRec.Status)
	assert.Equal(t, "run-now", curRec.TaskRunID)
}

// The cross-slot scan is independent of the due loop: even when the schedule is not yet due
// (next_triggered_at in the future), reapStaleClaims still lists and resolves stale claims by lease
// window; an empty ListDue must not skip the scan (the R30-04 gap was that only the due path could see claimed).
func TestManager_ReapStaleClaims_NotDueSchedule(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	// The schedule is due at 11:30 (no trigger at now=10:30).
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, now.Add(time.Hour))}
	oldSlot := Slot(now.Add(-2 * time.Hour))
	store.seedRunLog(model.TaskScheduleRunLog{
		ScheduleID: 1, Slot: oldSlot, Status: model.RunLogClaimed,
		CreatedAt: now.Add(-2 * lease),
	})

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-x"}, nil
	})
	m := NewManager(store, d)
	m.SetClaimLease(lease)
	m.tick(now)

	assert.Equal(t, int32(0), atomic.LoadInt32(&dispatches), "未到期计划不得派发")
	rec := store.runLogs[fmt.Sprintf("1|%s", oldSlot.Format(time.RFC3339))]
	assert.Equal(t, model.RunLogIndeterminate, rec.Status,
		"未到期计划的陈旧领取同样被跨槽扫描解析")
}

// Terminal records are not resolved: a slot whose writeback completed but whose advancement crashed
// (dispatched + next_triggered_at not advanced) is only advanced by the next instance, without rewriting the terminal value or redispatching.
func TestManager_TerminalRunLog_NotRewritten(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	store.seedRunLog(model.TaskScheduleRunLog{
		ScheduleID: 1, Slot: Slot(now), Status: "dispatched", TaskRunID: "run-done",
		CreatedAt: now.Add(-10 * lease),
	})

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-again"}, nil
	})
	m := NewManager(store, d)
	m.SetClaimLease(lease)
	m.tick(now)

	assert.Equal(t, int32(0), atomic.LoadInt32(&dispatches))
	rec := store.runLogs[fmt.Sprintf("1|%s", Slot(now).Format(time.RFC3339))]
	assert.Equal(t, "dispatched", rec.Status, "终态记录不被租约解析改写")
	assert.Equal(t, "run-done", rec.TaskRunID)
}

// R30-04 backlog convergence: when claims arrive faster than cleanup, the old implementation cleared only
// the first 100 per round with one UPDATE per row and no pagination cursor, so the backlog lingered. The fix
// makes reapStaleClaims page by created_at cursor, converging >100 stale claims to indeterminate in one round.
func TestManager_ReapStaleClaims_DrainsOver100(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	lease := 60 * time.Second
	store := newFakeStore()
	// No due schedules: pure cross-slot scan path.
	store.schedules = nil

	const n = 150
	for i := 0; i < n; i++ {
		oldSlot := Slot(now.Add(-time.Duration(2+i) * time.Hour))
		store.seedRunLog(model.TaskScheduleRunLog{
			ScheduleID: 1, Slot: oldSlot, Status: model.RunLogClaimed,
			CreatedAt: now.Add(-time.Duration(2+i) * lease),
		})
	}

	m := NewManager(store, nil)
	m.SetClaimLease(lease)
	m.tick(now)

	count := 0
	for _, l := range store.runLogs {
		if l.Status == model.RunLogIndeterminate {
			count++
		}
	}
	assert.Equal(t, n, count, "超过 100 条陈旧 claim 必须单轮全部收敛（分页游标）")
}

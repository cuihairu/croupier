// AUD-086: definite dispatch failures must count toward consecutive_failures (dead_letter threshold takes effect).
//
// Bug shape: triggerSchedule's dispatch-error branch only backfills run-log failed without advancing
// failures, and clears last_run_id so the next tick's terminal re-check (LastRunID empty) does not run,
// leaving consecutive_failures at the old value forever. With threshold 2: 3 dispatches, count stuck at 0,
// never dead_letter.
//
// Fix shape: when err is non-nil (no runID - result known, not unknown) failures++; threshold
// evaluation at the next due tick stops dispatch and dead_letters; the existing semantics for
// definite success reset (last run terminal succeeded) and unknown results (indeterminate / no terminal
// recorded) not counting as failures are unchanged.
package scheduler

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// aud086Store adds the real store's advancement write-back on top of fakeStore:
// next_triggered_at and last_run_id are applied to the in-memory schedule. fakeStore deliberately
// does not write these two keys (AUD-028 relies on the same due snapshot), but this file's multi-tick
// failure-count chain needs them, otherwise every tick claims the same slot and the second tick hits a unique conflict before dispatch.
type aud086Store struct{ *fakeStore }

func (a *aud086Store) UpdateSchedule(ctx context.Context, id uint, updates map[string]interface{}) error {
	if err := a.fakeStore.UpdateSchedule(ctx, id, updates); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.schedules {
		if a.schedules[i].ID != id {
			continue
		}
		if v, ok := updates["next_triggered_at"].(time.Time); ok {
			a.schedules[i].NextTriggeredAt = &v
		}
		if v, ok := updates["last_run_id"].(string); ok {
			a.schedules[i].LastRunID = v
		}
	}
	return nil
}

// Threshold 2, once per minute: after two consecutive definite dispatch failures, the third due tick must stop
// dispatching and dead_letter; once dead_lettered it is no longer scanned - at most 2 dispatches (vs 3 under the bug).
func TestManager_AUD086_DispatchFailureCountsTowardDeadLetter(t *testing.T) {
	base := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := &aud086Store{fakeStore: newFakeStore()}
	store.schedules = []model.TaskSchedule{dueSchedule(1, "* * * * *", "", 0, 2, Slot(base))}

	var dispatches int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return nil, fmt.Errorf("agent unreachable")
	})
	m := NewManager(store, d)

	// Tick 1: definite dispatch failure -> count advances to 1 (stuck at old value 0 under the bug).
	m.tick(base)
	require.Equal(t, int32(1), atomic.LoadInt32(&dispatches))
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"],
		"第一次派发确定失败必须推进连续失败计数")
	assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)

	// Tick 2: another failure -> count 2 (threshold evaluated pre-dispatch, over-limit takes effect next tick).
	m.tick(base.Add(time.Minute))
	require.Equal(t, int32(2), atomic.LoadInt32(&dispatches))
	updates = store.updates[1]
	assert.Equal(t, 2, updates[len(updates)-1]["consecutive_failures"])
	assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)

	// Tick 3: threshold reached - stop dispatch, dead_letter directly.
	m.tick(base.Add(2 * time.Minute))
	assert.Equal(t, int32(2), atomic.LoadInt32(&dispatches),
		"AUD-086: 阈值 2 必须至多派发 2 次（缺陷下错误分支不计数，观察到 3 次派发）")
	assert.Equal(t, model.ScheduleStatusDeadLetter, store.schedules[0].Status)
	logged, err := store.HasRunLog(context.Background(), 1, Slot(base.Add(2*time.Minute)))
	require.NoError(t, err)
	require.True(t, logged)
	skipped := store.runLogs[fmt.Sprintf("1|%s", Slot(base.Add(2*time.Minute)).Format(time.RFC3339))]
	assert.Equal(t, model.RunLogSkipped, skipped.Status, "越限槽位记 skipped（既有 dead_letter 语义）")
	assert.Contains(t, skipped.Message, "dead_letter")

	// Tick 4: after dead_letter it is no longer picked up by ListDue - dispatch stays stopped.
	m.tick(base.Add(3 * time.Minute))
	assert.Equal(t, int32(2), atomic.LoadInt32(&dispatches), "dead_letter 后不得再派发")

	// Failed slots are backfilled as definite failures (failed, not indeterminate - result known).
	for i := 0; i <= 1; i++ {
		rec := store.runLogs[fmt.Sprintf("1|%s", Slot(base.Add(time.Duration(i)*time.Minute)).Format(time.RFC3339))]
		require.NotNil(t, rec)
		assert.Equal(t, model.RunLogFailed, rec.Status)
		assert.Contains(t, rec.Message, "agent unreachable")
	}
}

// After a definite dispatch failure advances the count, definite success (last run terminal succeeded) resets it.
// Dispatch accepted (run has no terminal state) != trigger success, so no reset - existing terminal re-check semantics unchanged.
func TestManager_AUD086_DefiniteSuccessResetsFailureCount(t *testing.T) {
	base := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := &aud086Store{fakeStore: newFakeStore()}
	store.schedules = []model.TaskSchedule{dueSchedule(1, "* * * * *", "", 0, 2, Slot(base))}

	var dispatches int32
	fail := true
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		if fail {
			return nil, fmt.Errorf("agent unreachable")
		}
		return &sdkv1.StartTaskResponse{TaskId: "run-ok"}, nil
	})
	m := NewManager(store, d)

	// Tick 1: definite dispatch failure -> count 1.
	m.tick(base)
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"])

	// Tick 2: dispatch accepted (run-ok), run has no terminal state yet -> count stays 1, no reset.
	fail = false
	m.tick(base.Add(time.Minute))
	updates = store.updates[1]
	assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"],
		"派发被接受但 run 无终态，不得清零计数")
	require.Equal(t, "run-ok", store.schedules[0].LastRunID, "成功派发须回写 last_run_id（清零回查的依据）")

	// Tick 3: previous run terminal succeeded (definite success) -> count reset.
	m.tick(base.Add(2 * time.Minute))
	updates = store.updates[1]
	assert.Equal(t, 0, updates[len(updates)-1]["consecutive_failures"],
		"确定成功（上次 run 终态 succeeded）必须清零连续失败计数")
	assert.Equal(t, int32(3), atomic.LoadInt32(&dispatches))
	assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)
}

// Existing handling of unknown dispatch results is unchanged: neither counted as failure nor reset.
func TestManager_AUD086_UnknownOutcomeNotCountedAsFailure(t *testing.T) {
	t.Run("non-terminal last run neither counts nor resets", func(t *testing.T) {
		now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
		store := newFakeStore()
		// Previous run still running (LastRunStatus returns non-terminal ""), count 1.
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-pending", 1, 2, Slot(now))}
		NewManager(store, &fakeDispatcher{}).tick(now)

		updates := store.updates[1]
		require.NotEmpty(t, updates)
		assert.Equal(t, 1, updates[len(updates)-1]["consecutive_failures"],
			"终态未知（运行中）不得计为失败，也不得清零")
		assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)
	})

	t.Run("stale claim indeterminate keeps count unchanged", func(t *testing.T) {
		now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
		lease := 60 * time.Second
		store := newFakeStore()
		// Count 1 (threshold 2): previous dispatch failure was counted; the current slot retains a
		// claimed row from a crash; recovery is indeterminate (dispatch result unknown), not a failure.
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 1, 2, Slot(now))}
		store.seedRunLog(model.TaskScheduleRunLog{
			ScheduleID: 1, Slot: Slot(now), Status: model.RunLogClaimed,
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

		// Stale claim resolves to indeterminate, no redispatch (existing ARCH-023 semantics).
		assert.Equal(t, int32(0), atomic.LoadInt32(&dispatches))
		rec := store.runLogs[fmt.Sprintf("1|%s", Slot(now).Format(time.RFC3339))]
		assert.Equal(t, model.RunLogIndeterminate, rec.Status)
		// Unknown outcome does not advance the count (stays 1) nor dead_letter.
		assert.Equal(t, 1, store.schedules[0].ConsecutiveFailures,
			"indeterminate（派发结果未知）不得计为失败")
		assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)
	})
}

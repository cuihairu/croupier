package scheduler

// AUD-028 regression: tasks claim by planned occurrence time, not current minute.
//
// Bug shape: triggerSchedule built the claim key with Slot(now) (processing time).
// Two instances reading the same due record (same next_triggered_at) computed
// different slots across the minute (:59 -> 10:30, :00 -> 10:31), so the
// (schedule_id, slot) unique index could not arbitrate and both dispatched.
//
// Fixed shape: claim slot = Slot(NextTriggeredAt); cross-minute processing still
// claims the same slot, and the unique index rejects the second claim.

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

// TestManager_CrossMinuteClaimOnce covers the core AUD-028 scenario: two instances
// read the same due record (fakeStore never writes back next_triggered_at, so the
// second tick sees the same snapshot); even at 10:30:59 and 10:31:00 it dispatches once.
func TestManager_CrossMinuteClaimOnce(t *testing.T) {
	occurrence := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	// The planned occurrence is exactly the 10:30 slot (in production next_triggered_at is the slot-aligned occurrence).
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, occurrence)}

	var dispatches int32
	d := dispatcherFunc(func(context.Context, *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&dispatches, 1)
		return &sdkv1.StartTaskResponse{TaskId: "run-aud028"}, nil
	})
	m := NewManager(store, d)
	ctx := context.Background()

	// Instance A: 10:30:59 processing this due round.
	m.tick(occurrence.Add(59 * time.Second))
	require.Equal(t, int32(1), atomic.LoadInt32(&dispatches), "第一分钟内必须派发一次")

	// Instance B: 10:31:00 (next minute) processing the same due record.
	m.tick(occurrence.Add(time.Minute))
	require.Equal(t, int32(1), atomic.LoadInt32(&dispatches),
		"AUD-028: 跨分钟处理同一到期记录必须只派发一次（按当前分钟领取会导致双派发）")

	// Both ticks claim the same slot (planned time 10:30) - only one claim record.
	key := fmt.Sprintf("1|%s", Slot(occurrence).Format(time.RFC3339))
	require.Len(t, store.runLogs, 1, "跨分钟处理不得产生第二条领取记录")
	rec := store.runLogs[key]
	assert.Equal(t, model.RunLogDispatched, rec.Status)
	assert.Equal(t, "run-aud028", rec.TaskRunID)

	logged, err := store.HasRunLog(ctx, 1, Slot(occurrence))
	require.NoError(t, err)
	assert.True(t, logged)
}

// TestManager_NilNextTriggeredAtFallsBackToProcessingSlot covers the defensive
// trigger-slot branch: NextTriggeredAt is nil and the fallback must not panic.
func TestManager_NilNextTriggeredAtFallsBackToProcessingSlot(t *testing.T) {
	assert.Equal(t, Slot(time.Now()), triggerSlot(&model.TaskSchedule{}, time.Now()))
	assert.Equal(t, Slot(time.Now()), triggerSlot(nil, time.Now()))
}

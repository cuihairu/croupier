// Coverage targets: Manager's Start/Stop/loop lifecycle, SetInterval/SetNow,
// the tick ListDue error branch, cron dayMatches day/week combinations, and
// Next's five-year scan with no match returning zero.
package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errListStore makes ListDue return an infrastructure error; other behavior inherits fakeStore.
type errListStore struct {
	*fakeStore
	err error
}

func (e *errListStore) ListDue(ctx context.Context, now time.Time, limit int) ([]model.TaskSchedule, error) {
	return nil, e.err
}

func TestManager_SetIntervalAndSetNow(t *testing.T) {
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	m.SetInterval(123 * time.Millisecond)
	assert.Equal(t, 123*time.Millisecond, m.interval)

	fixed := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	m.SetNow(func() time.Time { return fixed })
	assert.Equal(t, fixed, m.nowFn())
}

func TestManager_StopBeforeStartIsNoop(t *testing.T) {
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	// Stop before Start: returns immediately, no panic, no block.
	done := make(chan struct{})
	go func() {
		m.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop before Start blocked")
	}
	// Stop still allows Start (stoppedCh's not-closed semantics are decided by the first Start).
	m.Start()
	m.Stop()
}

func TestManager_StartStopLifecycle(t *testing.T) {
	now := time.Date(2026, 9, 1, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(7, "30 10 * * *", "", 0, 5, Slot(now))}

	dispatched := make(chan *sdkv1.InvokeRequest, 1)
	var calls int32
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		atomic.AddInt32(&calls, 1)
		select {
		case dispatched <- req:
		default:
		}
		return &sdkv1.StartTaskResponse{TaskId: "run-7"}, nil
	})

	m := NewManager(store, d)
	m.SetInterval(2 * time.Millisecond)
	m.SetNow(func() time.Time { return now })

	m.Start()
	// Repeated Start is idempotent: no second loop (one Stop exits it).
	m.Start()

	select {
	case req := <-dispatched:
		assert.Equal(t, "player.cleanup", req.FunctionId)
		assert.Equal(t, "7", req.Metadata["scheduleId"])
	case <-time.After(3 * time.Second):
		t.Fatal("scheduler loop never dispatched the due schedule")
	}

	m.Stop()
	// After Stop returns the loop goroutine has exited; a brief window confirms no more dispatch.
	base := atomic.LoadInt32(&calls)
	time.Sleep(20 * time.Millisecond)
	assert.Equal(t, base, atomic.LoadInt32(&calls), "no dispatch should happen after Stop")
}

func TestManager_TickListDueError(t *testing.T) {
	m := NewManager(&errListStore{fakeStore: newFakeStore(), err: errors.New("db down")}, &fakeDispatcher{})
	// ListDue failure: logs and returns safely, no panic.
	assert.NotPanics(t, func() {
		m.tick(time.Date(2026, 9, 1, 10, 30, 0, 0, time.UTC))
	})
}

func TestDayMatches_BranchMatrix(t *testing.T) {
	// 2026-08-26 is Wednesday (weekday=3), the 26th.
	wednesday := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	thursday := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		expr  string
		at    time.Time
		match bool
		desc  string
	}{
		{"0 0 * * *", wednesday, true, "both stars hit"},
		{"0 0 * * 3", wednesday, true, "day star, dow hit"},
		// dayStar is fixed to (1<<32)-2 (bits 1..31): "day * dow 3" matches
		// Wednesdays only under standard cron semantics, not Thursdays.
		{"0 0 * * 3", thursday, false, "day star, dow miss (fixed: wed only)"},
		{"0 0 26 * *", wednesday, true, "dow star, day hit"},
		{"0 0 26 * *", thursday, false, "dow star, day miss"},
		{"0 0 26 * 3", wednesday, true, "both restricted, OR hit"},
		{"0 0 25 * 4", wednesday, false, "both restricted, OR miss"},
		{"0 0 25 * 3", wednesday, true, "both restricted, dow-only hit"},
		{"0 0 26 * 4", wednesday, true, "both restricted, day-only hit"},
	}
	for _, tc := range cases {
		spec, err := ParseCron(tc.expr)
		require.NoError(t, err, tc.expr)
		assert.Equal(t, tc.match, spec.Matches(tc.at), "%s (%s) vs %s", tc.expr, tc.desc, tc.at)
	}
}

func TestCronNext_NoMatchWithinFiveYearsReturnsZero(t *testing.T) {
	// February 30 never exists: no match in the five-year scan window, returns zero.
	spec, err := ParseCron("0 0 30 2 *")
	require.NoError(t, err)
	next := spec.Next(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	assert.True(t, next.IsZero(), "expected zero time for impossible spec, got %s", next)
}

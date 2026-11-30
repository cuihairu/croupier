package server

// ARCH-018 D3 watchdog reaper tests: runTaskWatchdog firing, nil reaper no-op,
// taskWatchdogLoop ticker scheduling branch, watchdogIntervalFor clamping.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/tasks"
	"github.com/stretchr/testify/require"
)

type mockTaskReaper struct {
	calls   int32 // atomic
	rows    int64
	budget  time.Duration
	status  string
	message string
}

func (m *mockTaskReaper) ReapStale(ctx context.Context, budget time.Duration, status, message string) (int64, error) {
	atomic.AddInt32(&m.calls, 1)
	m.budget = budget
	m.status = status
	m.message = message
	return m.rows, nil
}

func TestControlService_RunTaskWatchdog_Fires(t *testing.T) {
	svc := newTestControlService()
	reaper := &mockTaskReaper{rows: 2}
	svc.SetTaskReaper(reaper, 4*time.Second)

	svc.runTaskWatchdog()

	require.EqualValues(t, 1, atomic.LoadInt32(&reaper.calls))
	require.Equal(t, 4*time.Second, reaper.budget)
	require.Equal(t, string(tasks.StatusTimedOut), reaper.status)
	require.Equal(t, "no event past watchdog budget; execution state unknown", reaper.message)
	// SetTaskReaper derives the reap interval synchronously.
	require.Equal(t, 2*time.Second, svc.watchdogInterval)
}

func TestControlService_RunTaskWatchdog_NoReaper(t *testing.T) {
	svc := newTestControlService()
	// nil reaper: no-op, no panic (the background loop only starts when a reaper is wired).
	require.NotPanics(t, func() { svc.runTaskWatchdog() })
}

func TestControlService_TaskWatchdogLoop_TickFires(t *testing.T) {
	// Lower the clamp floor to 1ms so budget 4ms -> interval 2ms ticks fast.
	origMin := watchdogIntervalMin
	watchdogIntervalMin = time.Millisecond
	t.Cleanup(func() { watchdogIntervalMin = origMin })

	svc := newTestControlService()
	reaper := &mockTaskReaper{}
	svc.SetTaskReaper(reaper, 4*time.Millisecond)
	require.Equal(t, 2*time.Millisecond, svc.watchdogInterval)

	done := make(chan struct{})
	go func() {
		svc.taskWatchdogLoop()
		close(done)
	}()

	waitLoopCond(t, func() bool { return atomic.LoadInt32(&reaper.calls) >= 1 })

	svc.cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("taskWatchdogLoop did not exit after cancel")
	}
	require.Equal(t, string(tasks.StatusTimedOut), reaper.status)
}

func TestWatchdogIntervalFor_Clamps(t *testing.T) {
	require.Equal(t, 2*time.Second, watchdogIntervalFor(4*time.Second))
	require.Equal(t, watchdogIntervalMin, watchdogIntervalFor(time.Millisecond))
	require.Equal(t, watchdogIntervalMax, watchdogIntervalFor(10*time.Minute))
	require.Equal(t, watchdogIntervalMax, watchdogIntervalFor(0))
	require.Equal(t, watchdogIntervalMax, watchdogIntervalFor(-time.Second))
}

// Finding 7: SetTaskReaper writes watchdogBudget/watchdogInterval under the write lock, while
// runTaskWatchdog and taskWatchdogLoop previously read them unlocked. The "must be called before
// StartBackgroundTasks" rule dodges a live race via happens-before, but there was no sync contract;
// the fix adds RLock on reads, aligning with the write lock (race detector clean).
func TestControlService_WatchdogFields_RaceFreeRead(t *testing.T) {
	svc := newTestControlService()
	reaper := &mockTaskReaper{rows: 1}
	svc.SetTaskReaper(reaper, 4*time.Second)

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Loop reads (equivalent to the field reads done by background taskWatchdogLoop/runTaskWatchdog).
		for i := 0; i < 1000; i++ {
			svc.mu.RLock()
			_ = svc.watchdogBudget
			_ = svc.watchdogInterval
			_ = svc.taskReaper
			svc.mu.RUnlock()
			svc.runTaskWatchdog()
		}
	}()
	// Concurrent writes (equivalent to SetTaskReaper being called at runtime).
	for i := 0; i < 100; i++ {
		svc.SetTaskReaper(reaper, time.Duration(i%10)*time.Second+time.Second)
	}
	<-done
	require.EqualValues(t, 1000, atomic.LoadInt32(&reaper.calls))
}

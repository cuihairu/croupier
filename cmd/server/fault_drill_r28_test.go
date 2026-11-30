// ARCH-017 shutdown wind-down fault drill: inject a stuck scheduler tick (the
// R30-07 scenario — the tick drives library calls with context.Background and
// does not observe stopCh while stuck), verified through the real shutdown
// entry (SIGINT → runServer graceful shutdown sequence):
//
//  1. Overall deadline: both the shutdown sequence and runServer's defer
//     fallback return with bounds — a stuck scheduler does not drag the
//     process down (old behavior: after the outer 30s return, the unbounded
//     defer StopScheduler still ran, ultimately waiting forever).
//  2. Pool close ordering: shutdownDone is closed only after svcCtx.Close()
//     (flush with an audit trail + release the pool) — runServer returning
//     normally (not the "timed out, forcing exit" forced path) proves the pool
//     close has progressed, rather than assuming resources are released just
//     because a timeout was logged.
//  3. Resource release: the HTTP and control TCP listeners no longer accept
//     connections after return (sockets closed).
//
// Honest boundary: the stuck tick's goroutine stays alive until block is
// released (reclaimed at process exit); this drill does not assert that it
// "has terminated", only that the shutdown entry is not dragged down by it and
// the pool close still progresses.
package main

import (
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	scheduler "github.com/cuihairu/croupier/internal/tasks/scheduler"
	"github.com/stretchr/testify/require"
)

func TestDrill_BlockedScheduler_ShutdownBoundedAndCloseRuns(t *testing.T) {
	// injection: stuck tick + short scan interval (the first tick sticks) +
	// a 1s Stop bound (default 5s, shortened to keep drill duration down; the
	// "timeout returns, never wait forever" semantics is still verified).
	entered := make(chan struct{}, 1)
	block := make(chan struct{})
	oldHook := drillSchedulerHook
	drillSchedulerHook = func(mgr *scheduler.Manager) {
		mgr.SetTickHook(func() {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-block
		})
		mgr.SetStopTimeout(time.Second)
		mgr.SetInterval(5 * time.Millisecond)
	}
	t.Cleanup(func() {
		drillSchedulerHook = oldHook
		close(block) // release the stuck tick: the loop exits, no goroutine leaks across tests
	})

	s := drillBoot(t)

	// wait for the first tick to enter the stuck point (the loop is parked
	// inside the tick and does not observe stopCh).
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("scheduler tick did not enter the blocked hook")
	}

	// the real shutdown entry under a stuck scheduler.
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGINT))
	start := time.Now()
	require.NoError(t, s.waitExit(t, 30*time.Second),
		"runServer must return cleanly under a blocked scheduler (defer StopScheduler bounded)")
	require.Less(t, time.Since(start), 30*time.Second,
		"shutdown exceeded the outer 30s budget")

	// resource release: the HTTP and control listeners no longer accept
	// connections (sockets closed).
	require.Eventually(t, func() bool {
		_, err := net.DialTimeout("tcp", strings.TrimPrefix(s.base, "http://"), 200*time.Millisecond)
		return err != nil
	}, 3*time.Second, 100*time.Millisecond, "HTTP listener still accepting after shutdown")
	require.Eventually(t, func() bool {
		_, err := net.DialTimeout("tcp", s.ctrlAddr, 200*time.Millisecond)
		return err != nil
	}, 3*time.Second, 100*time.Millisecond, "control listener still accepting after shutdown")
}

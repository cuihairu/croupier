// Regression test (internal flaw found in capability matrix batch F): monitorProcess's AutoRestart retry
// delay used to time.Sleep while holding the p.mu write lock -- during the RestartDelay window, state readers such as ListProcesses/
// GetProcess were all blocked for the full delay. After the fix, the delay is awaited outside the lock and can be
// interrupted by stopCh: this test waits for the state machine to enter BACKOFF (the monitor must then be in an out-of-lock select
// wait), then samples p.mu -- between waitDone closing and the BACKOFF transition the monitor still takes the lock twice briefly
// (explicit-stop check / state transition), so a single TryLock at the moment waitDone closes would race with
// those (false red observed under heavy full-package load).
package agent

import (
	"context"
	"os"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestOpsServerMonitorProcess_RestartDelayOutsideLock(t *testing.T) {
	if os.Getenv("CROUPIER_V9_SKIP_SLOW") != "" {
		t.Skip("slow test skipped by env")
	}
	s := newTestOpsServer(t, &OpsConfig{
		Enabled:      true,
		AllowRestart: true,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"boom": {Command: "false", AutoRestart: true, RestartDelay: 3 * time.Second},
		},
	}, "a", "v", nil)

	_, err := s.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "boom"})
	require.NoError(t, err)

	s.mu.RLock()
	p := s.processes["boom"]
	s.mu.RUnlock()
	require.NotNil(t, p)

	// `false` exits immediately; wait for the state machine to move into BACKOFF (the start of the delay window, when the monitor must
	// be in an out-of-lock select with no p.mu holder) before sampling TryLock -- the old code
	// held the lock and slept for the entire RestartDelay before the BACKOFF transition, so the state never reached BACKOFF,
	// so this test still fails by timeout, preserving the regression exposure.
	deadline := time.Now().Add(10 * time.Second)
	for {
		p.mu.RLock()
		st := p.state
		p.mu.RUnlock()
		if st == opsv1.ProcessState_PROCESS_STATE_BACKOFF {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("process never reached BACKOFF (last state %v)", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.True(t, p.mu.TryLock(), "p.mu must be free during the restart delay (lock-sleep regression)")
	p.mu.Unlock()

	// State readers can return normally during the delay window (before the fix they were blocked for the full 3s RestartDelay).
	procs, err := s.ListProcesses(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.Len(t, procs.Processes, 1)

	// stopCh interrupts the remaining delay: stopProcess itself does not change state (the StopProcess handler/
	// Stop loop sets STOPPED), so we do the same here before verifying the interruption -- if the monitor
	// takes the stopCh branch it clears nextRestartAt under the lock; if not woken, it waits the full 3s and takes the
	// time.After branch, where it sees STOPPED and returns directly with nextRestartAt still
	// non-nil. Therefore polling until nextRestartAt becomes nil is deterministic evidence that "the monitor was woken by stopCh",
	// replacing the old 3.5s wall-clock wait (a source of runtime cost and slow-CI flakiness).
	s.stopProcess(p)
	p.mu.Lock()
	p.state = opsv1.ProcessState_PROCESS_STATE_STOPPED
	p.mu.Unlock()
	deadline = time.Now().Add(5 * time.Second)
	for {
		p.mu.RLock()
		cleared := p.nextRestartAt == nil
		p.mu.RUnlock()
		if cleared {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("monitor was not woken by stopCh (nextRestartAt still set)")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.mu.RLock()
	restarts := p.restarts
	p.mu.RUnlock()
	assert.Equal(t, int32(1), restarts, "stopped process must not be restarted after the delay elapses")
}

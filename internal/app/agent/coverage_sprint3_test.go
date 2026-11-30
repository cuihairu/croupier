// Coverage-sprint supplemental cases:
//   - sysinfo.go: systemdDetectPath injection covers the non-systemd branch ("unknown")
//   - ops_server.go: stopProcessWaitTimeout injection + waitDone with no closer
//     covers the wait-timeout branch
//   - upstream.go: stopAndResetTimer drain mode covers both the fired and not-fired branches
package agent

import (
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetectLinuxServiceManager_PathInjected(t *testing.T) {
	orig := systemdDetectPath
	defer func() { systemdDetectPath = orig }()

	// Point at a nonexistent path -> take the "unknown" branch.
	systemdDetectPath = t.TempDir() + "/no-such-systemd"
	assert.Equal(t, "unknown", detectLinuxServiceManager())

	// Point at a directory that really exists -> restore the "systemd" verdict, proving the detection logic itself is intact.
	systemdDetectPath = t.TempDir()
	assert.Equal(t, "systemd", detectLinuxServiceManager())
}

func TestStopProcess_WaitDoneTimeoutBranch(t *testing.T) {
	orig := stopProcessWaitTimeout
	defer func() { stopProcessWaitTimeout = orig }()
	stopProcessWaitTimeout = 20 * time.Millisecond

	// Construct a genuinely live managed process that nobody reaps (no monitorProcess,
	// waitDone is never closed): after Kill, stopProcess can only take the wait-timeout branch.
	cmd := exec.Command("sleep", "5")
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Wait() }()

	p := &managedProcess{
		name:     "orphan-sleeper",
		cmd:      cmd,
		waitDone: make(chan struct{}), // nobody closes it
	}
	s := NewOpsServer(nil, "agent-stop-timeout", "1.0.0", nil)

	start := time.Now()
	s.stopProcess(p)
	elapsed := time.Since(start)

	// The timeout branch is in effect: it must not return immediately (waitDone is open), nor wait the full default 5s.
	assert.GreaterOrEqual(t, elapsed, 20*time.Millisecond, "must have waited the injected timeout")
	assert.Less(t, elapsed, 3*time.Second, "must not wait the default 5s timeout")
}

func TestStopAndResetTimer_FiredTimer(t *testing.T) {
	// The timer has fired but its value has not been consumed: Stop() returns false, the drain branch clears the stale value,
	// so timer.C must not carry a value in the short window after Reset.
	timer := time.NewTimer(time.Millisecond)
	time.Sleep(20 * time.Millisecond) // make sure it fires

	stopAndResetTimer(timer, 10*time.Second)

	select {
	case <-timer.C:
		t.Fatal("stale fired value must be drained before Reset")
	default:
	}
}

func TestStopAndResetTimer_ActiveTimer(t *testing.T) {
	// The timer has not fired: Stop() returns true (no drain), and after Reset the value is readable when the new period elapses.
	timer := time.NewTimer(time.Minute)

	stopAndResetTimer(timer, 10*time.Millisecond)

	select {
	case <-timer.C:
	case <-time.After(2 * time.Second):
		t.Fatal("reset timer must fire after the new duration")
	}
}

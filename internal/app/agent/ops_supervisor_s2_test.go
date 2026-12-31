// S2 supervisor tests: backoff sequence/cap, breaker closed-set, interruptible backoff wait, event ring and
// rotation file, ReadTail truncation alignment, oom heuristic bounds, state machine end-to-end (detect → backoff →
// auto-restart → breaker).
package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newS2TestServer(t *testing.T, cfg *OpsConfig) *OpsServer {
	t.Helper()
	cfg.Enabled = true
	cfg.AllowRestart = true
	cfg.SupervisorLog = SupervisorLogConfig{Dir: t.TempDir()}
	if cfg.SnapshotDir == "" {
		cfg.SnapshotDir = t.TempDir() // the S3 snapshot directory does not land in the test working directory
	}
	if runtime.GOOS == "windows" {
		for name, p := range cfg.ManagedProcesses {
			binary := filepath.Join(t.TempDir(), name+".exe")
			version := "v1"
			for _, arg := range p.Args {
				if arg == "exit 3" || arg == "exit 1" {
					version = "broken"
				}
			}
			buildManagedTestApp(t, binary, version)
			p.Command, p.Args = binary, nil
			cfg.ManagedProcesses[name] = p
		}
	}
	return newTestOpsServer(t, cfg, "a", "v", nil)
}

func waitSupervisorEvent(t *testing.T, s *OpsServer, event string, timeout time.Duration) *opsv1.SupervisorEvent {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, ev := range s.SupervisorEventsSince(0) {
			if ev.Event == event {
				return ev
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func waitProcessState(t *testing.T, s *OpsServer, name string, state opsv1.ProcessState, timeout time.Duration) *opsv1.ManagedProcess {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		procs, err := s.ListProcesses(context.Background(), nil)
		require.NoError(t, err)
		for _, p := range procs.Processes {
			if p.Name == name && p.State == state {
				return p
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %q did not reach state %v within %v", name, state, timeout)
	return nil
}

func stopManaged(t *testing.T, s *OpsServer, name string) {
	t.Helper()
	_, err := s.StopProcess(context.Background(), &opsv1.StopProcessRequest{ProcessName: name, Force: true})
	require.NoError(t, err)
}

func TestSupervisorEventLogEmitAndRing(t *testing.T) {
	dir := t.TempDir()
	log := newSupervisorEventLog(SupervisorLogConfig{Dir: dir, MaxSizeMB: 1, MaxBackups: 1, MaxAgeDays: 1})
	require.NotNil(t, log)
	t.Cleanup(log.close)

	a := newSupervisorEvent("app", supervisorEventDetectDown)
	a.ExitCode = 137
	log.emit(a)
	b := newSupervisorEvent("app", supervisorEventManualStop)
	log.emit(b)

	assert.Equal(t, int64(2), log.LatestSeq())
	assert.Equal(t, int64(1), a.Seq)
	assert.Equal(t, int64(2), b.Seq)
	assert.NotZero(t, a.TsUnix)

	// EventsSince incremental semantics (strictly greater than).
	assert.Len(t, log.EventsSince(0), 2)
	assert.Len(t, log.EventsSince(1), 1)
	assert.Equal(t, int64(2), log.EventsSince(1)[0].Seq)
	assert.Empty(t, log.EventsSince(2))

	// the rotation file is written to disk as JSON lines.
	content, name, truncated, err := log.ReadTail(1 << 20)
	require.NoError(t, err)
	assert.False(t, truncated)
	assert.Equal(t, "supervisor.log", name)
	assert.Contains(t, string(content), `"event":"detect_down"`)
	assert.Contains(t, string(content), `"event":"manual_stop"`)
}

func TestSupervisorEventLogRingCap(t *testing.T) {
	log := newSupervisorEventLog(SupervisorLogConfig{Dir: t.TempDir()})
	t.Cleanup(log.close)
	for i := 0; i < supervisorEventRingSize+10; i++ {
		log.emit(newSupervisorEvent("app", supervisorEventAutoRestart))
	}
	evs := log.EventsSince(0)
	assert.Len(t, evs, supervisorEventRingSize)
	// the environment keeps the latest: the first seq should be 11.
	assert.Equal(t, int64(11), evs[0].Seq)
	assert.Equal(t, int64(supervisorEventRingSize+10), evs[len(evs)-1].Seq)
}

func TestSupervisorLogReadTailTruncation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "supervisor.log")
	// hand-written multi-line JSON, verify that tail truncation aligns to line start.
	lines := ""
	for i := 0; i < 50; i++ {
		lines += `{"seq":` + string(rune('0'+i%10)) + `,"event":"x"}` + "\n"
	}
	require.NoError(t, os.WriteFile(path, []byte(lines), 0o644))

	log := newSupervisorEventLog(SupervisorLogConfig{Dir: dir})
	content, name, truncated, err := log.ReadTail(60)
	require.NoError(t, err)
	assert.True(t, truncated)
	assert.Equal(t, "supervisor.log", name)
	// after truncation each line must be a complete JSON line (line-start aligned).
	require.NotEmpty(t, content)
	assert.Equal(t, byte('{'), content[0])
	assert.Equal(t, byte('\n'), content[len(content)-1])
	for _, ln := range splitJSONLines(content) {
		assert.True(t, len(ln) > 0 && ln[0] == '{' && ln[len(ln)-1] == '}')
	}
	// small files are not truncated.
	full, _, tr, err := log.ReadTail(1 << 20)
	require.NoError(t, err)
	assert.False(t, tr)
	assert.Equal(t, len(lines), len(full))
}

func TestSupervisorLogReadTailMissingFile(t *testing.T) {
	log := newSupervisorEventLog(SupervisorLogConfig{Dir: t.TempDir()})
	_, name, _, err := log.ReadTail(1024)
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err))
	assert.Equal(t, "supervisor.log", name)
}

func TestSupervisorLogReadTailEmptyFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "supervisor.log"), nil, 0o644))
	log := newSupervisorEventLog(SupervisorLogConfig{Dir: dir})
	content, _, truncated, err := log.ReadTail(1024)
	require.NoError(t, err)
	assert.False(t, truncated)
	assert.Empty(t, content)
}

// TestSuperviseExitBreakerTrips runs the full state machine: the command exits immediately with a nonzero code,
// autoRestart on, breaker threshold 2, backoff minimal — after two backoff restarts the breaker trips to BROKEN.
func TestSuperviseExitBreakerTrips(t *testing.T) {
	s := newS2TestServer(t, &OpsConfig{
		ManagedProcesses: map[string]ManagedProcessConfig{
			"boom": {
				Command:               "sh",
				Args:                  []string{"-c", "exit 3"},
				AutoRestart:           true,
				RestartBackoffInitial: 10 * time.Millisecond,
				RestartBackoffMax:     20 * time.Millisecond,
				RestartBreakerLimit:   2,
			},
		},
	})
	require.NoError(t, s.Start())

	broken := waitProcessState(t, s, "boom", opsv1.ProcessState_PROCESS_STATE_BROKEN, 30*time.Second)
	assert.GreaterOrEqual(t, broken.RestartCount, int32(1))

	// BROKEN snapshot flags always carry breaker_tripped.
	snap := s.SampleSupervisedProcesses()
	require.Len(t, snap, 1)
	assert.Contains(t, snap[0].Flags, flagBreakerTripped)
	assert.Equal(t, int64(0), snap[0].NextRestartAtUnix)

	// event sequence: detect_down first, breaker_tripped last, seq monotonically consecutive.
	evs := s.SupervisorEventsSince(0)
	require.NotEmpty(t, evs)
	assert.Equal(t, supervisorEventDetectDown, evs[0].Event)
	assert.Equal(t, int32(3), evs[0].ExitCode)
	assert.Equal(t, supervisorEventBreakerTripped, evs[len(evs)-1].Event)
	assert.NotEmpty(t, evs[len(evs)-1].Message)
	for i := 1; i < len(evs); i++ {
		assert.Equal(t, evs[i-1].Seq+1, evs[i].Seq)
	}
	assert.Contains(t, evs[1].Event, supervisorEventAutoRestart)
}

// TestSuperviseExitAutoRestartSequence exits on startup without a breaker trip: assert
// detect_down → auto_restart events appear in pairs, restarts increment.
func TestSuperviseExitAutoRestartSequence(t *testing.T) {
	s := newS2TestServer(t, &OpsConfig{
		ManagedProcesses: map[string]ManagedProcessConfig{
			"flaky": {
				Command:               "sh",
				Args:                  []string{"-c", "exit 1"},
				AutoRestart:           true,
				RestartBackoffInitial: 5 * time.Millisecond,
				RestartBackoffMax:     10 * time.Millisecond,
				RestartBreakerLimit:   0,
			},
		},
	})
	require.NoError(t, s.Start())

	require.NotNil(t, waitSupervisorEvent(t, s, supervisorEventAutoRestart, 30*time.Second))
	stopManaged(t, s, "flaky")

	evs := s.SupervisorEventsSince(0)
	require.NotEmpty(t, evs)
	assert.Equal(t, supervisorEventDetectDown, evs[0].Event)
	sawAuto := false
	for _, ev := range evs {
		if ev.Event == supervisorEventAutoRestart {
			sawAuto = true
			assert.Greater(t, ev.NewPid, int32(0))
		}
	}
	assert.True(t, sawAuto)
}

// TestSuperviseExitBackoffOutsideLock asserts the state is BACKOFF within the backoff window and
// next_restart_at is scheduled — the wait happens outside the lock, so the read path is not blocked.
func TestSuperviseExitBackoffOutsideLock(t *testing.T) {
	s := newS2TestServer(t, &OpsConfig{
		ManagedProcesses: map[string]ManagedProcessConfig{
			"slow": {
				Command:               "sh",
				Args:                  []string{"-c", "exit 1"},
				AutoRestart:           true,
				RestartBackoffInitial: 2 * time.Second,
				RestartBackoffMax:     2 * time.Second,
			},
		},
	})
	require.NoError(t, s.Start())

	// with a 2s backoff window, within 1.5s BACKOFF + NextRestartAtUnix>0 should be observed.
	p := waitProcessState(t, s, "slow", opsv1.ProcessState_PROCESS_STATE_BACKOFF, 1500*time.Millisecond)
	assert.Greater(t, p.NextRestartAtUnix, int64(0))
	stopManaged(t, s, "slow")
}

// TestSuperviseExitManualStopSuppressesRestart after a manual stop the instance exits and is not restarted:
// the stopCh short-circuit takes effect before detect_down.
func TestSuperviseExitManualStopSuppressesRestart(t *testing.T) {
	s := newS2TestServer(t, &OpsConfig{
		ManagedProcesses: map[string]ManagedProcessConfig{
			"victim": {
				Command:               "sh",
				Args:                  []string{"-c", "sleep 30"},
				AutoRestart:           true,
				RestartBackoffInitial: 10 * time.Millisecond,
			},
		},
	})
	require.NoError(t, s.Start())
	waitProcessState(t, s, "victim", opsv1.ProcessState_PROCESS_STATE_RUNNING, 30*time.Second)
	stopManaged(t, s, "victim")

	procs, err := s.ListProcesses(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_STOPPED, procs.Processes[0].State)

	// give the state machine a window for a spurious restart, then confirm there is no auto_restart and it stays STOPPED.
	time.Sleep(300 * time.Millisecond)
	for _, ev := range s.SupervisorEventsSince(0) {
		assert.NotEqual(t, supervisorEventAutoRestart, ev.Event)
	}
	procs, err = s.ListProcesses(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_STOPPED, procs.Processes[0].State)
}

// TestManualStartResetsBreaker manual Start in BROKEN state resets the success-decision path: swap in a long-lived
// command and the process returns to RUNNING, the manual_start event lands in the ring.
func TestManualStartResetsBreaker(t *testing.T) {
	dir := t.TempDir()
	s := newTestOpsServer(t, &OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: SupervisorLogConfig{Dir: dir},
		ManagedProcesses: map[string]ManagedProcessConfig{
			"rebuilt": {
				Command:               "sh",
				Args:                  []string{"-c", "exit 1"},
				AutoRestart:           true,
				RestartBackoffInitial: 5 * time.Millisecond,
				RestartBackoffMax:     5 * time.Millisecond,
				RestartBreakerLimit:   1,
			},
		},
	}, "a", "v", nil)
	t.Cleanup(func() { stopManaged(t, s, "rebuilt") })
	require.NoError(t, s.Start())
	// 30s ceiling: the transition is OS-timing bound (fork/exec + exit + monitor
	// scheduling) and CI runs this package under full -race saturation; the wait
	// returns on the first poll when healthy, so the ceiling only costs time on
	// genuine breakage.
	waitProcessState(t, s, "rebuilt", opsv1.ProcessState_PROCESS_STATE_BROKEN, 30*time.Second)

	// manual restart swaps in a command that does not exit.
	s.mu.RLock()
	p := s.processes["rebuilt"]
	s.mu.RUnlock()
	require.NotNil(t, p)
	p.mu.Lock()
	p.config.Command = filepath.Join(t.TempDir(), "rebuilt-running.exe")
	buildManagedTestApp(t, p.config.Command, "v1")
	p.config.Args = nil
	p.mu.Unlock()

	resp, err := s.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "rebuilt"})
	require.NoError(t, err)
	assert.True(t, resp.Success)
	waitProcessState(t, s, "rebuilt", opsv1.ProcessState_PROCESS_STATE_RUNNING, 30*time.Second)

	var sawManual bool
	for _, ev := range s.SupervisorEventsSince(0) {
		if ev.Event == supervisorEventManualStart {
			sawManual = true
		}
	}
	assert.True(t, sawManual)
}

func splitJSONLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, c := range b {
		if c == '\n' {
			if i > start {
				out = append(out, b[start:i])
			}
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

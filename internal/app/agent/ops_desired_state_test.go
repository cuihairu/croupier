package agent

// Desired-state persistence cases (§10.3, first block of the management-state face): operator
// manual start/stop intents survive agent restarts, boot auto-start no longer mis-starts
// processes that were deliberately stopped, and with no record behavior keeps zero drift from existing semantics.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func desiredTestDir(t *testing.T) SupervisorLogConfig {
	t.Helper()
	return SupervisorLogConfig{Dir: t.TempDir()}
}

func TestDesiredStateStorePersistsAndReloads(t *testing.T) {
	cfg := desiredTestDir(t)

	s1 := newDesiredStateStore(cfg)
	_, ok := s1.Running("sleeper")
	assert.False(t, ok, "no record yet: ok must be false (treated as running)")

	s1.SetRunning("sleeper", false)
	s1.SetRunning("worker", true)

	// A new instance (simulating an agent restart) reads the same intents back from disk.
	s2 := newDesiredStateStore(cfg)
	running, ok := s2.Running("sleeper")
	require.True(t, ok)
	assert.False(t, running)
	running, ok = s2.Running("worker")
	require.True(t, ok)
	assert.True(t, running)
	_, ok = s2.Running("unknown")
	assert.False(t, ok)
}

func TestDesiredStateStoreCorruptFileFailsOpen(t *testing.T) {
	cfg := desiredTestDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Dir, desiredStateFile),
		[]byte(`{not-json`), 0o644))

	s := newDesiredStateStore(cfg)
	_, ok := s.Running("sleeper")
	assert.False(t, ok, "corrupted file must fail open to the empty map")

	// A subsequent write overwrites the corrupted file.
	s.SetRunning("sleeper", false)
	s2 := newDesiredStateStore(cfg)
	running, ok := s2.Running("sleeper")
	require.True(t, ok)
	assert.False(t, running)
}

func TestBootStartsAutoRestartProcessWithoutRecord(t *testing.T) {
	// Regression: with no desired record, AutoRestart=true still boot-starts (zero drift from existing semantics).
	cfg := desiredTestDir(t)
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: cfg,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sleeper": {Command: "sleep", Args: []string{"30"}, AutoRestart: true},
		},
	}, "agent-desired-boot", "test", nil)
	defer s.Stop()

	require.NoError(t, s.Start())
	p := s.processes["sleeper"]
	require.NotNil(t, p)
	p.mu.RLock()
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_RUNNING, p.state)
	p.mu.RUnlock()
}

func TestBootSkipsOperatorStoppedProcess(t *testing.T) {
	cfg := desiredTestDir(t)

	// First agent generation: boot-start → operator manual stop (desired stopped persisted to disk).
	first := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: cfg,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sleeper": {Command: "sleep", Args: []string{"30"}, AutoRestart: true},
		},
	}, "agent-desired-1", "test", nil)
	require.NoError(t, first.Start())
	_, err := first.StopProcess(context.Background(), &opsv1.StopProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)
	first.Stop()

	// Second agent generation (restarted on the same dir): boot auto-start must not mis-start the operator-stopped process.
	second := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: cfg,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sleeper": {Command: "sleep", Args: []string{"30"}, AutoRestart: true},
		},
	}, "agent-desired-2", "test", nil)
	defer second.Stop()
	require.NoError(t, second.Start())
	p := second.processes["sleeper"]
	if p != nil {
		p.mu.RLock()
		state := p.state
		p.mu.RUnlock()
		assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_STOPPED, state,
			"operator-stopped process must stay stopped across agent restarts")
	}

	// Manual start restores the desired running state: the third agent generation boot-starts again.
	_, err = second.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)
	second.Stop()

	third := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: cfg,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sleeper": {Command: "sleep", Args: []string{"30"}, AutoRestart: true},
		},
	}, "agent-desired-3", "test", nil)
	defer third.Stop()
	require.NoError(t, third.Start())
	p3 := third.processes["sleeper"]
	require.NotNil(t, p3, "desired-running process must boot-start again")
	p3.mu.RLock()
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_RUNNING, p3.state)
	p3.mu.RUnlock()
}

func TestRestartProcessRestoresDesiredRunning(t *testing.T) {
	cfg := desiredTestDir(t)
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: cfg,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sleeper": {Command: "sleep", Args: []string{"30"}, AutoRestart: true},
		},
	}, "agent-desired-restart", "test", nil)
	defer s.Stop()
	require.NoError(t, s.Start())

	// Stop → desired stopped; restart → desired back to running.
	_, err := s.StopProcess(context.Background(), &opsv1.StopProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)
	_, err = s.RestartProcess(context.Background(), &opsv1.RestartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)

	running, ok := s.desired.Running("sleeper")
	require.True(t, ok)
	assert.True(t, running, "manual restart is an explicit running intent")
}

func TestBootSkipsAutoRestartFalseRegardlessOfDesired(t *testing.T) {
	// AutoRestart=false never boot-starts — desired state only governs the auto-start face, it does not widen the semantics.
	cfg := desiredTestDir(t)
	newDesiredStateStore(cfg).SetRunning("sleeper", true)

	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: cfg,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sleeper": {Command: "sleep", Args: []string{"30"}},
		},
	}, "agent-desired-norestart", "test", nil)
	defer s.Stop()
	require.NoError(t, s.Start())
	p := s.processes["sleeper"]
	assert.Nil(t, p, "AutoRestart=false must never boot-start")
}

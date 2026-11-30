package agent

// Schedule pause tests (agent-supervisor-design §10.2 pause and resume; the paused object is the schedule):
// cron is frozen during a maintenance window (the process running state is untouched), the pause intent survives agent restarts, and after resume
// the next matching slot fires as usual (no catch-up, crond semantics); pause/resume each leave one event, and the snapshot
// carries the pause state for the panel to render.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchedulePauseStorePersistsAndReloads(t *testing.T) {
	cfg := desiredTestDir(t)

	s1 := newSchedulePauseStore(cfg)
	_, ok := s1.Paused("sleeper")
	assert.False(t, ok, "no record yet: ok must be false (treated as not paused)")

	s1.SetPaused("sleeper", true)
	s1.SetPaused("worker", false)

	// A new instance (simulating an agent restart) reads back the same pause state from disk.
	s2 := newSchedulePauseStore(cfg)
	paused, ok := s2.Paused("sleeper")
	require.True(t, ok)
	assert.True(t, paused)
	paused, ok = s2.Paused("worker")
	require.True(t, ok)
	assert.False(t, paused)
	_, ok = s2.Paused("unknown")
	assert.False(t, ok)
}

func TestSchedulePauseStoreCorruptFileFailsOpen(t *testing.T) {
	cfg := desiredTestDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Dir, schedulePauseStateFile),
		[]byte(`{not-json`), 0o644))

	s := newSchedulePauseStore(cfg)
	_, ok := s.Paused("sleeper")
	assert.False(t, ok, "corrupted file must fail open to the empty map")

	// A later write overwrites the corrupt file.
	s.SetPaused("sleeper", true)
	s2 := newSchedulePauseStore(cfg)
	paused, ok := s2.Paused("sleeper")
	require.True(t, ok)
	assert.True(t, paused)
}

func TestSetSchedulePauseGateRejectsWhenDisabled(t *testing.T) {
	newSrv := func(enabled, allowRestart bool) *OpsServer {
		return NewOpsServer(&OpsConfig{
			Enabled:       enabled,
			AllowRestart:  allowRestart,
			SupervisorLog: desiredTestDir(t),
			ManagedProcesses: map[string]ManagedProcessConfig{
				"demo-app": {Command: "sleep", Args: []string{"30"}},
			},
		}, "agent-a", "test", nil)
	}
	req := &opsv1.SchedulePauseRequest{ProcessName: "demo-app", Suspend: true}

	_, err := newSrv(false, true).SetSchedulePause(context.Background(), req)
	assert.Error(t, err, "ops.Enabled=false must refuse remote pause")

	_, err = newSrv(true, false).SetSchedulePause(context.Background(), req)
	assert.Error(t, err, "ops.AllowRestart=false must refuse remote pause")
}

func TestSetSchedulePauseUnknownProcessFails(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: desiredTestDir(t),
	}, "agent-a", "test", nil)

	_, err := s.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "ghost", Suspend: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")

	_, err = s.SetSchedulePause(context.Background(), &opsv1.SchedulePauseRequest{})
	assert.Error(t, err, "empty process name must be rejected")
}

func TestSchedulePauseFreezesCronUntilResume(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: desiredTestDir(t),
		ManagedProcesses: map[string]ManagedProcessConfig{
			"demo-app": {
				Command:     "sleep",
				Args:        []string{"30"},
				AutoRestart: true,
				Schedule:    []ProcessScheduleAction{{Action: "restart", Cron: "* * * * *"}},
			},
		},
	}, "agent-a", "test", nil)
	// Drive scheduleTick directly: the real loop tick is lengthened to 1h to avoid concurrent firings.
	s.schedTick = time.Hour
	require.NoError(t, s.Start())
	defer s.Stop()

	require.Eventually(t, func() bool {
		snaps := s.SampleSupervisedProcesses()
		return len(snaps) == 1 && snaps[0].GetState() == opsv1.ProcessState_PROCESS_STATE_RUNNING
	}, 3*time.Second, 20*time.Millisecond)
	// boot counts as one restart.
	assert.Equal(t, int32(1), s.SampleSupervisedProcesses()[0].GetRestartCount())

	// Pin to minute start +10s: subsequent +1m/+2m/+3m each land in a separate minute slot (same convention as the §10.6 tests).
	now := time.Now().Truncate(time.Minute).Add(10 * time.Second)
	s.scheduleTick(now)
	assert.Equal(t, int32(2), s.SampleSupervisedProcesses()[0].GetRestartCount(), "unpaused slot fires")

	_, err := s.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "demo-app", Suspend: true})
	require.NoError(t, err)

	// While paused: neither matching slot fires (cron frozen, process running state untouched).
	s.scheduleTick(now.Add(time.Minute))
	s.scheduleTick(now.Add(2 * time.Minute))
	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	assert.Equal(t, int32(2), snaps[0].GetRestartCount(), "paused slots must not fire")
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_RUNNING, snaps[0].GetState(),
		"pause must not touch the running process")

	// After resume: the next matching slot fires again (no catch-up -- slots missed during the pause are not replayed).
	_, err = s.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "demo-app", Suspend: false})
	require.NoError(t, err)
	s.scheduleTick(now.Add(3 * time.Minute))
	assert.Equal(t, int32(3), s.SampleSupervisedProcesses()[0].GetRestartCount(),
		"resume must unfreeze the next slot")
}

func TestSchedulePauseSnapshotAndEvents(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		AllowRestart:  true,
		SupervisorLog: desiredTestDir(t),
		ManagedProcesses: map[string]ManagedProcessConfig{
			"scheduled-app": {
				Command:  "sleep",
				Args:     []string{"30"},
				Schedule: []ProcessScheduleAction{{Action: "stop", Cron: "30 7 * * *"}},
			},
			"plain-app": {Command: "sleep", Args: []string{"30"}},
		},
	}, "agent-a", "test", nil)
	require.NoError(t, s.Start())
	defer s.Stop()

	assert.False(t, s.isSchedulePaused("scheduled-app"), "nothing paused before the call")

	resp, err := s.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "scheduled-app", Suspend: true})
	require.NoError(t, err)
	assert.True(t, resp.GetSuccess())
	assert.True(t, resp.GetSuspended())
	assert.Equal(t, "schedule firing suspended", resp.GetMessage())

	// Snapshots carry the pause state (only processes with a declared schedule render this field).
	byName := map[string]*opsv1.SupervisedProcessSnapshot{}
	for _, sp := range s.SampleSupervisedProcesses() {
		byName[sp.GetName()] = sp
	}
	require.Contains(t, byName, "scheduled-app")
	assert.True(t, byName["scheduled-app"].GetScheduleSuspended())
	// With no schedule entry, the pause intent produces no panel field (no cron to freeze).
	_, err = s.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "plain-app", Suspend: true})
	require.NoError(t, err)
	assert.False(t, byName["plain-app"].GetScheduleSuspended())

	// Resume: the snapshot returns to normal, with one event of each of the two closed-set types.
	resp, err = s.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "scheduled-app", Suspend: false})
	require.NoError(t, err)
	assert.Equal(t, "schedule firing resumed", resp.GetMessage())
	assert.False(t, s.isSchedulePaused("scheduled-app"))
	for _, sp := range s.SampleSupervisedProcesses() {
		if sp.GetName() == "scheduled-app" {
			assert.False(t, sp.GetScheduleSuspended())
		}
	}

	// Event closed set: scheduled-app has one pause + one resume, each leaving one trace
	// (the plain-app pause event is counted separately and is outside this process's assertion scope).
	pausedCount, resumedCount := 0, 0
	for _, ev := range s.supLog.EventsSince(0) {
		if ev.GetProcess() != "scheduled-app" {
			continue
		}
		switch ev.GetEvent() {
		case supervisorEventSchedulePaused:
			pausedCount++
		case supervisorEventScheduleResumed:
			resumedCount++
		}
	}
	assert.Equal(t, 1, pausedCount)
	assert.Equal(t, 1, resumedCount)
}

func TestSchedulePauseSurvivesAgentRestart(t *testing.T) {
	cfg := desiredTestDir(t)
	mkCfg := func() *OpsConfig {
		return &OpsConfig{
			Enabled:       true,
			AllowRestart:  true,
			SupervisorLog: cfg,
			ManagedProcesses: map[string]ManagedProcessConfig{
				"demo-app": {
					Command:  "sleep",
					Args:     []string{"30"},
					Schedule: []ProcessScheduleAction{{Action: "restart", Cron: "*/5 * * * *"}},
				},
			},
		}
	}

	first := NewOpsServer(mkCfg(), "agent-a", "test", nil)
	defer first.Stop()
	_, err := first.SetSchedulePause(context.Background(),
		&opsv1.SchedulePauseRequest{ProcessName: "demo-app", Suspend: true})
	require.NoError(t, err)

	// Second-generation agent (restart in the same directory): the maintenance-window intent survives agent restarts.
	second := NewOpsServer(mkCfg(), "agent-a", "test", nil)
	assert.True(t, second.isSchedulePaused("demo-app"),
		"suspended schedule must persist across agent restarts")
}

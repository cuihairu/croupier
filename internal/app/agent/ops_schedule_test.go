package agent

// Scheduled action scheduling cases (agent-supervisor-design §10.6 schedule state): the scheduling entry uses one
// unified schedule model (same ParseCron as the server-side internal/tasks/scheduler), and
// firing goes through the same funnel as explicit actions (desired-state and supervisor events flow along). Key properties:
// scheduled stop uses the same signal as manual stop (stopCh), and the recovery loop does not wrongly restart a scheduled stop; minute-slot
// deduplication keeps the 30s scan idempotent; no catch-up (slots missed while the agent is down are not re-fired, crond semantics).

import (
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateScheduleClosedSetAndCron(t *testing.T) {
	// Closed action set: a value other than start/stop/restart fails at config load.
	badAction := ManagedProcessConfig{Schedule: []ProcessScheduleAction{{Action: "pause", Cron: "* * * * *"}}}
	err := badAction.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "action")

	// cron uses the same parser as the server side: wrong field count/range fails (one schedule model).
	badCrons := []string{"0 0 * *", "* * * * * *", "61 * * * *", "0 25 * * *", ""}
	for _, expr := range badCrons {
		cfg := ManagedProcessConfig{Schedule: []ProcessScheduleAction{{Action: "stop", Cron: expr}}}
		err := cfg.Validate()
		require.Error(t, err, "cron %q must be rejected", expr)
	}

	good := ManagedProcessConfig{Schedule: []ProcessScheduleAction{
		{Action: "stop", Cron: "0 3 * * *"},
		{Action: "start", Cron: "30 7 * * 1-5"},
		{Action: "restart", Cron: "*/10 * * * *"},
	}}
	assert.NoError(t, good.Validate())

	// An empty schedule is valid (zero drift for existing configs).
	var empty ManagedProcessConfig
	assert.NoError(t, empty.Validate())
}

func TestScheduledStopRecordsDesiredStateAndBlocksAutoRestart(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		SupervisorLog: desiredTestDir(t),
		ManagedProcesses: map[string]ManagedProcessConfig{
			"demo-app": {
				Command:     "sleep",
				Args:        []string{"30"},
				AutoRestart: true,
				Schedule:    []ProcessScheduleAction{{Action: "stop", Cron: "* * * * *"}},
			},
		},
	}, "agent-a", "test", nil)
	s.schedTick = 20 * time.Millisecond
	require.NoError(t, s.Start())
	defer s.Stop()

	// Boot autostart brings it up first.
	require.Eventually(t, func() bool {
		snaps := s.SampleSupervisedProcesses()
		return len(snaps) == 1 && snaps[0].GetState() == opsv1.ProcessState_PROCESS_STATE_RUNNING
	}, 3*time.Second, 20*time.Millisecond, "boot should start the process")

	// Scheduled stop comes due: goes through the same funnel as manual stop -> STOPPED plus desired stop persisted.
	require.Eventually(t, func() bool {
		snaps := s.SampleSupervisedProcesses()
		return len(snaps) == 1 && snaps[0].GetState() == opsv1.ProcessState_PROCESS_STATE_STOPPED
	}, 3*time.Second, 20*time.Millisecond, "scheduled stop should fire")

	running, ok := s.desired.Running("demo-app")
	assert.True(t, ok, "scheduled stop must record desired state")
	assert.False(t, running)

	// §10.6 key property: scheduled stop = intentional stop (same stopCh signal); the recovery loop does not wrongly restart.
	time.Sleep(300 * time.Millisecond)
	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	assert.Equal(t, int32(0), snaps[0].GetPid(), "process must stay stopped after scheduled stop")

	// Event trace: schedule_fire (distinct from manual_stop; the four states in §10.3 are distinguishable).
	fired := false
	for _, ev := range s.supLog.EventsSince(0) {
		if ev.GetEvent() == "schedule_fire" {
			fired = true
		}
	}
	assert.True(t, fired, "scheduled stop must emit a schedule_fire event")
}

func TestScheduledStartMaterializesAndRuns(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		SupervisorLog: desiredTestDir(t),
		ManagedProcesses: map[string]ManagedProcessConfig{
			"demo-app": {
				Command: "sleep",
				Args:    []string{"30"},
				// Not AutoRestart: boot autostart does not bring it up; only the scheduled start materializes and starts it when due.
				Schedule: []ProcessScheduleAction{{Action: "start", Cron: "* * * * *"}},
			},
		},
	}, "agent-a", "test", nil)
	s.schedTick = 20 * time.Millisecond
	require.NoError(t, s.Start())
	defer s.Stop()

	// Wait on the recorded contract, not the intermediate: desired running is
	// persisted AFTER the process reaches RUNNING (doStartProcess order), so a
	// poll landing between the two reads saw RUNNING with no record yet - the
	// CI-only flake. Waiting on the final state closes that window.
	require.Eventually(t, func() bool {
		running, ok := s.desired.Running("demo-app")
		return ok && running
	}, 3*time.Second, 20*time.Millisecond, "scheduled start should materialize, run and record the process")

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_RUNNING, snaps[0].GetState())

	running, ok := s.desired.Running("demo-app")
	assert.True(t, ok)
	assert.True(t, running)
}

func TestScheduledRestartAndMinuteSlotDedup(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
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
	// Drive scheduleTick directly: the real loop tick is lengthened to 1h to avoid concurrent firing.
	s.schedTick = time.Hour
	require.NoError(t, s.Start())
	defer s.Stop()

	require.Eventually(t, func() bool {
		snaps := s.SampleSupervisedProcesses()
		return len(snaps) == 1 && snaps[0].GetState() == opsv1.ProcessState_PROCESS_STATE_RUNNING
	}, 3*time.Second, 20*time.Millisecond)
	// boot counts as one restart.
	require.Equal(t, int32(1), s.SampleSupervisedProcesses()[0].GetRestartCount())

	// Pin to minute start + 10s: +30s must land in the same minute slot (when now falls in the second half of the minute,
	// +30s truncates into the next slot, legitimately firing again and changing assertion 2 to 3).
	now := time.Now().Truncate(time.Minute).Add(10 * time.Second)
	s.scheduleTick(now)
	assert.Equal(t, int32(2), s.SampleSupervisedProcesses()[0].GetRestartCount(), "matching slot fires once")

	// Repeated scans within the same minute slot do not re-fire (the idempotency window of the 30s scanner).
	s.scheduleTick(now)
	s.scheduleTick(now.Add(30 * time.Second))
	assert.Equal(t, int32(2), s.SampleSupervisedProcesses()[0].GetRestartCount(), "same slot must not re-fire")

	// The next minute slot fires again when due (exactly once per matching minute).
	s.scheduleTick(now.Add(time.Minute))
	assert.Equal(t, int32(3), s.SampleSupervisedProcesses()[0].GetRestartCount(), "next slot fires again")
}

func TestScheduledStopOnMissingInstanceIsIdempotent(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		SupervisorLog: desiredTestDir(t),
		ManagedProcesses: map[string]ManagedProcessConfig{
			"demo-app": {
				Command: "sleep",
				Args:    []string{"30"},
				// Not AutoRestart: not started at boot -> no instance exists.
				Schedule: []ProcessScheduleAction{{Action: "stop", Cron: "* * * * *"}},
			},
		},
	}, "agent-a", "test", nil)
	s.schedTick = time.Hour
	require.NoError(t, s.Start())
	defer s.Stop()

	// A non-running process has nothing to stop: idempotent no-op, no instance materialized, no event left.
	s.scheduleTick(time.Now())

	s.mu.RLock()
	count := len(s.processes)
	s.mu.RUnlock()
	assert.Equal(t, 0, count)
	assert.Empty(t, s.supLog.EventsSince(0))
}

func TestScheduleSnapshotNextFields(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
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

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 2)
	byName := map[string]*struct {
		at    int64
		event string
	}{}
	for _, sp := range snaps {
		byName[sp.GetName()] = &struct {
			at    int64
			event string
		}{sp.GetNextScheduleAtUnix(), sp.GetNextScheduleAction()}
	}

	// Schedule state is visible in advance: the next fire time and action are sent up with the snapshot.
	now := time.Now()
	nextAt := time.Unix(byName["scheduled-app"].at, 0)
	assert.Equal(t, "stop", byName["scheduled-app"].event)
	assert.False(t, byName["scheduled-app"].at == 0)
	assert.True(t, nextAt.After(now), "next fire must be in the future")
	assert.True(t, nextAt.Sub(now) < 24*time.Hour, "daily cron fires within a day")

	// No schedule entry means zero fields (zero drift).
	assert.Equal(t, int64(0), byName["plain-app"].at)
	assert.Empty(t, byName["plain-app"].event)
}

func TestScheduleLoopFiresEndToEnd(t *testing.T) {
	s := NewOpsServer(&OpsConfig{
		Enabled:       true,
		SupervisorLog: desiredTestDir(t),
		ManagedProcesses: map[string]ManagedProcessConfig{
			"demo-app": {
				Command:  "sleep",
				Args:     []string{"30"},
				Schedule: []ProcessScheduleAction{{Action: "start", Cron: "* * * * *"}},
			},
		},
	}, "agent-a", "test", nil)
	s.schedTick = 25 * time.Millisecond
	require.NoError(t, s.Start())
	defer s.Stop()

	// The real loop (ticker + minute-slot dedup + funnel) brings the process up end to end.
	require.Eventually(t, func() bool {
		snaps := s.SampleSupervisedProcesses()
		return len(snaps) == 1 && snaps[0].GetState() == opsv1.ProcessState_PROCESS_STATE_RUNNING
	}, 3*time.Second, 20*time.Millisecond, "schedule loop should fire without manual ticks")
}

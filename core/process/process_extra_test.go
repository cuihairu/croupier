package process

// Extra tests for cron.go / lifecycle.go / lifecycle_unix.go / supervisor.go: the
// non-numeric range bound arms of parseCronPart, Next's 5-year window exhaustion zero-value
// arm (a never-matching cron such as Feb 30), NextSchedule's continue arm on a zero next;
// ExitDetail's signal arm (SIGKILL child) and non-zero exit code arm (exit 3 child),
// IsOOMSuspect's memory-query failure arm (HOST_PROC pointing at an empty dir so gopsutil
// fails to read /meminfo), exitSignal's Signaled hit and fallback arms; SupervisorState's
// Config accessor and CancelBackoff clearing arm.
//
// Honestly skipped: parseCronPart's len(bounds) != 2 arm (cron.go:82-83) is unreachable --
// the precondition for that branch is rangePart containing "-", while strings.SplitN(rangePart, "-", 2)
// always returns exactly 2 segments for such input, so the length check is always false (defensive dead code).

import (
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseCronFieldRangeBoundErrors(t *testing.T) {
	// non-numeric range lower bound
	_, err := ParseCron("a-5 * * * *")
	require.ErrorContains(t, err, "field 1")
	require.ErrorContains(t, err, `invalid range "a-5"`)

	// non-numeric range upper bound
	_, err = ParseCron("5-b * * * *")
	require.ErrorContains(t, err, "field 1")
	require.ErrorContains(t, err, `invalid range "5-b"`)
}

func TestCronNextExhaustsWindowOnNeverMatchingSpec(t *testing.T) {
	// Feb 30 never occurs -> Next scans the full 5-year window and returns zero value
	spec, err := ParseCron("0 0 30 2 *")
	require.NoError(t, err)
	require.False(t, spec.Matches(time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)))
	require.True(t, spec.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)).IsZero())
}

func TestNextScheduleSkipsNeverMatchingEntry(t *testing.T) {
	never, err := ParseCron("0 0 30 2 *")
	require.NoError(t, err)
	every5, err := ParseCron("*/5 * * * *")
	require.NoError(t, err)

	now := time.Date(2026, 1, 1, 0, 3, 0, 0, time.UTC)
	// the zero-next entry comes first -> continue arm, replaced by the later one
	best, action := NextSchedule([]ScheduleEntry{
		{Action: "never", Spec: never},
		{Action: "every5", Spec: every5},
	}, now)
	require.Equal(t, now.Add(2*time.Minute), best)
	require.Equal(t, "every5", action)

	// all entries never match -> zero value + empty action
	best, action = NextSchedule([]ScheduleEntry{{Action: "never", Spec: never}}, now)
	require.True(t, best.IsZero())
	require.Empty(t, action)
}

func TestExitDetailSignalAndExitCodeArms(t *testing.T) {
	// signal termination: SIGKILL child -> Code -1 + signal name
	cmd := exec.Command("sleep", "30")
	require.NoError(t, cmd.Start())
	time.Sleep(20 * time.Millisecond)
	require.NoError(t, cmd.Process.Kill())
	st := ExitDetail(cmd.Wait())
	require.Equal(t, int32(-1), st.Code)
	require.NotEmpty(t, st.Signal)

	// non-zero exit code: Code is the exit code, no signal
	cmd2 := exec.Command("sh", "-c", "exit 3")
	st = ExitDetail(cmd2.Run())
	require.Equal(t, int32(3), st.Code)
	require.Empty(t, st.Signal)
}

func TestIsOOMSuspectQueryFailure(t *testing.T) {
	// HOST_PROC points to an empty dir -> gopsutil fails to read /meminfo -> query failure arm returns false
	t.Setenv("HOST_PROC", t.TempDir())
	require.False(t, IsOOMSuspect("killed", 1<<30))
}

func TestSupervisorStateConfigAccessorAndCancelBackoff(t *testing.T) {
	cfg := RestartConfig{InitialBackoff: time.Second, MaxBackoff: time.Second, BreakerLimit: 3}
	s := NewSupervisorState(cfg)
	require.Equal(t, cfg, s.Config())

	now := time.Now()
	d := s.DecideExit(true, now)
	require.Equal(t, SupervisorBackoff, d.Action)
	require.Equal(t, now.Add(time.Second), s.NextRestartAt())

	// CancelBackoff clears the pending restart time -> due check returns false
	s.CancelBackoff()
	require.True(t, s.NextRestartAt().IsZero())
	require.False(t, s.ConsumeBackoff(now.Add(2*time.Second)))
}

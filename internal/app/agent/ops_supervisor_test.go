// Supervisor S1 sampling-chain tests: OpsServer.SampleSupervisedProcesses samples real
// child processes for RSS/CPU/uptime and sets flags above thresholds; snapshots are folded by MetricsCollector into
// MetricsReport.SupervisedProcesses; ListProcesses carries out uptime and the latest flags.
package agent

import (
	"context"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

func newSupervisorTestServer(t *testing.T, cfg ManagedProcessConfig) *OpsServer {
	t.Helper()
	return newTestOpsServer(t, &OpsConfig{
		Enabled:          true,
		AllowRestart:     true,
		ManagedProcesses: map[string]ManagedProcessConfig{"sleeper": cfg},
	}, "agent-1", "test", nil)
}

func TestSampleSupervisedProcesses_Running(t *testing.T) {
	s := newSupervisorTestServer(t, ManagedProcessConfig{Command: "sleep", Args: []string{"30"}})
	defer s.Stop()

	_, err := s.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	snap := snaps[0]
	assert.Equal(t, "sleeper", snap.Name)
	assert.Positive(t, snap.Pid)
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_RUNNING, snap.State)
	assert.GreaterOrEqual(t, snap.UptimeSeconds, int64(0))
	assert.LessOrEqual(t, snap.UptimeSeconds, int64(30))
	assert.Positive(t, snap.RssBytes, "live sleep process must report RSS")
	assert.Empty(t, snap.Flags, "no thresholds configured, no flags expected")

	// ListProcesses carries out uptime and cached samples (empty flags but a non-nil field means:
	// an empty slice when no thresholds are configured).
	procs, err := s.ListProcesses(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.Len(t, procs.Processes, 1)
	assert.GreaterOrEqual(t, procs.Processes[0].UptimeSeconds, int64(0))
	assert.Empty(t, procs.Processes[0].Flags)
}

func TestSampleSupervisedProcesses_MemThresholdFlag(t *testing.T) {
	// RSS is always > 0, so a 1-byte threshold inevitably triggers mem_over_limit — independent of environmental load.
	s := newSupervisorTestServer(t, ManagedProcessConfig{
		Command: "sleep", Args: []string{"30"},
		MemThresholdBytes: 1,
	})
	defer s.Stop()

	_, err := s.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	assert.Contains(t, snaps[0].Flags, flagMemOverLimit)

	// Cached values feed back into ListProcesses
	procs, err := s.ListProcesses(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.Len(t, procs.Processes, 1)
	assert.Contains(t, procs.Processes[0].Flags, flagMemOverLimit)
}

func TestSampleSupervisedProcesses_NotStarted(t *testing.T) {
	// Configured but not started: the snapshot still appears (the panel can see the configured set), and all values are zero.
	s := newSupervisorTestServer(t, ManagedProcessConfig{Command: "sleep", Args: []string{"30"}})
	defer s.Stop()

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	snap := snaps[0]
	assert.Equal(t, "sleeper", snap.Name)
	assert.Equal(t, int32(0), snap.Pid)
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_STOPPED, snap.State)
	assert.Equal(t, int64(0), snap.RssBytes)
	assert.Equal(t, int64(0), snap.UptimeSeconds)
	assert.Empty(t, snap.Flags)
}

func TestMetricsCollector_FoldsSupervisedSnapshots(t *testing.T) {
	s := newSupervisorTestServer(t, ManagedProcessConfig{Command: "sleep", Args: []string{"30"}})
	defer s.Stop()
	_, err := s.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)

	collector := NewMetricsCollector("agent-1").WithSampler(s)
	report := collector.Collect(context.Background())
	require.NotEmpty(t, report.SupervisedProcesses)
	assert.Equal(t, "sleeper", report.SupervisedProcesses[0].Name)

	// No empty instance fields when there is no sampler
	bare := NewMetricsCollector("agent-1").Collect(context.Background())
	assert.Empty(t, bare.SupervisedProcesses)
}

func TestSupervisorFlagsThresholds(t *testing.T) {
	cfg := ManagedProcessConfig{MemThresholdBytes: 100, CpuThresholdPercent: 50}
	assert.Empty(t, supervisorFlags(cfg, 99, 49.9))
	assert.Equal(t, []string{flagMemOverLimit}, supervisorFlags(cfg, 100, 0))
	assert.Equal(t, []string{flagCPUOverLimit}, supervisorFlags(cfg, 0, 50))
	assert.Len(t, supervisorFlags(cfg, 200, 80), 2)

	// A threshold of 0 = that check is disabled
	off := ManagedProcessConfig{}
	assert.Empty(t, supervisorFlags(off, 1<<30, 100))
}

func TestSampleSupervisedProcesses_HandleRefreshAfterRestart(t *testing.T) {
	// After a restart changes the pid, the handle must be rebuilt; otherwise the CPUPercent diff is taken on the old handle and
	// MemoryInfo reads the old pid's resources.
	s := newSupervisorTestServer(t, ManagedProcessConfig{Command: "sleep", Args: []string{"30"}})
	defer s.Stop()

	_, err := s.StartProcess(context.Background(), &opsv1.StartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)

	s.mu.RLock()
	p := s.processes["sleeper"]
	s.mu.RUnlock()
	require.NotNil(t, p)

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	oldPid := snaps[0].Pid
	require.Positive(t, oldPid)

	// Manual restart (via RestartProcess: stop+start)
	_, err = s.RestartProcess(context.Background(), &opsv1.RestartProcessRequest{ProcessName: "sleeper"})
	require.NoError(t, err)
	time.Sleep(50 * time.Millisecond)

	snaps = s.SampleSupervisedProcesses()
	require.Len(t, snaps, 1)
	newPid := snaps[0].Pid
	require.Positive(t, newPid)
	assert.NotEqual(t, oldPid, newPid, "pid must change across restart")

	p.mu.RLock()
	handlePid := int32(p.proc.Pid)
	p.mu.RUnlock()
	assert.Equal(t, newPid, handlePid, "gopsutil handle must follow the new pid")
}

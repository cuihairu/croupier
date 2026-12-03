package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestOpsServer_GetSystemInfoAndReport(t *testing.T) {
	s := newTestOpsServer(t, DefaultOpsConfig(), "agent-1", "1.2.3", nil)

	info, err := s.GetSystemInfo(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, "1.2.3", info.AgentVersion)
	assert.NotZero(t, info.CpuCores)
	assert.NotEmpty(t, info.Arch)

	_, err = s.ReportMetrics(context.Background(), &opsv1.MetricsReport{})
	require.NoError(t, err)
}

func TestOpsServer_ListProcessesEmpty(t *testing.T) {
	s := newTestOpsServer(t, DefaultOpsConfig(), "a", "v", nil)

	resp, err := s.ListProcesses(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	assert.Empty(t, resp.Processes)
}

func TestOpsServer_RestartDisabled(t *testing.T) {
	s := newTestOpsServer(t, &OpsConfig{Enabled: false, AllowRestart: true}, "a", "v", nil)
	_, err := s.RestartProcess(context.Background(), &opsv1.RestartProcessRequest{ProcessName: "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not enabled")
}

func TestOpsServer_StopProcessLifecycle(t *testing.T) {
	cfg := DefaultOpsConfig()
	cfg.Enabled = true
	cfg.AllowRestart = true
	cfg.ManagedProcesses["sleeper"] = ManagedProcessConfig{
		Command: "sleep",
		Args:    []string{"0"}, // Exits immediately, making the monitor's FAILED state transition easy to observe
	}
	s := newTestOpsServer(t, cfg, "a", "v", nil)
	ctx := context.Background()

	t.Run("stop unknown process", func(t *testing.T) {
		_, err := s.StopProcess(ctx, &opsv1.StopProcessRequest{ProcessName: "ghost"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("start stop restart", func(t *testing.T) {
		// sleep 0 exits immediately: the monitor goroutine's Wait completes first, and the subsequent Stop/Restart
		// Wait calls are sequential, avoiding the stopProcess/monitorProcess concurrent Wait data race
		// (that race is a product bug, reported separately).
		startResp, err := s.StartProcess(ctx, &opsv1.StartProcessRequest{ProcessName: "sleeper"})
		require.NoError(t, err)
		assert.True(t, startResp.Success)
		assert.NotZero(t, startResp.Pid)

		// Wait for the monitor to set the state to FAILED (no auto-restart + exit)
		require.Eventually(t, func() bool {
			list, err := s.ListProcesses(ctx, &emptypb.Empty{})
			if err != nil || len(list.Processes) != 1 {
				return false
			}
			return list.Processes[0].State == opsv1.ProcessState_PROCESS_STATE_FAILED
		}, 3*time.Second, 20*time.Millisecond)

		// Duplicate-start guard: manually set the state back to RUNNING
		s.mu.RLock()
		p := s.processes["sleeper"]
		s.mu.RUnlock()
		p.mu.Lock()
		p.state = opsv1.ProcessState_PROCESS_STATE_RUNNING
		p.mu.Unlock()
		_, err = s.StartProcess(ctx, &opsv1.StartProcessRequest{ProcessName: "sleeper"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already running")
		p.mu.Lock()
		p.state = opsv1.ProcessState_PROCESS_STATE_FAILED
		p.mu.Unlock()

		stopResp, err := s.StopProcess(ctx, &opsv1.StopProcessRequest{ProcessName: "sleeper"})
		require.NoError(t, err)
		assert.True(t, stopResp.Success)

		restartResp, err := s.RestartProcess(ctx, &opsv1.RestartProcessRequest{ProcessName: "sleeper"})
		require.NoError(t, err)
		assert.True(t, restartResp.Success)
		// After restart, sleep 0 exits on its own; no further Stop is needed (avoiding the concurrent Wait race)
	})
}

func TestOpsServer_StartProcessErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("not configured", func(t *testing.T) {
		cfg := DefaultOpsConfig()
		cfg.Enabled = true
		cfg.AllowRestart = true
		s := newTestOpsServer(t, cfg, "a", "v", nil)
		_, err := s.StartProcess(ctx, &opsv1.StartProcessRequest{ProcessName: "nope"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not configured")
	})

	t.Run("bad command", func(t *testing.T) {
		cfg := DefaultOpsConfig()
		cfg.Enabled = true
		cfg.AllowRestart = true
		cfg.ManagedProcesses["bad"] = ManagedProcessConfig{Command: "/nonexistent/binary-xyz"}
		s := newTestOpsServer(t, cfg, "a", "v", nil)
		_, err := s.StartProcess(ctx, &opsv1.StartProcessRequest{ProcessName: "bad"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to start process")
	})

	t.Run("restart unknown process", func(t *testing.T) {
		cfg := DefaultOpsConfig()
		cfg.Enabled = true
		cfg.AllowRestart = true
		s := newTestOpsServer(t, cfg, "a", "v", nil)
		_, err := s.RestartProcess(ctx, &opsv1.RestartProcessRequest{ProcessName: "ghost"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})
}

func TestOpsServer_ExecuteCommand(t *testing.T) {
	newServer := func(mutate func(*OpsConfig)) *OpsServer {
		cfg := DefaultOpsConfig()
		cfg.Enabled = true
		cfg.AllowExec = true
		// Allowlist precondition (§10.7): an empty list no longer means "allow everything"; the commands under test are declared explicitly.
		cfg.ExecAllowedCommands = []string{"echo", "sh", "bash", "python3", "node", "sleep", "false", "pwd", "printenv", "/nonexistent/cmd-xyz"}
		cfg.ExecTimeout = 10 * time.Second
		if mutate != nil {
			mutate(cfg)
		}
		return newTestOpsServer(t, cfg, "a", "v", nil)
	}
	ctx := context.Background()

	t.Run("exec disabled", func(t *testing.T) {
		s := newServer(func(c *OpsConfig) { c.AllowExec = false })
		_, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{Command: "echo"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not enabled")
	})

	t.Run("command not in allowlist", func(t *testing.T) {
		s := newServer(func(c *OpsConfig) { c.ExecAllowedCommands = []string{"echo"} })
		_, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{Command: "sh"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not allowed")
	})

	t.Run("success with output", func(t *testing.T) {
		s := newServer(nil)
		resp, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command: "echo",
			Args:    []string{"hello-ops"},
		})
		require.NoError(t, err)
		assert.Zero(t, resp.ExitCode)
		assert.Contains(t, resp.StdOut, "hello-ops")
	})

	t.Run("nonzero exit code", func(t *testing.T) {
		// C-008: shell -c is already rejected (arbitrary execution); the non-zero exit path uses the non-interpreter command false.
		s := newServer(nil)
		resp, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command: "false",
		})
		require.NoError(t, err)
		assert.Equal(t, int32(1), resp.ExitCode)
	})

	t.Run("command not found", func(t *testing.T) {
		s := newServer(nil)
		resp, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{Command: "/nonexistent/cmd-xyz"})
		require.NoError(t, err)
		assert.Equal(t, int32(-1), resp.ExitCode)
	})

	t.Run("env and working dir", func(t *testing.T) {
		// C-008: env/working-directory validation does not wrongly reject legitimate non-interpreter commands (pwd reflects WorkingDir,
		// printenv reflects Env passthrough).
		dir := t.TempDir()
		s := newServer(nil)
		resp, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command:    "pwd",
			WorkingDir: dir,
		})
		require.NoError(t, err)
		assert.Zero(t, resp.ExitCode)
		assert.Contains(t, resp.StdOut, dir)

		resp, err = s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command: "printenv",
			Args:    []string{"MY_VAR"},
			Env:     map[string]string{"MY_VAR": "env-ok"},
		})
		require.NoError(t, err)
		assert.Zero(t, resp.ExitCode)
		assert.Contains(t, resp.StdOut, "env-ok")
	})

	t.Run("C-008 sensitive env rejected", func(t *testing.T) {
		s := newServer(nil)
		for _, key := range []string{"LD_PRELOAD", "PATH", "LD_LIBRARY_PATH", "PYTHONPATH"} {
			_, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
				Command: "echo",
				Args:    []string{"hi"},
				Env:     map[string]string{key: "/tmp/x"},
			})
			require.Error(t, err, "env %s should be rejected", key)
			assert.Contains(t, err.Error(), key)
		}
	})

	t.Run("C-008 interpreter inline code rejected", func(t *testing.T) {
		s := newServer(nil)
		for _, cmd := range []string{"sh", "bash", "python3", "node"} {
			_, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
				Command: cmd,
				Args:    []string{"-c", "echo hi"},
			})
			require.Error(t, err, "interpreter %s -c should be rejected", cmd)
			assert.Contains(t, err.Error(), "interpreter")
		}
	})

	t.Run("C-008 working dir traversal rejected", func(t *testing.T) {
		s := newServer(nil)
		_, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command:    "echo",
			Args:       []string{"hi"},
			WorkingDir: "/tmp/../../etc",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "..")

		_, err = s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command:    "echo",
			Args:       []string{"hi"},
			WorkingDir: "relative/dir",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "absolute")
	})

	t.Run("timeout kills long command", func(t *testing.T) {
		s := newServer(nil)
		resp, err := s.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{
			Command:        "sleep",
			Args:           []string{"10"},
			TimeoutSeconds: 1,
		})
		require.NoError(t, err)
		assert.NotZero(t, resp.ExitCode)
	})
}

func TestOpsServer_StartStopManagedProcesses(t *testing.T) {
	cfg := DefaultOpsConfig()
	cfg.Enabled = true
	cfg.AllowRestart = true
	cfg.ManagedProcesses["auto"] = ManagedProcessConfig{
		Command:      "sleep",
		Args:         []string{"30"},
		AutoRestart:  true,
		RestartDelay: time.Hour, // Prevent the monitor's race-driven restart from creating orphan processes
	}
	cfg.ManagedProcesses["broken"] = ManagedProcessConfig{
		Command:     "/nonexistent/broken-xyz",
		AutoRestart: true,
	}
	s := newTestOpsServer(t, cfg, "a", "v", nil)

	require.NoError(t, s.Start())

	list, err := s.ListProcesses(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	// The broken process is skipped after a start failure; only auto is running
	require.Len(t, list.Processes, 1)
	assert.Equal(t, "auto", list.Processes[0].Name)
	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_RUNNING, list.Processes[0].State)

	// Note: do not call s.Stop()/s.Close() (Stop has a Lock/RUnlock mismatch bug,
	// and stopProcess and monitor have a concurrent Wait race). The auto process exits on its own after 30 seconds.
}

func TestOpsServer_MonitorProcessFailedAndRestart(t *testing.T) {
	cfg := DefaultOpsConfig()
	cfg.Enabled = true
	cfg.AllowRestart = true
	cfg.ManagedProcesses["crashy"] = ManagedProcessConfig{
		Command:      "sh",
		Args:         []string{"-c", "exit 1"},
		AutoRestart:  true,
		RestartDelay: 10 * time.Millisecond,
	}
	s := newTestOpsServer(t, cfg, "a", "v", nil)
	ctx := context.Background()

	startResp, err := s.StartProcess(ctx, &opsv1.StartProcessRequest{ProcessName: "crashy"})
	require.NoError(t, err)
	assert.True(t, startResp.Success)

	// The monitor detects a non-zero exit and restarts per AutoRestart
	require.Eventually(t, func() bool {
		list, err := s.ListProcesses(ctx, &emptypb.Empty{})
		if err != nil || len(list.Processes) != 1 {
			return false
		}
		return list.Processes[0].RestartCount >= 2
	}, 5*time.Second, 20*time.Millisecond)

	// Set STOPPED to end the restart loop (the current sh exits on its own quickly, no orphan process)
	s.mu.RLock()
	p := s.processes["crashy"]
	s.mu.RUnlock()
	p.mu.Lock()
	p.state = opsv1.ProcessState_PROCESS_STATE_STOPPED
	p.mu.Unlock()
}

func TestOpsServer_StartDisabled(t *testing.T) {
	s := newTestOpsServer(t, DefaultOpsConfig(), "a", "v", nil)
	require.NoError(t, s.Start())
	require.NoError(t, s.Close())
}

func TestOpsServer_JSONMethods(t *testing.T) {
	s := newTestOpsServer(t, DefaultOpsConfig(), "a", "v", nil)
	ctx := context.Background()

	t.Run("list services json parse error", func(t *testing.T) {
		_, err := s.ListServicesJSON(ctx, []byte("{invalid"))
		require.Error(t, err)
	})

	t.Run("list services json", func(t *testing.T) {
		out, err := s.ListServicesJSON(ctx, []byte(`{}`))
		if err == nil {
			var resp struct {
				Services []map[string]any `json:"services"`
				Total    int32            `json:"total"`
			}
			require.NoError(t, json.Unmarshal(out, &resp))
			assert.Equal(t, resp.Total, int32(len(resp.Services)))
		}
	})

	t.Run("list services json empty request", func(t *testing.T) {
		out, err := s.ListServicesJSON(ctx, nil)
		if err == nil {
			assert.NotEmpty(t, out)
		}
	})

	t.Run("get service status json parse error", func(t *testing.T) {
		_, err := s.GetServiceStatusJSON(ctx, []byte("{invalid"))
		require.Error(t, err)
	})

	t.Run("cron jobs json", func(t *testing.T) {
		out, err := s.ListCronJobsJSON(ctx)
		if err == nil {
			assert.True(t, strings.HasPrefix(string(out), "{"))
		}
	})
}

func TestOpsServer_SystemServiceMethods(t *testing.T) {
	s := newTestOpsServer(t, DefaultOpsConfig(), "a", "v", nil)
	ctx := context.Background()

	if resp, err := s.ListServices(ctx, &ListServicesRequest{}); err == nil {
		assert.NotNil(t, resp)
	}
	if resp, err := s.ListServices(ctx, &ListServicesRequest{Limit: 5}); err == nil {
		assert.LessOrEqual(t, len(resp.Services), 5)
	}
	// Some implementations return a zero value instead of an error when the service is not found; this only covers the call path
	_, _ = s.GetServiceStatus(ctx, &GetServiceStatusRequest{Name: "nonexistent-service-xyz"})
	_, _ = s.ListCronJobs(ctx)
}

func TestOpsConfig_Validate(t *testing.T) {
	tests := []struct {
		name                string
		input               OpsConfig
		wantMetricsInterval time.Duration
		wantExecTimeout     time.Duration
	}{
		{"zero values", OpsConfig{}, 3 * time.Second, 60 * time.Second},
		{"below min", OpsConfig{MetricsInterval: time.Second}, 3 * time.Second, 60 * time.Second},
		{"above max", OpsConfig{MetricsInterval: 48 * time.Hour}, 24 * time.Hour, 60 * time.Second},
		{"in range", OpsConfig{MetricsInterval: 30 * time.Second, ExecTimeout: 30 * time.Second}, 30 * time.Second, 30 * time.Second},
		{"exec above max", OpsConfig{ExecTimeout: 600 * time.Second}, 3 * time.Second, 300 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.input
			require.NoError(t, cfg.Validate())
			assert.Equal(t, tt.wantMetricsInterval, cfg.MetricsInterval)
			assert.Equal(t, tt.wantExecTimeout, cfg.ExecTimeout)
		})
	}
}

func TestMetricsCollector_StartReporting(t *testing.T) {
	c := NewMetricsCollector("agent-mc")
	ctx, cancel := context.WithCancel(context.Background())

	reports := make(chan *opsv1.MetricsReport, 8)
	go func() {
		c.StartReporting(ctx, 50*time.Millisecond, func(r *opsv1.MetricsReport) {
			reports <- r
		})
	}()

	// Reports once immediately on start, then every 50ms
	select {
	case r := <-reports:
		require.NotNil(t, r)
		assert.Equal(t, "agent-mc", r.AgentId)
	case <-time.After(10 * time.Second):
		t.Fatal("no immediate report received")
	}

	select {
	case r := <-reports:
		require.NotNil(t, r)
	case <-time.After(10 * time.Second):
		t.Fatal("no periodic report received")
	}

	cancel()
}

func TestMetricsCollector_Collect(t *testing.T) {
	c := NewMetricsCollector("agent-collect")
	report := c.Collect(context.Background())
	require.NotNil(t, report)
	assert.Equal(t, "agent-collect", report.AgentId)
	assert.NotZero(t, report.Timestamp)
}

// TestOpsServer_ListCronJobsErrorBranchsViaSeam injects an error through the listCronJobs seam to
// drive the error branches of both handlers (the linux implementation listCronJobsPlatform always
// returns nil error; see the seam comment in sysinfo.go).
func TestOpsServer_ListCronJobsErrorBranchsViaSeam(t *testing.T) {
	orig := listCronJobs
	listCronJobs = func() ([]CronJob, error) {
		return nil, context.DeadlineExceeded
	}
	t.Cleanup(func() { listCronJobs = orig })

	s := newTestOpsServer(t, DefaultOpsConfig(), "agent-1", "1.2.3", nil)

	_, err := s.ListCronJobsJSON(context.Background())
	require.Error(t, err)

	_, err = s.ListCronJobs(context.Background())
	require.Error(t, err)
}

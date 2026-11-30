package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kardianos/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// platformFamily normalizes the kardianos platform string: linux+systemd
// returns "linux-systemd" rather than "linux", which made the legacy exact
// comparison always false (a real defect, fixed 2026-09-22). This table pins
// the normalization semantics themselves.
func TestPlatformFamily(t *testing.T) {
	cases := []struct{ in, want string }{
		{"linux-systemd", "linux"},
		{"linux-upstart", "linux"},
		{"linux-openrc", "linux"},
		{"linux-SysV", "linux"},
		{"windows-service", "windows"},
		{"darwin-launchd", "darwin"},
		{"test", "test"},
		{"", ""},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, platformFamily(c.in), c.in)
	}
}

// The linux branch of createService: kardianos returns "linux-systemd" on
// linux+systemd; before the fix it equaled "linux" and was always false, so
// the unit's network-online dependency and the croupier run user were never
// written (asserted via the svcConfig captured at the service.New seam).
func TestCreateService_LinuxUnitOptions(t *testing.T) {
	saveServiceGlobals(t)
	oldDir, oldName := serviceConfigDir, serviceName
	serviceConfigDir = t.TempDir()
	serviceName = "croupier-agent-test"
	t.Cleanup(func() { serviceConfigDir, serviceName = oldDir, oldName })

	var gotCfg *service.Config
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, cfg *service.Config) (service.Service, error) {
		gotCfg = cfg
		return newFakeService(), nil
	}
	t.Cleanup(func() { newKardianosService = restore })

	svc, err := createService()
	require.NoError(t, err)
	require.NotNil(t, svc)
	require.NotNil(t, gotCfg)
	assert.Equal(t, "croupier-agent-test", gotCfg.Name)
	assert.Equal(t, "croupier", gotCfg.UserName)
	assert.Contains(t, gotCfg.Dependencies, "After=network-online.target")
	assert.Contains(t, gotCfg.Dependencies, "Wants=network-online.target")
}

// runServiceStatus's three states plus per-platform hints: a controllable
// fake is injected through the service.New seam, without touching real
// systemd.
func TestRunServiceStatus_States(t *testing.T) {
	saveServiceGlobals(t)
	oldDir, oldName, oldDisplay := serviceConfigDir, serviceName, serviceDisplayName
	serviceConfigDir = t.TempDir()
	serviceName = "croupier-agent-test"
	serviceDisplayName = "Croupier Agent Test"
	t.Cleanup(func() { serviceConfigDir, serviceName, serviceDisplayName = oldDir, oldName, oldDisplay })

	cases := []struct {
		name     string
		status   service.Status
		platform string
		wantOut  []string
		notOut   []string
	}{
		{
			name:     "running-linux",
			status:   service.StatusRunning,
			platform: "linux-systemd",
			wantOut:  []string{"运行中 ✓", "平台: linux-systemd", "systemctl status croupier-agent-test", "journalctl -u croupier-agent-test -f"},
			notOut:   []string{"PowerShell"},
		},
		{
			name:     "stopped-linux",
			status:   service.StatusStopped,
			platform: "linux-systemd",
			wantOut:  []string{"已停止", "systemctl status croupier-agent-test"},
		},
		{
			name:     "unknown",
			status:   service.StatusUnknown,
			platform: "linux-systemd",
			wantOut:  []string{"未安装", "请先执行: " + rootCmd.Name() + " service install"},
		},
		{
			name:     "running-windows",
			status:   service.StatusRunning,
			platform: "windows-service",
			wantOut:  []string{"运行中 ✓", "平台: windows-service", "PowerShell: Get-Service croupier-agent-test", "services.msc"},
			notOut:   []string{"systemctl"},
		},
		{
			name:     "stopped-windows-no-hint",
			status:   service.StatusStopped,
			platform: "windows-service",
			wantOut:  []string{"已停止"},
			notOut:   []string{"PowerShell", "systemctl"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restore := newKardianosService
			newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
				f := newFakeService()
				f.platform = tc.platform
				f.status = tc.status
				return f, nil
			}
			t.Cleanup(func() { newKardianosService = restore })

			var err error
			out := captureAgentStdout(t, func() { err = runServiceStatus(nil, nil) })
			require.NoError(t, err)
			for _, want := range tc.wantOut {
				assert.Contains(t, out, want)
			}
			for _, ban := range tc.notOut {
				assert.NotContains(t, out, ban)
			}
		})
	}

	// Status query failure → unified error
	t.Run("status-error", func(t *testing.T) {
		restore := newKardianosService
		newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
			f := newFakeService()
			f.statusErr = assert.AnError
			return f, nil
		}
		t.Cleanup(func() { newKardianosService = restore })

		err := runServiceStatus(nil, nil)
		assert.ErrorContains(t, err, "查询服务状态失败")
	})

	// createService failure → entry guard
	t.Run("create-failure", func(t *testing.T) {
		restore := newKardianosService
		newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
			return nil, assert.AnError
		}
		t.Cleanup(func() { newKardianosService = restore })

		err := runServiceStatus(nil, nil)
		assert.ErrorContains(t, err, "创建服务失败")
	})
}

// The createService-failure variant of runServiceRun: the config file exists
// and the service name is empty → service.New refuses → the "failed to
// create service object" error.
func TestRunServiceRun_CreateFailure(t *testing.T) {
	saveServiceGlobals(t)
	oldDir, oldName := serviceConfigDir, serviceName
	dir := t.TempDir()
	serviceConfigDir = dir
	serviceName = "" // createService → service.New rejects an empty service name
	t.Cleanup(func() { serviceConfigDir, serviceName = oldDir, oldName })
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte("log:\n  level: info\n"), 0o600))

	err := runServiceRun(nil, nil)
	assert.ErrorContains(t, err, "创建服务对象失败")
}

// The filepath.Abs failure fallback chain of createService: configPath is
// relative and Getwd fails (cwd deleted) → filepath.Abs(execPath) never
// consults Getwd for absolute input and always succeeds → falls back to
// joining "the executable's directory".
func TestCreateService_AbsFailureFallback(t *testing.T) {
	saveServiceGlobals(t)
	oldDir, oldArgs := serviceConfigDir, os.Args
	oldWd, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() {
		serviceConfigDir, os.Args = oldDir, oldArgs
		require.NoError(t, os.Chdir(oldWd))
	})

	gone := filepath.Join(t.TempDir(), "gone")
	require.NoError(t, os.MkdirAll(gone, 0o755))
	require.NoError(t, os.Chdir(gone))
	require.NoError(t, os.RemoveAll(gone)) // Getwd fails from here on

	serviceConfigDir = "relative-etc"
	os.Args = []string{"prog"}

	var gotCfg *service.Config
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, cfg *service.Config) (service.Service, error) {
		gotCfg = cfg
		return newFakeService(), nil
	}
	t.Cleanup(func() { newKardianosService = restore })

	_, err = createService()
	require.NoError(t, err)
	require.NotNil(t, gotCfg)
	// Fallback: the relative path is anchored under the executable's directory
	assert.Equal(t,
		filepath.Join(filepath.Dir(gotCfg.Executable), "relative-etc", "agent.yaml"),
		gotCfg.Arguments[1],
	)
}

// runServiceRun: empty configDir → defaultConfigDir fallback (made
// deterministic via an env var injection) → no agent.yaml in the directory →
// missing-config error.
func TestRunServiceRun_DefaultConfigDir(t *testing.T) {
	saveServiceGlobals(t)
	oldDir := serviceConfigDir
	serviceConfigDir = ""
	t.Cleanup(func() { serviceConfigDir = oldDir })
	t.Setenv("CROUPIER_CONFIG_DIR", t.TempDir()) // no agent.yaml in the directory

	err := runServiceRun(nil, nil)
	assert.ErrorContains(t, err, "配置文件不存在")
}

// runServiceRun's successful start path: the config file exists →
// createService (fake injected at the seam) → after svcObj.Start's synchronous
// check passes it returns nil immediately → runServiceRun returns nil; the
// background runAgentFunc stub returns an error, triggering the fake's Stop
// (confirmed by waitStopped).
func TestRunServiceRun_Starts(t *testing.T) {
	saveServiceGlobals(t)
	oldDir, oldName := serviceConfigDir, serviceName
	dir := t.TempDir()
	serviceConfigDir = dir
	serviceName = "croupier-agent-test"
	t.Cleanup(func() { serviceConfigDir, serviceName = oldDir, oldName })
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte("log:\n  level: info\n"), 0o600))
	stubRunAgentFunc(t, assert.AnError) // background start fails → svc.Stop

	fake := newFakeService()
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
		return fake, nil
	}
	t.Cleanup(func() { newKardianosService = restore })

	assert.NoError(t, runServiceRun(nil, nil))
	waitStopped(t, fake.stopped)
}

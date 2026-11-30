package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kardianos/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureServerStdout captures stdout output produced during a function call.
func captureServerStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	fn()
	_ = w.Close()
	os.Stdout = old
	return <-done
}

// platformFamily normalizes kardianos platform strings: linux+systemd returns
// "linux-systemd" rather than "linux"; older code compared exactly and always got false (a real bug,
// fixed 2026-09-22). This table pins the normalization semantics.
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

// Linux branch of createServerService: kardianos returns "linux-systemd" on linux+systemd;
// before the fix, == "linux" was always false, so the unit's network-online dependencies
// and the croupier run user were never written (asserted on the svcConfig captured at the service.New seam).
func TestCreateServerService_LinuxUnitOptions(t *testing.T) {
	saveServerServiceGlobals(t)
	oldDisplay := serviceDisplayName
	serviceConfigDir = t.TempDir()
	serviceName = "croupier-server-test"
	t.Cleanup(func() { serviceDisplayName = oldDisplay })

	var gotCfg *service.Config
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, cfg *service.Config) (service.Service, error) {
		gotCfg = cfg
		return newFakeServerSvc(), nil
	}
	t.Cleanup(func() { newKardianosService = restore })

	svc, err := createServerService()
	require.NoError(t, err)
	require.NotNil(t, svc)
	require.NotNil(t, gotCfg)
	assert.Equal(t, "croupier-server-test", gotCfg.Name)
	assert.Equal(t, "croupier", gotCfg.UserName)
	assert.Contains(t, gotCfg.Dependencies, "After=network-online.target")
	assert.Contains(t, gotCfg.Dependencies, "Wants=network-online.target")
}

// Three states and platform hints for runServerServiceStatus: a controllable fake is injected
// through the service.New seam; real systemd is never touched.
func TestRunServerServiceStatus_States(t *testing.T) {
	saveServerServiceGlobals(t)
	oldDisplay := serviceDisplayName
	serviceConfigDir = t.TempDir()
	serviceName = "croupier-server-test"
	serviceDisplayName = "Croupier Server Test"
	t.Cleanup(func() { serviceDisplayName = oldDisplay })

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
			wantOut:  []string{"运行中 ✓", "平台: linux-systemd", "systemctl status croupier-server-test", "journalctl -u croupier-server-test -f"},
			notOut:   []string{"PowerShell"},
		},
		{
			name:     "stopped-linux",
			status:   service.StatusStopped,
			platform: "linux-systemd",
			wantOut:  []string{"已停止", "systemctl status croupier-server-test"},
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
			wantOut:  []string{"运行中 ✓", "平台: windows-service", "PowerShell: Get-Service croupier-server-test", "services.msc"},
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
				f := newFakeServerSvc()
				f.platform = tc.platform
				f.status = tc.status
				return f, nil
			}
			t.Cleanup(func() { newKardianosService = restore })

			var err error
			out := captureServerStdout(t, func() { err = runServerServiceStatus(nil, nil) })
			require.NoError(t, err)
			for _, want := range tc.wantOut {
				assert.Contains(t, out, want)
			}
			for _, ban := range tc.notOut {
				assert.NotContains(t, out, ban)
			}
		})
	}

	// Status query failure -> unified error
	t.Run("status-error", func(t *testing.T) {
		restore := newKardianosService
		newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
			f := newFakeServerSvc()
			f.statusErr = assert.AnError
			return f, nil
		}
		t.Cleanup(func() { newKardianosService = restore })

		err := runServerServiceStatus(nil, nil)
		assert.ErrorContains(t, err, "查询服务状态失败")
	})

	// createServerService failure -> entry guard
	t.Run("create-failure", func(t *testing.T) {
		restore := newKardianosService
		newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
			return nil, assert.AnError
		}
		t.Cleanup(func() { newKardianosService = restore })

		err := runServerServiceStatus(nil, nil)
		assert.ErrorContains(t, err, "创建服务失败")
	})
}

// createServerService failure variant of runServerServiceRun: the config file exists but
// the service name is missing -> service.New rejects -> "failed to create service object".
func TestRunServerServiceRun_CreateFailure(t *testing.T) {
	saveServerServiceGlobals(t)
	oldName := serviceName
	dir := t.TempDir()
	serviceConfigDir = dir
	serviceName = ""
	t.Cleanup(func() { serviceName = oldName })
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.yaml"), []byte("log:\n  level: info\n"), 0o600))

	err := runServerServiceRun(nil, nil)
	assert.ErrorContains(t, err, "创建服务对象失败")
}

// Abs-failure fallback chain in createServerService: configPath is relative and Getwd fails
// (constructed by deleting the cwd) -> fall back to joining with the executable's directory; the
// relative directory must not be silently dropped (Abs's err return clears the destination variable,
// and an older implementation lost the directory during the join).
func TestCreateServerService_AbsFailureFallback(t *testing.T) {
	saveServerServiceGlobals(t)
	oldArgs := os.Args
	oldWd, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() {
		os.Args = oldArgs
		require.NoError(t, os.Chdir(oldWd))
	})

	gone := filepath.Join(t.TempDir(), "gone")
	require.NoError(t, os.MkdirAll(gone, 0o755))
	require.NoError(t, os.Chdir(gone))
	require.NoError(t, os.RemoveAll(gone)) // Getwd fails after this

	serviceConfigDir = "relative-etc"
	os.Args = []string{"prog"}

	var gotCfg *service.Config
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, cfg *service.Config) (service.Service, error) {
		gotCfg = cfg
		return newFakeServerSvc(), nil
	}
	t.Cleanup(func() { newKardianosService = restore })

	_, err = createServerService()
	require.NoError(t, err)
	require.NotNil(t, gotCfg)
	assert.Equal(t,
		filepath.Join(filepath.Dir(gotCfg.Executable), "relative-etc", "server.yaml"),
		gotCfg.Arguments[1],
	)
}

// runServerServiceRun: empty configDir -> defaultServerConfigDir fallback (env var injection keeps it
// deterministic) -> no server.yaml in the directory -> missing-config error.
func TestRunServerServiceRun_DefaultConfigDir(t *testing.T) {
	saveServerServiceGlobals(t)
	oldDir := serviceConfigDir
	serviceConfigDir = ""
	t.Cleanup(func() { serviceConfigDir = oldDir })
	t.Setenv("CROUPIER_CONFIG_DIR", t.TempDir()) // no server.yaml in the directory

	err := runServerServiceRun(nil, nil)
	assert.ErrorContains(t, err, "配置文件不存在")
}

// Successful start path of runServerServiceRun: config file exists -> createServerService
// (fake injected at the seam) -> svcObj.Start passes its synchronous check and returns nil ->
// runServerServiceRun returns nil; the background runServerFunc stub returns an error, triggering
// the fake's Stop (confirmed by waitServerStopped).
func TestRunServerServiceRun_Starts(t *testing.T) {
	saveServerServiceGlobals(t)
	oldDir, oldName := serviceConfigDir, serviceName
	dir := t.TempDir()
	serviceConfigDir = dir
	serviceName = "croupier-server-test"
	t.Cleanup(func() { serviceConfigDir, serviceName = oldDir, oldName })
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.yaml"), []byte("log:\n  level: info\n"), 0o600))
	stubRunServerFunc(t, assert.AnError) // background start failure -> svc.Stop

	fake := newFakeServerSvc()
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
		return fake, nil
	}
	t.Cleanup(func() { newKardianosService = restore })

	assert.NoError(t, runServerServiceRun(nil, nil))
	waitServerStopped(t, fake.stopped)
}

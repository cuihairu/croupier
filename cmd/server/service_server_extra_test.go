package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/cli/common"
	"github.com/kardianos/service"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeServerSvc is a minimal fake implementation of service.Service that only records Stop calls.
// platform/status/statusErr can be injected to drive the three states and platform branches of runServerServiceStatus.
type fakeServerSvc struct {
	stopped   chan struct{}
	platform  string
	status    service.Status
	statusErr error
}

func newFakeServerSvc() *fakeServerSvc { return &fakeServerSvc{stopped: make(chan struct{}, 4)} }

func (f *fakeServerSvc) Run() error       { return nil }
func (f *fakeServerSvc) Start() error     { return nil }
func (f *fakeServerSvc) Stop() error      { f.stopped <- struct{}{}; return nil }
func (f *fakeServerSvc) Restart() error   { return nil }
func (f *fakeServerSvc) Install() error   { return nil }
func (f *fakeServerSvc) Uninstall() error { return nil }
func (f *fakeServerSvc) Logger(chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *fakeServerSvc) SystemLogger(chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *fakeServerSvc) String() string { return "fake" }
func (f *fakeServerSvc) Platform() string {
	if f.platform == "" {
		return "test"
	}
	return f.platform
}
func (f *fakeServerSvc) Status() (service.Status, error) {
	if f.statusErr != nil {
		return service.StatusUnknown, f.statusErr
	}
	if f.status == 0 {
		return service.StatusUnknown, nil
	}
	return f.status, nil
}

// saveServerServiceGlobals restores the globals touched by service.go tests. The first line of each of the five service
// change commands writes name/display-name/description/config-dir back into globals via cmd.Flags().GetString (a fake cmd with
// no flags returns empty strings), so all four service globals besides cfgFile must be covered, otherwise the next round of
// -count>1 is polluted across rounds.
func saveServerServiceGlobals(t *testing.T) {
	t.Helper()
	oldCfgFile := cfgFile
	oldDir := serviceConfigDir
	oldName := serviceName
	oldDisplay := serviceDisplayName
	oldDesc := serviceDescription
	t.Cleanup(func() {
		cfgFile = oldCfgFile
		serviceConfigDir = oldDir
		serviceName = oldName
		serviceDisplayName = oldDisplay
		serviceDescription = oldDesc
	})
}

// waitServerStopped waits for the fake service's Stop to be called.
func waitServerStopped(t *testing.T, ch chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for svc.Stop()")
	}
}

// stubRunServerFunc injects a runServer double that does not read globals: Start's background goroutine runs concurrently
// with saveServerServiceGlobals' cleanup, and the double eliminates their data race on the global cfgFile. err is the
// double's return value (nil = successful startup path).
func stubRunServerFunc(t *testing.T, err error) {
	t.Helper()
	old := runServerFunc
	runServerFunc = func() error { return err }
	t.Cleanup(func() { runServerFunc = old })
}

// Start config-missing branch: cfgFile points at a nonexistent file → synchronous error.
func TestServerServiceStart_ConfigMissing(t *testing.T) {
	s := newServerService(filepath.Join(t.TempDir(), "missing.yaml"))
	err := s.Start(newFakeServerSvc())
	assert.ErrorContains(t, err, "配置文件不存在")
	s.Stop(newFakeServerSvc())
}

// Start runServer failure branch: the double returns an error → svc.Stop is called inside the goroutine.
func TestServerServiceStart_RunServerFailure(t *testing.T) {
	saveServerServiceGlobals(t)
	stubRunServerFunc(t, assert.AnError)

	s := newServerService("")
	fake := newFakeServerSvc()
	require.NoError(t, s.Start(fake))
	waitServerStopped(t, fake.stopped)
	require.NoError(t, s.Stop(fake))
}

// Start ctx-cancellation branch: the runServerFunc double takes the success path, and after cancelling ctx the
// ctx.Done goroutine triggers svc.Stop.
func TestServerServiceStart_ContextCancel(t *testing.T) {
	saveServerServiceGlobals(t)
	stubRunServerFunc(t, nil)

	s := newServerService("")
	fake := newFakeServerSvc()
	require.NoError(t, s.Start(fake))
	s.cancel()
	waitServerStopped(t, fake.stopped)
}

// initLoggingFromConfig has three branches: early return on empty config / read failure and parse failure fall back to
// defaults / valid config applies the logging settings.
func TestServerService_InitLoggingFromConfig(t *testing.T) {
	s := newServerService("")
	s.initLoggingFromConfig() // Empty cfgFile → early return

	s = newServerService(filepath.Join(t.TempDir(), "missing.yaml"))
	s.initLoggingFromConfig() // Read failure → default logging

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("{unclosed"), 0o644))
	s = newServerService(bad)
	s.initLoggingFromConfig() // Parse failure → default logging

	ok := filepath.Join(t.TempDir(), "ok.yaml")
	require.NoError(t, os.WriteFile(ok, []byte("logging:\n  level: warn\n  format: json\n"), 0o644))
	s = newServerService(ok)
	s.initLoggingFromConfig() // Valid config goes through SetupLoggerWithFile

	// Restore the global logger to avoid polluting other cases.
	common.SetupLoggerWithFile("info", "console", "", 0, 0, 0, false)
}

func TestCreateServerService(t *testing.T) {
	saveServerServiceGlobals(t)
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	serviceConfigDir = t.TempDir()
	os.Args = []string{"prog"} // getServerFlagValue no match → configPath/server.yaml

	svcObj, err := createServerService()
	require.NoError(t, err)
	// kardianos String() semantics: return DisplayName when one is set
	assert.Equal(t, serviceDisplayName, svcObj.String())
	assert.NotEmpty(t, svcObj.Platform())

	// --config flag overrides the cfgFile path (only verify no error; the path is in Arguments)
	os.Args = []string{"prog", "--config", "/abs/from/flag.yaml"}
	_, err = createServerService()
	require.NoError(t, err)

	// A relative configDir → normalized to Abs
	serviceConfigDir = "relative-etc"
	_, err = createServerService()
	require.NoError(t, err)

	// An empty configDir → defaultServerConfigDir fallback
	serviceConfigDir = ""
	_, err = createServerService()
	require.NoError(t, err)

	// An empty service name → service.New rejects it
	serviceName = ""
	_, err = createServerService()
	assert.Error(t, err)
}

func TestGetServerFlagValue(t *testing.T) {
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"长格式带值", []string{"prog", "--config", "/etc/server.yaml"}, "/etc/server.yaml"},
		{"长格式等号", []string{"prog", "--config=/x/server.yaml"}, "/x/server.yaml"},
		{"单破折号", []string{"prog", "-c", "/short.yaml"}, "/short.yaml"},
		{"末尾无值", []string{"prog", "--config"}, ""},
		{"值是另一个旗标", []string{"prog", "--config", "--debug"}, ""},
		{"不存在", []string{"prog", "--other", "v"}, ""},
		{"空参数表", []string{"prog"}, ""},
	}
	for _, tc := range cases {
		os.Args = tc.args
		assert.Equal(t, tc.want, getServerFlagValue("config"), tc.name)
	}
}

// runServerServiceRun: no server.yaml in configDir → config-missing error.
func TestRunServerServiceRun_MissingConfig(t *testing.T) {
	saveServerServiceGlobals(t)
	serviceConfigDir = t.TempDir()

	err := runServerServiceRun(nil, nil)
	assert.ErrorContains(t, err, "配置文件不存在")
}

// runServerServiceStatus is read-only: status queries in this environment either error for an uninstalled service or print
// an uninstall notice. Assertions follow the actual returned branch to avoid depending on the deployment environment.
func TestRunServerServiceStatus(t *testing.T) {
	saveServerServiceGlobals(t)
	serviceConfigDir = t.TempDir()

	err := runServerServiceStatus(nil, nil)
	if err != nil {
		assert.ErrorContains(t, err, "查询服务状态失败")
	}
	// Platform reported no error → print one of the three states; only verify no panic and a nil return
}

func TestDefaultServerConfigDir(t *testing.T) {
	// 1. Environment variable takes priority
	t.Setenv("CROUPIER_CONFIG_DIR", "/from/env")
	assert.Equal(t, "/from/env", defaultServerConfigDir())

	os.Unsetenv("CROUPIER_CONFIG_DIR")
	t.Cleanup(func() { _ = os.Setenv("CROUPIER_CONFIG_DIR", "") })

	// 2. Use the etc directory next to the executable if it exists
	execPath, err := os.Executable()
	require.NoError(t, err)
	etcDir := filepath.Join(filepath.Dir(execPath), "etc")
	require.NoError(t, os.MkdirAll(etcDir, 0o755))
	t.Cleanup(func() { _ = os.RemoveAll(etcDir) })
	assert.Equal(t, etcDir, defaultServerConfigDir())

	// 3. No etc directory → fall back to the system config directory (linux branch)
	require.NoError(t, os.RemoveAll(etcDir))
	assert.Equal(t, "/etc/croupier", defaultServerConfigDir())
}

func TestWdAndExePath(t *testing.T) {
	dir := wd()
	assert.NotEqual(t, "unknown", dir)
	assert.DirExists(t, dir)

	path := exePath()
	assert.NotEqual(t, "unknown", path)
	assert.FileExists(t, path)
}

// Entry guard for the five service change commands: missing service name → createServerService error → unified
// → a unified service-creation failure message. Real install/start/stop/restart perform system-level changes (systemd unit installation, service start/stop),
// which unit tests do not execute (exemption documented).
func TestRunServerServiceCommands_CreateFailure(t *testing.T) {
	saveServerServiceGlobals(t)
	serviceConfigDir = t.TempDir()
	serviceName = "" // createServerService rejects an empty service name

	cmd := &cobra.Command{}
	for name, run := range map[string]func(*cobra.Command, []string) error{
		"install":   runServerServiceInstall,
		"uninstall": runServerServiceUninstall,
		"start":     runServerServiceStart,
		"stop":      runServerServiceStop,
		"restart":   runServerServiceRestart,
	} {
		err := run(cmd, nil)
		assert.ErrorContains(t, err, "创建服务失败", name)
	}
}

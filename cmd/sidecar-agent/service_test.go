package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeService is a minimal fake implementation of service.Service that only records Stop calls.
// platform/status/statusErr are injectable and drive runServiceStatus's three states and platform
// branches.
type fakeService struct {
	stopped   chan struct{}
	platform  string
	status    service.Status
	statusErr error
}

func newFakeService() *fakeService { return &fakeService{stopped: make(chan struct{}, 4)} }

func (f *fakeService) Run() error       { return nil }
func (f *fakeService) Start() error     { return nil }
func (f *fakeService) Stop() error      { f.stopped <- struct{}{}; return nil }
func (f *fakeService) Restart() error   { return nil }
func (f *fakeService) Install() error   { return nil }
func (f *fakeService) Uninstall() error { return nil }
func (f *fakeService) Logger(errs chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *fakeService) SystemLogger(errs chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *fakeService) String() string { return "fake" }
func (f *fakeService) Platform() string {
	if f.platform == "" {
		return "test"
	}
	return f.platform
}
func (f *fakeService) Status() (service.Status, error) {
	if f.statusErr != nil {
		return service.StatusUnknown, f.statusErr
	}
	if f.status == 0 {
		return service.StatusUnknown, nil
	}
	return f.status, nil
}

// saveServiceGlobals restores the globals touched by tests. The first line of each of service's four
// run-mutation commands writes name/display-name/description/config-dir back into globals via
// cmd.Flags().GetString (returning the empty string when a fake cmd has no flags), so all five globals
// must be restored here, or the next round with -count>1 would be polluted cross-round.
func saveServiceGlobals(t *testing.T) {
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

func waitStopped(t *testing.T, ch chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for svc.Stop()")
	}
}

// stubRunAgentFunc injects a runAgent stand-in that does not read globals: Start's background
// goroutine runs concurrently with saveServiceGlobals' cleanup, and the stand-in eliminates their
// data race on the global cfgFile. err is the stand-in's return value (nil = successful startup path).
func stubRunAgentFunc(t *testing.T, err error) {
	t.Helper()
	old := runAgentFunc
	runAgentFunc = func() error { return err }
	t.Cleanup(func() { runAgentFunc = old })
}

// Start's runAgent failure branch: the stand-in returns an error -> svc.Stop is called inside the
// goroutine.
func TestAgentServiceStart_RunAgentFailure(t *testing.T) {
	stubRunAgentFunc(t, assert.AnError)

	svc := newAgentService("")
	fake := newFakeService()
	require.NoError(t, svc.Start(fake))
	waitStopped(t, fake.stopped)

	// Stop method: cancels ctx and logs. The runner already exited with an error, so Stop must
	// report that error truthfully to the service manager (AUD-004), not disguise it as a clean
	// shutdown.
	err := svc.Stop(fake)
	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "agent runner 以错误退出")
}

// Start's ctx cancellation branch: the runAgentFunc stand-in takes the success path; after ctx is
// cancelled, the ctx.Done goroutine triggers svc.Stop.
func TestAgentServiceStart_ContextCancel(t *testing.T) {
	stubRunAgentFunc(t, nil)

	svc := newAgentService("")
	fake := newFakeService()
	require.NoError(t, svc.Start(fake))
	svc.cancel()
	waitStopped(t, fake.stopped)
	// svc.Stop() on the ctx.Done branch is reported immediately by fakeService (it does not wait
	// for done); Start.func1's success path still writes "service started" to stdout before
	// close(done). If the test returns right after waitStopped, the tail of Start.func1 keeps
	// writing stdout when the next test swaps in a new os.Stdout (proven by -race on 2026-11-12:
	// under shuffle, TestPrintVersionInfo's captureAgentStdout races with the tail reading
	// os.Stdout). Wait for done to converge.
	select {
	case <-svc.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Start.func1 to finish")
	}
}

// writeAgentConfigForStart seeds an agent config that can actually start a listener (empty
// upstream address).
func writeAgentConfigForStart(t *testing.T, dir, port string) string {
	t.Helper()
	path := filepath.Join(dir, "agent.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`
server:
  addr: ""
  insecure: true
agent:
  gameId: demo-game
  env: development
  localAddr: "127.0.0.1:`+port+`"
`), 0o644))
	return path
}

// Start's runAgent success branch: print "service started" once the gateway listener is ready,
// then converge on SIGTERM.
func TestAgentServiceStart_RunAgentSuccess(t *testing.T) {
	saveServiceGlobals(t)
	cfgFile = writeAgentConfigForStart(t, t.TempDir(), "18932")

	svc := newAgentService(cfgFile)
	fake := newFakeService()
	require.NoError(t, svc.Start(fake))

	// Listener ready -> runAgent has entered signal wait (the success branch).
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:18932", 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("local gateway never came up: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
	// Service manager semantics: Stop is called by the manager -> cancel ctx -> the ctx.Done
	// goroutine triggers svc.Stop.
	require.NoError(t, svc.Stop(fake))
	waitStopped(t, fake.stopped)
}

func TestCreateService_ConfigPathVariants(t *testing.T) {
	oldDir := serviceConfigDir
	oldArgs := os.Args
	t.Cleanup(func() { serviceConfigDir = oldDir; os.Args = oldArgs })

	// Relative path + os.Args carries --config -> getFlagValue hits the override.
	serviceConfigDir = "relative-etc"
	os.Args = []string{"prog", "--config", "/abs/from/flag.yaml"}
	_, err := createService()
	require.NoError(t, err)

	// config-dir empty -> defaultConfigDir fallback.
	serviceConfigDir = ""
	os.Args = []string{"prog"}
	_, err = createService()
	require.NoError(t, err)
}

func TestCreateService(t *testing.T) {
	svc, err := createService()
	require.NoError(t, err)
	// kardianos String() semantics: returns DisplayName when DisplayName is set.
	assert.Equal(t, serviceDisplayName, svc.String())
	assert.NotEmpty(t, svc.Platform())

	// Empty config name -> service.New rejects.
	oldName := serviceName
	serviceName = ""
	_, err = createService()
	serviceName = oldName
	assert.Error(t, err)
}

func TestGetFlagValue(t *testing.T) {
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"长格式带值", []string{"prog", "--config", "/etc/agent.yaml"}, "/etc/agent.yaml"},
		{"长格式等号", []string{"prog", "--config=/x/agent.yaml"}, "/x/agent.yaml"},
		{"短格式带值", []string{"prog", "-c", "/short.yaml"}, "/short.yaml"},
		{"末尾无值", []string{"prog", "--config"}, ""},
		{"值是另一个旗标", []string{"prog", "--config", "--debug"}, ""},
		{"等号空值", []string{"prog", "--config="}, ""},
		{"不存在", []string{"prog", "--other", "v"}, ""},
		{"空参数表", []string{"prog"}, ""},
	}
	for _, tc := range cases {
		os.Args = tc.args
		assert.Equal(t, tc.want, getFlagValue("config"), tc.name)
	}
}

func TestRunServiceRun_MissingConfig(t *testing.T) {
	saveServiceGlobals(t)
	oldDir := serviceConfigDir
	serviceConfigDir = t.TempDir() // the directory has no agent.yaml inside
	t.Cleanup(func() { serviceConfigDir = oldDir })

	err := runServiceRun(nil, nil)
	assert.ErrorContains(t, err, "配置文件不存在")
}

func TestDefaultConfigDir(t *testing.T) {
	// 1. Environment variable takes priority.
	t.Setenv("CROUPIER_CONFIG_DIR", "/from/env")
	assert.Equal(t, "/from/env", defaultConfigDir())

	os.Unsetenv("CROUPIER_CONFIG_DIR")
	t.Cleanup(func() { _ = os.Setenv("CROUPIER_CONFIG_DIR", "") })

	// 2. Use the etc directory next to the executable when it exists.
	execPath, err := os.Executable()
	require.NoError(t, err)
	etcDir := filepath.Join(filepath.Dir(execPath), "etc")
	require.NoError(t, os.MkdirAll(etcDir, 0o755))
	t.Cleanup(func() { _ = os.RemoveAll(etcDir) })
	assert.Equal(t, etcDir, defaultConfigDir())

	// 3. No etc directory -> fall back to the system config directory (linux branch).
	require.NoError(t, os.RemoveAll(etcDir))
	assert.Equal(t, "/etc/croupier", defaultConfigDir())
}

// runServiceStatus is read-only: in this environment, a status query errors (or prints a
// not-installed notice) for an uninstalled service. Assertions follow whichever branch actually
// returns, avoiding dependence on whether the deployment environment has a service with the same
// name installed.
func TestRunServiceStatus(t *testing.T) {
	err := runServiceStatus(nil, nil)
	if err != nil {
		assert.ErrorContains(t, err, "查询服务状态失败")
		return
	}
	// No platform error -> the service name must have been printed (one of running/stopped/not
	// installed). runServiceStatus writes stdout directly; here we only verify no panic and a nil
	// return.
}

func TestPrintVersionInfo(t *testing.T) {
	oldVer, oldCommit, oldBuild := Version, GitCommit, BuildTime
	t.Cleanup(func() { Version, GitCommit, BuildTime = oldVer, oldCommit, oldBuild })

	// Version line only (GitCommit=unknown, BuildTime empty).
	Version, GitCommit, BuildTime = "vtest", "unknown", ""
	out := captureAgentStdout(t, PrintVersionInfo)
	assert.Contains(t, out, "Croupier Agent vtest")
	assert.NotContains(t, out, "Git commit")

	// All three lines.
	Version, GitCommit, BuildTime = "vtest", "abc123", "2026-01-01"
	out = captureAgentStdout(t, PrintVersionInfo)
	assert.True(t, strings.Contains(out, "Git commit: abc123") && strings.Contains(out, "Build time: 2026-01-01"))
}

// Entry guard of the five service mutation commands: a missing service name -> createService
// errors -> the uniform "create service failed" message. Real install/start/stop/restart perform
// system-level changes (systemd unit installation, service start/stop); unit tests do not execute
// that part (documented exemption).
func TestRunServiceCommands_CreateFailure(t *testing.T) {
	saveServiceGlobals(t)
	serviceConfigDir = t.TempDir()
	serviceName = "" // createService rejects an empty service name

	cmd := &cobra.Command{}
	for name, run := range map[string]func(*cobra.Command, []string) error{
		"install":   runServiceInstall,
		"uninstall": runServiceUninstall,
		"start":     runServiceStart,
		"stop":      runServiceStop,
		"restart":   runServiceRestart,
	} {
		err := run(cmd, nil)
		assert.ErrorContains(t, err, "创建服务失败", name)
	}
}

// Coverage sweep round 25 (wt-api): the cmd/server service mutation command
// bodies — runServerServiceInstall/Uninstall/Start/Stop/Restart, all five —
// are tested directly across their branch matrix by injecting a controllable
// fake (status/statusErr + per-method errors + call counters) through the
// newKardianosService seam, without touching real systemd (same batch as the
// cmd/agent side service_wings_r25_test.go; the cmd-2 exemption narrows as
// both packages are covered). The invocation shape follows the
// service_status_extra_test.go precedent: call the run* function bodies
// directly (install gets an empty cobra.Command — its first lines write back
// globals via Flags().GetString; saveServerServiceGlobals restores them as a
// safety net).
package main

import (
	"errors"
	"os"
	"testing"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serverSvcCmdFake is a controllable fake service for the five mutation
// commands (isomorphic to the agent-side svcCmdFake; the two packages'
// tests compile independently, nothing shared). The counters back
// "early-exit without reaching the call" assertions (as opposed to only
// inspecting error strings).
type serverSvcCmdFake struct {
	status                                      service.Status
	statusErr                                   error
	installErr, uninstallErr, startErr, stopErr error
	installs, uninstalls, starts, stops         int
}

func (f *serverSvcCmdFake) Run() error     { return nil }
func (f *serverSvcCmdFake) Restart() error { return nil }
func (f *serverSvcCmdFake) Start() error {
	if f.startErr != nil {
		return f.startErr
	}
	f.starts++
	return nil
}
func (f *serverSvcCmdFake) Stop() error {
	if f.stopErr != nil {
		return f.stopErr
	}
	f.stops++
	return nil
}
func (f *serverSvcCmdFake) Install() error {
	if f.installErr != nil {
		return f.installErr
	}
	f.installs++
	return nil
}
func (f *serverSvcCmdFake) Uninstall() error {
	if f.uninstallErr != nil {
		return f.uninstallErr
	}
	f.uninstalls++
	return nil
}
func (f *serverSvcCmdFake) Logger(chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *serverSvcCmdFake) SystemLogger(chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *serverSvcCmdFake) String() string   { return "server-svc-cmd-fake" }
func (f *serverSvcCmdFake) Platform() string { return "linux-systemd" }
func (f *serverSvcCmdFake) Status() (service.Status, error) {
	if f.statusErr != nil {
		return service.StatusUnknown, f.statusErr
	}
	return f.status, nil
}

// injectServerSvcCmdFake injects through the newKardianosService seam and
// returns the fake for assertions.
func injectServerSvcCmdFake(t *testing.T) *serverSvcCmdFake {
	t.Helper()
	fake := &serverSvcCmdFake{}
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
		return fake, nil
	}
	t.Cleanup(func() { newKardianosService = restore })
	return fake
}

// injectServerSvcCreateError is the createServerService failure wing.
func injectServerSvcCreateError(t *testing.T) {
	t.Helper()
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
		return nil, errors.New("svc construct denied")
	}
	t.Cleanup(func() { newKardianosService = restore })
}

func TestRunServerServiceInstall_Branches(t *testing.T) {
	saveServerServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectServerSvcCreateError(t)
		require.ErrorContains(t, runServerServiceInstall(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("already-exists", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		require.ErrorContains(t, runServerServiceInstall(&cobra.Command{}, nil), "已存在")
		assert.Zero(t, fake.installs, "已存在即早退，Install 不得触达")
	})

	t.Run("install-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.installErr = errors.New("unit write denied")
		require.ErrorContains(t, runServerServiceInstall(&cobra.Command{}, nil), "安装服务失败")
	})

	t.Run("success", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceInstall(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.installs)
		// The server side prints the full platform string (the agent side only
		// prints [:1]; each package locks its own contract)
		assert.Contains(t, out, "平台: linux-systemd")
		assert.Contains(t, out, "安装成功")
	})
}

func TestRunServerServiceUninstall_Branches(t *testing.T) {
	saveServerServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectServerSvcCreateError(t)
		require.ErrorContains(t, runServerServiceUninstall(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServerServiceUninstall(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		require.ErrorContains(t, runServerServiceUninstall(&cobra.Command{}, nil), "不存在")
		assert.Zero(t, fake.uninstalls)
	})

	t.Run("running-stop-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.stopErr = errors.New("stop timed out")
		require.ErrorContains(t, runServerServiceUninstall(&cobra.Command{}, nil), "停止服务失败")
		assert.Zero(t, fake.uninstalls)
	})

	t.Run("stopped-uninstall-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusStopped
		fake.uninstallErr = errors.New("unit busy")
		require.ErrorContains(t, runServerServiceUninstall(&cobra.Command{}, nil), "卸载服务失败")
	})

	// running + clean Stop: waits 2s, then uninstall succeeds (the sleep wing
	// is covered by the success path)
	t.Run("running-success", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceUninstall(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.stops)
		assert.Equal(t, 1, fake.uninstalls)
		assert.Contains(t, out, "已卸载")
	})
}

func TestRunServerServiceStart_Branches(t *testing.T) {
	saveServerServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectServerSvcCreateError(t)
		require.ErrorContains(t, runServerServiceStart(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServerServiceStart(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown-hint-install", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		err := runServerServiceStart(&cobra.Command{}, nil)
		require.ErrorContains(t, err, "不存在")
		assert.Contains(t, err.Error(), "service install")
		assert.Zero(t, fake.starts)
	})

	t.Run("already-running", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceStart(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Contains(t, out, "已在运行中")
		assert.Zero(t, fake.starts, "已在运行即早退，Start 不得触达")
	})

	t.Run("start-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusStopped
		fake.startErr = errors.New("start denied")
		require.ErrorContains(t, runServerServiceStart(&cobra.Command{}, nil), "启动服务失败")
	})

	t.Run("success", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusStopped
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceStart(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.starts)
		assert.Contains(t, out, "已启动")
	})
}

func TestRunServerServiceStop_Branches(t *testing.T) {
	saveServerServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectServerSvcCreateError(t)
		require.ErrorContains(t, runServerServiceStop(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServerServiceStop(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		require.ErrorContains(t, runServerServiceStop(&cobra.Command{}, nil), "不存在")
		assert.Zero(t, fake.stops)
	})

	t.Run("already-stopped", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusStopped
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceStop(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Contains(t, out, "已停止")
		assert.NotContains(t, out, "✅", "已停止早退翼不打成功标")
		assert.Zero(t, fake.stops, "已停止即早退，Stop 不得触达")
	})

	t.Run("stop-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.stopErr = errors.New("stop denied")
		require.ErrorContains(t, runServerServiceStop(&cobra.Command{}, nil), "停止服务失败")
	})

	t.Run("success", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceStop(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.stops)
		assert.Contains(t, out, "✅")
	})
}

func TestRunServerServiceRestart_Branches(t *testing.T) {
	saveServerServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectServerSvcCreateError(t)
		require.ErrorContains(t, runServerServiceRestart(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServerServiceRestart(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		require.ErrorContains(t, runServerServiceRestart(&cobra.Command{}, nil), "不存在")
		assert.Zero(t, fake.starts)
	})

	t.Run("running-stop-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.stopErr = errors.New("stop timed out")
		require.ErrorContains(t, runServerServiceRestart(&cobra.Command{}, nil), "停止服务失败")
		assert.Zero(t, fake.starts)
	})

	// running + clean Stop then a failed Start: covers the Stop → 2s wait →
	// Start-error wing
	t.Run("running-start-error", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.startErr = errors.New("start denied")
		require.ErrorContains(t, runServerServiceRestart(&cobra.Command{}, nil), "启动服务失败")
		assert.Equal(t, 1, fake.stops)
	})

	// stopped: skips the Stop block and goes straight to Start (the
	// status != Running branch)
	t.Run("stopped-success", func(t *testing.T) {
		fake := injectServerSvcCmdFake(t)
		fake.status = service.StatusStopped
		var err error
		out := captureServerStdout(t, func() { err = runServerServiceRestart(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Zero(t, fake.stops, "stopped 重启不触达 Stop")
		assert.Equal(t, 1, fake.starts)
		assert.Contains(t, out, "已重启")
	})
}

// The panic-recovery wing of the Start background goroutine (154-156): a
// runServerFunc stub, mirroring the runAgentFunc one, that panics → recover
// catches it → svc.Stop. Existing cases only covered the error-return and
// success wings; the panic wing was never reached.
func TestServerServiceStart_RunServerPanic(t *testing.T) {
	saveServerServiceGlobals(t)
	old := runServerFunc
	runServerFunc = func() error { panic("r25 panic wing") }
	t.Cleanup(func() { runServerFunc = old })

	s := newServerService("")
	fake := newFakeServerSvc()
	require.NoError(t, s.Start(fake))
	waitServerStopped(t, fake.stopped)
	require.NoError(t, s.Stop(fake))
}

// The Getwd failure wing of wd (595): chdir into a deleted directory to
// produce ENOENT. The package has no t.Parallel (sequential execution), so
// process-level cwd manipulation is safe; the original directory is restored
// at the end.
func TestWd_GetwdFailureWing(t *testing.T) {
	home, err := os.Getwd()
	require.NoError(t, err)
	doomed := t.TempDir()
	require.NoError(t, os.Chdir(doomed))
	require.NoError(t, os.RemoveAll(doomed))
	t.Cleanup(func() { _ = os.Chdir(home) })
	assert.Equal(t, "unknown", wd())
}

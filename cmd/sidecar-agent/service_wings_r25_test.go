// Coverage sweep round 25 (wt-api): cmd/sidecar-agent service mutation command
// bodies -- the five install/uninstall/start/stop/restart bodies are tested
// directly across their full branch matrix by injecting a controllable fake
// (status/statusErr + per-method errors + call counters) through the
// newKardianosService seam, without touching real systemd. The cmd-2 exemption
// narrows accordingly: the mutation surface is a system-level change only on the
// real path where no seam is injected; below the seam, every error/early-exit/
// success branch of the five bodies is constructible. The call shape follows the
// service_status_extra_test.go precedent: call the run* function bodies directly
// (install passes an empty cobra.Command -- its first lines write globals back
// via Flags().GetString, with saveServiceGlobals restoring them).
package main

import (
	"errors"
	"testing"

	"github.com/kardianos/service"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// svcCmdFake: a controllable fake service for the five mutation commands.
// status/statusErr drives the pre-flight status query branches, per-method errors
// drive the syscall error wings, and the counters support "early exit without
// reaching that call" assertions (as opposed to only checking error strings).
type svcCmdFake struct {
	status                                      service.Status
	statusErr                                   error
	installErr, uninstallErr, startErr, stopErr error
	installs, uninstalls, starts, stops         int
}

func (f *svcCmdFake) Run() error     { return nil }
func (f *svcCmdFake) Restart() error { return nil }
func (f *svcCmdFake) Start() error {
	if f.startErr != nil {
		return f.startErr
	}
	f.starts++
	return nil
}
func (f *svcCmdFake) Stop() error {
	if f.stopErr != nil {
		return f.stopErr
	}
	f.stops++
	return nil
}
func (f *svcCmdFake) Install() error {
	if f.installErr != nil {
		return f.installErr
	}
	f.installs++
	return nil
}
func (f *svcCmdFake) Uninstall() error {
	if f.uninstallErr != nil {
		return f.uninstallErr
	}
	f.uninstalls++
	return nil
}
func (f *svcCmdFake) Logger(chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *svcCmdFake) SystemLogger(chan<- error) (service.Logger, error) {
	return service.ConsoleLogger, nil
}
func (f *svcCmdFake) String() string   { return "svc-cmd-fake" }
func (f *svcCmdFake) Platform() string { return "linux-systemd" }
func (f *svcCmdFake) Status() (service.Status, error) {
	if f.statusErr != nil {
		return service.StatusUnknown, f.statusErr
	}
	return f.status, nil
}

// injectSvcCmdFake: newKardianosService seam injection (same pattern as
// service_status_extra_test.go), returning the fake for assertions.
func injectSvcCmdFake(t *testing.T) *svcCmdFake {
	t.Helper()
	fake := &svcCmdFake{}
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
		return fake, nil
	}
	t.Cleanup(func() { newKardianosService = restore })
	return fake
}

// injectSvcCreateError: the createService failure wing (newKardianosService returns an error).
func injectSvcCreateError(t *testing.T) {
	t.Helper()
	restore := newKardianosService
	newKardianosService = func(_ service.Interface, _ *service.Config) (service.Service, error) {
		return nil, errors.New("svc construct denied")
	}
	t.Cleanup(func() { newKardianosService = restore })
}

func TestRunServiceInstall_Branches(t *testing.T) {
	saveServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectSvcCreateError(t)
		require.ErrorContains(t, runServiceInstall(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("already-exists", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		require.ErrorContains(t, runServiceInstall(&cobra.Command{}, nil), "已存在")
		assert.Zero(t, fake.installs, "已存在即早退，Install 不得触达")
	})

	t.Run("install-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.installErr = errors.New("unit write denied")
		require.ErrorContains(t, runServiceInstall(&cobra.Command{}, nil), "安装服务失败")
	})

	t.Run("success", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		var err error
		out := captureAgentStdout(t, func() { err = runServiceInstall(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.installs)
		assert.Contains(t, out, "安装成功")
	})
}

func TestRunServiceUninstall_Branches(t *testing.T) {
	saveServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectSvcCreateError(t)
		require.ErrorContains(t, runServiceUninstall(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServiceUninstall(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		require.ErrorContains(t, runServiceUninstall(&cobra.Command{}, nil), "不存在")
		assert.Zero(t, fake.uninstalls)
	})

	t.Run("running-stop-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.stopErr = errors.New("stop timed out")
		require.ErrorContains(t, runServiceUninstall(&cobra.Command{}, nil), "停止服务失败")
		assert.Zero(t, fake.uninstalls)
	})

	t.Run("stopped-uninstall-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusStopped
		fake.uninstallErr = errors.New("unit busy")
		require.ErrorContains(t, runServiceUninstall(&cobra.Command{}, nil), "卸载服务失败")
	})

	// running + clean Stop: uninstall succeeds after the 2s wait (sleep wing covered by the success path)
	t.Run("running-success", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		var err error
		out := captureAgentStdout(t, func() { err = runServiceUninstall(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.stops)
		assert.Equal(t, 1, fake.uninstalls)
		assert.Contains(t, out, "已卸载")
	})
}

func TestRunServiceStart_Branches(t *testing.T) {
	saveServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectSvcCreateError(t)
		require.ErrorContains(t, runServiceStart(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServiceStart(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown-hint-install", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		err := runServiceStart(&cobra.Command{}, nil)
		require.ErrorContains(t, err, "不存在")
		assert.Contains(t, err.Error(), "service install")
		assert.Zero(t, fake.starts)
	})

	t.Run("already-running", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		var err error
		out := captureAgentStdout(t, func() { err = runServiceStart(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Contains(t, out, "已在运行中")
		assert.Zero(t, fake.starts, "已在运行即早退，Start 不得触达")
	})

	t.Run("start-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusStopped
		fake.startErr = errors.New("start denied")
		require.ErrorContains(t, runServiceStart(&cobra.Command{}, nil), "启动服务失败")
	})

	t.Run("success", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusStopped
		var err error
		out := captureAgentStdout(t, func() { err = runServiceStart(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.starts)
		assert.Contains(t, out, "已启动")
	})
}

func TestRunServiceStop_Branches(t *testing.T) {
	saveServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectSvcCreateError(t)
		require.ErrorContains(t, runServiceStop(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServiceStop(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		require.ErrorContains(t, runServiceStop(&cobra.Command{}, nil), "不存在")
		assert.Zero(t, fake.stops)
	})

	t.Run("already-stopped", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusStopped
		var err error
		out := captureAgentStdout(t, func() { err = runServiceStop(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Contains(t, out, "已停止")
		assert.NotContains(t, out, "✅", "已停止早退翼不打成功标")
		assert.Zero(t, fake.stops, "已停止即早退，Stop 不得触达")
	})

	t.Run("stop-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.stopErr = errors.New("stop denied")
		require.ErrorContains(t, runServiceStop(&cobra.Command{}, nil), "停止服务失败")
	})

	t.Run("success", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		var err error
		out := captureAgentStdout(t, func() { err = runServiceStop(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Equal(t, 1, fake.stops)
		assert.Contains(t, out, "✅")
	})
}

func TestRunServiceRestart_Branches(t *testing.T) {
	saveServiceGlobals(t)

	t.Run("create-fail", func(t *testing.T) {
		injectSvcCreateError(t)
		require.ErrorContains(t, runServiceRestart(&cobra.Command{}, nil), "创建服务失败")
	})

	t.Run("status-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.statusErr = errors.New("systemd bus down")
		require.ErrorContains(t, runServiceRestart(&cobra.Command{}, nil), "查询服务状态失败")
	})

	t.Run("unknown", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		require.ErrorContains(t, runServiceRestart(&cobra.Command{}, nil), "不存在")
		assert.Zero(t, fake.starts)
	})

	t.Run("running-stop-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.stopErr = errors.New("stop timed out")
		require.ErrorContains(t, runServiceRestart(&cobra.Command{}, nil), "停止服务失败")
		assert.Zero(t, fake.starts)
	})

	// running + clean Stop then Start fails: covers the Stop -> 2s wait -> Start error wing
	t.Run("running-start-error", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusRunning
		fake.startErr = errors.New("start denied")
		require.ErrorContains(t, runServiceRestart(&cobra.Command{}, nil), "启动服务失败")
		assert.Equal(t, 1, fake.stops)
	})

	// stopped: skips the Stop block and goes straight to Start (status != Running branch)
	t.Run("stopped-success", func(t *testing.T) {
		fake := injectSvcCmdFake(t)
		fake.status = service.StatusStopped
		var err error
		out := captureAgentStdout(t, func() { err = runServiceRestart(&cobra.Command{}, nil) })
		require.NoError(t, err)
		assert.Zero(t, fake.stops, "stopped 重启不触达 Stop")
		assert.Equal(t, 1, fake.starts)
		assert.Contains(t, out, "已重启")
	})
}

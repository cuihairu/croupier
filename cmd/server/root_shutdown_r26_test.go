// ARCH-017 regression: graceful shutdown must not be blocked by an active
// Agent control connection.
//
// Old implementation: the shutdown goroutine called TCPListener.Close()
// first, whose internal wg.Wait() waited for all active sessions to end —
// but sessions only end after rootCancel (which is queued after Close),
// creating a mutual wait: with any Agent connection held open, SIGINT would
// never finish graceful shutdown.
//
// New implementation: StopAccepting (stop only the accept loop) → HTTP drain
// → rootCancel (unblocks session reads) → bounded WaitConnections → flush /
// close pools. This test opens an Agent connection that sends no frames
// after connecting, occupying a serveConn goroutine, and asserts that after
// SIGINT runServer returns nil within a bounded time — the old code hung
// here; the new code must complete.
package main

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRunServer_SigintWithActiveControlConn(t *testing.T) {
	// Pre-register SIGINT: a Kill at any moment never falls through to the
	// default disposition (which would kill the test process).
	mine := make(chan os.Signal, 1)
	signal.Notify(mine, syscall.SIGINT)
	t.Cleanup(func() { signal.Stop(mine) })

	// SetupLoggerWithFile replaces the process-level default slog logger
	// (pointing at the startup pipe); it is restored afterwards to avoid
	// polluting later cases.
	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	// Isolate relative paths (data/uploads, logs).
	t.Chdir(t.TempDir())

	dbPath := filepath.Join(t.TempDir(), "shutdown.db")

	// Pre-pick a free control port (a deterministic dial target; the control
	// server must be listening by then).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctrlPort := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	cfg := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 0\n"+
		"database:\n  driver: sqlite\n  dataSource: "+dbPath+"\n"+
		"auth:\n  jwtSecret: r26-shutdown-secret-0123456789\n"+
		"control:\n  addr: 127.0.0.1:"+fmt.Sprint(ctrlPort)+"\n"+
		"cluster:\n  enabled: false\n"+
		"telemetry:\n  enabled: false\n")

	oldCfg, oldMode, oldPort, oldDebug := cfgFile, mode, port, debug
	oldHost, oldLevel, oldBoot := host, logLevel, bootstrapDataDir
	t.Cleanup(func() {
		cfgFile, mode, port, debug = oldCfg, oldMode, oldPort, oldDebug
		host, logLevel, bootstrapDataDir = oldHost, oldLevel, oldBoot
	})
	cfgFile = cfg
	bootstrapDataDir = filepath.Join(t.TempDir(), "boot")

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	readyCh := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "Starting Croupier Server at ") {
				readyCh <- struct{}{}
				break
			}
		}
		// Keep draining: bulky output such as the gin debug route table can
		// fill the pipe and block the startup path.
		io.Copy(io.Discard, r)
	}()

	done := make(chan error, 1)
	go func() { done <- runServer() }()

	select {
	case <-readyCh:
	case <-time.After(120 * time.Second):
		os.Stdout = oldStdout
		t.Fatal("runServer 未在期限内打出就绪行")
	}

	// Open an Agent control connection and keep it open (no frames sent).
	// Its serveConn goroutine blocks in mux.Run's read loop — the old
	// Close's wg.Wait waited there for the session to end, and the session
	// only ends because of rootCancel (queued after Close).
	agentConn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", ctrlPort))
	require.NoError(t, err)
	defer agentConn.Close()
	time.Sleep(200 * time.Millisecond) // let the server accept and enter serveConn

	// SIGINT → runServer must return nil along graceful shutdown rather than
	// hanging on the active connection.
	var shutdownErr error
	exited := false
	for i := 0; i < 20 && !exited; i++ {
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGINT))
		select {
		case shutdownErr = <-done:
			exited = true
		case <-time.After(3 * time.Second):
		}
	}
	os.Stdout = oldStdout
	if !exited {
		t.Fatal("runServer 未随 SIGINT 退出：活跃 Agent 连接阻塞了优雅停机（ARCH-017）")
	}
	require.NoError(t, shutdownErr, "SIGINT 后 runServer 须走完优雅停机并返回 nil")
}

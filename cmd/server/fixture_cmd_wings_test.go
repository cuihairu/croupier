// Coverage inspection round 23 (wt-api): the dev-fixture command RunE plus
// provider wings —
// ① fixtureCmd.RunE start-failure wing: BaseDir points at an existing file →
//
//	MkdirAll fails → StartDashboardFixture errors and propagates it up;
//
// ② fixtureCmd.RunE full chain: a real server+agent+SDK+provider full stack
//
//	boots,
//
//	then after FIXTURE_READY SIGINT triggers cleanup and exit (the in-command
//	signal.Notify is registered before startup — zero window with the
//	FIXTURE_READY line — so the first SIGINT after readiness must land in
//	the command's wait channel);
//	the CleanupScope-failure Fprintf wing is unreachable and therefore
//	registered as untestable (it would need the fixture store write path
//	sabotaged at runtime, and there is no deterministic injection point —
//	a failed sabotage makes the case a white-run);
//
// ③ players provider update name-only wing (192): PUT with name only
//
//	(the existing
//
//	CRUD cases only touch level; this wing has never been reached);
//
// ④ readBody nil Body wing (237): http.Server always hands a non-nil Body,
//
//	so the
//
//	zero-value http.Request directly exercises the helper contract.
package main

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFixtureCmd_RunE_StartError(t *testing.T) {
	occupied := filepath.Join(t.TempDir(), "occupied-file")
	require.NoError(t, os.WriteFile(occupied, nil, 0o600))

	oldBase := fixtureBaseDir
	fixtureBaseDir = occupied
	t.Cleanup(func() { fixtureBaseDir = oldBase })

	require.Error(t, fixtureCmd.RunE(fixtureCmd, nil),
		"BaseDir 被文件占位 → MkdirAll 失败 → RunE 报错")
}

// TestFixtureCmd_RunE_SignalNotifyBeforeStart pins the registration ordering
// (zero wall clock, zero race window): signal registration must precede the
// StartDashboardFixture call — in the start-failure wing (BaseDir occupied by
// a file) startup never succeeds and FIXTURE_READY is never printed, yet under
// the fixed ordering the stub must still have been called; the old
// implementation (registered only after Printf) never registered on this path,
// the event lacks notify, and the assertion necessarily goes red.
func TestFixtureCmd_RunE_SignalNotifyBeforeStart(t *testing.T) {
	occupied := filepath.Join(t.TempDir(), "occupied-file")
	require.NoError(t, os.WriteFile(occupied, nil, 0o600))

	notifyCalled := false
	origNotify := fixtureSignalNotify
	fixtureSignalNotify = func(sig chan os.Signal) { notifyCalled = true }
	t.Cleanup(func() { fixtureSignalNotify = origNotify })

	oldBase := fixtureBaseDir
	fixtureBaseDir = occupied
	t.Cleanup(func() { fixtureBaseDir = oldBase })

	require.Error(t, fixtureCmd.RunE(fixtureCmd, nil))
	require.True(t, notifyCalled,
		"signal.Notify must be registered before StartDashboardFixture is called")
}

func TestFixtureCmd_RunE_FullBootAndSignalShutdown(t *testing.T) {
	// Pin the ordering (no wall-clock dependence): the fixtureSignalNotify
	// stub records "notify" after the real registration, and stdoutRecorder
	// records "ready" when FIXTURE_READY lands — the program order must be
	// notify before ready. The old implementation (registered only after
	// Printf) makes this assertion necessarily red: the stub is never called
	// and the event sequence lacks notify.
	events := []string{}
	var evMu sync.Mutex
	origNotify := fixtureSignalNotify
	fixtureSignalNotify = func(sig chan os.Signal) {
		origNotify(sig)
		evMu.Lock()
		events = append(events, "notify")
		evMu.Unlock()
	}
	t.Cleanup(func() { fixtureSignalNotify = origNotify })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	httpAddr := ln.Addr().String()
	require.NoError(t, ln.Close())

	oldBase, oldHTTP := fixtureBaseDir, fixtureHTTPAddr
	fixtureBaseDir, fixtureHTTPAddr = t.TempDir(), httpAddr
	t.Cleanup(func() { fixtureBaseDir, fixtureHTTPAddr = oldBase, oldHTTP })

	// The ready signal anchors on the FIXTURE_READY line (printed after all
	// components are up): the in-command signal.Notify was moved ahead of
	// start-up (76f057be9-style fix), leaving zero window between the ready
	// line and the listener registration, so the first SIGINT after readiness
	// triggers cleanup and exit — the old implementation's 200ms wait plus
	// idempotent-resend workaround disappeared with the root cause and is no
	// longer needed.
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	readyCh := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "FIXTURE_READY ") {
				evMu.Lock()
				events = append(events, "ready")
				evMu.Unlock()
				readyCh <- struct{}{}
				break
			}
		}
		// Keep draining continuously: the child processes (e2eprovider) inherit
		// the same pipe, so without draining it fills up and blocks
		io.Copy(io.Discard, r)
	}()

	done := make(chan error, 1)
	go func() { done <- fixtureCmd.RunE(fixtureCmd, nil) }()

	select {
	case <-readyCh:
	case <-time.After(120 * time.Second):
		os.Stdout = oldStdout
		t.Fatal("fixture 未在期限内打出 FIXTURE_READY")
	}
	os.Stdout = oldStdout

	// Program-order assertion: registration must precede the ready line
	// (window-free, no wall-clock timing dependence).
	evMu.Lock()
	order := append([]string(nil), events...)
	evMu.Unlock()
	require.NotEmpty(t, order, "no order events recorded")
	require.Equal(t, "notify", order[0],
		"signal.Notify must register before the FIXTURE_READY line is printed")

	// First SIGINT: the listener registration precedes start-up, so the
	// command's wait channel is necessarily in place when the ready line is
	// printed.
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGINT))
	select {
	case err := <-done:
		require.NoError(t, err, "SIGINT 后 RunE 须干净退出")
		_ = w.Close()
		return
	case <-time.After(10 * time.Second):
		t.Fatal("RunE 未随 SIGINT 退出")
	}
}

// players provider update path name-only wing (req.Level == nil).
func TestPlayersProvider_UpdateNameOnlyWing(t *testing.T) {
	h := newPlayersProvider().handler()

	code, updated := doJSON(t, h, http.MethodPut, "/players/p-002", `{"name":"Renamed"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "Renamed", updated["name"])
	assert.Equal(t, float64(20), updated["level"], "level 未随 name-only 更新变动（种子值保持）")
}

// readBody nil-Body contract (http.Server requests always carry a non-nil
// Body; the helper is exercised directly).
func TestReadBody_NilBodyWing(t *testing.T) {
	raw, err := readBody(&http.Request{})
	require.NoError(t, err)
	assert.Nil(t, raw)
}

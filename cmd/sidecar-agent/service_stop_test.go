package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// stubRunAgentFuncStuck injects a runAgent stub that never returns: done never
// closes, driving Stop's timeout branch (stuck runner). The goroutine leak is
// harmless within this test's lifetime (no globals touched, no stdout writes).
func stubRunAgentFuncStuck(t *testing.T) {
	t.Helper()
	old := runAgentFunc
	runAgentFunc = func() error { select {} }
	t.Cleanup(func() { runAgentFunc = old })
}

// Stop timeout (stuck runner): done is not closed within stopTimeout -> return a
// recognizable timeout error and log that the runner did not exit; never fake a
// clean shutdown (AUD-004).
func TestAgentServiceStop_Timeout(t *testing.T) {
	stubRunAgentFuncStuck(t)

	svc := newAgentService("")
	svc.stopTimeout = 50 * time.Millisecond
	fake := newFakeService()
	require.NoError(t, svc.Start(fake))

	err := svc.Stop(fake)
	require.ErrorContains(t, err, "停止超时")
	require.ErrorContains(t, err, "后台 runner 未退出")

	// Repeated Stop: runner still stuck -> still reports the timeout honestly (never returns nil).
	require.ErrorContains(t, svc.Stop(fake), "停止超时")
}

// Normal completion: runAgent returns nil -> done closes -> Stop returns nil; a
// repeated Stop also returns nil (done is settled; the fast path returns
// immediately without waiting).
func TestAgentServiceStop_NormalAndRepeat(t *testing.T) {
	stubRunAgentFunc(t, nil)

	svc := newAgentService("")
	fake := newFakeService()
	require.NoError(t, svc.Start(fake))

	// Wait for the background runner to settle (done closed).
	select {
	case <-svc.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Start.func1 to finish")
	}

	require.NoError(t, svc.Stop(fake))
	require.NoError(t, svc.Stop(fake)) // repeated Stop
}

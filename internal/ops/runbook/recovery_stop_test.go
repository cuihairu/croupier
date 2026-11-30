package runbook

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// AUD-024: recovery loop must be shared and stopped per service lifetime. Previously
// each per-request orchestrator started a background goroutine that never exited
// (waiting for wake until process exit); Stop must converge it, or workers leak after shutdown.

// TestRecoveryLoop_StopReleasesWorker: AUD-024 main assertion -- after enqueue starts
// the loop, Stop waits for done (background goroutine converged), leaving no worker behind.
// A always-failing store drives the loop into backoff wait (which Stop can interrupt).
func TestRecoveryLoop_StopReleasesWorker(t *testing.T) {
	loop := NewRecoveryLoop(&countingStore{fail: true})
	loop.enqueue(&pendingTerminal{runID: 1, status: "failed"})
	require.Eventually(t, loop.started.Load, time.Second, time.Millisecond)

	done := make(chan struct{})
	go func() { loop.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop 未释放恢复后台 goroutine（等待 done 超时）")
	}
}

// TestRecoveryLoop_StopWithoutStartNoBlock: without enqueue (loop not started, no background
// goroutine) Stop must return immediately, not block on a nonexistent done.
func TestRecoveryLoop_StopWithoutStartNoBlock(t *testing.T) {
	loop := NewRecoveryLoop(&countingStore{fail: true})
	done := make(chan struct{})
	go func() { loop.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("未启动循环的 Stop 不得阻塞")
	}
}

// TestRecoveryLoop_StopIdempotent: repeated Stop is idempotent (no panic, no double close).
func TestRecoveryLoop_StopIdempotent(t *testing.T) {
	loop := NewRecoveryLoop(&countingStore{fail: true})
	loop.enqueue(&pendingTerminal{runID: 1, status: "failed"})
	require.Eventually(t, loop.started.Load, time.Second, time.Millisecond)
	require.NotPanics(t, func() { loop.Stop(); loop.Stop() })
}

// TestOrchestrator_WithRecoverySharesLoop: orchestrators reuse the same loop via
// WithRecovery (pointer-identity); Stop converges the shared worker. Guarantees
// per-request orchestrators share one service-level loop, not separate workers.
func TestOrchestrator_WithRecoverySharesLoop(t *testing.T) {
	store := &countingStore{fail: true}
	shared := NewRecoveryLoop(store)
	o1 := New(store, nil, nil, nil).WithRecovery(shared)
	o2 := New(store, nil, nil, nil).WithRecovery(shared)
	require.Same(t, shared, o1.recovery)
	require.Same(t, shared, o2.recovery)

	// enqueue via o1 (start shared loop); Stop shared loop and release worker.
	o1.recovery.enqueue(&pendingTerminal{runID: 1, status: "failed"})
	require.Eventually(t, shared.started.Load, time.Second, time.Millisecond)
	done := make(chan struct{})
	go func() { shared.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("共享恢复循环未在 Stop 时释放")
	}
}

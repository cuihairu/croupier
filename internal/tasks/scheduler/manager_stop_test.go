// ARCH-017: Manager.Stop idempotency - graceful shutdown calls StopScheduler
// explicitly before closing the pool and keeps runServer's defer fallback, so
// repeated calls are safe (no close of a closed stopCh, no blocked stoppedCh).
package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

func TestManagerStopIdempotent(t *testing.T) {
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	m.Start()
	m.Stop()

	// Second Stop: no panic (close of closed channel), returns in bounded time.
	done := make(chan struct{})
	go func() { m.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("second Stop hung on stoppedCh")
	}

	// A manager already stopped cannot be restarted by Start (stays stopped).
	m.Start()
	done2 := make(chan struct{})
	go func() { m.Stop(); close(done2) }()
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop after re-Start hung")
	}
}

func TestManagerStopBeforeStart(t *testing.T) {
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	m.Stop() // before Start: no-op, no panic, no block
	m.Stop()
	require.False(t, m.started)
}

// TestManagerStop_AbortsBlockedTick verifies ARCH-017 R30-07: a tick blocked
// inside a store/dispatch call on the lifecycle context is aborted by Stop,
// so Stop returns within a bounded time instead of hanging past the 30s
// shutdown budget (the loop previously used context.Background(), which a
// hung store call never observes).
func TestManagerStop_AbortsBlockedTick(t *testing.T) {
	entered := make(chan struct{})
	blockStore := &blockingStore{entered: entered}
	m := NewManager(blockStore, &fakeDispatcher{})
	m.SetInterval(5 * time.Millisecond)
	m.Start()

	// Wait until the first tick has entered the blocking store call.
	<-entered

	done := make(chan struct{})
	go func() {
		m.Stop()
		close(done)
	}()
	select {
	case <-done:
		// Stop must return promptly: the lifecycle context is canceled, the
		// blocked ListDue observes cancellation and the loop exits.
	case <-time.After(2 * time.Second):
		t.Fatal("Stop hung on a blocked tick; lifecycle context was not honored")
	}
}

// blockingStore is a ScheduleStore whose ListDue blocks until the context is
// canceled (simulating a hung DB query during shutdown).
type blockingStore struct {
	entered chan struct{}
}

func (b *blockingStore) ListDue(ctx context.Context, _ time.Time, _ int) ([]model.TaskSchedule, error) {
	// Non-blocking and idempotent: after Stop cancels the lifecycle ctx the loop
	// may run one more tick (the ticker wins over stopCh); a second call would
	// close(entered) twice and panic with "close of closed channel" (seen under load).
	select {
	case <-b.entered: // closed (first call signaled)
	default:
		close(b.entered)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func (b *blockingStore) UpdateSchedule(context.Context, uint, map[string]interface{}) error {
	return nil
}
func (b *blockingStore) HasRunLog(context.Context, uint, time.Time) (bool, error) { return false, nil }
func (b *blockingStore) CreateRunLog(context.Context, *model.TaskScheduleRunLog) (bool, error) {
	return false, nil
}
func (b *blockingStore) GetRunLog(context.Context, uint, time.Time) (*model.TaskScheduleRunLog, error) {
	return nil, nil
}
func (b *blockingStore) UpdateRunLog(context.Context, uint, time.Time, string, string, string) error {
	return nil
}
func (b *blockingStore) ListStaleClaimsAfter(context.Context, time.Time, uint, int) ([]model.TaskScheduleRunLog, error) {
	return nil, nil
}
func (b *blockingStore) LastRunStatus(context.Context, string, string, string) (string, error) {
	return "", nil
}

// ---- ARCH-017 / R30-07 addition: stuck calls ignoring lifecycle ctx (hard bound) ----

// tickBlock is a tick hook blocked on ch: simulates a tick stuck in a call that
// neither observes the lifecycle ctx nor has a deadline - ctx cancellation
// cannot save it, so Stop's hard bound must cover it.
func tickBlock(ch <-chan struct{}) func() {
	return func() { <-ch }
}

func TestManagerStopBoundedWhenTickStuck(t *testing.T) {
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	block := make(chan struct{})
	m.SetTickHook(tickBlock(block))
	m.SetStopTimeout(200 * time.Millisecond)
	m.SetInterval(time.Millisecond) // first tick fires immediately and blocks
	m.Start()

	done := make(chan struct{})
	go func() { m.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop hung on a stuck tick (unbounded wait)")
	}

	// The loop is still stuck in the hook; it must exit once unblocked (no leak).
	close(block)
	select {
	case <-m.stoppedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("loop did not exit after unblocking the stuck tick")
	}
}

func TestManagerStopSecondCallerBoundedWhenTickStuck(t *testing.T) {
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	block := make(chan struct{})
	m.SetTickHook(tickBlock(block))
	m.SetStopTimeout(150 * time.Millisecond)
	m.SetInterval(time.Millisecond)
	m.Start()

	// Mimic runServer: graceful Stop plus the deferred second Stop, both bounded.
	done := make(chan struct{})
	go func() {
		m.Stop() // graceful synchronous Stop (returns on timeout, shutdown continues)
		m.Stop() // defer fallback (must not wait unbounded a second time)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("second Stop hung on a stuck tick")
	}
	close(block)
	select {
	case <-m.stoppedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("loop did not exit after unblocking")
	}
}

func TestManagerStopUnblocksBeforeTimeoutWhenTickHealthy(t *testing.T) {
	// Normal path: with ticks not blocked, Stop returns within the stop bound and
	// well before it (bounded wait must not drag a healthy loop to stopTimeout).
	m := NewManager(newFakeStore(), &fakeDispatcher{})
	m.SetStopTimeout(5 * time.Second)
	m.SetInterval(time.Hour) // no tick interference: loop waits on stopCh in select
	m.Start()

	start := time.Now()
	m.Stop()
	require.WithinDuration(t, start, time.Now(), 2*time.Second,
		"Stop should return promptly when the loop is healthy")
}

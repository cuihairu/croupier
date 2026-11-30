//go:build !no_go_plugin

package pluginhost

// AUD-026 regression: a plugin's first start (subprocess spawn + Describe handshake)
// must not hold the controller's global state lock and block other plugins' calls.
//
// Bug shape: ensure calls startLocked inside c.mu -- while a slow plugin's Describe
// holds the lock, every plugin's Call (including isStopped) blocks and the caller
// deadline has no effect. Fix shape: start is moved out of the state lock
// (first starts serialized per plugin via startLock), Describe budget = min(caller context, pc.Timeout).

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestSlowStartDoesNotBlockOtherPlugins covers "a slow start must not block other calls": the slow plugin's
// Describe hangs (simulating a slow handshake), and the other plugin quick's call must be unaffected -- quick's
// Describe must be invoked while slow is still hung. Under the bug quick blocks on the global lock until slow's
// Describe is released, and this case fails.
func TestSlowStartDoesNotBlockOtherPlugins(t *testing.T) {
	slowDescribe := make(chan struct{}, 1)
	releaseSlow := make(chan struct{})
	quickDescribe := make(chan struct{}, 1)
	var describeCalls atomic.Int32

	ct := echoContract()
	ct.Describe = func(ctx context.Context, impl testImpl) (string, string, error) {
		// The first Describe (slow plugin's handshake) blocks until the test releases it; later ones
		// (quick plugin) return immediately. The test waits for slowDescribe before issuing the quick call to guarantee order.
		if describeCalls.Add(1) == 1 {
			slowDescribe <- struct{}{}
			select {
			case <-releaseSlow:
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		}
		select {
		case quickDescribe <- struct{}{}:
		default:
		}
		return "echo", "1.0.0", nil
	}
	controller := NewController([]Config{
		{Name: "slow", Command: echoBin, Timeout: 30 * time.Second, Enabled: true},
		{Name: "quick", Command: echoBin, Timeout: 30 * time.Second, Enabled: true},
	}, ct, Knobs{Log: testLogger(t)})
	t.Cleanup(controller.Stop)

	slowDone := make(chan string, 1)
	go func() {
		slowDone <- controller.Call(context.Background(), "slow", time.Minute,
			func(context.Context, testImpl) error { return nil })
	}()
	<-slowDescribe // slow handshake in progress (under the bug this is when the global state lock is held)

	quickDone := make(chan string, 1)
	go func() {
		quickDone <- controller.Call(context.Background(), "quick", time.Minute,
			func(context.Context, testImpl) error { return nil })
	}()
	select {
	case <-quickDescribe:
	case <-time.After(2 * time.Second):
		t.Fatal("call for another plugin was blocked by the slow plugin's start")
	}
	quickCause := <-quickDone
	requireEmptyCause(t, "quick call", quickCause)

	close(releaseSlow)
	requireEmptyCause(t, "slow call", <-slowDone)
}

// TestCallStartBudgetFollowsCallerContext covers "the start budget must honor the caller context": the caller
// issues a cold start with a short deadline (50ms), Describe hangs, and the call must return on the order of the
// caller deadline (not wait for the configured long start timeout). Under the bug Describe uses Background+pc.Timeout,
// the caller deadline does not take effect, and the call returns only after hanging for pc.Timeout.
func TestCallStartBudgetFollowsCallerContext(t *testing.T) {
	releaseDescribe := make(chan struct{})
	entered := make(chan struct{}, 1)
	ct := echoContract()
	ct.Describe = func(ctx context.Context, impl testImpl) (string, string, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-releaseDescribe:
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
		return "echo", "1.0.0", nil
	}
	// The configured start timeout is far larger than the caller deadline: under the fix it is cut off by the caller
	// deadline; under the bug it hangs for the full duration.
	const configuredTimeout = 10 * time.Second
	controller := NewController([]Config{
		{Name: "echo", Command: echoBin, Timeout: configuredTimeout, Enabled: true},
	}, ct, Knobs{Log: testLogger(t)})
	t.Cleanup(controller.Stop)

	start := time.Now()
	done := make(chan string, 1)
	go func() {
		done <- controller.Call(context.Background(), "echo", 50*time.Millisecond,
			func(context.Context, testImpl) error { return nil })
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("start never began")
	}
	// Fix: the call returns within the caller deadline (50ms) magnitude (including process spawn time);
	// bug: hangs for the full configuredTimeout. The window is the midpoint between the two, leaving the fix ample margin.
	select {
	case cause := <-done:
		if elapsed := time.Since(start); elapsed >= configuredTimeout/2 {
			t.Fatalf("start budget did not follow the caller context: returned after %s (configured timeout %s)", elapsed, configuredTimeout)
		}
		if cause == "" {
			t.Fatal("call with a 50ms deadline against a hung handshake must not report success")
		}
	case <-time.After(configuredTimeout + time.Second):
		t.Fatal("call did not return at all")
	}
}

// requireEmptyCause asserts the call was not degraded (cause is empty), reporting context on failure.
func requireEmptyCause(t *testing.T, what, cause string) {
	t.Helper()
	if cause != "" {
		t.Fatalf("%s degraded: %s", what, cause)
	}
}

//go:build !no_go_plugin

package pluginhost

// engine.go supplementary tests: NewController nil Log fallback, Call ensure-failure
// passthrough arm, callFailureCause timeout/unavailable/plain-error classification arm,
// ensure stopped/not-configured/disabled/circuit-open/backoff-window guard arms and
// two active-hit arms (alive reuse + Kill+failLocked after crash), start connect/Client-
// cast/Describe-handshake arms, failLocked cap clamp, isDeadline errors.Is, Stop drain window.
//
// Honest skip: start's Dispense-failure arm — start calls Dispense with the same ct.Key
// registered in ClientConfig.Plugins, so the key always exists; the gRPC client's
// unknown-plugin-type guard is unreachable via this entry point.

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/stretchr/testify/require"
)

func TestNewControllerNilLogFallback(t *testing.T) {
	c := NewController[testImpl](nil, echoContract(), Knobs{})
	t.Cleanup(c.Stop)
	require.NotNil(t, c.log)
	require.Equal(t, DefaultMaxConcurrent, c.maxConcurrent)
}

func TestCallEnsureFailurePassthrough(t *testing.T) {
	c := newEchoController(t, Knobs{})
	t.Cleanup(c.Stop)
	cause := c.Call(context.Background(), "ghost", time.Second,
		func(context.Context, testImpl) error { return nil })
	require.Contains(t, cause, CauseNotConfigured)
}

func TestCallFailureCauseClassification(t *testing.T) {
	c := newEchoController(t, Knobs{})
	t.Cleanup(c.Stop)

	// Timeout: context.DeadlineExceeded -> CauseTimeout
	require.Contains(t,
		c.callFailureCause(&process[testImpl]{}, context.DeadlineExceeded), CauseTimeout)

	// gRPC Unavailable (including the short circuit where client is nil) -> CauseUnavailable
	require.Contains(t,
		c.callFailureCause(&process[testImpl]{}, status.Error(codes.Unavailable, "conn gone")),
		CauseUnavailable)

	// Plain error -> CauseError
	require.Contains(t,
		c.callFailureCause(&process[testImpl]{}, errors.New("plain")), CauseError)
}

func TestEnsureGuards(t *testing.T) {
	// ensure fallback after Stop (Call short-circuits via isStopped; test this arm directly)
	stopped := newEchoController(t, Knobs{})
	stopped.Stop()
	p, cause := stopped.ensure(context.Background(), "echo")
	require.Nil(t, p)
	require.Contains(t, cause, CauseDisabled)

	c := newEchoController(t, Knobs{})
	t.Cleanup(c.Stop)

	// Not configured
	p, cause = c.ensure(context.Background(), "ghost")
	require.Nil(t, p)
	require.Contains(t, cause, CauseNotConfigured)

	// Declared but disabled
	c.cfgs["off"] = Config{Name: "off", Command: echoBin, Enabled: false}
	_, cause = c.ensure(context.Background(), "off")
	require.Contains(t, cause, CauseDisabled)

	// Circuit open
	now := time.Now()
	c.health["echo"] = &pluginHealth{openUntil: now.Add(time.Minute)}
	_, cause = c.ensure(context.Background(), "echo")
	require.Contains(t, cause, CauseCircuitOpen)

	// Backoff window (circuit closed, next retry not yet due)
	c.health["echo"] = &pluginHealth{nextAttempt: now.Add(time.Minute)}
	_, cause = c.ensure(context.Background(), "echo")
	require.Contains(t, cause, CauseBackoff)
	delete(c.health, "echo")

	// active hit and alive: repeated Call reuses the resident process (290)
	cause = c.Call(context.Background(), "echo", time.Second,
		func(context.Context, testImpl) error { return nil })
	require.Empty(t, cause)
	cause = c.Call(context.Background(), "echo", time.Second,
		func(context.Context, testImpl) error { return nil })
	require.Empty(t, cause)
}

// active hit but the process exited: once the Kill flag is set, ensure takes the
// crash arm (Kill + removal + failLocked backoff); next ensure rejected in backoff.
func TestEnsureActiveCrashedKillsAndBacksOff(t *testing.T) {
	c := newEchoController(t, Knobs{})
	t.Cleanup(c.Stop)
	cause := c.Call(context.Background(), "echo", time.Second,
		func(context.Context, testImpl) error { return nil })
	require.Empty(t, cause)

	c.mu.Lock()
	p := c.active["echo"]
	c.mu.Unlock()
	require.NotNil(t, p)
	p.client.Kill()

	// After Kill returns, the watcher sets the exited flag; poll until Exited() reads true.
	deadline := time.Now().Add(time.Second)
	for !p.client.Exited() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	require.True(t, p.client.Exited())

	_, cause = c.ensure(context.Background(), "echo")
	require.Contains(t, cause, CauseUnavailable)

	_, cause = c.ensure(context.Background(), "echo")
	require.Contains(t, cause, CauseBackoff)
}

func TestStartLockedConnectFailure(t *testing.T) {
	c := newEchoController(t, Knobs{})
	t.Cleanup(c.Stop)
	c.cfgs["bad"] = Config{
		Name: "bad", Command: "/nonexistent-croupier-plugin-bin",
		Timeout: 200 * time.Millisecond, Enabled: true,
	}
	_, cause := c.ensure(context.Background(), "bad")
	require.Contains(t, cause, CauseUnavailable)
	require.Contains(t, cause, "connect")
}

// Client-cast and Describe-handshake failures: reuse the echo subprocess (handshake
// and dispense both pass), injecting errors into the Contract's two adaptation hooks.
func TestStartLockedClientCastAndDescribeFailures(t *testing.T) {
	build := func(mutate func(*Contract[testImpl])) *Controller[testImpl] {
		ct := echoContract()
		mutate(&ct)
		c := NewController([]Config{
			{Name: "echo", Command: echoBin, Timeout: 5 * time.Second, Enabled: true},
		}, ct, Knobs{Log: testLogger(t)})
		t.Cleanup(c.Stop)
		return c
	}

	castBad := build(func(ct *Contract[testImpl]) {
		ct.Client = func(any) (testImpl, error) { return testImpl{}, errors.New("cast refused") }
	})
	_, cause := castBad.ensure(context.Background(), "echo")
	require.Contains(t, cause, "client")

	descBad := build(func(ct *Contract[testImpl]) {
		ct.Describe = func(context.Context, testImpl) (string, string, error) {
			return "", "", errors.New("describe refused")
		}
	})
	_, cause = descBad.ensure(context.Background(), "echo")
	require.Contains(t, cause, "describe handshake")
}

// failLocked exponential-cap clamp: backoff=3s, cap=4s, consecFails=5 ->
// d=3s*2=6s exceeds cap -> clamped to 4s (circuit not tripped, original cause returned).
func TestFailLockedBackoffCapClamp(t *testing.T) {
	c := newEchoController(t, Knobs{Backoff: 3 * time.Second, BackoffCap: 4 * time.Second, BreakAfter: 100})
	t.Cleanup(c.Stop)
	c.health["echo"] = &pluginHealth{consecFails: 5}
	require.Equal(t, "boom", c.failLocked("echo", "boom"))
	st := c.health["echo"]
	require.WithinDuration(t, time.Now().Add(4*time.Second), st.nextAttempt, time.Second)
}

func TestIsDeadlineErrorsIs(t *testing.T) {
	require.True(t, isDeadline(context.DeadlineExceeded))
	require.True(t, isDeadline(status.Error(codes.DeadlineExceeded, "late")))
	require.False(t, isDeadline(errors.New("other")))
}

// Stop's in-flight drain window: pre-occupy one slot; Stop must close out as soon as
// the slot is released (rather than waiting out the full stopDrainWindow).
func TestStopDrainsInFlightWindow(t *testing.T) {
	c := newEchoController(t, Knobs{})
	c.gate <- struct{}{}
	go func() {
		time.Sleep(30 * time.Millisecond)
		<-c.gate
	}()
	c.Stop()
	require.Equal(t, 0, c.InFlight())
}

package healthprobe

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startProbeListener starts a mock listener (for private-handshake demos), returns the address; closed at test end.
func startProbeListener(t *testing.T, handler func(conn net.Conn)) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handler(conn)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestNewProtocolCheckerValidation(t *testing.T) {
	_, err := NewProtocolChecker("", []StepSpec{{Name: "a"}}, 0)
	assert.ErrorContains(t, err, "address required")
	_, err = NewProtocolChecker("127.0.0.1:1", nil, 0)
	assert.ErrorContains(t, err, "at least one step")
	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{{Send: []byte("x")}}, 0)
	assert.ErrorContains(t, err, "name required")
	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{{Name: "a", Expect: StepExpect{Regexp: "["}}}, 0)
	assert.ErrorContains(t, err, "invalid regexp")

	chk, err := NewProtocolChecker("127.0.0.1:1", []StepSpec{{Name: "a", Timeout: time.Second}}, 3*time.Second)
	require.NoError(t, err)
	assert.Equal(t, 3*time.Second, chk.DialTimeout)
	// Steps are copied at construction; later external changes don't affect the built checker.
	steps := []StepSpec{{Name: "a"}}
	chk, err = NewProtocolChecker("127.0.0.1:1", steps, 0)
	require.NoError(t, err)
	steps[0].Name = "mutated"
	assert.Equal(t, "a", chk.Steps[0].Name)
}

// TestNewProtocolCheckerHexFields config surface hex field normalization (sendHex/containsHex/
// prefixHex): decode into byte fields, error on double-write, bad hex fails at construction.
func TestNewProtocolCheckerHexFields(t *testing.T) {
	chk, err := NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "hs", SendHex: "48454c4f", Expect: StepExpect{PrefixHex: "57454c"}},
	}, 0)
	require.NoError(t, err)
	assert.Equal(t, []byte("HELO"), chk.Steps[0].Send)
	assert.Equal(t, "", chk.Steps[0].SendHex) // no dual source left after normalization
	assert.Equal(t, []byte("WEL"), chk.Steps[0].Expect.Prefix)
	assert.Equal(t, "", chk.Steps[0].Expect.PrefixHex)

	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "hs", Send: []byte("A"), SendHex: "41"},
	}, 0)
	assert.ErrorContains(t, err, "send and sendHex are mutually exclusive")
	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "hs", Expect: StepExpect{Contains: []byte("A"), ContainsHex: "41"}},
	}, 0)
	assert.ErrorContains(t, err, "contains and containsHex are mutually exclusive")
	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "hs", SendHex: "zz"},
	}, 0)
	assert.ErrorContains(t, err, "invalid sendHex")
}

// TestProtocolCheckerPrivateHandshake §5.5.4 L2 acceptance main scenario: mock listener demonstrates
// a private handshake -- send handshake packet -> expect prefix -> send login -> expect success code, zero-code config onboarding.
func TestProtocolCheckerPrivateHandshake(t *testing.T) {
	addr, stop := startProbeListener(t, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}
		if string(buf) != "HELO" {
			return
		}
		_, _ = conn.Write([]byte("WELCOME-1.0"))
		line := make([]byte, 9) // "LOGIN u1\n"
		if _, err := io.ReadFull(conn, line); err != nil {
			return
		}
		_, _ = conn.Write([]byte("AUTH OK"))
	})
	defer stop()

	chk, err := NewProtocolChecker(addr, []StepSpec{
		{Name: "handshake", Send: []byte("HELO"), Expect: StepExpect{Prefix: []byte("WEL")}},
		{Name: "login", Send: []byte("LOGIN u1\n"), Expect: StepExpect{Contains: []byte("OK")}},
	}, 0)
	require.NoError(t, err)
	require.NoError(t, chk.Check(context.Background()))

	d := chk.Details()
	assert.Equal(t, "protocol", d["probeType"])
	assert.Equal(t, "done", d["phase"])
	assert.Equal(t, "2/2", d["step"])
	assert.NotContains(t, d, "reconnect")
}

// TestProtocolCheckerStepFailureMarksPhase protocol failure: error string carries the phase tag,
// Details records phase/step; via Probe into a window LastReason is likewise distinguishable (§5.5.3 protocol-failed).
func TestProtocolCheckerStepFailureMarksPhase(t *testing.T) {
	addr, stop := startProbeListener(t, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}
		_, _ = conn.Write([]byte("WELCOME")) // step 1 passes
		line := make([]byte, 9)
		if _, err := io.ReadFull(conn, line); err != nil {
			return
		}
		_, _ = conn.Write([]byte("REJECTED")) // step 2: does not contain expected OK
	})
	defer stop()

	chk, err := NewProtocolChecker(addr, []StepSpec{
		{Name: "handshake", Send: []byte("HELO"), Expect: StepExpect{Prefix: []byte("WEL")}},
		{Name: "login", Send: []byte("LOGIN u1\n"), Expect: StepExpect{Contains: []byte("OK")}, Timeout: 300 * time.Millisecond},
	}, 0)
	require.NoError(t, err)
	err = chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "protocol failed at step 2 (login)")
	assert.Contains(t, err.Error(), "REJECTED") // live bytes enter the diagnostic string
	d := chk.Details()
	assert.Equal(t, "login", d["phase"])
	assert.Equal(t, "2/2", d["step"])

	// Via Probe: failThreshold=1 opens a window immediately, LastReason carries the phase tag.
	var windows []Window
	tc := TargetConfig{Name: "gw", Type: TargetTypeProtocol, Address: addr,
		Category: TargetCategoryGame, Steps: chk.Steps, FailThreshold: 1}
	p, err := ProbeFromTarget(tc, "demo", "prod", func(ev WindowEvent) { windows = append(windows, ev.Window) }, nil)
	require.NoError(t, err)
	res := p.ProbeOnce(context.Background())
	require.False(t, res.OK)
	require.Len(t, windows, 1)
	assert.Contains(t, windows[0].LastReason, "protocol failed at step 2 (login)")
	assert.Equal(t, "login", res.Details["phase"])
}

// TestProtocolCheckerDialFailureDistinct dual to the previous case: a dial failure's LastReason
// lacks the "protocol failed" prefix, so the two fault classes are distinguishable (§5.5.3 acceptance).
func TestProtocolCheckerDialFailureDistinct(t *testing.T) {
	chk, err := NewProtocolChecker("127.0.0.1:1", []StepSpec{{Name: "handshake", Send: []byte("HELO")}}, 0)
	require.NoError(t, err)
	err = chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dial tcp")
	assert.NotContains(t, err.Error(), "protocol failed")
	assert.Equal(t, "dial", chk.Details()["phase"])

	var windows []Window
	tc := TargetConfig{Name: "dead", Type: TargetTypeProtocol, Address: "127.0.0.1:1",
		Category: TargetCategoryGame,
		Steps:    []StepSpec{{Name: "handshake", Send: []byte("HELO")}}, FailThreshold: 1}
	p, err := ProbeFromTarget(tc, "demo", "prod", func(ev WindowEvent) { windows = append(windows, ev.Window) }, nil)
	require.NoError(t, err)
	res := p.ProbeOnce(context.Background())
	require.False(t, res.OK)
	require.Len(t, windows, 1)
	assert.NotContains(t, windows[0].LastReason, "protocol failed")
	assert.Equal(t, "dial", res.Details["phase"])
}

// TestProtocolCheckerDialRetryOnce rule 4: one retry on transient dial errors, count recorded in Details.
func TestProtocolCheckerDialRetryOnce(t *testing.T) {
	var attempts atomic.Int32
	chk := &ProtocolChecker{
		Address: "127.0.0.1:0",
		Steps:   []StepSpec{{Name: "only"}},
		dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if attempts.Add(1) == 1 {
				return nil, errors.New("connection reset")
			}
			c1, c2 := net.Pipe()
			go func() { _ = c1.Close() }() // immediate EOF: no-response step will fail
			return c2, nil
		},
	}
	// Step has no Send and the pipe hits immediate EOF -> no-response failure, but the retry count must be recorded.
	err := chk.Check(context.Background())
	require.Error(t, err)
	d := chk.Details()
	assert.Equal(t, "1", d["reconnect"])
	assert.EqualValues(t, 2, attempts.Load())

	// Success after retry: reconnect=1 and Check passes.
	var attempts2 atomic.Int32
	chk2 := &ProtocolChecker{
		Address: "127.0.0.1:0",
		Steps:   []StepSpec{{Name: "only"}},
		dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if attempts2.Add(1) == 1 {
				return nil, errors.New("connection reset")
			}
			c1, c2 := net.Pipe()
			go func() {
				_, _ = c1.Write([]byte("hi"))
				_ = c1.Close()
			}()
			return c2, nil
		},
	}
	require.NoError(t, chk2.Check(context.Background()))
	assert.Equal(t, "1", chk2.Details()["reconnect"])
	assert.EqualValues(t, 2, attempts2.Load())
}

// TestProtocolCheckerNoRetryMidHandshake no retry halfway through the handshake (non-idempotent):
// a step failure must not trigger a redial.
func TestProtocolCheckerNoRetryMidHandshake(t *testing.T) {
	addr, stop := startProbeListener(t, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		// Read but do not respond; wait for the peer to time out.
		buf := make([]byte, 4)
		_, _ = io.ReadFull(conn, buf)
		time.Sleep(2 * time.Second)
	})
	defer stop()

	var dials atomic.Int32
	chk := &ProtocolChecker{
		Address: addr,
		Steps:   []StepSpec{{Name: "handshake", Send: []byte("HELO"), Timeout: 200 * time.Millisecond}},
		dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials.Add(1)
			return net.Dial(network, addr)
		},
	}
	err := chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "protocol failed at step 1 (handshake)")
	assert.EqualValues(t, 1, dials.Load()) // no redial on mid-handshake failure
	assert.NotContains(t, chk.Details(), "reconnect")
}

// TestProtocolCheckerFreshConnectionPerCheck rule 1: a new connection per Check.
func TestProtocolCheckerFreshConnectionPerCheck(t *testing.T) {
	var conns atomic.Int32
	addr, stop := startProbeListener(t, func(conn net.Conn) {
		conns.Add(1)
		defer func() { _ = conn.Close() }()
		_, _ = conn.Write([]byte("ok"))
	})
	defer stop()

	chk, err := NewProtocolChecker(addr, []StepSpec{{Name: "only", Expect: StepExpect{Contains: []byte("ok")}}}, 0)
	require.NoError(t, err)
	require.NoError(t, chk.Check(context.Background()))
	require.NoError(t, chk.Check(context.Background()))
	assert.EqualValues(t, 2, conns.Load())
}

func TestProtocolCheckerExpectVariants(t *testing.T) {
	t.Run("empty expect any response", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			_, _ = conn.Write([]byte{0x00, 0xff})
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{{Name: "only", Timeout: time.Second}}, 0)
		require.NoError(t, err)
		assert.NoError(t, chk.Check(context.Background()))
	})
	t.Run("regexp full buffer", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			_, _ = conn.Write([]byte("v=1.2.3 status=green"))
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{
			{Name: "only", Expect: StepExpect{Regexp: `status=(green|yellow)`}, Timeout: time.Second},
		}, 0)
		require.NoError(t, err)
		assert.NoError(t, chk.Check(context.Background()))
	})
	t.Run("regexp no match then timeout", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			_, _ = conn.Write([]byte("status=red"))
			time.Sleep(500 * time.Millisecond) // keep connection open: wait for the peer's read timeout
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{
			{Name: "only", Expect: StepExpect{Regexp: `status=green`}, Timeout: 200 * time.Millisecond},
		}, 0)
		require.NoError(t, err)
		err = chk.Check(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "timeout waiting for match")
	})
	t.Run("partial data then closed", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			_, _ = conn.Write([]byte("status=red"))
			_ = conn.Close() // close after receiving partial data: distinct from empty-buffer EOF
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{
			{Name: "only", Expect: StepExpect{Regexp: `status=green`}, Timeout: time.Second},
		}, 0)
		require.NoError(t, err)
		err = chk.Check(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "connection closed while waiting")
	})
	t.Run("multi-form AND", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			_, _ = conn.Write([]byte("PREFIX ok"))
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{
			{Name: "only", Expect: StepExpect{Prefix: []byte("PREFIX"), Contains: []byte("ok"), Regexp: `^PREFIX\s+ok$`}, Timeout: time.Second},
		}, 0)
		require.NoError(t, err)
		assert.NoError(t, chk.Check(context.Background()))

		// Contains not satisfied -> wait until timeout failure.
		chk, err = NewProtocolChecker(addr, []StepSpec{
			{Name: "only", Expect: StepExpect{Prefix: []byte("PREFIX"), Contains: []byte("great")}, Timeout: 200 * time.Millisecond},
		}, 0)
		require.NoError(t, err)
		assert.Error(t, chk.Check(context.Background()))
	})
	t.Run("closed without response", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			_ = conn.Close() // close immediately
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{{Name: "only", Timeout: time.Second}}, 0)
		require.NoError(t, err)
		err = chk.Check(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "connection closed without response")
	})
	t.Run("timeout without response", func(t *testing.T) {
		addr, stop := startProbeListener(t, func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			time.Sleep(time.Second)
		})
		defer stop()
		chk, err := NewProtocolChecker(addr, []StepSpec{{Name: "only", Timeout: 150 * time.Millisecond}}, 0)
		require.NoError(t, err)
		err = chk.Check(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "timeout waiting for response")
	})
}

// TestNewCheckerProtocolTarget factory closure: two subpaths, declarative steps and the protocol adapter.
func TestNewCheckerProtocolTarget(t *testing.T) {
	chk, err := NewChecker(TargetConfig{Name: "gw", Type: TargetTypeProtocol,
		Category: TargetCategoryGame,
		Address:  "127.0.0.1:7777",
		Steps:    []StepSpec{{Name: "handshake", Send: []byte("HELO"), Expect: StepExpect{Prefix: []byte("WEL")}}}})
	require.NoError(t, err)
	pc, ok := chk.(*ProtocolChecker)
	require.True(t, ok)
	require.Len(t, pc.Steps, 1)
	assert.Equal(t, "handshake", pc.Steps[0].Name)

	// Missing address / missing steps and adapter name.
	_, err = NewChecker(TargetConfig{Name: "gw", Category: TargetCategoryGame, Type: TargetTypeProtocol, Steps: []StepSpec{{Name: "a"}}})
	assert.ErrorContains(t, err, "requires address")
	_, err = NewChecker(TargetConfig{Name: "gw", Category: TargetCategoryGame, Type: TargetTypeProtocol, Address: "127.0.0.1:1"})
	assert.ErrorContains(t, err, "requires steps or protocol")

	// steps and protocol are mutually exclusive.
	_, err = NewChecker(TargetConfig{Name: "gw", Type: TargetTypeProtocol, Address: "127.0.0.1:1",
		Category: TargetCategoryGame, Protocol: "testgame", Steps: []StepSpec{{Name: "a"}}})
	assert.ErrorContains(t, err, "mutually exclusive")

	// Unregistered adapter name.
	_, err = NewChecker(TargetConfig{Name: "gw", Category: TargetCategoryGame, Type: TargetTypeProtocol, Address: "127.0.0.1:1", Protocol: "no-such-game"})
	assert.ErrorContains(t, err, "unknown game protocol")

	// Register (in-package test fake adapter) -> factory resolves to the registered artifact.
	registerTestGameOnce.Do(func() {
		RegisterGameProtocol("TestGame", func(tc TargetConfig) (Checker, error) {
			return CheckerFunc(func(ctx context.Context) error { return errors.New("testgame stub") }), nil
		})
	})
	chk, err = NewChecker(TargetConfig{Name: "gw2", Category: TargetCategoryGame, Type: TargetTypeProtocol, Address: "127.0.0.1:1", Protocol: "testgame"})
	require.NoError(t, err)
	_, isFunc := chk.(CheckerFunc)
	assert.True(t, isFunc)
	assert.Contains(t, RegisteredGameProtocols(), "testgame")
}

var registerTestGameOnce sync.Once

func TestRegisterGameProtocolPanicsOnDuplicate(t *testing.T) {
	assert.PanicsWithValue(t, "healthprobe: RegisterGameProtocol called twice for dup-probe-game", func() {
		RegisterGameProtocol("dup-probe-game", func(tc TargetConfig) (Checker, error) { return nil, nil })
		RegisterGameProtocol("dup-probe-game", func(tc TargetConfig) (Checker, error) { return nil, nil })
	})
	assert.Panics(t, func() { RegisterGameProtocol("", func(tc TargetConfig) (Checker, error) { return nil, nil }) })
	assert.Panics(t, func() { RegisterGameProtocol("nil-maker", nil) })
}

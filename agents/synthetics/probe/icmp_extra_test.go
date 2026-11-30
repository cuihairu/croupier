package probe

// Extra coverage for icmp.go: exercise the Run aggregation layer through an
// injected dial double (resolve failure/cancel/retry exhaustion taking
// lastErr/timeout aggregation) and all branches of pingOnce (dial permission
// error → CapabilityError; SetDeadline/WriteTo/ReadFrom failures; timeout;
// bad-packet skip; non-Echo body skip; ID/Seq/payload mismatch skip; echo
// reply hit success; type-mismatch error), the three-way
// classifyICMPError, both forms of CapabilityError, NewICMPProbe zero-value
// fallback, and timeout aggregation driven by a real deadline expiry.
//
// Honest skips (structurally unreachable): the Marshal error branch of
// pingOnce (:101, the packet is a fixed type + random payload so the Echo
// body is always serializable) and the ctx.Deadline-forever branch (:105, Run
// always derives its ctx via WithTimeout so the sole call site always carries
// a deadline).
//
// Known production defect (tests only, no behavior change): the dynamic type
// of received.Type for an IPv6 echo reply is ipv6.ICMPType, so the == against
// replyType (an ipv4.ICMPType conversion) is always false by dynamic type —
// a correct IPv6 reply also falls into the "network: ICMP ..." error branch
// (TestICMPv6EchoReplyDefectPinned pins the current status; fixing it needs
// user instruction).

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// fakePacketConn is a PacketConn double with injectable failures and
// replayable packets.
type fakePacketConn struct {
	deadlineErr error
	writeErr    error
	writeHook   func(p []byte)
	readErr     error
	readBufs    [][]byte
	// When blockUntilDeadline is true, ReadFrom sleeps until the deadline
	// recorded by SetDeadline and then returns timeout (mimics real socket
	// behavior, driving Run's real-deadline-expiry aggregation branch).
	blockUntilDeadline bool
	deadline           time.Time
}

func (c *fakePacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	if c.blockUntilDeadline {
		if wait := time.Until(c.deadline); wait > 0 {
			time.Sleep(wait)
		}
		return 0, nil, os.ErrDeadlineExceeded
	}
	if len(c.readBufs) > 0 {
		b := c.readBufs[0]
		c.readBufs = c.readBufs[1:]
		return copy(p, b), &net.IPAddr{IP: net.IPv4(1, 2, 3, 4)}, nil
	}
	if c.readErr != nil {
		return 0, nil, c.readErr
	}
	return 0, nil, os.ErrDeadlineExceeded
}

func (c *fakePacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	if c.writeHook != nil {
		c.writeHook(p)
	}
	return len(p), nil
}

func (c *fakePacketConn) Close() error                     { return nil }
func (c *fakePacketConn) LocalAddr() net.Addr              { return nil }
func (c *fakePacketConn) SetDeadline(d time.Time) error    { c.deadline = d; return c.deadlineErr }
func (c *fakePacketConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakePacketConn) SetWriteDeadline(time.Time) error { return nil }

// echoReplyFrom builds an echo reply from a captured request packet,
// preserving ID/Seq/payload.
func echoReplyFrom(t *testing.T, proto int, req []byte, mutate func(*icmp.Echo)) []byte {
	t.Helper()
	msg, err := icmp.ParseMessage(proto, req)
	require.NoError(t, err)
	echo, ok := msg.Body.(*icmp.Echo)
	require.True(t, ok, "captured probe must be an echo request")
	if mutate != nil {
		mutate(echo)
	}
	reply := &icmp.Message{Type: msg.Type, Code: 0, Body: echo}
	if proto == 58 {
		reply.Type = ipv6.ICMPTypeEchoReply
	} else {
		reply.Type = ipv4.ICMPTypeEchoReply
	}
	out, err := reply.Marshal(nil)
	require.NoError(t, err)
	return out
}

func TestCapabilityErrorVariants(t *testing.T) {
	capErr := &CapabilityError{Capability: "CAP_NET_RAW"}
	require.Equal(t, "capability: CAP_NET_RAW is required for ICMP", capErr.Error())
	require.Nil(t, capErr.Unwrap())

	wrapped := &CapabilityError{Capability: "CAP_NET_RAW", Err: os.ErrPermission}
	require.Contains(t, wrapped.Error(), "capability: CAP_NET_RAW is required for ICMP:")
	require.True(t, errors.Is(wrapped.Unwrap(), os.ErrPermission))
}

func TestClassifyICMPErrorFamilies(t *testing.T) {
	require.Contains(t, classifyICMPError(fmt.Errorf("socket: %w", os.ErrPermission)),
		"capability: CAP_NET_RAW is required for ICMP")
	require.Contains(t, classifyICMPError(errors.New("lookup xyz: no such host")), "dns: ")
	require.Contains(t, classifyICMPError(errors.New("connection refused")), "network: ")
}

func TestICMPRunResolveError(t *testing.T) {
	// An invalid literal (256 overflows an octet) must fail to resolve (an
	// empty string actually parses to nil).
	r := NewICMPProbe("256.256.256.256", time.Second, 1).Run(context.Background())
	require.False(t, r.OK)
	require.Contains(t, r.Error, "dns: ")
}

func TestNewICMPProbeDefaults(t *testing.T) {
	// Zero-value fallback: non-positive count/timeout become 1 attempt / 1s.
	p := NewICMPProbe("127.0.0.1", 0, 0)
	require.Equal(t, 1, p.Count)
	require.Equal(t, time.Second, p.Timeout)
}

func TestICMPRunAggregateTimeoutAtDeadline(t *testing.T) {
	// ReadFrom really sleeps until the deadline → ctx actually expires →
	// Run's aggregation layer produces the timeout text (the path that
	// returns a timeout error immediately goes through lastErr, same text).
	p := NewICMPProbe("127.0.0.1", 100*time.Millisecond, 1)
	p.dial = func(string, string) (net.PacketConn, error) {
		return &fakePacketConn{blockUntilDeadline: true}, nil
	}
	r := p.Run(context.Background())
	require.False(t, r.OK)
	require.Contains(t, r.Error, "timeout: no ICMP reply within 100ms")
}

func TestICMPRunDialPermissionError(t *testing.T) {
	p := NewICMPProbe("127.0.0.1", time.Second, 1)
	p.dial = func(string, string) (net.PacketConn, error) {
		return nil, fmt.Errorf("socket: %w", os.ErrPermission)
	}
	r := p.Run(context.Background())
	require.False(t, r.OK)
	require.Contains(t, r.Error, "capability: CAP_NET_RAW is required for ICMP")
}

func TestICMPRunRetryExhaustedKeepsLastError(t *testing.T) {
	// Retries exhausted while ctx has not expired → lastErr is aggregated
	// (not the timeout/cancelled branches).
	p := NewICMPProbe("127.0.0.1", time.Second, 2)
	p.dial = func(string, string) (net.PacketConn, error) {
		return nil, errors.New("dial: connection refused")
	}
	r := p.Run(context.Background())
	require.False(t, r.OK)
	require.Contains(t, r.Error, "network: dial: connection refused")
}

func TestICMPRunContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := NewICMPProbe("127.0.0.1", time.Second, 3)
	p.dial = func(string, string) (net.PacketConn, error) {
		return &fakePacketConn{}, nil
	}
	r := p.Run(ctx)
	require.False(t, r.OK)
	require.Contains(t, r.Error, "cancelled: ")
}

func TestICMPRunSuccessWithFakeConn(t *testing.T) {
	conn := &fakePacketConn{}
	conn.writeHook = func(p []byte) {
		conn.readBufs = append(conn.readBufs, echoReplyFrom(t, 1, p, nil))
	}
	p := NewICMPProbe("127.0.0.1", time.Second, 1)
	p.dial = func(string, string) (net.PacketConn, error) { return conn, nil }

	r := p.Run(context.Background())
	require.True(t, r.OK)
	require.Equal(t, 200, r.Status)
	require.Empty(t, r.Error)
}

func TestICMPRunIgnoresForeignReplies(t *testing.T) {
	// Replay sequence: garbage packet → non-Echo body → wrong ID → wrong
	// payload → correct reply
	conn := &fakePacketConn{}
	conn.writeHook = func(p []byte) {
		reply, err := icmp.ParseMessage(1, p)
		require.NoError(t, err)
		echo := reply.Body.(*icmp.Echo)

		garbage := []byte{0xFF, 0x01, 0x02}
		dstUnreach, err := (&icmp.Message{
			Type: ipv4.ICMPTypeDestinationUnreachable, Code: 1,
			Body: &icmp.DstUnreach{Data: make([]byte, 8)},
		}).Marshal(nil)
		require.NoError(t, err)
		wrongID, err := (&icmp.Message{
			Type: ipv4.ICMPTypeEchoReply, Code: 0,
			Body: &icmp.Echo{ID: echo.ID + 1, Seq: echo.Seq, Data: echo.Data},
		}).Marshal(nil)
		require.NoError(t, err)
		wrongPayload, err := (&icmp.Message{
			Type: ipv4.ICMPTypeEchoReply, Code: 0,
			Body: &icmp.Echo{ID: echo.ID, Seq: echo.Seq, Data: make([]byte, 8)},
		}).Marshal(nil)
		require.NoError(t, err)
		conn.readBufs = append(conn.readBufs, garbage, dstUnreach, wrongID, wrongPayload,
			echoReplyFrom(t, 1, p, nil))
	}
	p := NewICMPProbe("127.0.0.1", time.Second, 1)
	p.dial = func(string, string) (net.PacketConn, error) { return conn, nil }

	r := p.Run(context.Background())
	require.True(t, r.OK, "foreign replies must be skipped, not fatal")
}

func TestICMPRunEchoRequestAsReplyErrors(t *testing.T) {
	// The Echo body triple matches fully but the type is a request, not a
	// reply → an ICMP type error is raised.
	conn := &fakePacketConn{}
	conn.writeHook = func(p []byte) {
		conn.readBufs = append(conn.readBufs, p) // echoed verbatim (request type)
	}
	p := NewICMPProbe("127.0.0.1", time.Second, 1)
	p.dial = func(string, string) (net.PacketConn, error) { return conn, nil }

	r := p.Run(context.Background())
	require.False(t, r.OK)
	require.Contains(t, r.Error, "network: ICMP echo code 0")
}

func TestICMPRunPingOnceFailureFamilies(t *testing.T) {
	newProbe := func(conn net.PacketConn) *ICMPProbe {
		p := NewICMPProbe("127.0.0.1", time.Second, 1)
		p.dial = func(string, string) (net.PacketConn, error) { return conn, nil }
		return p
	}

	// SetDeadline failure
	p := newProbe(&fakePacketConn{deadlineErr: errors.New("fd gone")})
	r := p.Run(context.Background())
	require.Contains(t, r.Error, "network: fd gone")

	// WriteTo failure
	p = newProbe(&fakePacketConn{writeErr: errors.New("send refused")})
	r = p.Run(context.Background())
	require.Contains(t, r.Error, "network: send send refused")

	// Generic ReadFrom error
	p = newProbe(&fakePacketConn{readErr: errors.New("reset by peer")})
	r = p.Run(context.Background())
	require.Contains(t, r.Error, "network: reset by peer")

	// ReadFrom timeout (pingOnce timeout + Run aggregation timeout text)
	p = newProbe(&fakePacketConn{})
	r = p.Run(context.Background())
	require.Contains(t, r.Error, "timeout: no ICMP reply within ")
}

func TestICMPv6EchoReplyDefectPinned(t *testing.T) {
	// Defect pinned (tests only, no behavior change): the type comparison for
	// a correct IPv6 reply is always false by dynamic type (ipv6.ICMPType vs
	// ipv4.ICMPType) → a correct reply is judged erroneous too.
	conn := &fakePacketConn{}
	conn.writeHook = func(p []byte) {
		conn.readBufs = append(conn.readBufs, echoReplyFrom(t, 58, p, nil))
	}
	p := NewICMPProbe("::1", time.Second, 1)
	var dialedNetwork string
	p.dial = func(network, address string) (net.PacketConn, error) {
		dialedNetwork = network
		return conn, nil
	}

	r := p.Run(context.Background())
	require.Equal(t, "ip6:ipv6-icmp", dialedNetwork)
	require.False(t, r.OK, "known defect: correct IPv6 echo reply is rejected")
	require.Contains(t, r.Error, "network: ICMP echo reply code 0")
}

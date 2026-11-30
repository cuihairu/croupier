package healthprobe

// icmp.go supplementary tests: inject a fake PacketConn through the open seam to drive pingOnce
// through its full lifecycle (echo reply v4/v6 success, non-echo/wrong seq/bad payload/non-reply type
// skipped case by case, write failure, SetDeadline failure, read error, no-reply timeout, retry count),
// listen error classification (CAP_NET_RAW CapabilityError / ordinary network errors), Check guards
// (empty address/DNS failure/cancellation/timeout) and the CapabilityError message surface. No real raw socket required.

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// fakeICMPConn is a net.PacketConn stand-in: WriteTo records requests, ReadFrom dynamically
// generates replies via the reply closure (nil reply = no answer, sleeps until deadline then reports timeout).
type fakeICMPConn struct {
	reply       func(req []byte) ([]byte, error)
	writeErr    error
	deadlineErr error

	mu       sync.Mutex
	deadline time.Time
	written  [][]byte
	reads    int
}

func (c *fakeICMPConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	c.mu.Lock()
	c.written = append(c.written, append([]byte(nil), p...))
	c.mu.Unlock()
	return len(p), nil
}

func (c *fakeICMPConn) ReadFrom(p []byte) (int, net.Addr, error) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()
	if c.reply != nil {
		c.mu.Lock()
		var req []byte
		if n := len(c.written); n > 0 {
			req = c.written[n-1]
		}
		c.mu.Unlock()
		reply, err := c.reply(req)
		if err != nil {
			return 0, nil, err
		}
		if reply != nil {
			return copy(p, reply), &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}, nil
		}
	}
	c.mu.Lock()
	until := time.Until(c.deadline)
	c.mu.Unlock()
	if until > 0 {
		time.Sleep(until)
	}
	return 0, nil, os.ErrDeadlineExceeded
}

func (c *fakeICMPConn) SetDeadline(t time.Time) error {
	if c.deadlineErr != nil {
		return c.deadlineErr
	}
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}

func (c *fakeICMPConn) SetReadDeadline(t time.Time) error { return c.SetDeadline(t) }
func (c *fakeICMPConn) SetWriteDeadline(time.Time) error  { return nil }
func (c *fakeICMPConn) LocalAddr() net.Addr               { return &net.IPAddr{IP: net.IPv4zero} }
func (c *fakeICMPConn) Close() error                      { return nil }

func (c *fakeICMPConn) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func icmpProtoFor(ip string) int {
	if net.ParseIP(ip).To4() != nil {
		return icmpProtocolIPv4
	}
	return icmpProtocolIPv6
}

// echoReplyOf builds an echo reply with the same ID/Seq/payload from the request bytes; mutate can
// change fields to create a mismatched reply. Setting replyType to the request type produces the "non-reply type" branch.
func echoReplyOf(t *testing.T, proto int, req []byte, mutate func(*icmp.Echo), replyType icmp.Type) []byte {
	t.Helper()
	msg, err := icmp.ParseMessage(proto, req)
	require.NoError(t, err)
	echo, ok := msg.Body.(*icmp.Echo)
	require.True(t, ok, "request body must be echo")
	if mutate != nil {
		mutate(echo)
	}
	reply := icmp.Message{Type: replyType, Body: echo}
	out, err := reply.Marshal(nil)
	require.NoError(t, err)
	return out
}

func newStubbedICMP(t *testing.T, address string, conn *fakeICMPConn, count int) *ICMPChecker {
	t.Helper()
	c := NewICMPChecker(address, 200*time.Millisecond, count)
	c.open = func(string, string) (net.PacketConn, error) { return conn, nil }
	return c
}

func TestICMPPingOnceEchoReplySuccess(t *testing.T) {
	ctx := context.Background()

	// IPv4 echo reply -> passes
	c := newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func(req []byte) ([]byte, error) {
			return echoReplyOf(t, icmpProtocolIPv4, req, nil, ipv4.ICMPTypeEchoReply), nil
		},
	}, 1)
	require.NoError(t, c.Check(ctx))

	// IPv6 (after AUD-021 fix): open arguments use the ip6 form, valid echo reply passes.
	var gotNetwork, gotAddr string
	c6 := NewICMPChecker("::1", 200*time.Millisecond, 1)
	c6.open = func(network, address string) (net.PacketConn, error) {
		gotNetwork, gotAddr = network, address
		return &fakeICMPConn{
			reply: func(req []byte) ([]byte, error) {
				return echoReplyOf(t, icmpProtocolIPv6, req, nil, ipv6.ICMPTypeEchoReply), nil
			},
		}, nil
	}
	require.NoError(t, c6.Check(ctx))
	require.Equal(t, "ip6:ipv6-icmp", gotNetwork)
	require.Equal(t, "::", gotAddr)
}

// AUD-021: the IPv6 branch is verified separately from IPv4 — after switching the type comparison
// to the concrete ipv6 type, non-reply types still error explicitly and sequence mismatches still time out (fix must not loosen validation).
func TestICMPPingOnceIPv6MismatchedReplies(t *testing.T) {
	ctx := context.Background()

	c := newStubbedICMP(t, "::1", &fakeICMPConn{
		reply: func(req []byte) ([]byte, error) {
			return echoReplyOf(t, icmpProtocolIPv6, req, nil, ipv6.ICMPTypeEchoRequest), nil
		},
	}, 1)
	err := c.Check(ctx)
	require.ErrorContains(t, err, "network: ICMP")
	require.ErrorContains(t, err, "code 0")

	c = newStubbedICMP(t, "::1", &fakeICMPConn{
		reply: func(req []byte) ([]byte, error) {
			return echoReplyOf(t, icmpProtocolIPv6, req, func(e *icmp.Echo) { e.Seq++ }, ipv6.ICMPTypeEchoReply), nil
		},
	}, 1)
	require.ErrorContains(t, c.Check(ctx), "timeout: no ICMP reply")
}

func TestICMPPingOnceRejectsMismatchedReplies(t *testing.T) {
	ctx := context.Background()

	// sequence mismatch -> skipped -> timeout
	c := newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func(req []byte) ([]byte, error) {
			return echoReplyOf(t, icmpProtocolIPv4, req, func(e *icmp.Echo) { e.Seq++ }, ipv4.ICMPTypeEchoReply), nil
		},
	}, 1)
	require.ErrorContains(t, c.Check(ctx), "timeout: no ICMP reply")

	// payload mismatch -> skipped -> timeout
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func(req []byte) ([]byte, error) {
			return echoReplyOf(t, icmpProtocolIPv4, req, func(e *icmp.Echo) {
				e.Data = []byte("tail-padding-bytes")
			}, ipv4.ICMPTypeEchoReply), nil
		},
	}, 1)
	require.ErrorContains(t, c.Check(ctx), "timeout: no ICMP reply")

	// non-echo body -> skipped -> timeout
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func([]byte) ([]byte, error) {
			msg := icmp.Message{
				Type: ipv4.ICMPTypeDestinationUnreachable,
				Body: &icmp.DstUnreach{Data: []byte("x")},
			}
			out, err := msg.Marshal(nil)
			require.NoError(t, err)
			return out, nil
		},
	}, 1)
	require.ErrorContains(t, c.Check(ctx), "timeout: no ICMP reply")

	// malformed packet (parse failure) -> skipped -> timeout
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func([]byte) ([]byte, error) { return []byte{0x21, 0x03, 0x00}, nil },
	}, 1)
	require.ErrorContains(t, c.Check(ctx), "timeout: no ICMP reply")

	// request type returned (non-reply type) -> explicit ICMP type/code error
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func(req []byte) ([]byte, error) {
			return echoReplyOf(t, icmpProtocolIPv4, req, nil, ipv4.ICMPTypeEcho), nil
		},
	}, 1)
	err := c.Check(ctx)
	require.ErrorContains(t, err, "network: ICMP")
	require.ErrorContains(t, err, "code 0")
}

func TestICMPPingOnceNetworkFaults(t *testing.T) {
	ctx := context.Background()

	// write failure
	c := newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{writeErr: errors.New("broken pipe")}, 1)
	require.ErrorContains(t, c.Check(ctx), "network: send")

	// SetDeadline failure
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{deadlineErr: errors.New("bad fd")}, 1)
	require.ErrorContains(t, c.Check(ctx), "network:")

	// read error (non-timeout)
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{
		reply: func([]byte) ([]byte, error) { return nil, errors.New("conn reset") },
	}, 1)
	require.ErrorContains(t, c.Check(ctx), "network:")

	// no reply (sleeps until deadline) -> timeout
	c = newStubbedICMP(t, "127.0.0.1", &fakeICMPConn{}, 1)
	require.ErrorContains(t, c.Check(ctx), "timeout: no ICMP reply within")
}

func TestICMPCheckRetriesEachAttempt(t *testing.T) {
	// Each attempt fails fast (read error) -> Count=3 runs all three rounds; the last error is propagated.
	// Note the shared ctx timeout semantics: a scenario where a single attempt consumes the full timeout runs only one round.
	conn := &fakeICMPConn{
		reply: func([]byte) ([]byte, error) { return nil, errors.New("conn reset") },
	}
	c := newStubbedICMP(t, "127.0.0.1", conn, 3)
	err := c.Check(context.Background())
	require.ErrorContains(t, err, "conn reset")
	require.Equal(t, 3, conn.readCount())
}

func TestICMPListenErrorClassification(t *testing.T) {
	ctx := context.Background()

	// insufficient permission -> CapabilityError(CAP_NET_RAW)
	c := NewICMPChecker("127.0.0.1", 200*time.Millisecond, 1)
	c.open = func(string, string) (net.PacketConn, error) {
		return nil, os.ErrPermission
	}
	err := c.Check(ctx)
	var capErr *CapabilityError
	require.True(t, errors.As(err, &capErr))
	require.Equal(t, "CAP_NET_RAW", capErr.Capability)
	require.ErrorIs(t, capErr, os.ErrPermission)
	require.Contains(t, capErr.Error(), "CAP_NET_RAW is required for ICMP")

	// ordinary network error -> wrapped as-is
	c.open = func(string, string) (net.PacketConn, error) { return nil, errors.New("no such device") }
	require.ErrorContains(t, c.Check(ctx), "network: no such device")

	// CapabilityError message: no cause / with cause / Unwrap
	bare := &CapabilityError{Capability: "CAP_NET_RAW"}
	require.Equal(t, "capability: CAP_NET_RAW is required for ICMP", bare.Error())
	require.Nil(t, bare.Unwrap())
	wrapped := &CapabilityError{Capability: "CAP_NET_RAW", Err: os.ErrPermission}
	require.Contains(t, wrapped.Error(), "permission denied")
	require.ErrorIs(t, wrapped.Unwrap(), os.ErrPermission)
}

func TestICMPCheckGuards(t *testing.T) {
	ctx := context.Background()

	// empty address
	require.ErrorContains(t, NewICMPChecker("", time.Second, 1).Check(ctx), "address is required")

	// DNS resolution failure branch (.invalid should be NXDOMAIN; skip if this environment resolves it via wildcard)
	if _, err := net.ResolveIPAddr("ip", "no-such-host.invalid"); err != nil {
		require.ErrorContains(t, NewICMPChecker("no-such-host.invalid", time.Second, 1).Check(ctx), "dns:")
	}

	// parent ctx already cancelled -> cancelled branch
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorContains(t, NewICMPChecker("127.0.0.1", time.Second, 1).Check(cancelled), "cancelled:")

	// default normalization
	c := NewICMPChecker("127.0.0.1", 0, 0)
	require.Equal(t, 2*time.Second, c.Timeout)
	require.Equal(t, 1, c.Count)

	// local listen address dispatch
	require.Equal(t, "0.0.0.0", localICMPAddress(true))
	require.Equal(t, "::", localICMPAddress(false))
}

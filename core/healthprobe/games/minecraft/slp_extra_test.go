package minecraft

// slp.go supplementary tests: Check's default timeout fallback arm, ctx deadline-priority arm,
// SetDeadline failure arm, handshake invalid-port arm and handshake write-failure arm (via injected
// stub connections through the dialer), the two protocolVersion arms, dialSLP's empty-address arm,
// resolveSLPAddress's invalid-address arm, splitSLPAddress's resolve-failure pass-through arm,
// appendVarInt's multi-byte loop body, readVarInt's EOF and overlong arms, readStatusResponse's guard arms
// (frame length/payload truncation/packet id/string length), readConnVarInt's overlong arm, and parseStatus's shape/tolerant arms.
//
// Honestly skipped: readStatusResponse's final io.ReadFull (301) — the string length guard (296)
// already guarantees strLen <= bytes.Reader remaining, so bytes.Reader never errors before being
// fully read and this arm is unreachable; splitSLPAddress's post-resolve SplitHostPort defensive arm (210)
// — resolveSLPAddress returns either the input as-is (already verified splittable inside resolve) or
// JoinHostPort output (both tolerated AddrError input forms are bracketed and thus splittable), so the
// second split always succeeds.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// stubConn is a test stub connection: reads from a built-in reader, writes are discarded, deadline/write errors can be injected.
type stubConn struct {
	io.Reader
	setDeadlineErr error
	writeErr       error
}

func (c *stubConn) Read(p []byte) (int, error) { return c.Reader.Read(p) }

func (c *stubConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return len(p), nil
}

func (c *stubConn) Close() error                       { return nil }
func (c *stubConn) LocalAddr() net.Addr                { return stubAddr{} }
func (c *stubConn) RemoteAddr() net.Addr               { return stubAddr{} }
func (c *stubConn) SetDeadline(time.Time) error        { return c.setDeadlineErr }
func (c *stubConn) SetReadDeadline(t time.Time) error  { return c.setDeadlineErr }
func (c *stubConn) SetWriteDeadline(t time.Time) error { return c.setDeadlineErr }

type stubAddr struct{}

func (stubAddr) Network() string { return "tcp" }
func (stubAddr) String() string  { return "stub" }

func stubDialer(conn net.Conn) func(context.Context, string, string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) { return conn, nil }
}

func TestSLPCheckerDefaultTimeoutAndCtxDeadline(t *testing.T) {
	addr, stop := startSLPServer(t, statusFixture("vanilla", 47, 0, 0))
	defer stop()

	// Timeout<=0 -> DefaultSLPTimeout (86)
	chk := NewSLPChecker(addr, 0)
	require.NoError(t, chk.Check(context.Background()))
	require.Equal(t, "done", chk.Details()["phase"])

	// ctx deadline earlier than the timeout cap -> take the ctx deadline (97)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	chk2 := NewSLPChecker(addr, time.Hour)
	require.NoError(t, chk2.Check(ctx))
}

func TestSLPCheckerDeadlineSetFailure(t *testing.T) {
	chk := &SLPChecker{Address: "127.0.0.1:25565", dialer: stubDialer(
		&stubConn{Reader: bytes.NewReader(nil), setDeadlineErr: errors.New("deadline refused")})}
	err := chk.Check(context.Background())
	require.ErrorContains(t, err, "set deadline")
	require.Equal(t, "handshake", chk.Details()["phase"])
}

func TestSLPCheckerHandshakeBadPortAndWriteFailure(t *testing.T) {
	// invalid port: splitSLPAddress rejects (split's invalid port guard + Check's
	// handshake-stage pass-through arm)
	badPort := &SLPChecker{Address: "host:abc", dialer: stubDialer(&stubConn{Reader: bytes.NewReader(nil)})}
	err := badPort.Check(context.Background())
	require.ErrorContains(t, err, "invalid port")
	require.Equal(t, "handshake", badPort.Details()["phase"])

	// handshake write failure
	chk := &SLPChecker{Address: "127.0.0.1:25565", dialer: stubDialer(
		&stubConn{Reader: bytes.NewReader(nil), writeErr: errors.New("pipe broken")})}
	err = chk.Check(context.Background())
	require.ErrorContains(t, err, "handshake: write")
	require.Equal(t, "handshake", chk.Details()["phase"])
}

func TestProtocolVersionAndDialAddressArms(t *testing.T) {
	require.Equal(t, 47, (&SLPChecker{ProtocolVersion: 47}).protocolVersion())
	require.Equal(t, DefaultProtocolVersion, (&SLPChecker{}).protocolVersion())

	// empty address: dialSLP's resolve failure pass-through
	_, err := (&SLPChecker{}).dialSLP(context.Background(), time.Second)
	require.ErrorContains(t, err, "address required")
}

func TestResolveAndSplitAddressArms(t *testing.T) {
	// invalid form other than bare IPv6 (missing ']'): not a tolerated AddrError -> invalid address
	_, err := resolveSLPAddress("[::1")
	require.ErrorContains(t, err, "invalid address")

	_, _, err = splitSLPAddress("")
	require.ErrorContains(t, err, "address required")
}

func TestAppendVarIntMultiByte(t *testing.T) {
	// 300 = 0b100101100 -> low 7 bits |0x80 followed by the final byte
	require.Equal(t, []byte{0xAC, 0x02}, appendVarInt(nil, 300))
}

func TestReadVarIntErrors(t *testing.T) {
	_, err := readVarInt(bytes.NewReader(nil))
	require.Error(t, err)

	_, err = readVarInt(bytes.NewReader([]byte{0x80, 0x80, 0x80, 0x80, 0x80}))
	require.ErrorContains(t, err, "varint too long")
}

func TestReadConnVarIntTooLong(t *testing.T) {
	five := []byte{0x80, 0x80, 0x80, 0x80, 0x80}
	_, err := readConnVarInt(&stubConn{Reader: bytes.NewReader(five)})
	require.ErrorContains(t, err, "varint too long")
}

func TestReadStatusResponseGuardArms(t *testing.T) {
	// frame length is 0
	_, err := readStatusResponse(&stubConn{Reader: bytes.NewReader(testVarInt(nil, 0))})
	require.ErrorContains(t, err, "invalid frame length")

	// payload truncated
	_, err = readStatusResponse(&stubConn{
		Reader: bytes.NewReader(append(testVarInt(nil, 8), 0x01))})
	require.ErrorContains(t, err, "read payload")

	// packet id varint bytes incomplete
	_, err = readStatusResponse(&stubConn{
		Reader: bytes.NewReader(append(testVarInt(nil, 1), 0x80))})
	require.ErrorContains(t, err, "read packet id")

	// string length varint bytes incomplete
	payload := append([]byte{slpPacketResponse}, 0x80)
	_, err = readStatusResponse(&stubConn{Reader: bytes.NewReader(
		append(testVarInt(nil, uint32(len(payload))), payload...))})
	require.ErrorContains(t, err, "read string length")

	// string length exceeds remaining payload
	payload = append([]byte{slpPacketResponse}, testVarInt(nil, 16)...)
	_, err = readStatusResponse(&stubConn{Reader: bytes.NewReader(
		append(testVarInt(nil, uint32(len(payload))), payload...))})
	require.ErrorContains(t, err, "exceeds payload")
}

func TestParseStatusArms(t *testing.T) {
	// version key present but wrong shape -> malformed version
	_, _, err := parseStatus([]byte(`{"version":5}`))
	require.ErrorContains(t, err, "malformed version")

	// players parse failure tolerated: success decided by version, players zeroed
	st, pl, err := parseStatus([]byte(`{"version":{"name":"v","protocol":47},"players":"oops"}`))
	require.NoError(t, err)
	require.Equal(t, "v", st.Name)
	require.Equal(t, 0, pl.Online)
}

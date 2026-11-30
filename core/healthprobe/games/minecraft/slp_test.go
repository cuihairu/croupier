package minecraft

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	healthprobe "github.com/cuihairu/croupier/core/healthprobe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- Test-side SLP server (written from the protocol spec, not third-party code) ----

func testVarInt(b []byte, v uint32) []byte {
	for {
		if v&^0x7F == 0 {
			return append(b, byte(v))
		}
		b = append(b, byte(v&0x7F)|0x80)
		v >>= 7
	}
}

type testVarIntReader struct{ *bytes.Reader }

func (r testVarIntReader) readVarInt() (uint32, error) {
	var result uint32
	for i := 0; i < 5; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		result |= uint32(b&0x7F) << (7 * i)
		if b&0x80 == 0 {
			return result, nil
		}
	}
	return 0, fmt.Errorf("varint too long")
}

// readTestFrame reads one frame: length prefix + payload.
func readTestFrame(conn net.Conn) ([]byte, error) {
	one := make([]byte, 1)
	var length uint32
	for i := 0; i < 5; i++ {
		if _, err := ioReadFull(conn, one); err != nil {
			return nil, err
		}
		length |= uint32(one[0]&0x7F) << (7 * i)
		if one[0]&0x80 == 0 {
			break
		}
	}
	payload := make([]byte, length)
	if _, err := ioReadFull(conn, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func ioReadFull(conn net.Conn, buf []byte) (int, error) {
	return ioReadFullReader(conn, buf)
}

func ioReadFullReader(r interface{ Read([]byte) (int, error) }, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// startSLPServer starts a mock SLP server: parses the handshake (checks nextState=1), reads the
// Status Request, and replies statusJSON. With statusJSON nil it drops after the handshake (badServer).
func startSLPServer(t *testing.T, statusJSON []byte) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				hs, err := readTestFrame(conn)
				if err != nil {
					return
				}
				r := testVarIntReader{bytes.NewReader(hs)}
				id, err := r.readVarInt()
				if err != nil || id != 0 {
					return
				}
				proto, err := r.readVarInt() // protocol version
				if err != nil {
					return
				}
				hostLen, err := r.readVarInt()
				if err != nil || hostLen > 1024 {
					return
				}
				host := make([]byte, hostLen)
				if _, err := ioReadFullReader(r, host); err != nil { // read inside the frame, connection stream untouched
					return
				}
				portBytes := make([]byte, 2)
				if _, err := ioReadFullReader(r, portBytes); err != nil {
					return
				}
				nextState, err := r.readVarInt()
				if err != nil || nextState != 1 {
					return // non-status handshake, no reply
				}
				_ = proto
				_ = string(host)

				if _, err := readTestFrame(conn); err != nil {
					return // Status Request
				}
				if statusJSON == nil {
					return
				}
				// In-frame payload = VarInt(packet ID) + VarInt(string length) + JSON.
				payload := append(testVarInt(nil, uint32(slpPacketResponse)), testVarInt(nil, uint32(len(statusJSON)))...)
				payload = append(payload, statusJSON...)
				resp := append(testVarInt(nil, uint32(len(payload))), payload...)
				_, _ = conn.Write(resp)
			}()
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func statusFixture(name string, protocol int, online, max int) []byte {
	body := map[string]interface{}{
		"version": map[string]interface{}{"name": name, "protocol": protocol},
		"players": map[string]interface{}{"online": online, "max": max},
	}
	b, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return b
}

// ---- Test cases ----

func TestSLPCheckerSuccess(t *testing.T) {
	addr, stop := startSLPServer(t, statusFixture("Paper 1.21.4", 769, 3, 20))
	defer stop()

	chk := NewSLPChecker(addr, time.Second)
	require.NoError(t, chk.Check(context.Background()))

	d := chk.Details()
	assert.Equal(t, "minecraft", d["probeType"])
	assert.Equal(t, "done", d["phase"])
	assert.Equal(t, "Paper 1.21.4", d["version"])
	assert.Equal(t, "769", d["serverProtocol"])
	assert.Equal(t, "3/20", d["players"])
}

func TestSLPCheckerDialFailure(t *testing.T) {
	chk := NewSLPChecker("127.0.0.1:1", time.Second)
	err := chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "minecraft slp: dial")
	assert.NotContains(t, err.Error(), "protocol failed")
	assert.Equal(t, "dial", chk.Details()["phase"])
}

func TestSLPCheckerHandshakeClosed(t *testing.T) {
	// Close right after accepting: the handshake write fails (or EOF before reading the reply)
	// -> phase resolves to handshake/status, never dial.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = conn.Close() }()
		}
	}()

	chk := NewSLPChecker(ln.Addr().String(), time.Second)
	err = chk.Check(context.Background())
	require.Error(t, err)
	d := chk.Details()
	assert.True(t, d["phase"] == "handshake" || d["phase"] == "status",
		"want handshake|status, got %q (err=%v)", d["phase"], err)
}

func TestSLPCheckerGarbageStatus(t *testing.T) {
	// Reply with one frame of non-protocol bytes (length right, packet ID garbage): status phase fails.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				if _, err := readTestFrame(conn); err != nil { // handshake
					return
				}
				if _, err := readTestFrame(conn); err != nil { // Status Request
					return
				}
				garbage := append(testVarInt(nil, 3), 0x7f, 0x01, 0x02)
				_, _ = conn.Write(garbage)
			}()
		}
	}()

	chk := NewSLPChecker(ln.Addr().String(), time.Second)
	err = chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "minecraft slp: status")
	assert.Equal(t, "status", chk.Details()["phase"])
}

func TestSLPCheckerMissingVersion(t *testing.T) {
	// Valid JSON but no version key: SLP unverified (protocol cut short, not connectivity).
	addr, stop := startSLPServer(t, []byte(`{"players":{"online":1,"max":2}}`))
	defer stop()
	chk := NewSLPChecker(addr, time.Second)
	err := chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "response missing version")
	assert.Equal(t, "status", chk.Details()["phase"])
	assert.NotContains(t, chk.Details(), "players") // no summary recorded on failure
}

func TestSLPCheckerInvalidJSON(t *testing.T) {
	addr, stop := startSLPServer(t, []byte(`not-json`))
	defer stop()
	chk := NewSLPChecker(addr, time.Second)
	err := chk.Check(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid json")
}

func TestSLPCheckerLargeFavicon(t *testing.T) {
	// A large favicon response (~64KB) does not break frame parsing.
	body := statusFixture("Paper 1.21.4", 769, 0, 20)
	favicon := fmt.Sprintf(`,"favicon":"data:image/png;base64,%s"}`, strings.Repeat("A", 64*1024))
	withFavicon := append(bytes.TrimSuffix(body, []byte("}")), []byte(favicon)...)

	addr, stop := startSLPServer(t, withFavicon)
	defer stop()
	chk := NewSLPChecker(addr, time.Second)
	require.NoError(t, chk.Check(context.Background()))
	assert.Equal(t, "Paper 1.21.4", chk.Details()["version"])
}

// TestSLPCheckerHandshakeShape verifies handshake frame contents (protocol correctness, not
// just success): asserts the host/port/nextState received on the server side.
func TestSLPCheckerHandshakeShape(t *testing.T) {
	var gotProto, gotHost, gotPort, gotNext atomic.Value
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				hs, err := readTestFrame(conn)
				if err != nil {
					return
				}
				r := testVarIntReader{bytes.NewReader(hs)}
				id, err := r.readVarInt()
				if err != nil || id != 0 {
					return
				}
				proto, _ := r.readVarInt()
				hostLen, _ := r.readVarInt()
				host := make([]byte, hostLen)
				if _, err := ioReadFullReader(r, host); err != nil { // read inside the frame, connection stream untouched
					return
				}
				portBytes := make([]byte, 2)
				if _, err := ioReadFullReader(r, portBytes); err != nil {
					return
				}
				port := int(portBytes[0])<<8 | int(portBytes[1])
				next, _ := r.readVarInt()
				gotProto.Store(int(proto))
				gotHost.Store(string(host))
				gotPort.Store(port)
				gotNext.Store(int(next))

				if _, err := readTestFrame(conn); err != nil {
					return
				}
				sf := statusFixture("v", 1, 0, 0)
				payload := append(testVarInt(nil, uint32(slpPacketResponse)), testVarInt(nil, uint32(len(sf)))...)
				payload = append(payload, sf...)
				resp := append(testVarInt(nil, uint32(len(payload))), payload...)
				_, _ = conn.Write(resp)
			}()
		}
	}()

	// Explicit port in the address: handshake host without port, port as a separate field, nextState=1.
	chk := NewSLPChecker(ln.Addr().String(), time.Second)
	require.NoError(t, chk.Check(context.Background()))
	assert.EqualValues(t, DefaultProtocolVersion, gotProto.Load())
	assert.Equal(t, "127.0.0.1", gotHost.Load())
	port := gotPort.Load().(int)
	assert.Equal(t, ln.Addr().(*net.TCPAddr).Port, port)
	assert.EqualValues(t, 1, gotNext.Load())
}

func TestResolveSLPAddress(t *testing.T) {
	got, err := resolveSLPAddress("127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:25565", got) // default port added when missing

	got, err = resolveSLPAddress("mc.example.com:25566")
	require.NoError(t, err)
	assert.Equal(t, "mc.example.com:25566", got)

	got, err = resolveSLPAddress("::1")
	require.NoError(t, err)
	assert.Equal(t, "[::1]:25565", got) // bare IPv6 gets brackets

	_, err = resolveSLPAddress("")
	assert.ErrorContains(t, err, "address required")
}

// TestSLPCheckerViaNewChecker factory wiring: protocol=minecraft resolves to this package's Checker.
func TestSLPCheckerViaNewChecker(t *testing.T) {
	chk, err := healthprobe.NewChecker(healthprobe.TargetConfig{
		Name: "mc", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeProtocol, Address: "127.0.0.1:25565", Protocol: "minecraft",
	})
	require.NoError(t, err)
	slp, ok := chk.(*SLPChecker)
	require.True(t, ok)
	assert.Equal(t, "127.0.0.1:25565", slp.Address)
	assert.Contains(t, healthprobe.RegisteredGameProtocols(), "minecraft")
}

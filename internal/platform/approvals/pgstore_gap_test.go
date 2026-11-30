package approvals

import (
	"encoding/binary"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakePGWireServer starts a minimal in-process PostgreSQL wire protocol
// server (127.0.0.1 loopback only, no external process dependency): it
// completes the startup handshake (AuthenticationOk + ReadyForQuery) and
// answers simple-protocol queries ('Q' — gorm's automatic ping "-- ping"
// takes this path) with CommandComplete/ReadyForQuery. Real SQL (extended
// protocol Parse/Bind) simply disconnects — NewPGStore's openDB only needs
// handshake+ping to succeed to reach the NewSQLStore branch; AutoMigrate
// failing afterwards is expected (the stub speaks no SQL).
func fakePGWireServer(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakePGConn(conn)
		}
	}()

	return "postgres://croupier:croupier@127.0.0.1:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port) +
		"/croupier?sslmode=disable&connect_timeout=2"
}

func serveFakePGConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	// First frame has no type prefix: int32 length + payload. Could be
	// SSLRequest or StartupMessage.
	startup, err := readPGUntypedFrame(conn)
	if err != nil {
		return
	}
	if len(startup) >= 4 && binary.BigEndian.Uint32(startup[:4]) == 80877103 {
		// SSLRequest → refuse the upgrade ('N'), keep reading the real
		// StartupMessage.
		if _, err := conn.Write([]byte{'N'}); err != nil {
			return
		}
		_, err = readPGUntypedFrame(conn)
		if err != nil {
			return
		}
	}

	// AuthenticationOk.
	writePGMessage(conn, 'R', func(b []byte) []byte {
		return append(b, 0, 0, 0, 0)
	})
	// ParameterStatus (pgx tolerates its absence; filling it in is closer to
	// a real server).
	writePGParameterStatus(conn, "server_version", "16.2")
	writePGParameterStatus(conn, "client_encoding", "UTF8")
	// BackendKeyData.
	writePGMessage(conn, 'K', func(b []byte) []byte {
		return append(b, 0, 0, 0, 1, 0, 0, 0, 1)
	})
	// ReadyForQuery(idle).
	writePGMessage(conn, 'Z', func(b []byte) []byte {
		return append(b, 'I')
	})

	for {
		msgType, _, err := readPGTypedFrame(conn)
		if err != nil {
			return
		}
		switch msgType {
		case 'Q': // simple-protocol query (includes gorm ping's "-- ping").
			// CommandComplete: the tag is an empty string; the wire body must
			// contain the trailing NUL (the decoder checks
			// IndexByte(src,0) == len(src)-1; a missing NUL is judged a bad
			// connection).
			writePGMessage(conn, 'C', func(b []byte) []byte { return append(b, 0) })
			writePGMessage(conn, 'Z', func(b []byte) []byte { return append(b, 'I') })
		case 'X': // Terminate.
			return
		default:
			// Extended protocol (Parse/Bind/...) means the caller wants to run
			// real SQL — disconnect so the caller fails fast.
			return
		}
	}
}

// readPGUntypedFrame reads typeless byte frames such as
// StartupMessage/SSLRequest.
func readPGUntypedFrame(conn net.Conn) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := readFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(lenBuf[:])
	if n < 4 || n > 1<<20 {
		return nil, errFakePGProtocol
	}
	body := make([]byte, n-4)
	if _, err := readFull(conn, body); err != nil {
		return nil, err
	}
	return body, nil
}

// readPGTypedFrame reads regular frontend messages (1-byte type + int32
// length + payload).
func readPGTypedFrame(conn net.Conn) (byte, []byte, error) {
	var head [5]byte
	if _, err := readFull(conn, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:5])
	if n < 4 || n > 1<<20 {
		return 0, nil, errFakePGProtocol
	}
	body := make([]byte, n-4)
	if _, err := readFull(conn, body); err != nil {
		return 0, nil, err
	}
	return head[0], body, nil
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		if n > 0 {
			total += n
		}
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

type fakePGError struct{}

func (fakePGError) Error() string { return "fake pg protocol error" }

var errFakePGProtocol = fakePGError{}

// writePGMessage writes a backend message: type byte + int32 length
// (including itself) + payload.
func writePGMessage(conn net.Conn, msgType byte, build func([]byte) []byte) {
	body := build(nil)
	payload := make([]byte, 0, 5+len(body))
	payload = append(payload, msgType)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(4+len(body)))
	payload = append(payload, lenBuf[:]...)
	payload = append(payload, body...)
	_, _ = conn.Write(payload)
}

func writePGParameterStatus(conn net.Conn, key, value string) {
	writePGMessage(conn, 'S', func(b []byte) []byte {
		b = append(b, key...)
		b = append(b, 0)
		b = append(b, value...)
		return append(b, 0)
	})
}

// TestNewPGStore_ReachesStoreConstruction: after the DSN handshake + gorm
// automatic ping succeed, the NewSQLStore construction branch is reached and
// a Store is returned (real PostgreSQL migrations are not verified against
// the stub — the stub only answers the handshake and simple-protocol ping).
func TestNewPGStore_ReachesStoreConstruction(t *testing.T) {
	dsn := fakePGWireServer(t)

	store, err := NewPGStore(dsn)
	require.NoError(t, err, "handshake + ping against the stub server must succeed")
	require.NotNil(t, store)
}

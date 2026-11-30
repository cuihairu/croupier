package svc

// Fake PostgreSQL / MySQL wire servers covering the error and success branches of the
// "database missing -> auto-create -> reconnect" path in openGorm / EnsureGameDatabase.
// The PostgreSQL side speaks the simple query protocol (the DSN forces
// default_query_exec_mode=simple_protocol); the MySQL side implements a minimal handshake plus ERR/OK scripting.

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// fake PostgreSQL
// ---------------------------------------------------------------------------

type fakePGServer struct {
	ln net.Listener

	mu          sync.Mutex
	pingCount   int
	failPing    int // the first N connections reply FATAL 3D000 at startup (database does not exist)
	failCreate  bool
	probeExists bool
}

func startFakePGServer(t *testing.T) (*fakePGServer, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := &fakePGServer{ln: ln}
	go s.acceptLoop()
	t.Cleanup(func() { _ = ln.Close() })
	return s, ln.Addr().String()
}

func (s *fakePGServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakePGServer) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	// StartupMessage / SSLRequest: int32 length-prefixed frames.
	head := make([]byte, 4)
	for {
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		frameLen := int(binary.BigEndian.Uint32(head))
		if frameLen < 8 || frameLen > 10000 {
			return
		}
		body := make([]byte, frameLen-4)
		if _, err := io.ReadFull(conn, body); err != nil {
			return
		}
		code := binary.BigEndian.Uint32(body)
		if code == 80877103 { // SSLRequest
			_, _ = conn.Write([]byte{'N'})
			continue
		}
		break // StartupMessage
	}
	// Real PG rejects connections for a missing database at startup (FATAL 3D000);
	// that error flows from driver Connect to gorm.Open verbatim (an error from the Ping query
	// phase becomes driver.ErrBadConn in the pgx stdlib, losing the message text).
	s.mu.Lock()
	reject := s.pingCount < s.failPing
	if reject {
		s.pingCount++
	}
	s.mu.Unlock()
	if reject {
		writePGError(conn, "3D000", fmt.Sprintf("database %q does not exist", "game_x"))
		return
	}
	// AuthenticationOk + required ParameterStatus + ReadyForQuery.
	// The pgx simple protocol requires standard_conforming_strings=on and
	// client_encoding=UTF8; without them the connection fails outright.
	writePGMessage(conn, 'R', func(b *pgBuf) { b.int32(0) })
	writePGMessage(conn, 'S', func(b *pgBuf) { b.str("server_version"); b.str("16.0") })
	writePGMessage(conn, 'S', func(b *pgBuf) { b.str("standard_conforming_strings"); b.str("on") })
	writePGMessage(conn, 'S', func(b *pgBuf) { b.str("client_encoding"); b.str("UTF8") })
	writePGMessage(conn, 'Z', func(b *pgBuf) { b.byte('I') })

	for {
		typ, payload, err := readPGMessage(conn)
		if err != nil {
			return
		}
		switch typ {
		case 'Q':
			query := strings.TrimSpace(strings.TrimRight(string(payload), "\x00"))
			s.answerQuery(conn, query)
		case 'X': // Terminate
			return
		default:
			// Ignore other frontend messages.
		}
	}
}

func (s *fakePGServer) answerQuery(conn net.Conn, query string) {
	s.mu.Lock()
	failCreate := s.failCreate
	probeExists := s.probeExists
	s.mu.Unlock()

	upper := strings.ToUpper(query)
	switch {
	case strings.HasPrefix(upper, "CREATE DATABASE"):
		if failCreate {
			writePGError(conn, "3D000", fmt.Sprintf("database %q already exists", "x"))
			writePGMessage(conn, 'Z', func(b *pgBuf) { b.byte('I') })
			return
		}
		writePGMessage(conn, 'C', func(b *pgBuf) { b.str("CREATE DATABASE") })
	case strings.HasPrefix(upper, "SELECT EXISTS"):
		if !probeExists {
			writePGError(conn, "3D000", "probe failed")
			writePGMessage(conn, 'Z', func(b *pgBuf) { b.byte('I') })
			return
		}
		writePGMessage(conn, 'T', func(b *pgBuf) {
			b.int16(1)
			b.str("exists")
			b.int32(0)  // table oid
			b.int16(0)  // column attr
			b.int32(16) // bool type oid
			b.int16(1)
			b.int32(-1)
			b.int16(0)
		})
		writePGMessage(conn, 'D', func(b *pgBuf) {
			b.int16(1)
			b.int32(1)
			b.byte('t')
		})
		writePGMessage(conn, 'C', func(b *pgBuf) { b.str("SELECT 1") })
	default:
		writePGMessage(conn, 'C', func(b *pgBuf) { b.str("SELECT 1") })
	}
	writePGMessage(conn, 'Z', func(b *pgBuf) { b.byte('I') })
}

type pgBuf struct{ b []byte }

func (p *pgBuf) byte(v byte) { p.b = append(p.b, v) }
func (p *pgBuf) int16(v int16) {
	p.b = binary.BigEndian.AppendUint16(p.b, uint16(v))
}
func (p *pgBuf) int32(v int32) {
	p.b = binary.BigEndian.AppendUint32(p.b, uint32(v))
}
func (p *pgBuf) str(v string) { p.b = append(p.b, v...); p.b = append(p.b, 0) }

func writePGMessage(conn net.Conn, typ byte, build func(*pgBuf)) {
	var body pgBuf
	build(&body)
	head := make([]byte, 5)
	// PG protocol: 1-byte type first; length field = 4 (itself) + payload, excluding the type byte.
	head[0] = typ
	binary.BigEndian.PutUint32(head[1:], uint32(len(body.b)+4))
	_, _ = conn.Write(head)
	_, _ = conn.Write(body.b)
}

func writePGError(conn net.Conn, code, message string) {
	writePGMessage(conn, 'E', func(b *pgBuf) {
		b.byte('S')
		b.str("ERROR")
		b.byte('V')
		b.str("ERROR")
		b.byte('C')
		b.str(code)
		b.byte('M')
		b.str(message)
		b.byte(0)
	})
}

func readPGMessage(conn net.Conn) (byte, []byte, error) {
	head := make([]byte, 5)
	if _, err := io.ReadFull(conn, head); err != nil {
		return 0, nil, err
	}
	// Regular PG messages: 1-byte type first, then Int32 length (includes itself, excludes the type byte).
	frameLen := int(binary.BigEndian.Uint32(head[1:5])) - 4
	if frameLen < 0 || frameLen > 1<<20 {
		return 0, nil, fmt.Errorf("bad frame length")
	}
	payload := make([]byte, frameLen)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return 0, nil, err
	}
	return head[0], payload, nil
}

func fakePGDSN(addr, dbName string) string {
	host, port, _ := net.SplitHostPort(addr)
	return fmt.Sprintf(
		"host=%s port=%s user=testuser dbname=%s sslmode=disable default_query_exec_mode=simple_protocol",
		host, port, dbName)
}

// L119-143: openGorm postgres "database missing -> create -> reconnect succeeds" chain.
func TestOpenGorm_PostgresAutoCreateSuccess(t *testing.T) {
	s, addr := startFakePGServer(t)
	s.mu.Lock()
	s.failPing = 1 // the first Ping (game_x database) reports does not exist; later ones are fine
	s.mu.Unlock()

	db, err := openGorm("postgres", fakePGDSN(addr, "game_x"))
	require.NoError(t, err)
	require.NotNil(t, db)
}

// L119-124: the connection error mentions a missing database but the DSN yields no database name.
func TestOpenGorm_PostgresAutoCreateNoDatabaseName(t *testing.T) {
	s, addr := startFakePGServer(t)
	s.mu.Lock()
	s.failPing = 1
	s.mu.Unlock()

	dsn := fmt.Sprintf("host=%s port=%s user=testuser sslmode=disable default_query_exec_mode=simple_protocol",
		strings.Split(addr, ":")[0], strings.Split(addr, ":")[1])
	_, err := openGorm("postgres", dsn)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to extract database name")
}

// L131-133 + L411-413: CREATE fails but a concurrent creator already made the database (probe hits) -> treat as success.
func TestOpenGorm_PostgresCreateRaceProbeExists(t *testing.T) {
	s, addr := startFakePGServer(t)
	s.mu.Lock()
	s.failPing = 1
	s.failCreate = true
	s.probeExists = true
	s.mu.Unlock()

	db, err := openGorm("postgres", fakePGDSN(addr, "game_x"))
	require.NoError(t, err)
	require.NotNil(t, db)
}

// L131-133 + L414: CREATE fails and the probe also fails.
func TestOpenGorm_PostgresCreateFails(t *testing.T) {
	s, addr := startFakePGServer(t)
	s.mu.Lock()
	s.failPing = 1
	s.failCreate = true
	s.probeExists = false
	s.mu.Unlock()

	_, err := openGorm("postgres", fakePGDSN(addr, "game_x"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create database")
}

// L517-526: EnsureGameDatabase postgres: target database missing -> create succeeds -> return DSN.
func TestEnsureGameDatabase_PostgresAutoCreate(t *testing.T) {
	s, addr := startFakePGServer(t)
	s.mu.Lock()
	s.failPing = 1
	s.mu.Unlock()

	metaDSN := fakePGDSN(addr, "croupier_meta")
	gameDSN, err := EnsureGameDatabase(context.Background(), "postgres", metaDSN, "game_demo_prod")
	require.NoError(t, err)
	assert.Contains(t, gameDSN, "game_demo_prod")
}

// L519-521: EnsureGameDatabase postgres creation fails.
func TestEnsureGameDatabase_PostgresCreateFails(t *testing.T) {
	s, addr := startFakePGServer(t)
	s.mu.Lock()
	s.failPing = 1
	s.failCreate = true
	s.probeExists = false
	s.mu.Unlock()

	_, err := EnsureGameDatabase(context.Background(), "postgres", fakePGDSN(addr, "croupier_meta"), "game_demo_prod")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create postgres database")
}

// ---------------------------------------------------------------------------
// fake MySQL
// ---------------------------------------------------------------------------

type fakeMySQLServer struct {
	ln net.Listener

	mu           sync.Mutex
	firstConnErr bool // the first connection replies ERR 1049 after the handshake
	createErr    bool
}

func startFakeMySQLServer(t *testing.T) (*fakeMySQLServer, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := &fakeMySQLServer{ln: ln}
	go s.acceptLoop()
	t.Cleanup(func() { _ = ln.Close() })
	return s, ln.Addr().String()
}

func (s *fakeMySQLServer) acceptLoop() {
	connID := 0
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		connID++
		go s.handle(conn, connID)
	}
}

func (s *fakeMySQLServer) handle(conn net.Conn, connID int) {
	defer func() { _ = conn.Close() }()
	s.mu.Lock()
	firstErr := s.firstConnErr && connID == 1
	createErr := s.createErr
	s.mu.Unlock()

	if err := writeMySQLHandshake(conn, uint32(connID)); err != nil {
		return
	}
	// Read the client HandshakeResponse41 (one frame, contents ignored).
	if _, err := readMySQLPacket(conn); err != nil {
		return
	}
	if firstErr {
		writeMySQLAuthERR(conn, 1049, "Unknown database 'game_x'")
		return
	}
	writeMySQLAuthOK(conn)

	for {
		payload, err := readMySQLPacket(conn)
		if err != nil || len(payload) == 0 {
			return
		}
		switch payload[0] {
		case 0x01: // COM_QUIT
			return
		case 0x03: // COM_QUERY
			query := strings.ToUpper(string(payload[1:]))
			if createErr && strings.HasPrefix(query, "CREATE DATABASE") {
				writeMySQLCommandERR(conn, 1007, "Can't create database")
				continue
			}
			if strings.HasPrefix(query, "SELECT VERSION()") {
				writeMySQLVersionResultSet(conn)
				continue
			}
			writeMySQLCommandOK(conn)
		case 0x0e: // COM_PING
			writeMySQLCommandOK(conn)
		default:
			writeMySQLCommandOK(conn)
		}
	}
}

func writeMySQLHandshake(conn net.Conn, threadID uint32) error {
	var p []byte
	p = append(p, 0x0a)
	p = append(p, "8.0.36\x00"...)
	p = binary.LittleEndian.AppendUint32(p, threadID)
	p = append(p, []byte("12345678")...) // auth-plugin-data-part-1
	p = append(p, 0x00)
	p = binary.LittleEndian.AppendUint16(p, 0x0200|0x8000|0x0004) // PROTOCOL_41|SECURE_CONN|CONNECT_WITH_DB
	p = append(p, 33)                                             // charset
	p = binary.LittleEndian.AppendUint16(p, 0x0002)               // status autocommit
	p = binary.LittleEndian.AppendUint16(p, 0x0008)               // PLUGIN_AUTH
	p = append(p, 21)                                             // auth data len
	p = append(p, make([]byte, 10)...)
	// auth-plugin-data-part-2: must be exactly auth_data_len-8 = 13 bytes (12 + NUL),
	// otherwise the client misparses the plugin name.
	p = append(p, []byte("123456789012\x00")...) // auth-plugin-data-part-2
	p = append(p, "mysql_native_password\x00"...)
	return writeMySQLPacket(conn, 0, p)
}

func writeMySQLPacket(conn net.Conn, seq byte, payload []byte) error {
	head := make([]byte, 4)
	n := len(payload)
	head[0] = byte(n)
	head[1] = byte(n >> 8)
	head[2] = byte(n >> 16)
	head[3] = seq
	if _, err := conn.Write(head); err != nil {
		return err
	}
	_, err := conn.Write(payload)
	return err
}

func readMySQLPacket(conn net.Conn) ([]byte, error) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil {
		return nil, err
	}
	n := int(head[0]) | int(head[1])<<8 | int(head[2])<<16
	if n > 1<<20 {
		return nil, fmt.Errorf("packet too large")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func writeMySQLOK(conn net.Conn, seq byte) {
	var p []byte
	p = append(p, 0x00)
	p = append(p, 0, 0, 0) // affected rows
	p = append(p, 0, 0, 0) // last insert id
	p = binary.LittleEndian.AppendUint16(p, 0x0002)
	p = binary.LittleEndian.AppendUint16(p, 0x0000)
	_ = writeMySQLPacket(conn, seq, p)
}

// Auth-phase responses: the client HandshakeResponse41 uses seq 1, the server replies with seq 2.
func writeMySQLAuthOK(conn net.Conn)    { writeMySQLOK(conn, 2) }
func writeMySQLCommandOK(conn net.Conn) { writeMySQLOK(conn, 1) }

func writeMySQLERRBody(code int, message string) []byte {
	var p []byte
	p = append(p, 0xff)
	p = binary.LittleEndian.AppendUint16(p, uint16(code))
	p = append(p, '#')
	p = append(p, "42000"...)
	p = append(p, message...)
	return p
}

func writeMySQLAuthERR(conn net.Conn, code int, message string) {
	_ = writeMySQLPacket(conn, 2, writeMySQLERRBody(code, message))
}

func writeMySQLCommandERR(conn net.Conn, code int, message string) {
	_ = writeMySQLPacket(conn, 1, writeMySQLERRBody(code, message))
}

// writeMySQLVersionResultSet answers SELECT VERSION(): one column, one row "8.0.36".
// The gorm mysql dialector runs this query during Initialize and requires a real result set.
func writeMySQLVersionResultSet(conn net.Conn) {
	// ResultSetHeader: column count = 1
	_ = writeMySQLPacket(conn, 1, []byte{0x01})
	// ColumnDefinition 41: catalog/schema/table/org_table/name/org_name/
	// filler(0x0c)/charset/colLen/type/flags/decimals/filler(2)
	var col []byte
	for _, s := range []string{"def", "", "", "", "VERSION()", ""} {
		col = append(col, byte(len(s)))
		col = append(col, s...)
	}
	col = append(col, 0x0c)
	col = binary.LittleEndian.AppendUint16(col, 33) // charset utf8_general_ci
	col = binary.LittleEndian.AppendUint32(col, 32)
	col = append(col, 0xfd) // VAR_STRING
	col = binary.LittleEndian.AppendUint16(col, 0)
	col = append(col, 0)
	col = append(col, 0, 0)
	_ = writeMySQLPacket(conn, 2, col)
	_ = writeMySQLPacket(conn, 3, []byte{0xfe, 0x00, 0x00, 0x02, 0x00}) // EOF
	// DataRow: "8.0.36"
	row := []byte{byte(len("8.0.36"))}
	row = append(row, "8.0.36"...)
	_ = writeMySQLPacket(conn, 4, row)
	_ = writeMySQLPacket(conn, 5, []byte{0xfe, 0x00, 0x00, 0x02, 0x00}) // EOF
}

func fakeMySQLDSN(addr, dbName string) string {
	return fmt.Sprintf("testuser:testpass@tcp(%s)/%s?allowNativePasswords=true", addr, dbName)
}

// L152-176: openGorm mysql Unknown database -> create -> reconnect chain.
func TestOpenGorm_MySQLAutoCreateSuccess(t *testing.T) {
	s, addr := startFakeMySQLServer(t)
	s.mu.Lock()
	s.firstConnErr = true
	s.mu.Unlock()

	db, err := openGorm("mysql", fakeMySQLDSN(addr, "game_x"))
	require.NoError(t, err)
	require.NotNil(t, db)
}

// L164-166: creation fails.
func TestOpenGorm_MySQLCreateFails(t *testing.T) {
	s, addr := startFakeMySQLServer(t)
	s.mu.Lock()
	s.firstConnErr = true
	s.createErr = true
	s.mu.Unlock()

	_, err := openGorm("mysql", fakeMySQLDSN(addr, "game_x"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create database")
}

// L529-538: EnsureGameDatabase mysql: Unknown database -> create -> return DSN.
func TestEnsureGameDatabase_MySQLAutoCreate(t *testing.T) {
	s, addr := startFakeMySQLServer(t)
	s.mu.Lock()
	s.firstConnErr = true
	s.mu.Unlock()

	gameDSN, err := EnsureGameDatabase(context.Background(), "mysql", fakeMySQLDSN(addr, "croupier_meta"), "game_demo_prod")
	require.NoError(t, err)
	assert.Contains(t, gameDSN, "game_demo_prod")
}

// L531-533: EnsureGameDatabase mysql creation fails.
func TestEnsureGameDatabase_MySQLCreateFails(t *testing.T) {
	s, addr := startFakeMySQLServer(t)
	s.mu.Lock()
	s.firstConnErr = true
	s.createErr = true
	s.mu.Unlock()

	_, err := EnsureGameDatabase(context.Background(), "mysql", fakeMySQLDSN(addr, "croupier_meta"), "game_demo_prod")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create mysql database")
}

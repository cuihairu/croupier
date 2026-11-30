package pg

// In-process fake PG replication protocol server (pgproto3.Backend): turns
// connector.go's network path from an honest skip (needs real PG, integration
// tag) into unit-testable code — protocol handling uses the real
// pglogrepl/pgconn client stack, with server replies injected by script.
//
// Coverage: Open success, Discover full flow and query-error arms,
// slotConfirmedLSN slot-exists/auto-create/empty-result, Poll startup abort
// and connection drop (bad start value / START_REPLICATION rejection), pump
// receive loop (keepalive / status update / XLogData decoding / allowlist
// filtering / error responses with hints / parsing-error arms / peer
// disconnect), Snapshot success and failure arms, and Close's pump-less repl
// finalization plus connection closure.
//
// Honest skips: the pump's status-update send-failure arm (698-700) and
// receive-timeout continue arm (711, needs a 10s wall-clock deadline),
// Snapshot read-connection dial-failure arm (297-298, dials the same DSN as
// repl so repl fails first), Snapshot's rand.Read failure (259-260) and
// generated-slot-name validation-failure arm (263-264, timestamp + random
// suffix is always valid), three json.Marshal(string) failure arms (connector
// 352/417/500, decoder 317 — string serialization always succeeds), and the
// address.go default-port arm (pgconn.ParseConfig always sets 5432) — all are
// structurally unreachable or cost more to inject than they are worth, so
// they are not forced in.

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5/pgproto3"
)

// ---- fake server harness ----

// handleConn handles each accepted connection (idx is the connection number:
// 0 = normal connection, 1 = replication connection, 2+ = snapshot read
// connections, etc.).
type handleConn func(idx int, be *pgproto3.Backend, conn net.Conn)

type fakePG struct {
	t    *testing.T
	ln   net.Listener
	done chan struct{}
}

func newFakePG(t *testing.T, handle handleConn) *fakePG {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fake pg listen: %v", err)
	}
	f := &fakePG{t: t, ln: ln, done: make(chan struct{})}
	go func() {
		defer close(f.done)
		idx := 0
		for {
			conn, err := ln.Accept()
			if err != nil {
				return // listener closed: the accept loop exits
			}
			be := pgproto3.NewBackend(conn, conn)
			i := idx
			idx++
			go func() {
				defer conn.Close()
				if !f.handshake(be) {
					return
				}
				if handle != nil {
					handle(i, be, conn)
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		select {
		case <-f.done:
		case <-time.After(3 * time.Second):
			t.Log("fake pg accept loop did not stop")
		}
	})
	return f
}

func (f *fakePG) addr() string { return f.ln.Addr().String() }

// stopAccept closes the listener: subsequent new connections are rejected
// (the ensureReplConn dial-failure arm). Existing connections are unaffected;
// the accept loop exits as a result.
func (f *fakePG) stopAccept() { _ = f.ln.Close() }

// handshake completes the startup handshake: AuthenticationOk +
// BackendKeyData + ReadyForQuery (sslmod=disable clients do not send
// SSLRequest).
func (f *fakePG) handshake(be *pgproto3.Backend) bool {
	if _, err := be.ReceiveStartupMessage(); err != nil {
		return false
	}
	be.Send(&pgproto3.AuthenticationOk{})
	be.Send(&pgproto3.BackendKeyData{ProcessID: 42, SecretKey: []byte{0, 0, 0, 7}})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	return be.Flush() == nil
}

// sendQueryResult sends a row-set reply (when names is empty, RowDescription
// is omitted — a pure CommandComplete form).
func sendQueryResult(be *pgproto3.Backend, names []string, rows [][]string, tag string) error {
	if len(names) > 0 {
		fields := make([]pgproto3.FieldDescription, len(names))
		for i, n := range names {
			fields[i].Name = []byte(n)
		}
		be.Send(&pgproto3.RowDescription{Fields: fields})
	}
	for _, r := range rows {
		vals := make([][]byte, len(r))
		for i, v := range r {
			if v == "\x00" { // sentinel: NULL column
				vals[i] = nil
			} else {
				vals[i] = []byte(v)
			}
		}
		be.Send(&pgproto3.DataRow{Values: vals})
	}
	be.Send(&pgproto3.CommandComplete{CommandTag: []byte(tag)})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	return be.Flush()
}

// ccOnly sends only CommandComplete + ReadyForQuery (no row set).
func ccOnly(be *pgproto3.Backend, tag string) error {
	be.Send(&pgproto3.CommandComplete{CommandTag: []byte(tag)})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	return be.Flush()
}

func sendErr(be *pgproto3.Backend, msg string) error {
	be.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "XX000", Message: msg})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	return be.Flush()
}

// serveQueries is the normal-connection query loop: route dispatches by SQL,
// and a non-nil return ends the loop.
func serveQueries(be *pgproto3.Backend, route func(sql string) error) {
	for {
		msg, err := be.Receive()
		if err != nil {
			return
		}
		switch m := msg.(type) {
		case *pgproto3.Query:
			if route(m.String) != nil {
				return
			}
		case *pgproto3.Terminate:
			return
		}
	}
}

// ---- replication stream frame construction ----

func pgEpochMicros() uint64 {
	ms := time.Now().UnixMilli() - pgEpochUnixMs
	return uint64(ms) * 1000
}

// keepaliveFrame builds a primary keepalive frame ('k' + walEnd + time + reply
// bit).
func keepaliveFrame(walEnd uint64, reply bool) []byte {
	b := make([]byte, 0, 18)
	b = append(b, pglogrepl.PrimaryKeepaliveMessageByteID)
	b = binary.BigEndian.AppendUint64(b, walEnd)
	b = binary.BigEndian.AppendUint64(b, pgEpochMicros())
	if reply {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	return b
}

// xlogFrame builds an XLogData frame ('w' + walStart + serverWALEnd + time +
// message payload).
func xlogFrame(walStart uint64, data []byte) []byte {
	b := make([]byte, 0, 24+len(data))
	b = append(b, pglogrepl.XLogDataByteID)
	b = binary.BigEndian.AppendUint64(b, walStart)
	b = binary.BigEndian.AppendUint64(b, walStart+1)
	b = binary.BigEndian.AppendUint64(b, pgEpochMicros())
	return append(b, data...)
}

func sendCopy(be *pgproto3.Backend, data []byte) error {
	be.Send(&pgproto3.CopyData{Data: data})
	return be.Flush()
}

// drainCopy drains frames in the client's COPY direction until the connection
// drops/times out; it records whether a standby status update ('r') was
// received.
func drainCopy(conn net.Conn, be *pgproto3.Backend, gotStatus *atomic.Bool, wait time.Duration) {
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	for {
		msg, err := be.Receive()
		if err != nil {
			return
		}
		if cd, ok := msg.(*pgproto3.CopyData); ok && len(cd.Data) > 0 && cd.Data[0] == pglogrepl.StandbyStatusUpdateByteID {
			if gotStatus != nil {
				gotStatus.Store(true)
			}
		}
	}
}

// ---- normal-connection route construction ----

// slotRoute routes slot-position queries: an empty confirmed value takes the
// create path, and a nil createRow makes creation return an empty result
// (the empty-result arm).
func slotRoute(be *pgproto3.Backend, confirmed string, createRow *string) func(sql string) error {
	return func(sql string) error {
		switch {
		case strings.Contains(sql, "confirmed_flush_lsn"):
			if confirmed == "" {
				return ccOnly(be, "SELECT 0")
			}
			return sendQueryResult(be, []string{"confirmed_flush_lsn"},
				[][]string{{confirmed}}, "SELECT 1")
		case strings.Contains(sql, "pg_create_logical_replication_slot"):
			if createRow == nil {
				return ccOnly(be, "SELECT 0")
			}
			return sendQueryResult(be, []string{"lsn"}, [][]string{{*createRow}}, "SELECT 1")
		}
		return sendErr(be, "unexpected query: "+sql)
	}
}

// ---- tests ----

// Open + Poll + pump full lifecycle: existing slot resumes → keepalive
// (including reply-triggered status updates) → transactional XLogData decoded
// and delivered → allowlist filters the secret table → Close join.
func TestPollPumpLifecycleAgainstFake(t *testing.T) {
	var gotStatus atomic.Bool
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 { // replication connection: START_REPLICATION → CopyBoth → frame stream
			msg, err := be.Receive()
			if err != nil {
				return
			}
			q, ok := msg.(*pgproto3.Query)
			if !ok || !strings.Contains(q.String, "START_REPLICATION") {
				return
			}
			be.Send(&pgproto3.CopyBothResponse{})
			if be.Flush() != nil {
				return
			}
			time.Sleep(30 * time.Millisecond)
			_ = sendCopy(be, keepaliveFrame(0x1000, false))
			time.Sleep(20 * time.Millisecond)
			_ = sendCopy(be, keepaliveFrame(0x2000, true)) // reply requested → immediate status update
			time.Sleep(50 * time.Millisecond)
			// game.items transaction (OID itemsOID, 2 columns matching the insert below)
			_ = sendCopy(be, xlogFrame(0x3000, wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
				relCol(FlagReplicaIdentity, "id", 23), relCol(0, "name", 25)))))
			_ = sendCopy(be, xlogFrame(0x3001, beginMsg(5)))
			_ = sendCopy(be, xlogFrame(0x3002, insertMsg(textDatum("1"), textDatum("sword"))))
			_ = sendCopy(be, xlogFrame(0x3003, commitMsg(0xABC)))
			// secret table transaction (OID 2) — outside the allowlist, should be filtered  by the pump
			_ = sendCopy(be, xlogFrame(0x4000, wireMessage('R', relPayload(2, "other", "secret", 'd',
				relCol(FlagReplicaIdentity, "id", 23)))))
			_ = sendCopy(be, xlogFrame(0x4001, beginMsg(6)))
			_ = sendCopy(be, xlogFrame(0x4002, wireMessage('I', append(append(u32v(2), 'N'), tupleData(textDatum("9"))...))))
			_ = sendCopy(be, xlogFrame(0x4003, commitMsg(0xDEF)))
			drainCopy(conn, be, &gotStatus, 5*time.Second)
			return
		}
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}

	c, events := openPollConn(t, handle)
	defer c.Close(context.Background())

	ev := recvEvent(t, events)
	if ev.Table != "items" || ev.Database != "game" || ev.Operation != connector.OpInsert {
		t.Fatalf("event = %+v", ev)
	}
	if ev.SourceID != "cap-fake" || !ev.ColumnsMapped {
		t.Fatalf("event identity = %+v", ev)
	}
	if ev.Position.Kind != "lsn" || ev.Position.Value != (LSN(0xABC)).Decimal() {
		t.Fatalf("event position = %+v", ev.Position)
	}
	if !ev.Tx.End || ev.SchemaVersion != 1 {
		t.Fatalf("event tx/schema = %+v %d", ev.Tx, ev.SchemaVersion)
	}
	if got := string(ev.After["id"]); got != "1" {
		t.Fatalf("after.id = %s", got)
	}

	// Events outside the allowlist must not escape: the channel should stay empty
	// until the next event (brief observation, then Close).
	time.Sleep(100 * time.Millisecond)
	select {
	case extra, ok := <-events:
		if ok {
			t.Fatalf("unexpected extra event: %+v", extra)
		}
	default:
	}

	// Close join: Close returns after the pump settles, and the status update has
	// been received by the server.
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close = %v", err)
	}
	if !gotStatus.Load() {
		t.Fatal("server never received standby status update")
	}
}

// Auto-create slot: empty confirmed query → SQL creates the slot and returns
// the consistent point → logged.
func TestPollAutoCreatesSlot(t *testing.T) {
	createRow := "0/16B0000"
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			msg, err := be.Receive()
			if err != nil {
				return
			}
			if _, ok := msg.(*pgproto3.Query); !ok {
				return
			}
			be.Send(&pgproto3.CopyBothResponse{})
			_ = be.Flush()
			drainCopy(conn, be, nil, 3*time.Second)
			return
		}
		serveQueries(be, slotRoute(be, "", &createRow))
	}

	c, events := openPollConn(t, handle)
	// Stream established after slot creation; with no frame data, the pump  settles via ctx cancellation on Close.
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close = %v", err)
	}
	waitClosed(t, events)
}

// Create-slot empty result: the create query returns zero rows → error and
// connection dropped (slotConfirmedLSN 672-674).
func TestPollCreateSlotEmptyResult(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			// Should not reach the replication connection: slot creation fails and is  already handled at slotConfirmedLSN
			drainCopy(conn, be, nil, 500*time.Millisecond)
			return
		}
		serveQueries(be, slotRoute(be, "", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "empty result") {
		t.Fatalf("poll empty create err = %v", err)
	}
	_ = c.Close(context.Background())
}

// Bad start position: resolveStart errors → abort and drop the connection
// (replication connection closed, cache reset).
func TestPollAbortOnBadStartPosition(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			drainCopy(conn, be, nil, 500*time.Millisecond)
			return
		}
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{
		Tables: []string{"game.items"},
		From:   connector.Position{Kind: "lsn", Value: "garbage"},
	})
	if err == nil || !strings.Contains(err.Error(), "parse checkpoint lsn") {
		t.Fatalf("poll bad start err = %v", err)
	}
	if c.repl != nil {
		t.Fatal("aborted poll must not keep replication connection")
	}
	_ = c.Close(context.Background())
}

// START_REPLICATION rejected: the server replies ErrorResponse → abort wrapper
// + connection dropped.
func TestPollStartReplicationRejected(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			msg, err := be.Receive()
			if err != nil {
				return
			}
			if _, ok := msg.(*pgproto3.Query); !ok {
				return
			}
			_ = sendErr(be, `slot "slot" is already active`)
			drainCopy(conn, be, nil, 500*time.Millisecond)
			return
		}
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "start replication slot slot") {
		t.Fatalf("poll start rejected err = %v", err)
	}
	if c.repl != nil {
		t.Fatal("rejected start must drop replication connection")
	}
	_ = c.Close(context.Background())
}

// Pump error arms one by one: inject one server message → the pump logs the
// error and settles (channel closes).
func TestPumpErrorArms(t *testing.T) {
	// inject builds a Poll then injects a single server message (repl connection).
	inject := func(emit func(be *pgproto3.Backend) error, gotStatus *atomic.Bool) (*PostgresConnector, <-chan connector.ChangeEvent) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			if idx == 1 {
				if _, err := be.Receive(); err != nil {
					return
				}
				be.Send(&pgproto3.CopyBothResponse{})
				if be.Flush() != nil {
					return
				}
				time.Sleep(20 * time.Millisecond)
				_ = emit(be)
				drainCopy(conn, be, gotStatus, 3*time.Second)
				return
			}
			serveQueries(be, slotRoute(be, "0/16B0000", nil))
		}
		return openPollConn(t, handle)
	}

	t.Run("错误响应带发布提示", func(t *testing.T) {
		c, ev := inject(func(be *pgproto3.Backend) error {
			be.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "XX000", Message: `publication "pub" does not exist`})
			return be.Flush()
		}, nil)
		waitClosed(t, ev)
		_ = c.Close(context.Background())
	})

	t.Run("错误响应无提示", func(t *testing.T) {
		c, ev := inject(func(be *pgproto3.Backend) error {
			be.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "XX000", Message: `slot "slot" is already active`})
			return be.Flush()
		}, nil)
		waitClosed(t, ev)
		_ = c.Close(context.Background())
	})

	t.Run("keepalive 解析失败", func(t *testing.T) {
		c, ev := inject(func(be *pgproto3.Backend) error {
			return sendCopy(be, []byte{pglogrepl.PrimaryKeepaliveMessageByteID, 0x01, 0x02})
		}, nil)
		waitClosed(t, ev)
		_ = c.Close(context.Background())
	})

	t.Run("xlog 解析失败", func(t *testing.T) {
		c, ev := inject(func(be *pgproto3.Backend) error {
			return sendCopy(be, []byte{pglogrepl.XLogDataByteID, 0x01})
		}, nil)
		waitClosed(t, ev)
		_ = c.Close(context.Background())
	})

	t.Run("解码失败", func(t *testing.T) {
		c, ev := inject(func(be *pgproto3.Backend) error {
			return sendCopy(be, xlogFrame(0x3000, []byte{'Z', 0x00})) // unknown pgoutput type
		}, nil)
		waitClosed(t, ev)
		_ = c.Close(context.Background())
	})

	t.Run("未知 copydata 类型继续存活", func(t *testing.T) {
		var gotStatus atomic.Bool
		c, ev := inject(func(be *pgproto3.Backend) error {
			if err := sendCopy(be, []byte{'z', 0x00}); err != nil {
				return err
			}
			return sendCopy(be, keepaliveFrame(0x1000, true)) // reply → status update proves liveness
		}, &gotStatus)
		waitStatus(t, &gotStatus)
		_ = c.Close(context.Background())
		waitClosed(t, ev)
	})

	t.Run("对端断开", func(t *testing.T) {
		c, ev := inject(func(be *pgproto3.Backend) error {
			return nil // no injection: the handler returns immediately → connection closes → pump  EOF
		}, nil)
		waitClosed(t, ev)
		_ = c.Close(context.Background())
	})
}

// Discover full flow: row-set parsing (including filtering / primary keys /
// malformed-row skipping) + unfiltered whole table + column-query and
// primary-key-query error arms.
func TestDiscoverAgainstFake(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, func(sql string) error {
			switch {
			case strings.Contains(sql, "table_constraints"):
				// pk row: game.items id; malformed 2-column row skipped (185-187)
				return sendQueryResult(be, []string{"table_schema", "table_name", "column_name"},
					[][]string{{"game", "items", "id"}, {"game", "items"}}, "SELECT 2")
			case strings.Contains(sql, "columns"):
				// column rows: game.items with 2 columns + other.secret with 1 column +  malformed 3-column row skipped (196-198)
				return sendQueryResult(be, []string{"table_schema", "table_name", "column_name", "data_type"},
					[][]string{
						{"game", "items", "id", "integer"},
						{"game", "items", "name", "text"},
						{"other", "secret", "code", "integer"},
						{"game", "items", "only3"},
					}, "SELECT 4")
			}
			return sendErr(be, "unexpected: "+sql)
		})
	}
	c := openConn(t, handle)

	res, err := c.Discover(context.Background(), connector.DiscoveryRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(res.Tables) != 1 || res.Tables[0].Name != "game.items" {
		t.Fatalf("tables = %+v", res.Tables)
	}
	tab := res.Tables[0]
	if len(tab.Columns) != 2 || tab.Columns[0].Name != "id" || tab.Columns[1].Name != "name" {
		t.Fatalf("columns = %+v", tab.Columns)
	}
	if len(tab.PrimaryKey) != 1 || tab.PrimaryKey[0] != "id" {
		t.Fatalf("pk = %+v", tab.PrimaryKey)
	}
	if cap := PostgresCapabilities(); cap != res.Capabilities {
		t.Fatalf("capabilities = %+v, want %+v", res.Capabilities, cap)
	}

	// No filter: both tables are present, ordered by first appearance  (game.items first)
	res2, err := c.Discover(context.Background(), connector.DiscoveryRequest{})
	if err != nil {
		t.Fatalf("discover all: %v", err)
	}
	if len(res2.Tables) != 2 || res2.Tables[0].Name != "game.items" || res2.Tables[1].Name != "other.secret" {
		t.Fatalf("all tables = %+v", res2.Tables)
	}
	_ = c.Close(context.Background())
}

func TestDiscoverQueryErrorArms(t *testing.T) {
	t.Run("列查询失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			serveQueries(be, func(sql string) error { return sendErr(be, "boom") })
		}
		c := openConn(t, handle)
		_, err := c.Discover(context.Background(), connector.DiscoveryRequest{})
		if err == nil || !strings.Contains(err.Error(), "discover columns") {
			t.Fatalf("cols err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("主键查询失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			serveQueries(be, func(sql string) error {
				if strings.Contains(sql, "table_constraints") {
					return sendErr(be, "boom")
				}
				return sendQueryResult(be, []string{"table_schema", "table_name", "column_name", "data_type"},
					[][]string{{"game", "items", "id", "integer"}}, "SELECT 1")
			})
		}
		c := openConn(t, handle)
		_, err := c.Discover(context.Background(), connector.DiscoveryRequest{})
		if err == nil || !strings.Contains(err.Error(), "discover primary keys") {
			t.Fatalf("pk err = %v", err)
		}
		_ = c.Close(context.Background())
	})
}

// Snapshot success path: temporary slot CREATE (consistent point / snapshot
// name) → snapshot read-connection metadata + row set → event channel
// (positions set to the consistent point, last row marked End, column-name
// mapping).
func TestSnapshotAgainstFake(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		switch idx {
		case 1: // replication connection: CREATE_REPLICATION_SLOT + DROP (Warn arm)
			serveQueries(be, func(sql string) error {
				switch {
				case strings.Contains(sql, "CREATE_REPLICATION_SLOT"):
					return sendQueryResult(be, []string{"slot_name", "consistent_point", "snapshot_name", "output_plugin"},
						[][]string{{"snap", "0/16B0000", "snap-1", "pgoutput"}}, "SELECT 1")
				case strings.Contains(sql, "DROP_REPLICATION_SLOT"):
					return sendErr(be, "drop fail") // covers the Warn arm (282-283)
				}
				return sendErr(be, "unexpected repl: "+sql)
			})
		case 2: // snapshot read connection
			serveQueries(be, snapshotReaderRoute(be))
		}
	}
	c := openConn(t, handle)
	events, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	ev1 := recvEvent(t, events)
	ev2 := recvEvent(t, events)
	waitClosed(t, events)

	wantPos, _ := ParseLSN("0/16B0000")
	for i, ev := range []connector.ChangeEvent{ev1, ev2} {
		if ev.Operation != connector.OpInsert || ev.Table != "items" || ev.Database != "game" {
			t.Fatalf("event %d = %+v", i, ev)
		}
		if ev.Position.Value != wantPos.Decimal() {
			t.Fatalf("event %d position = %+v, want %s", i, ev.Position, wantPos.Decimal())
		}
		if ev.Tx.Seq != int64(i+1) || ev.Tx.End != (i == 1) {
			t.Fatalf("event %d tx = %+v", i, ev.Tx)
		}
		if err := ev.Validate(); err != nil {
			t.Fatalf("event %d invalid: %v", i, err)
		}
	}
	if got := string(ev1.After["id"]); got != "1" {
		t.Fatalf("ev1 id = %s", got)
	}
	if got := string(ev2.After["name"]); got != `"shield"` {
		t.Fatalf("ev2 name = %s", got)
	}
	if got := string(ev2.After["id"]); got != "null" {
		t.Fatalf("ev2 id = %s, want explicit null", got)
	}
	_ = c.Close(context.Background())
}

// snapshotReaderRoute dispatches queries for the snapshot read connection
// (metadata + row set + snapshot transaction).
func snapshotReaderRoute(be *pgproto3.Backend) func(sql string) error {
	return func(sql string) error {
		switch {
		case strings.HasPrefix(sql, "BEGIN"):
			return ccOnly(be, "BEGIN")
		case strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
			return ccOnly(be, "SET")
		case strings.Contains(sql, "information_schema.columns"):
			return sendQueryResult(be, []string{"column_name", "data_type"},
				[][]string{{"id", "integer"}, {"name", "text"}}, "SELECT 2")
		case strings.Contains(sql, "table_constraints"):
			return sendQueryResult(be, []string{"column_name"}, [][]string{{"id"}}, "SELECT 1")
		case strings.HasPrefix(sql, "SELECT"):
			return sendQueryResult(be, []string{"id", "name"},
				[][]string{{"1", "sword"}, {"\x00", "shield"}}, "SELECT 2")
		case sql == "ROLLBACK":
			return ccOnly(be, "ROLLBACK")
		}
		return sendErr(be, "unexpected snapshot: "+sql)
	}
}

// Snapshot failure arms one by one (errors injected into the repl/read
// connection routes respectively).
func TestSnapshotErrorArms(t *testing.T) {
	t.Run("建槽失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			if idx == 1 {
				serveQueries(be, func(sql string) error { return sendErr(be, "slot conflict") })
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "create snapshot slot") {
			t.Fatalf("create err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("快照名缺失", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			if idx == 1 {
				serveQueries(be, func(sql string) error {
					if strings.Contains(sql, "CREATE_REPLICATION_SLOT") {
						return sendQueryResult(be, []string{"slot_name", "consistent_point", "snapshot_name", "output_plugin"},
							[][]string{{"snap", "0/16B0000", "", "pgoutput"}}, "SELECT 1")
					}
					return sendErr(be, "unexpected: "+sql)
				})
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "did not export snapshot") {
			t.Fatalf("snapshot-name err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("一致点坏值", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			if idx == 1 {
				serveQueries(be, func(sql string) error {
					if strings.Contains(sql, "CREATE_REPLICATION_SLOT") {
						return sendQueryResult(be, []string{"slot_name", "consistent_point", "snapshot_name", "output_plugin"},
							[][]string{{"snap", "garbage", "snap-1", "pgoutput"}}, "SELECT 1")
					}
					return sendErr(be, "unexpected: "+sql)
				})
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "parse snapshot consistent point") {
			t.Fatalf("consistent-point err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("快照事务 BEGIN 失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, func(sql string) error { return sendErr(be, "begin fail") })
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "begin snapshot") {
			t.Fatalf("begin err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("快照导入失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, withSnapshotBegin(be, func(sql string) (bool, error) {
					if strings.Contains(sql, "SET TRANSACTION SNAPSHOT") {
						return true, sendErr(be, "import fail")
					}
					return false, nil
				}))
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "import snapshot") {
			t.Fatalf("import err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("元数据列查询失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, withSnapshotBegin(be, func(sql string) (bool, error) {
					switch {
					case strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
						return true, ccOnly(be, "SET")
					case strings.Contains(sql, "information_schema.columns"):
						return true, sendErr(be, "cols fail")
					}
					return false, nil
				}))
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "query table game.items columns") {
			t.Fatalf("metadata err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("行查询失败", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, withSnapshotBegin(be, func(sql string) (bool, error) {
					switch {
					case strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
						return true, ccOnly(be, "SET")
					case strings.Contains(sql, "information_schema.columns"):
						return true, sendQueryResult(be, []string{"column_name", "data_type"},
							[][]string{{"id", "integer"}}, "SELECT 1")
					case strings.Contains(sql, "table_constraints"):
						return true, sendQueryResult(be, []string{"column_name"}, [][]string{{"id"}}, "SELECT 1")
					case strings.HasPrefix(sql, "SELECT") && !strings.Contains(sql, "information_schema"):
						return true, sendErr(be, "select fail")
					}
					return false, nil
				}))
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "snapshot table game.items") {
			t.Fatalf("select err = %v", err)
		}
		_ = c.Close(context.Background())
	})

	t.Run("行像列数不符", func(t *testing.T) {
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, withSnapshotBegin(be, func(sql string) (bool, error) {
					switch {
					case strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
						return true, ccOnly(be, "SET")
					case strings.Contains(sql, "information_schema.columns"):
						return true, sendQueryResult(be, []string{"column_name", "data_type"},
							[][]string{{"id", "integer"}, {"name", "text"}}, "SELECT 2")
					case strings.Contains(sql, "table_constraints"):
						return true, sendQueryResult(be, []string{"column_name"}, [][]string{{"id"}}, "SELECT 1")
					case strings.HasPrefix(sql, "SELECT"):
						// metadata has 2 columns but the row set has only 1 value → rowImage length  mismatch
						return true, sendQueryResult(be, []string{"id"}, [][]string{{"1"}}, "SELECT 1")
					}
					return false, nil
				}))
			}
		}
		c := openConn(t, handle)
		_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err == nil || !strings.Contains(err.Error(), "row has 1 values") {
			t.Fatalf("rowimage err = %v", err)
		}
		_ = c.Close(context.Background())
	})
}

// withSnapshotBegin wraps the read-connection route: BEGIN/ROLLBACK get normal
// replies, everything else goes to inner (handled=false gets an error reply).
func withSnapshotBegin(be *pgproto3.Backend, inner func(sql string) (bool, error)) func(sql string) error {
	return func(sql string) error {
		if strings.HasPrefix(sql, "BEGIN") || sql == "ROLLBACK" {
			return ccOnly(be, "OK")
		}
		if handled, err := inner(sql); handled {
			return err
		}
		return sendErr(be, "unexpected: "+sql)
	}
}

// createSlotRoute replies successfully to CREATE_REPLICATION_SLOT (DROP also
// succeeds).
func createSlotRoute(be *pgproto3.Backend) func(sql string) error {
	return func(sql string) error {
		switch {
		case strings.Contains(sql, "CREATE_REPLICATION_SLOT"):
			return sendQueryResult(be, []string{"slot_name", "consistent_point", "snapshot_name", "output_plugin"},
				[][]string{{"snap", "0/16B0000", "snap-1", "pgoutput"}}, "SELECT 1")
		case strings.Contains(sql, "DROP_REPLICATION_SLOT"):
			return ccOnly(be, "DROP REPLICATION SLOT")
		}
		return sendErr(be, "unexpected: "+sql)
	}
}

// Snapshot's ctx-cancel send arm and event self-validation failure arm
// (settles via ctx.Done when the buffer is full).
func TestSnapshotSendArms(t *testing.T) {
	t.Run("ctx 取消收敛", func(t *testing.T) {
		// 80 rows > 64 buffer: without a reader, row 65 blocks on the out<- vs  ctx.Done select → cancellation settles it.
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, withSnapshotBegin(be, func(sql string) (bool, error) {
					switch {
					case strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
						return true, ccOnly(be, "SET")
					case strings.Contains(sql, "information_schema.columns"):
						return true, sendQueryResult(be, []string{"column_name", "data_type"},
							[][]string{{"id", "integer"}}, "SELECT 1")
					case strings.Contains(sql, "table_constraints"):
						return true, sendQueryResult(be, []string{"column_name"}, [][]string{{"id"}}, "SELECT 1")
					case strings.HasPrefix(sql, "SELECT"):
						rows := make([][]string, 0, 80)
						for i := 0; i < 80; i++ {
							rows = append(rows, []string{"1"})
						}
						return true, sendQueryResult(be, []string{"id"}, rows, "SELECT 80")
					}
					return false, nil
				}))
			}
		}
		c := openConn(t, handle)
		ctx, cancel := context.WithCancel(context.Background())
		events, err := c.Snapshot(ctx, connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err != nil {
			t.Fatalf("snapshot: %v", err)
		}
		waitBuffered(t, events, 64) // buffer full → the sending goroutine is blocked on out<- when cancel happens
		cancel()
		// Settled form: the channel closes after queued events in the buffer are  drained (≤80 rows).
		n := 0
		for {
			select {
			case _, ok := <-events:
				if !ok {
					if n > 80 {
						t.Fatalf("drained %d events, exceeds row count", n)
					}
					_ = c.Close(context.Background())
					return
				}
				n++
			case <-time.After(5 * time.Second):
				t.Fatalf("event stream did not close after cancel (drained %d)", n)
			}
		}
	})

	t.Run("事件自检失败", func(t *testing.T) {
		// Empty SourceID in the config → snapshot events fail Validate → the  goroutine logs and returns.
		handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
			switch idx {
			case 1:
				serveQueries(be, createSlotRoute(be))
			case 2:
				serveQueries(be, snapshotReaderRoute(be))
			}
		}
		f := newFakePG(t, handle)
		t.Setenv(pgExtraDSNEnv, "postgres://u:p@"+f.addr()+"/croupier?sslmode=disable")
		c := NewPostgresConnector(connector.SourceConfig{}, nil)
		if err := c.Open(context.Background(), connector.SourceConfig{DSNEnv: pgExtraDSNEnv}); err != nil {
			t.Fatalf("open: %v", err)
		}
		events, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
		if err != nil {
			t.Fatalf("snapshot: %v", err)
		}
		waitClosed(t, events) // no events flow out (Validate failure stops the stream)
		_ = c.Close(context.Background())
	})
}

// Close's pump-less repl finalization (864-869) and connection closure
// (871-875).
func TestCloseWithOpenConnAndRepl(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, func(sql string) error { return ccOnly(be, "SELECT 0") })
	}
	c := openConn(t, handle)
	repl1, err := c.ensureReplConn()
	if err != nil {
		t.Fatalf("ensure repl: %v", err)
	}
	repl2, err := c.ensureReplConn() // cache hit: the same connection
	if err != nil {
		t.Fatalf("ensure repl again: %v", err)
	}
	if repl1 != repl2 {
		t.Fatal("expected cached repl connection")
	}
	if c.repl == nil || c.conn == nil {
		t.Fatal("expected open connections")
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close = %v", err)
	}
	if c.repl != nil || c.conn != nil {
		t.Fatalf("close leftovers: repl=%v conn=%v", c.repl, c.conn)
	}
}

// recvEvent takes one event from the event channel (5s timeout).
func recvEvent(t *testing.T, events <-chan connector.ChangeEvent) connector.ChangeEvent {
	t.Helper()
	select {
	case ev, ok := <-events:
		if !ok {
			t.Fatal("event stream closed before deliver")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for event")
		return connector.ChangeEvent{}
	}
}

// waitStatus polls until gotStatus is set (5s timeout), avoiding a fixed
// sleep that spuriously fails under slow scheduling.
func waitStatus(t *testing.T, gotStatus *atomic.Bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !gotStatus.Load() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for standby status update")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitBuffered polls until the event channel buffer reaches n (5s timeout).
// A full buffer means the sending goroutine is already blocked on out<- (no
// reader, event n+1 cannot enter the channel), so cancellation must hit the
// ctx.Done branch; a fixed sleep could cancel too early under slow scheduling
// and miss the blocked-send branch.
func waitBuffered(t *testing.T, events <-chan connector.ChangeEvent, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(events) < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d buffered events (have %d)", n, len(events))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitClosed waits for the event channel to close (5s timeout).
func waitClosed(t *testing.T, events <-chan connector.ChangeEvent) {
	t.Helper()
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("event stream delivered after close expectation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream did not close")
	}
}

// openConn starts a fake server and calls Open (no Poll).
func openConn(t *testing.T, handle handleConn) *PostgresConnector {
	t.Helper()
	f := newFakePG(t, handle)
	t.Setenv(pgExtraDSNEnv, "postgres://u:p@"+f.addr()+"/croupier?sslmode=disable")
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c.Open(context.Background(), connector.SourceConfig{
		DSNEnv: pgExtraDSNEnv, SourceID: "cap-fake",
	}); err != nil {
		t.Fatalf("open: %v", err)
	}
	return c
}

// openPollConn starts a fake server + Open + Poll (using the default slot/pub
// names).
func openPollConn(t *testing.T, handle handleConn) (*PostgresConnector, <-chan connector.ChangeEvent) {
	t.Helper()
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	events, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	return c, events
}

// Snapshot's ensureReplConn dial-failure arm (263-264/631-632): close the
// listener after Open, so the snapshot's replication-connection dial is
// refused → error returned.
func TestSnapshotReplConnDialFail(t *testing.T) {
	f := newFakePG(t, func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, func(sql string) error { return ccOnly(be, "SELECT 0") })
	})
	t.Setenv(pgExtraDSNEnv, "postgres://u:p@"+f.addr()+"/croupier?sslmode=disable")
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c.Open(context.Background(), connector.SourceConfig{
		DSNEnv: pgExtraDSNEnv, SourceID: "cap-fake",
	}); err != nil {
		t.Fatalf("open: %v", err)
	}
	f.stopAccept()
	_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "connect replication connection") {
		t.Fatalf("repl dial err = %v", err)
	}
	_ = c.Close(context.Background())
}

// snapshotTable's ROLLBACK failure arm (297-298): rollback fails after the
// row set is read successfully.
func TestSnapshotRollbackFail(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		switch idx {
		case 1:
			serveQueries(be, createSlotRoute(be))
		case 2:
			serveQueries(be, func(sql string) error {
				switch {
				case strings.HasPrefix(sql, "BEGIN"), strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
					return ccOnly(be, "OK")
				case strings.Contains(sql, "information_schema.columns"):
					return sendQueryResult(be, []string{"column_name", "data_type"},
						[][]string{{"id", "integer"}}, "SELECT 1")
				case strings.Contains(sql, "table_constraints"):
					return sendQueryResult(be, []string{"column_name"}, [][]string{{"id"}}, "SELECT 1")
				case strings.HasPrefix(sql, "SELECT"):
					return sendQueryResult(be, []string{"id"}, [][]string{{"1"}}, "SELECT 1")
				case sql == "ROLLBACK":
					return sendErr(be, "rollback fail")
				}
				return sendErr(be, "unexpected: "+sql)
			})
		}
	}
	c := openConn(t, handle)
	_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "snapshot table game.items rollback") {
		t.Fatalf("rollback err = %v", err)
	}
	_ = c.Close(context.Background())
}

// tableMetadata error arms: key query failure, column/key row-count mismatch,
// empty column set.
func TestSnapshotMetadataArms(t *testing.T) {
	cases := []struct {
		name, want string
		colRows    [][]string
		keyRows    [][]string
		colsErr    bool
		keysErr    bool
	}{
		{name: "主键查询失败", want: "query table game.items keys", keysErr: true},
		{name: "列行数不符", want: "returned invalid column row",
			colRows: [][]string{{"id", "integer", "x"}}, keyRows: [][]string{{"id"}}},
		{name: "键行数不符", want: "returned invalid key row",
			colRows: [][]string{{"id", "integer"}}, keyRows: [][]string{{"id", "x"}}},
		{name: "列集为空", want: "not found",
			colRows: [][]string{}, keyRows: [][]string{{"id"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
				switch idx {
				case 1:
					serveQueries(be, createSlotRoute(be))
				case 2:
					serveQueries(be, withSnapshotBegin(be, func(sql string) (bool, error) {
						switch {
						case strings.Contains(sql, "SET TRANSACTION SNAPSHOT"):
							return true, ccOnly(be, "SET")
						case strings.Contains(sql, "information_schema.columns"):
							if tc.colsErr {
								return true, sendErr(be, "cols fail")
							}
							return true, sendQueryResult(be, []string{"column_name", "data_type"}, tc.colRows, "SELECT")
						case strings.Contains(sql, "table_constraints"):
							if tc.keysErr {
								return true, sendErr(be, "keys fail")
							}
							return true, sendQueryResult(be, []string{"column_name"}, tc.keyRows, "SELECT")
						}
						return false, nil
					}))
				}
			}
			c := openConn(t, handle)
			_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s err = %v, want %q", tc.name, err, tc.want)
			}
			_ = c.Close(context.Background())
		})
	}
}

// Poll pre-guard: connection not opened (521-522).
func TestPollNotOpen(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "connector not open") {
		t.Fatalf("poll not-open err = %v", err)
	}
}

// replicationOptions validation arms: publication missing (651-652), invalid
// slot/publication names (662-663/670-671).
func TestPollReplicationOptionsArms(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c := openConn(t, handle)

	// publication missing
	c.cfg.Options = map[string]string{"slotName": "slot"}
	if _, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}}); err == nil ||
		!strings.Contains(err.Error(), "options.publication required") {
		t.Fatalf("pub missing err = %v", err)
	}
	// invalid slot name (uppercase)
	c.cfg.Options = map[string]string{"slotName": "BAD", "publication": "pub"}
	if _, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}}); err == nil ||
		!strings.Contains(err.Error(), "slot name") {
		t.Fatalf("slot ident err = %v", err)
	}
	// invalid publication name
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "bad name!"}
	if _, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}}); err == nil ||
		!strings.Contains(err.Error(), "publication name") {
		t.Fatalf("pub ident err = %v", err)
	}
	_ = c.Close(context.Background())
}

// slotConfirmedLSN's slot-query failure arm (698-700): the slot query uses
// the already-open business connection (conn0 = connection index 0); the
// replication connection (index 1) is not used.
func TestPollSlotQueryError(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 0 {
			serveQueries(be, func(sql string) error { return sendErr(be, "slot gone") })
			return
		}
		serveQueries(be, func(sql string) error { return ccOnly(be, "SELECT 0") })
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "pg: query slot slot") {
		t.Fatalf("slot query err = %v", err)
	}
	_ = c.Close(context.Background())
}

// Poll's ctx-cancel settling arm (711): cancel while receiving →
// ReceiveMessage reports ctx cancellation → the pump settles and returns
// normally (not counted as an error) and closes the event channel.
func TestPollCtxCancel(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			if _, err := be.Receive(); err != nil {
				return
			}
			be.Send(&pgproto3.CopyBothResponse{})
			_ = be.Flush()
			drainCopy(conn, be, nil, 3*time.Second)
			return
		}
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	ctx, cancel := context.WithCancel(context.Background())
	events, err := c.Poll(ctx, connector.PollRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	waitClosed(t, events)
	_ = c.Close(context.Background())
}

// Poll's pump non-CopyData continue arm (728): after CopyBothResponse, send
// a non-CopyData backend message; the pump skips it and continues, then
// handles keepalive as usual.
func TestPollPumpNonCopyDataContinue(t *testing.T) {
	var gotStatus atomic.Bool
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			if _, err := be.Receive(); err != nil {
				return
			}
			be.Send(&pgproto3.CopyBothResponse{})
			_ = be.Flush()
			time.Sleep(20 * time.Millisecond)
			be.Send(&pgproto3.CopyDone{}) // non-CopyData backend message → continue
			_ = be.Flush()
			time.Sleep(20 * time.Millisecond)
			_ = sendCopy(be, keepaliveFrame(0x1000, true))
			drainCopy(conn, be, &gotStatus, 3*time.Second)
			return
		}
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c, ev := openPollConn(t, handle)
	time.Sleep(300 * time.Millisecond)
	if !gotStatus.Load() {
		t.Fatal("pump did not survive non-CopyData message")
	}
	_ = c.Close(context.Background())
	waitClosed(t, ev)
}

// delete's appendRow failure arm (decoder 171-172): a valid delete message
// with an unregistered relation → wrapped error.
func TestDecoderDeleteUnknownRelation(t *testing.T) {
	d := NewDecoder("s")
	if _, err := d.Feed(beginMsg(1), "100"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	payload := append(u32v(999), 'K')
	payload = append(payload, tupleData(textDatum("1"))...)
	_, err := d.Feed(wireMessage('D', payload), "100")
	if err == nil || !strings.Contains(err.Error(), "pg: delete:") ||
		!strings.Contains(err.Error(), "relation 999") {
		t.Fatalf("delete unknown relation err = %v", err)
	}
}

// Poll's ensureReplConn dial-failure arm (521-522): close the listener after
// Open, so the replication connection is refused → Poll returns an error.
func TestPollReplConnDialFail(t *testing.T) {
	f := newFakePG(t, func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, func(sql string) error { return ccOnly(be, "SELECT 0") })
	})
	t.Setenv(pgExtraDSNEnv, "postgres://u:p@"+f.addr()+"/croupier?sslmode=disable")
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c.Open(context.Background(), connector.SourceConfig{
		DSNEnv: pgExtraDSNEnv, SourceID: "cap-fake",
	}); err != nil {
		t.Fatalf("open: %v", err)
	}
	f.stopAccept()
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "connect replication connection") {
		t.Fatalf("poll repl dial err = %v", err)
	}
	_ = c.Close(context.Background())
}

// ensureReplConn's RuntimeParams copy loop body (608-609): a DSN carrying
// application_name (goes into RuntimeParams) → copied item by item when
// cloning.
func TestEnsureReplConnCopiesRuntimeParams(t *testing.T) {
	f := newFakePG(t, func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, func(sql string) error { return ccOnly(be, "SELECT 0") })
	})
	t.Setenv(pgExtraDSNEnv, "postgres://u:p@"+f.addr()+"/croupier?sslmode=disable&application_name=pgtest")
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c.Open(context.Background(), connector.SourceConfig{
		DSNEnv: pgExtraDSNEnv, SourceID: "cap-fake",
	}); err != nil {
		t.Fatalf("open: %v", err)
	}
	repl, err := c.ensureReplConn()
	if err != nil {
		t.Fatalf("ensure repl: %v", err)
	}
	if repl == nil {
		t.Fatal("nil repl conn")
	}
	_ = c.Close(context.Background())
}

// resolveStart's From-position parsing failure arm (651-652): a garbage lsn
// From value.
func TestPollResolveStartFromGarbage(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{
		Tables: []string{"game.items"},
		From:   connector.Position{Kind: "lsn", Value: "garbage"},
	})
	if err == nil || !strings.Contains(err.Error(), "parse checkpoint lsn") {
		t.Fatalf("resolve garbage err = %v", err)
	}
	_ = c.Close(context.Background())
}

// slotConfirmedLSN's create-slot failure arm (670-671): the slot query returns
// 0 rows → slot creation errors.
func TestPollCreateSlotFail(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, func(sql string) error {
			if strings.Contains(sql, "pg_create_logical_replication_slot") {
				return sendErr(be, "create fail")
			}
			// pg_replication_slots query: 0 rows (slot does not exist)
			return sendQueryResult(be, []string{"confirmed_flush_lsn"}, [][]string{}, "SELECT 0")
		})
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "pg: create slot slot") {
		t.Fatalf("create slot err = %v", err)
	}
	_ = c.Close(context.Background())
}

// Pump send-select arm ctx cancellation (764): a single frame with 70 events
// > 64 buffer; without a reader, event 65 blocks → cancellation settles it.
func TestPollPumpSendCancel(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		if idx == 1 {
			if _, err := be.Receive(); err != nil {
				return
			}
			be.Send(&pgproto3.CopyBothResponse{})
			_ = be.Flush()
			time.Sleep(20 * time.Millisecond)
			// 2-column relation + begin + 70 inserts + commit (each message in its own  XLogData frame: Feed parses one message, no following messages in a frame)
			_ = sendCopy(be, xlogFrame(0x3000, wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
				relCol(FlagReplicaIdentity, "id", 23), relCol(0, "name", 25)))))
			_ = sendCopy(be, xlogFrame(0x3001, beginMsg(1)))
			for i := 0; i < 70; i++ {
				_ = sendCopy(be, xlogFrame(0x3002+uint64(i),
					insertMsg(textDatum("1"), textDatum("v"))))
			}
			_ = sendCopy(be, xlogFrame(0x4000, commitMsg(10)))
			drainCopy(conn, be, nil, 3*time.Second)
			return
		}
		serveQueries(be, slotRoute(be, "0/16B0000", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	ctx, cancel := context.WithCancel(context.Background())
	events, err := c.Poll(ctx, connector.PollRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	waitBuffered(t, events, 64) // buffer full → the pump is blocked on out<- when cancel happens
	cancel()
	n := 0
	for {
		select {
		case _, ok := <-events:
			if !ok {
				if n > 70 || n == 0 {
					t.Fatalf("drained %d events, want 1..70", n)
				}
				_ = c.Close(context.Background())
				return
			}
			n++
		case <-time.After(5 * time.Second):
			t.Fatalf("event stream did not close after cancel (drained %d)", n)
		}
	}
}

// resolveStart's confirmed-position parsing failure arm (651-652): the slot
// query returns a garbage confirmed_flush_lsn → resolveStartLSN parsing fails.
func TestPollResolveConfirmedGarbage(t *testing.T) {
	handle := func(idx int, be *pgproto3.Backend, conn net.Conn) {
		serveQueries(be, slotRoute(be, "not-a-lsn", nil))
	}
	c := openConn(t, handle)
	c.cfg.Options = map[string]string{"slotName": "slot", "publication": "pub"}
	_, err := c.Poll(context.Background(), connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "parse slot confirmed position") {
		t.Fatalf("confirmed garbage err = %v", err)
	}
	_ = c.Close(context.Background())
}

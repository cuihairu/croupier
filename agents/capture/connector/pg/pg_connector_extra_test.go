package pg

// Additional tests for connector.go: Open's closed/already-open/bad-DSN/unreachable paths,
// resolveStart's position pass-through and bad confirmed values, Snapshot's validation guard chain
// (active poll / empty and duplicate tables / shape and identifier closed set / empty list),
// ensureReplConn's cache reuse and connection-failure discard, the snapshot metadata pure-function
// surface (all arms of splitQualifiedTable/quoteIdent/selectNames/rowImage/snapshotDatumJSON),
// the three SchemaHistorySource surfaces (no-session fail-closed / position shape / unrecorded
// and hit), AckCheckpoint guards, and Close's closed guard and pump-join finish.
//
// Network paths (Discover row-set parsing, temporary slot snapshot transaction, pump receive loop,
// slotConfirmedLSN slot query and creation, Close's direct repl/conn close) are covered by the
// in-process fake PG wire server in fakepg_test.go.
//
// Honest skips (structurally unreachable / require in-stream fault injection, see the header of
// fakepg_test.go): Snapshot's rand.Read failure and generated slot-name overlength validation
// branches (the timestamp + random suffix always stays within 63 characters); the json.Marshal
// failure branches of rowImage/snapshotDatumJSON (string serialization always succeeds); and
// snapshot reader connection dial failure (same DSN as repl, which fails first).

import (
	"context"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/jackc/pgx/v5/pgconn"
)

const pgExtraDSNEnv = "CROUPIER_CAPTURE_PG_DSN_EXTRA_TEST"

func TestOpenClosedAndAlreadyOpenGuards(t *testing.T) {
	const dsn = "postgres://u:p@127.0.0.1:1/db?connect_timeout=1"

	// Closed state rejects.
	c := NewPostgresConnector(connector.SourceConfig{DSNEnv: pgExtraDSNEnv}, nil)
	c.closed.Store(true)
	if err := c.Open(context.Background(), connector.SourceConfig{DSNEnv: pgExtraDSNEnv}); err == nil ||
		!strings.Contains(err.Error(), "closed") {
		t.Fatalf("open after close = %v", err)
	}

	// Already-open rejects (a placeholder connection object suffices; Open does not touch connection methods).
	c2 := NewPostgresConnector(connector.SourceConfig{}, nil)
	c2.conn = &pgconn.PgConn{}
	if err := c2.Open(context.Background(), connector.SourceConfig{DSNEnv: pgExtraDSNEnv}); err == nil ||
		!strings.Contains(err.Error(), "already open") {
		t.Fatalf("double open = %v", err)
	}

	// Bad DSN (parse failure; the error mentions only the environment variable name).
	t.Setenv(pgExtraDSNEnv, "postgres://%zz@host/db")
	c3 := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c3.Open(context.Background(), connector.SourceConfig{DSNEnv: pgExtraDSNEnv}); err == nil ||
		!strings.Contains(err.Error(), "parse dsn") {
		t.Fatalf("bad dsn = %v", err)
	}

	// Unreachable: connection failure path (127.0.0.1:1 refuses immediately).
	t.Setenv(pgExtraDSNEnv, dsn)
	c4 := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c4.Open(context.Background(), connector.SourceConfig{DSNEnv: pgExtraDSNEnv}); err == nil ||
		!strings.Contains(err.Error(), "connect via") {
		t.Fatalf("unreachable = %v", err)
	}
}

func TestResolveStartConfirmedGarbageAndFromPosition(t *testing.T) {
	// Bad confirmed position (:104).
	if _, err := resolveStartLSN(connector.Position{}, "garbage-lsn"); err == nil ||
		!strings.Contains(err.Error(), "parse slot confirmed position") {
		t.Fatalf("bad confirmed = %v", err)
	}

	// resolveStart's position pass-through arm (does not touch the connection).
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if _, err := c.resolveStart(context.Background(), "slot",
		connector.Position{Kind: "lsn", Value: "not-an-lsn"}); err == nil {
		t.Fatal("bad from position accepted")
	}
	lsn, err := c.resolveStart(context.Background(), "slot",
		connector.Position{Kind: "lsn", Value: "12345678901"})
	if err != nil || lsn != 12345678901 {
		t.Fatalf("from position = %d, %v", lsn, err)
	}
}

func TestSnapshotValidationGuards(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{SourceID: "pg-x"}, nil)
	c.conn = &pgconn.PgConn{} // only passes the "already open" guard; validation arms return before touching the connection

	// Reject snapshot while poll is active.
	c.pumpCancel = func() {}
	_, err := c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items"}})
	if err == nil || !strings.Contains(err.Error(), "not allowed while poll is active") {
		t.Fatalf("snapshot during poll = %v", err)
	}
	c.pumpCancel = nil

	// Empty table name / duplicate table name.
	_, err = c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{""}})
	if err == nil || !strings.Contains(err.Error(), `table "" invalid`) {
		t.Fatalf("empty table = %v", err)
	}
	_, err = c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{"game.items", "game.items"}})
	if err == nil || !strings.Contains(err.Error(), "game.items") {
		t.Fatalf("duplicate table = %v", err)
	}

	// Shape and identifier closed set.
	for _, table := range []string{"nodot", ".tbl", "db.", "Game.items"} {
		_, err = c.Snapshot(context.Background(), connector.SnapshotRequest{Tables: []string{table}})
		if err == nil {
			t.Fatalf("table %q accepted", table)
		}
	}

	// Empty list.
	_, err = c.Snapshot(context.Background(), connector.SnapshotRequest{})
	if err == nil || !strings.Contains(err.Error(), "explicit table list") {
		t.Fatalf("empty list = %v", err)
	}
}

func TestEnsureReplConnCacheAndFailure(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{}, nil)

	// Cache reuse: an existing replication connection is returned directly (no new connection, no close).
	fake := &pgconn.PgConn{}
	c.repl = fake
	got, err := c.ensureReplConn()
	if err != nil || got != fake {
		t.Fatalf("cached repl = %v, %v (want same handle)", got, err)
	}
	c.repl = nil

	// Unreachable: connection failure path after cloning the config and adding the replication parameter.
	pcc, err := pgconn.ParseConfig("postgres://u:p@127.0.0.1:1/db?connect_timeout=1")
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	c.pcc = pcc
	if _, err = c.ensureReplConn(); err == nil ||
		!strings.Contains(err.Error(), "connect replication connection") {
		t.Fatalf("repl connect = %v", err)
	}
	if c.repl != nil {
		t.Fatal("failed repl connect must not cache a handle")
	}
}

func TestSplitQualifiedTableShapes(t *testing.T) {
	schema, name, err := splitQualifiedTable("game.items")
	if err != nil || schema != "game" || name != "items" {
		t.Fatalf("valid = %q %q %v", schema, name, err)
	}
	for _, table := range []string{"nodot", ".tbl", "db.", "a.b.c"} {
		if _, _, err = splitQualifiedTable(table); err == nil {
			t.Fatalf("table %q accepted", table)
		}
	}
}

func TestQuoteIdentAndSelectNames(t *testing.T) {
	if got := quoteIdent(`we"ird`); got != `"we""ird"` {
		t.Fatalf("quoteIdent = %q", got)
	}
	m := snapshotMetadata{columns: []connector.ColumnMeta{
		{Name: "id"}, {Name: `na"me`},
	}}
	got := m.selectNames()
	if len(got) != 2 || got[0] != `"id"` || got[1] != `"na""me"` {
		t.Fatalf("selectNames = %v", got)
	}
}

func TestRowImageArms(t *testing.T) {
	m := snapshotMetadata{columns: []connector.ColumnMeta{
		{Name: "flag", Type: "boolean"},
		{Name: "gold", Type: "numeric"},
		{Name: "note", Type: "text"},
	}}

	// Length mismatch is rejected.
	if _, err := m.rowImage([][]byte{{'t'}}); err == nil {
		t.Fatal("row length mismatch accepted")
	}

	image, err := m.rowImage([][]byte{[]byte("t"), []byte("123.45"), []byte("hello")})
	if err != nil {
		t.Fatalf("rowImage: %v", err)
	}
	if string(image["flag"]) != "true" || string(image["gold"]) != "123.45" || string(image["note"]) != `"hello"` {
		t.Fatalf("image = %v", image)
	}

	// NULL column image -> null.
	image, err = m.rowImage([][]byte{nil, []byte("1"), []byte("x")})
	if err != nil || string(image["flag"]) != "null" {
		t.Fatalf("null column = %v, %v", image["flag"], err)
	}

	// Numeric domain non-JSON literals (NaN/Infinity) and bad numerics -> string fallback.
	image, err = m.rowImage([][]byte{[]byte("f"), []byte("NaN"), []byte("12x")})
	if err != nil || string(image["flag"]) != "false" || string(image["gold"]) != `"NaN"` || string(image["note"]) != `"12x"` {
		t.Fatalf("non-json arms = %v, %v", image, err)
	}
}

func TestSnapshotDatumJSONArms(t *testing.T) {
	for _, pair := range []struct {
		typ, in, want string
	}{
		{"boolean", "t", "true"},
		{"boolean", "true", "true"},
		{"boolean", "f", "false"},
		{"boolean", "false", "false"},
		{"boolean", "yes", `"yes"`},
		{"integer", "42", "42"},
		{"numeric", "1.5", "1.5"},
		{"numeric", "NaN", `"NaN"`},
		{"double precision", "Infinity", `"Infinity"`},
		{"bigint", "-Infinity", `"-Infinity"`},
		{"integer", "12x", `"12x"`},
		{"text", "hi", `"hi"`},
	} {
		got, err := snapshotDatumJSON(pair.typ, []byte(pair.in))
		if err != nil || string(got) != pair.want {
			t.Fatalf("snapshotDatumJSON(%s, %s) = %s, %v (want %s)", pair.typ, pair.in, got, err, pair.want)
		}
	}
	// The result is an independent copy (does not overwrite the passed slice's underlying array).
	v := []byte("42")
	out, _ := snapshotDatumJSON("integer", v)
	v[0] = '9'
	if string(out) != "42" {
		t.Fatal("datum json must copy the input")
	}
}

func TestSchemaHistorySourceFailsClosed(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{SourceID: "pg-h"}, nil)

	// No active session -> fail-closed.
	if _, err := c.SchemaAt(context.Background(), "game.items",
		connector.Position{Kind: "lsn", Value: "200"}); err == nil ||
		!strings.Contains(err.Error(), "no active poll session") {
		t.Fatalf("schema at without session = %v", err)
	}
	if _, err := c.CurrentSchemaVersions(context.Background()); err == nil {
		t.Fatal("versions without session accepted")
	}

	// Build two history versions via the decoder (v1@100 with three columns -> v2@500 with an added column).
	d := NewDecoder("pg-h")
	mustFeedAt(t, d, "100", wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23), relCol(0, "name", 25), relCol(0, "gold", 1700))))
	mustFeedAt(t, d, "500", wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23), relCol(0, "name", 25), relCol(0, "gold", 1700),
		relCol(0, "extra", 25))))
	c.schemaMu.Lock()
	c.schemaHist = d.SchemaHistory()
	c.schemaMu.Unlock()

	// Position shape guard: non-lsn kind is rejected.
	_, err := c.SchemaAt(context.Background(), "game.items",
		connector.Position{Kind: "gtid", Value: "1"})
	if err == nil || !strings.Contains(err.Error(), "needs an lsn position") {
		t.Fatalf("gtid lookup = %v", err)
	}

	// Unrecorded: position predates the first version.
	if _, err = c.SchemaAt(context.Background(), "game.items",
		connector.Position{Kind: "lsn", Value: "50"}); err == nil ||
		!strings.Contains(err.Error(), "no schema version recorded") {
		t.Fatalf("pre-first-version lookup = %v", err)
	}

	// Hit v1 (no extra) and current version number 2.
	v1, err := c.SchemaAt(context.Background(), "game.items",
		connector.Position{Kind: "lsn", Value: "100"})
	if err != nil || v1.HasColumn("extra") {
		t.Fatalf("v1 lookup = %+v, %v", v1, err)
	}
	versions, err := c.CurrentSchemaVersions(context.Background())
	if err != nil || versions["game.items"] != 2 {
		t.Fatalf("versions = %v, %v", versions, err)
	}

	// The snapshot is non-nil and consistent (Clone surface).
	snap := c.schemaHistorySnapshot()
	if snap == nil {
		t.Fatal("snapshot nil with wired history")
	}
	if _, rev, ok := snap.At("game.items", "100"); !ok || rev != 1 {
		t.Fatalf("snapshot At = rev %d found %v", rev, ok)
	}
}

func TestAckCheckpointGuards(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{}, nil)

	// Closed state rejects.
	c.closed.Store(true)
	if err := c.AckCheckpoint(context.Background(),
		connector.Position{Kind: "lsn", Value: "1"}); err == nil ||
		!strings.Contains(err.Error(), "closed") {
		t.Fatalf("ack after close = %v", err)
	}
	c.closed.Store(false)

	// Position kind closed set.
	if err := c.AckCheckpoint(context.Background(),
		connector.Position{Kind: "gtid", Value: "1"}); err == nil ||
		!strings.Contains(err.Error(), "invalid lsn checkpoint") {
		t.Fatalf("gtid ack = %v", err)
	}

	// A valid position lands in the checkpoint.
	if err := c.AckCheckpoint(context.Background(),
		connector.Position{Kind: "lsn", Value: "12345"}); err != nil {
		t.Fatalf("valid ack = %v", err)
	}
	pos, err := c.Checkpoint(context.Background())
	if err != nil || pos.Value != "12345" {
		t.Fatalf("checkpoint = %+v, %v", pos, err)
	}
}

func TestPollReplicationOptionsRequired(t *testing.T) {
	// Already open but missing slot/publication name: Poll rejects before touching the replication
	// connection (wired off before ensureReplConn; no connection is created).
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	c.conn = &pgconn.PgConn{}
	if _, err := c.Poll(context.Background(), connector.PollRequest{}); err == nil ||
		!strings.Contains(err.Error(), "options.slotName required") {
		t.Fatalf("poll without slot = %v", err)
	}

	// Publication name identifier closed set (replicationOptions' pub validation arm).
	c.cfg.Options = map[string]string{"slotName": "slot_ok", "publication": "BAD PUB"}
	if _, _, err := c.replicationOptions(); err == nil ||
		!strings.Contains(err.Error(), "publication name") {
		t.Fatalf("bad publication = %v", err)
	}
}

func TestCloseJoinsStuckPumpWithTimeout(t *testing.T) {
	// Pump stuck: Close finishes after its defensive timeout (5s) instead of hanging forever.
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	c.pumpCancel = func() {} // a pump that never ends
	c.pumpDone = make(chan struct{})
	c.repl = &pgconn.PgConn{}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close stuck pump = %v", err)
	}
	if c.pumpCancel != nil || c.pumpDone != nil || c.repl != nil {
		t.Fatalf("stuck pump close handles = %v %v %v", c.pumpCancel, c.pumpDone, c.repl)
	}
}

func TestCloseJoinPumpAndGuards(t *testing.T) {
	// Close without an open connection is a no-op and idempotent.
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close fresh = %v", err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close idempotent = %v", err)
	}

	// Pump-join finish: the cancel function was called, handles reset, repl cache cleared.
	cancelled := false
	done := make(chan struct{})
	repl := &pgconn.PgConn{}
	c2 := NewPostgresConnector(connector.SourceConfig{}, nil)
	c2.repl = repl
	c2.pumpCancel = func() { cancelled = true }
	c2.pumpDone = done
	close(done)
	if err := c2.Close(context.Background()); err != nil {
		t.Fatalf("close with pump = %v", err)
	}
	if !cancelled || c2.pumpCancel != nil || c2.pumpDone != nil || c2.repl != nil {
		t.Fatalf("close join = cancelled %v cancel %v done %v repl %v",
			cancelled, c2.pumpCancel, c2.pumpDone, c2.repl)
	}
	if _, err := c2.Poll(context.Background(), connector.PollRequest{}); err == nil {
		t.Fatal("poll after close accepted")
	}
}

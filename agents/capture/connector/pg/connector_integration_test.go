//go:build integration

package pg

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"

	// pgx stdlib: database/sql driver registration (tests use a regular connection for
	// table/publication setup).
	"github.com/cuihairu/croupier/pkg/cdc/schema"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Live-stack smoke test (todo 4306 increment 2, same run method for CI capture-matrix and local
// docker): a postgres:16 with wal_level=logical runs the full chain -- create table and
// publication -> Poll with an empty position (auto-create slot) -> receive all INSERT/UPDATE/DELETE
// events (column mapping / primary key / before-image capability) -> Checkpoint=lsn is resumable ->
// disconnect and reconnect from the checkpoint position to receive subsequent events.
//
// Environment variable: TEST_POSTGRES_CAPTURE_DSN (skip when absent; distinct from the migration
// matrix's TEST_POSTGRES_DSN -- this test requires source-side wal_level=logical, and a regular
// instance would reject START_REPLICATION, so they cannot be shared).

func mustExecPG(t *testing.T, dsn string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("admin open: %v", err)
	}
	defer func() { _ = db.Close() }()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("admin exec %q: %v", s, err)
		}
	}
}

func waitPGEvent(t *testing.T, events <-chan connector.ChangeEvent, match func(connector.ChangeEvent) bool) connector.ChangeEvent {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("event stream closed before match")
			}
			if match(ev) {
				return ev
			}
			if b, err := json.Marshal(ev); err == nil {
				t.Logf("non-matching event: %s", b)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for matching event")
		}
	}
}

// imageHasMarker checks whether any key value in a row image contains the marker string (matching
// at the JSON text level, sufficient for tests).
func imageHasMarker(ev connector.ChangeEvent, marker string) bool {
	for _, img := range []map[string]json.RawMessage{ev.Before, ev.After} {
		for _, raw := range img {
			if strings.Contains(string(raw), marker) {
				return true
			}
		}
	}
	return false
}

func TestPostgresConnectorLogicalReplication(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_CAPTURE_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_CAPTURE_DSN not configured")
	}
	const slot = "capture_pg_test_slot"
	const pub = "capture_pg_test_pub"

	// Reset: clear old slot/publication/table (repeatable; slots persist with the database, so
	// drop the slot before the table).
	mustExecPG(t, dsn,
		`SELECT pg_drop_replication_slot('`+slot+`') WHERE EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name='`+slot+`')`,
		`DROP PUBLICATION IF EXISTS `+pub,
		`DROP TABLE IF EXISTS public.t1`,
		`CREATE TABLE public.t1 (id INT PRIMARY KEY, v TEXT NOT NULL)`,
		`CREATE PUBLICATION `+pub+` FOR TABLE public.t1`,
	)
	t.Cleanup(func() {
		// The connection is closed by defer, but pump convergence may lag slightly -- retry the
		// slot drop.
		for i := 0; i < 10; i++ {
			db, err := sql.Open("pgx", dsn)
			if err != nil {
				break
			}
			_, err = db.Exec(`SELECT pg_drop_replication_slot('` + slot + `') WHERE EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name='` + slot + `')`)
			_ = db.Close()
			if err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		mustExecPG(t, dsn,
			`DROP PUBLICATION IF EXISTS `+pub,
			`DROP TABLE IF EXISTS public.t1`,
		)
	})

	cfg := connector.SourceConfig{
		SourceID:   "pg-itest",
		SourceType: "postgres",
		DSNEnv:     "TEST_POSTGRES_CAPTURE_DSN",
		Options:    map[string]string{"slotName": slot, "publication": pub},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	c := NewPostgresConnector(cfg, nil)
	if err := c.Open(ctx, cfg); err != nil {
		t.Fatalf("open: %v", err)
	}
	// Even Fatalf (Goexit) guarantees the connection is closed, keeping the slot unoccupied by
	// the replication stream (cleanup's slot drop depends on this).
	defer func() { _ = c.Close(ctx) }()

	// Discover: metadata and capabilities come from the same source.
	disc, err := c.Discover(ctx, connector.DiscoveryRequest{Tables: []string{"public.t1"}})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(disc.Tables) != 1 || disc.Tables[0].Name != "public.t1" {
		t.Fatalf("discover tables = %+v", disc.Tables)
	}
	if len(disc.Tables[0].PrimaryKey) != 1 || disc.Tables[0].PrimaryKey[0] != "id" {
		t.Fatalf("discover pk = %+v", disc.Tables[0].PrimaryKey)
	}
	if !disc.Capabilities.AfterImage || !disc.Capabilities.ResumableCheckpoint {
		t.Fatalf("capabilities = %+v", disc.Capabilities)
	}

	// Poll with an empty position: auto-create the slot and subscribe from the consistent point.
	events, err := c.Poll(ctx, connector.PollRequest{Tables: []string{"public.t1"}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("dml open: %v", err)
	}
	defer func() { _ = db.Close() }()

	// INSERT -> event (column mapping / primary key / after-image).
	if _, err := db.Exec(`INSERT INTO public.t1 (id, v) VALUES (1, 'marker-ins')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	ev := waitPGEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpInsert && imageHasMarker(e, "marker-ins")
	})
	if ev.Database != "public" || ev.Table != "t1" {
		t.Fatalf("insert identity: %+v", ev)
	}
	if !ev.ColumnsMapped || string(ev.After["v"]) != `"marker-ins"` {
		t.Fatalf("insert image: columnsMapped=%v after=%v", ev.ColumnsMapped, ev.After)
	}
	if len(ev.Key) != 1 || ev.Key[0] != "id" {
		t.Fatalf("insert key = %v, want [id]", ev.Key)
	}
	if ev.Position.Kind != "lsn" || !ev.Position.Valid() || ev.TsUnixMs <= 0 {
		t.Fatalf("insert position/ts: %+v", ev)
	}

	// UPDATE of a non-key column -> the before image truly does not exist: REPLICA IDENTITY DEFAULT
	// only carries a 'K' old tuple when a key column changes -- consistent with the
	// beforeImage=false capability declaration's honest semantics.
	if _, err := db.Exec(`UPDATE public.t1 SET v = 'marker-upd' WHERE id = 1`); err != nil {
		t.Fatalf("update: %v", err)
	}
	ev = waitPGEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpUpdate && imageHasMarker(e, "marker-upd")
	})
	if ev.Before != nil {
		t.Fatalf("non-key update before image should be nil (REPLICA IDENTITY DEFAULT), got %v", ev.Before)
	}
	if string(ev.After["v"]) != `"marker-upd"` {
		t.Fatalf("update after image: %v", ev.After)
	}

	// UPDATE of a key column (id 1 -> 2) -> the 'K' identity-key old tuple appears (live test
	// confirms: the 'K' tuple is full-width, with null placeholders for non-key columns, not
	// "key columns only" -- Before={"id":1,"v":null}).
	if _, err := db.Exec(`UPDATE public.t1 SET id = 2 WHERE id = 1`); err != nil {
		t.Fatalf("key update: %v", err)
	}
	ev = waitPGEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpUpdate &&
			string(e.Before["id"]) == "1" && string(e.After["id"]) == "2"
	})
	if string(ev.Before["id"]) != "1" {
		t.Fatalf("key update before = %v, want id=1", ev.Before)
	}
	if string(ev.After["id"]) != "2" {
		t.Fatalf("key update after = %v, want id=2", ev.After)
	}

	// Checkpoint: ack the position first, then read the snapshot (from b0e035d on, Checkpoint only
	// returns acked positions); the lsn position can be parsed back.
	if err := c.AckCheckpoint(ctx, ev.Position); err != nil {
		t.Fatalf("ack checkpoint: %v", err)
	}
	cp, err := c.Checkpoint(ctx)
	if err != nil || cp.Kind != "lsn" || cp.Value == "" {
		t.Fatalf("checkpoint = %+v err=%v", cp, err)
	}
	if _, err := ParseLSN(cp.Value); err != nil {
		t.Fatalf("checkpoint lsn %q unparseable: %v", cp.Value, err)
	}

	// Disconnect -> resume from the checkpoint -> receive the DELETE event (slot preserves position semantics).
	if err := c.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := c.Poll(ctx, connector.PollRequest{}); err == nil {
		t.Fatal("poll after close accepted")
	}

	c2 := NewPostgresConnector(cfg, nil)
	if err := c2.Open(ctx, cfg); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = c2.Close(ctx) }()
	events2, err := c2.Poll(ctx, connector.PollRequest{From: cp, Tables: []string{"public.t1"}})
	if err != nil {
		t.Fatalf("repoll: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM public.t1 WHERE id = 2`); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// Resuming from a checkpoint may replay the boundary transaction (at-least-once), so match
	// DELETE by the operation closed set. Under REPLICA IDENTITY DEFAULT, DELETE always carries the
	// 'K' identity-key old tuple.
	ev = waitPGEvent(t, events2, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpDelete && len(e.After) == 0 && string(e.Before["id"]) == "2"
	})
	if ev.Table != "t1" {
		t.Fatalf("delete identity: %+v", ev)
	}
	if err := c2.Close(ctx); err != nil {
		t.Fatalf("close2: %v", err)
	}
}

func TestPostgresConnectorSnapshot(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_CAPTURE_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_CAPTURE_DSN not configured")
	}
	const pub = "snapshot_test_pub"
	mustExecPG(t, dsn,
		`DROP PUBLICATION IF EXISTS `+pub,
		`DROP TABLE IF EXISTS public.snapshot_rows`,
		`CREATE TABLE public.snapshot_rows (
			id BIGINT PRIMARY KEY,
			label TEXT,
			amount NUMERIC,
			enabled BOOLEAN,
			created_at TIMESTAMPTZ
		)`,
		`CREATE PUBLICATION `+pub+` FOR TABLE public.snapshot_rows`,
		`INSERT INTO public.snapshot_rows VALUES
			(1, 'one', 1.25, true, '2026-10-19T00:00:00Z'),
			(2, NULL, 2.50, false, '2026-10-19T01:00:00Z')`,
	)
	t.Cleanup(func() {
		mustExecPG(t, dsn,
			`DROP PUBLICATION IF EXISTS `+pub,
			`DROP TABLE IF EXISTS public.snapshot_rows`,
		)
	})

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("dml open: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := connector.SourceConfig{
		SourceID:   "pg-snapshot-itest",
		SourceType: "postgres",
		DSNEnv:     "TEST_POSTGRES_CAPTURE_DSN",
		Options:    map[string]string{"slotName": "snapshot_poll_slot", "publication": pub},
	}
	c := NewPostgresConnector(cfg, nil)
	if err := c.Open(ctx, cfg); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = c.Close(ctx) }()

	events, err := c.Snapshot(ctx, connector.SnapshotRequest{Tables: []string{"public.snapshot_rows"}})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	rows := make([]connector.ChangeEvent, 0, 2)
	for event := range events {
		rows = append(rows, event)
	}
	if len(rows) != 2 {
		t.Fatalf("snapshot rows = %d, want 2: %+v", len(rows), rows)
	}
	if rows[0].Database != "public" || rows[0].Table != "snapshot_rows" {
		t.Fatalf("snapshot identity = %+v", rows[0])
	}
	if rows[0].Operation != connector.OpInsert || !rows[0].ColumnsMapped {
		t.Fatalf("snapshot operation = %+v", rows[0])
	}
	if len(rows[0].Key) != 1 || rows[0].Key[0] != "id" {
		t.Fatalf("snapshot key = %v", rows[0].Key)
	}
	if got := string(rows[0].After["id"]); got != "1" {
		t.Fatalf("snapshot id = %s, want 1", got)
	}
	if got := string(rows[0].After["amount"]); got != "1.25" {
		t.Fatalf("snapshot amount = %s, want 1.25", got)
	}
	if got := string(rows[0].After["enabled"]); got != "true" {
		t.Fatalf("snapshot enabled = %s, want true", got)
	}
	if got := string(rows[1].After["label"]); got != "null" {
		t.Fatalf("snapshot label = %s, want null", got)
	}
	if rows[0].Position.Kind != "lsn" || rows[0].Position.Value == "" || rows[0].Position != rows[1].Position {
		t.Fatalf("snapshot positions = %+v and %+v", rows[0].Position, rows[1].Position)
	}
	if rows[0].Tx.ID != "" || rows[0].Tx.Seq != 1 || rows[0].Tx.End {
		t.Fatalf("first transaction = %+v", rows[0].Tx)
	}
	if rows[1].Tx.Seq != 2 || !rows[1].Tx.End {
		t.Fatalf("last transaction = %+v", rows[1].Tx)
	}
	for _, row := range rows {
		if err := row.Validate(); err != nil {
			t.Fatalf("row validation: %v", err)
		}
	}

	var slots int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_replication_slots WHERE slot_name LIKE 'croupier_snapshot_%'`).Scan(&slots); err != nil {
		t.Fatalf("count snapshot slots: %v", err)
	}
	if slots != 0 {
		t.Fatalf("temporary snapshot slots = %d, want 0", slots)
	}
}

// Real-container acceptance of schema evolution history (todo 69): a DDL change (ALTER TABLE ADD
// COLUMN) is injected into a real postgres replication stream -> the connector records versioned
// column-type mappings at message positions; recovery queries the schema by transaction point in
// time (SchemaAt) -- an old transaction position yields the old column set and post-DDL yields the
// new column set; events referencing columns outside the time point are rejected by the historic
// schema (the old-event recovery rejection path).
func TestPostgresConnectorSchemaEvolutionHistory(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_CAPTURE_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_CAPTURE_DSN not configured")
	}
	const slot = "capture_pg_schema_test_slot"
	const pub = "capture_pg_schema_test_pub"
	const table = "public.schema_evo"

	mustExecPG(t, dsn,
		`SELECT pg_drop_replication_slot('`+slot+`') WHERE EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name='`+slot+`')`,
		`DROP PUBLICATION IF EXISTS `+pub,
		`DROP TABLE IF EXISTS `+table,
		`CREATE TABLE `+table+` (id INT PRIMARY KEY, v TEXT NOT NULL)`,
		`CREATE PUBLICATION `+pub+` FOR TABLE `+table,
	)
	t.Cleanup(func() {
		for i := 0; i < 10; i++ {
			db, err := sql.Open("pgx", dsn)
			if err != nil {
				break
			}
			_, err = db.Exec(`SELECT pg_drop_replication_slot('` + slot + `') WHERE EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name='` + slot + `')`)
			_ = db.Close()
			if err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		mustExecPG(t, dsn, `DROP PUBLICATION IF EXISTS `+pub, `DROP TABLE IF EXISTS `+table)
	})

	cfg := connector.SourceConfig{
		SourceID:   "pg-schema-itest",
		SourceType: "postgres",
		DSNEnv:     "TEST_POSTGRES_CAPTURE_DSN",
		Options:    map[string]string{"slotName": slot, "publication": pub},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	c := NewPostgresConnector(cfg, nil)
	if err := c.Open(ctx, cfg); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = c.Close(ctx) }()

	events, err := c.Poll(ctx, connector.PollRequest{Tables: []string{table}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("dml open: %v", err)
	}
	defer func() { _ = db.Close() }()

	// v1 event (pre-DDL: the two columns id, v).
	if _, err := db.Exec(`INSERT INTO ` + table + ` (id, v) VALUES (1, 'v1')`); err != nil {
		t.Fatalf("insert v1: %v", err)
	}
	ev1 := waitPGEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpInsert && imageHasMarker(e, "v1")
	})
	if ev1.SchemaVersion != 1 {
		t.Fatalf("v1 event schema version = %d, want 1", ev1.SchemaVersion)
	}
	if ev1.Position.Kind != "lsn" || !ev1.Position.Valid() {
		t.Fatalf("v1 event position = %+v", ev1.Position)
	}

	// DDL injection: add column w.
	if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN w INT`); err != nil {
		t.Fatalf("alter: %v", err)
	}

	// v2 event (post-DDL: the three columns id, v, w).
	if _, err := db.Exec(`INSERT INTO ` + table + ` (id, v, w) VALUES (2, 'v2', 7)`); err != nil {
		t.Fatalf("insert v2: %v", err)
	}
	ev2 := waitPGEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpInsert && imageHasMarker(e, "v2")
	})
	if ev2.SchemaVersion != 2 {
		t.Fatalf("v2 event schema version = %d, want 2", ev2.SchemaVersion)
	}

	// The connector's exposed schema history: two versions, with column sets split by the DDL.
	hist := c.schemaHistorySnapshot()
	if err := hist.Validate(); err != nil {
		t.Fatalf("history validate: %v", err)
	}
	if got := len(hist.Versions(table)); got != 2 {
		t.Fatalf("history versions = %d, want 2", got)
	}
	s1, rev1, found1 := hist.At(table, ev1.Position.Value)
	if !found1 || rev1 != 1 {
		t.Fatalf("At(ev1 lsn) = rev %d found %v, want rev 1", rev1, found1)
	}
	if !s1.HasColumn("id") || !s1.HasColumn("v") || s1.HasColumn("w") {
		t.Fatalf("v1 schema columns = %v, want [id v]", s1.ColumnNames())
	}
	s2, rev2, found2 := hist.At(table, ev2.Position.Value)
	if !found2 || rev2 != 2 || !s2.HasColumn("w") {
		t.Fatalf("At(ev2 lsn) = rev %d found %v cols %v, want rev 2 with w", rev2, found2, s2.ColumnNames())
	}

	// The connector's SchemaHistorySource extension surface: SchemaAt and CurrentSchemaVersions.
	viaConn, err := c.SchemaAt(ctx, table, ev1.Position)
	if err != nil {
		t.Fatalf("SchemaAt(ev1): %v", err)
	}
	if viaConn.HasColumn("w") {
		t.Fatalf("SchemaAt(ev1) returned future column set: %v", viaConn.ColumnNames())
	}
	viaConn2, err := c.SchemaAt(ctx, table, ev2.Position)
	if err != nil {
		t.Fatalf("SchemaAt(ev2): %v", err)
	}
	if !viaConn2.HasColumn("w") {
		t.Fatalf("SchemaAt(ev2) missing w: %v", viaConn2.ColumnNames())
	}
	cur, err := c.CurrentSchemaVersions(ctx)
	if err != nil {
		t.Fatalf("CurrentSchemaVersions: %v", err)
	}
	if cur[table] != 2 {
		t.Fatalf("current schema versions = %v, want %s=2", cur, table)
	}

	// Old-event recovery rejection path: the v2 event column set (with w) is rejected under the
	// v1 time-point schema.
	if err := schema.ValidateColumns(s1, []string{"id", "v", "w"}); err == nil {
		t.Fatal("v2 event columns validated under v1 time-point schema must be rejected")
	}
	// The v1 event column set passes under the v1 time-point schema (no false rejection).
	if err := schema.ValidateColumns(s1, []string{"id", "v"}); err != nil {
		t.Fatalf("v1 event under v1 schema: %v", err)
	}
}

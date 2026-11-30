//go:build integration

package runner

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/config"
	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/agents/capture/gate"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"

	// pgx stdlib: database/sql driver registration (plain connections for table
	// creation, publication and slot probing).
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Full chain against a live PG stack (agent-side evidence for the todo 4306 P0
// "rules→dashboard" loop): real PG (wal_level=logical) → PostgresConnector →
// runSourceOnce consumption chain (coarse event filtering → three-gate
// evaluation → sweep reconciliation → alert reporting) → bookmark flush and
// resume after restart.
//
// Key detail: PG row images are keyed by column name (ColumnsMapped=true;
// the pgoutput Relation carries column names) — gate-rule specs use column
// names (e.g. "player_id"), dual to MySQL's positional-index form ("0",
// "1"). This test locks in that column-name specs resolve keys correctly on
// PG, gates hit, and alerts carry the right key values, proving the three-gate
// chain is not MySQL-specific.
//
// Environment variable: TEST_POSTGRES_CAPTURE_DSN (skip if absent; requires
// wal_level=logical, run the same way as CI capture-matrix:
// docker run postgres:16 -c wal_level=logical).

func mustChainExec(t *testing.T, dsn string, stmts ...string) {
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

// chainDiagnostics captures the failure scene: actual rows in the source DB
// plus the runner's event-level log (to determine which event was consumed
// by which role).
func chainDiagnostics(logBuf *bytes.Buffer, dsn string) string {
	var out strings.Builder
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Sprintf("diagnostics: db open %v", err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT t, v FROM (
		SELECT 'items' t, player_id::text || '/' || item_id::text || '/' || amount::text v FROM game.items
		UNION ALL
		SELECT 'ledger', player_id::text || '/' || item_id::text || '/' || memo FROM game.ledger
	) x ORDER BY 1, 2`)
	if err != nil {
		out.WriteString(fmt.Sprintf("rows query: %v\n", err))
	} else {
		for rows.Next() {
			var t, v string
			if err := rows.Scan(&t, &v); err == nil {
				fmt.Fprintf(&out, "%s=%s\n", t, v)
			}
		}
		_ = rows.Close()
	}
	out.WriteString("--- runner log ---\n")
	out.WriteString(logBuf.String())
	return out.String()
}

func waitSlotActive(t *testing.T, dsn, slot string) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("slot probe open: %v", err)
	}
	defer func() { _ = db.Close() }()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var active bool
		if err := db.QueryRow(`SELECT active FROM pg_replication_slots WHERE slot_name = $1`, slot).Scan(&active); err == nil && active {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("replication slot %s never became active", slot)
}

func waitForStats(t *testing.T, r *Runner, match func(Stats) bool, diag ...func() string) Stats {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		st := r.Stats()
		if match(st) {
			return st
		}
		time.Sleep(50 * time.Millisecond)
	}
	msg := fmt.Sprintf("stats condition not met in time; last = %+v", r.Stats())
	for _, d := range diag {
		msg += "\n" + d()
	}
	t.Fatalf("%s", msg)
	return Stats{}
}

// captureSend records alert reports (test stub: replaces the sendAlert seam
// in the same package).
type captureSend struct {
	mu   sync.Mutex
	sent []*opsv1.CaptureRuleHitReport
}

func (s *captureSend) send(_ context.Context, rep *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, rep)
	return &opsv1.CaptureRuleHitAck{}, nil
}

func (s *captureSend) snapshot() []*opsv1.CaptureRuleHitReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*opsv1.CaptureRuleHitReport(nil), s.sent...)
}

func waitReportCount(t *testing.T, s *captureSend, n int) []*opsv1.CaptureRuleHitReport {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := s.snapshot()
		if len(got) >= n {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("reports = %d, want >= %d", len(s.snapshot()), n)
	return nil
}

// TestRunnerPostgresFullChain: real source → filtering → three gates → alerts
// → bookmark → resume.
func TestRunnerPostgresFullChain(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_CAPTURE_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_CAPTURE_DSN not set")
	}
	suffix := strconv.FormatInt(time.Now().UnixNano()%1_000_000, 10)
	slot := "cap_runner_" + suffix
	pub := "cap_pub_" + suffix

	mustChainExec(t, dsn,
		`DROP PUBLICATION IF EXISTS `+pub,
		`DROP SCHEMA IF EXISTS game CASCADE`,
		`CREATE SCHEMA game`,
		`CREATE TABLE game.items (player_id int PRIMARY KEY, item_id int, amount int)`,
		`CREATE TABLE game.ledger (player_id int PRIMARY KEY, item_id int, memo text)`,
		`CREATE PUBLICATION `+pub+` FOR TABLE game.items, game.ledger`,
	)
	t.Cleanup(func() {
		// The slot can only be dropped after the connection is released (best effort;
		// failures are logged but do not block the test).
		db, err := sql.Open("pgx", dsn)
		if err == nil {
			_, _ = db.Exec(`SELECT pg_drop_replication_slot($1) WHERE EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name = $1)`, slot)
			_, _ = db.Exec(`DROP PUBLICATION IF EXISTS ` + pub)
			_ = db.Close()
		}
	})

	dir := t.TempDir()
	if _, err := os.Stat(filepath.Join(dir, "postgres.json")); err == nil {
		t.Fatalf("fresh TempDir already holds a bookmark: %s", filepath.Join(dir, "postgres.json"))
	}
	cfg := config.Config{
		Agent: config.Agent{ID: "cap-pg-chain", ServerAddr: "127.0.0.1:1", GameID: "demo", Env: "prod"},
		Capture: config.Capture{
			Enabled:                  true,
			SourceType:               "postgres",
			DSNEnv:                   "TEST_POSTGRES_CAPTURE_DSN",
			BookmarkDir:              dir,
			BookmarkFlushIntervalSec: 1,
			Options: map[string]string{
				"tables":      "game.items,game.ledger",
				"slotName":    slot,
				"publication": pub,
			},
		},
	}
	// Gates' inner layer is an anonymous struct (config.Gates); following the
	// runner_gate_test.go precedent, each field is assigned individually.
	cfg.Capture.Gates.Reconcile.Rules = []gate.ReconcileRule{{
		Name: "item-ledger", ItemTable: "game.items", LedgerTable: "game.ledger",
		ItemKey: "player_id", LedgerKey: "player_id", WindowSec: 2, Severity: "warn",
	}}
	cfg.Capture.Gates.CEP.Burst = []gate.BurstRule{{
		Name: "drain", Table: "game.items", DeltaField: "amount",
		Threshold: 1000, Mode: "single", Severity: "critical",
	}}
	// Coarse event-filter allowlist: insert/delete allowed (all DML in this case
	// is insert), a valid operation not listed = NoMatch, an invalid operation
	// form = Error (phase ④ verifies the counter chain).
	cfg.Capture.Gates.Event.Ops = []string{"insert", "delete"}
	// DEBUG logger buffer: on failure, export event-level traces (consume's
	// "change event" lines carry table/op/gtid, the ground truth for determining
	// which event went to which role).
	var logBuf bytes.Buffer
	r := New(cfg, slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	send := &captureSend{}
	r.sendAlert = send.send

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.startHitSender(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := r.runSourceOnce(ctx); err != nil && ctx.Err() == nil {
			t.Errorf("runSourceOnce: %v", err)
		}
	}()

	// Readiness sync: replication slot active = START_REPLICATION is up, so all
	// subsequent DML is guaranteed to arrive.
	waitSlotActive(t, dsn, slot)

	// ① Reconcile gate (column-name key spec): an item change enters the window
	// with no ledger entry → a tick sweep (production reconciliation path:
	// Evaluate in the event loop and Sweep in the bookmark tick run serially in
	// the same loop, FlushInterval=1s, WindowSec=2 → hit within ~2-3s) past the
	// window yields reconcile.missing_ledger.
	// The test goroutine must not concurrently call r.sweepGates out of band —
	// gate-layer state is lock-free (see the package comment's concurrency
	// contract), and such side calls previously caused spurious concurrent-map-
	// writes failures.
	mustChainExec(t, dsn, `INSERT INTO game.items VALUES (9001, 1, 500)`)
	waitForStats(t, r, func(st Stats) bool { return st.GateHits >= 1 },
		func() string { return chainDiagnostics(&logBuf, dsn) })
	reports := waitReportCount(t, send, 1)
	rep := reports[0]
	if got := rep.GetRule(); got != "reconcile.missing_ledger" {
		t.Fatalf("report rule = %q, want reconcile.missing_ledger", got)
	}
	if got := rep.GetKey(); got != "9001" {
		t.Fatalf("report key = %q, want 9001 (column-name spec extraction)", got)
	}

	// ② Ledger reconciliation: after a ledger entry with the same key, new
	// changes do not hit (key extraction is dual on both sides); 9002 has no
	// ledger entry → a tick sweep past the window hits, for 2 hits total.
	mustChainExec(t, dsn, `INSERT INTO game.ledger VALUES (9001, 1, 'purchase')`)
	waitForStats(t, r, func(st Stats) bool { return st.Total >= 2 })
	mustChainExec(t, dsn, `INSERT INTO game.items VALUES (9002, 2, 300)`)
	waitForStats(t, r, func(st Stats) bool { return st.GateHits >= 2 },
		func() string { return chainDiagnostics(&logBuf, dsn) })

	// ③ CEP burst gate (column-name numeric spec): amount above the threshold
	// hits immediately, with no sweep needed.
	// burst is a table-level rule (design §8.2: no row-key extraction; only
	// probing degrades to (row key, table)), so key=empty is the proto-allowed
	// missing-key sentinel; the PG-specific evidence is "delta 5000" in the
	// detail — proving deltaOf read the value from the PG row image by column
	// name "amount" (MySQL uses positional-index key form; this test locks in
	// that the column-name form works on PG).
	mustChainExec(t, dsn, `INSERT INTO game.items VALUES (9003, 3, 5000)`)
	waitReportCount(t, send, 3)
	last := send.snapshot()[2]
	if got := last.GetRule(); got != "cep.burst_delta" {
		t.Fatalf("report rule = %q, want cep.burst_delta", got)
	}
	if got := last.GetKey(); got != "" {
		t.Fatalf("burst key = %q, want empty (table-level rule, missing-key sentinel)", got)
	}
	if !strings.Contains(last.GetDetail(), "5000") {
		t.Fatalf("burst detail = %q, want column-name delta extraction of 5000", last.GetDetail())
	}

	// ④ Coarse event filtering (EventFilterPolicy v1): inject an invalid
	// operation form outside the allowlist (a real source never emits an op other
	// than insert/update/delete) to prove there is a counted, observable drop
	// chain before gates — FilteredError++, not silent, never reaching gates.
	// Calling consume across goroutines is safe here because an invalid op returns
	// at the event-filter layer and never touches gate-layer state (the
	// single-goroutine concurrency contract only constrains gate reads/writes).
	r.consume(connector.ChangeEvent{
		SourceType: "postgres", Database: "game", Table: "game.items",
		Operation: connector.Operation("truncate"), ColumnsMapped: true,
		Position: connector.Position{Kind: "lsn", Value: "1"}, TsUnixMs: time.Now().UnixMilli(),
	})
	waitForStats(t, r, func(st Stats) bool { return st.FilteredError >= 1 })

	// ⑤ Bookmark flush: postgres.json exists with a valid lsn position (flushed
	// on a periodic tick, BookmarkFlushIntervalSec=1 → poll until the file
	// appears).
	var raw []byte
	var rerr error
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, rerr = os.ReadFile(filepath.Join(dir, "postgres.json"))
		if rerr == nil {
			break
		}
		if !os.IsNotExist(rerr) {
			t.Fatalf("bookmark read: %v", rerr)
		}
		if time.Now().After(deadline) {
			t.Fatalf("bookmark file never appeared under %s", dir)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var bm struct {
		Position string `json:"position"`
	}
	if err := json.Unmarshal(raw, &bm); err != nil {
		t.Fatalf("bookmark parse: %v", err)
	}
	pos, perr := connector.ParsePosition(bm.Position)
	if perr != nil || pos.Kind != "lsn" || pos.Value == "" {
		t.Fatalf("bookmark = %+v err = %v, want lsn position", bm, perr)
	}

	// ⑥ Resume after restart: once the first instance exits (flush-then-close),
	cancel()
	<-done
	mustChainExec(t, dsn, `INSERT INTO game.items VALUES (9004, 4, 10)`)

	r2 := New(cfg, nil)
	send2 := &captureSend{}
	r2.sendAlert = send2.send
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		_ = r2.runSourceOnce(ctx2)
	}()
	// the new instance receives only new events.
	// The failure path must also stop deterministically (flush writes to
	// BookmarkDir): this cleanup is registered after t.TempDir(), and LIFO
	// guarantees r2 stops before the directory is deleted, eliminating a flush
	// race.
	t.Cleanup(func() {
		cancel2()
		<-done2
	})
	r2.startHitSender(ctx2)
	waitSlotActive(t, dsn, slot)
	waitForStats(t, r2, func(st Stats) bool { return st.Total >= 1 })
	if total2 := r2.Stats().Total; total2 != 1 {
		t.Fatalf("resumed runner total = %d, want 1 (no replay of consumed window)", total2)
	}
}

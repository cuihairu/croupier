//go:build integration

package pg

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"

	// pgx stdlib: database/sql driver registration (plain connections for the
	// walsender count probe).
	_ "github.com/jackc/pgx/v5/stdlib"
)

// A failed Poll start sequence must not leave a walsender behind (todo 4301
// increment: field regression of the reopen loop cascading 55006 until
// max_wal_senders is exhausted). When connector A holds the slot, connector
// B's Poll must fail at START_REPLICATION with 55006 — the earlier
// implementation returned directly, leaving B's freshly dialed replication
// connection parked on the PG side as a startup walsender that never goes
// away; the agent reopen loop leaked one per round until max_wal_senders ran
// out and no one could reconnect.
//
// Environment variable: TEST_POSTGRES_CAPTURE_DSN (skip when absent; same
// setup as the runner_pg_chain integration test).
func TestPostgresConnectorPollStartErrorDropsReplicationConn(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_CAPTURE_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_CAPTURE_DSN not set")
	}
	probe, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("probe open: %v", err)
	}
	defer func() { _ = probe.Close() }()

	slot := "cap_leak_" + strconv.FormatInt(time.Now().UnixNano()%1_000_000, 10)
	cfgA := connector.SourceConfig{
		SourceID: "leak-a", SourceType: "postgres", DSNEnv: "TEST_POSTGRES_CAPTURE_DSN",
		Options: map[string]string{
			"slotName":    slot,
			"publication": "cap_e2e_pub",
		},
	}

	// A: empty From → resolveStart auto-creates the slot and holds it while
	// streaming.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := NewPostgresConnector(cfgA, slog.New(slog.DiscardHandler))
	if err := a.Open(ctx, cfgA); err != nil {
		t.Fatalf("A open: %v", err)
	}
	eventsA, err := a.Poll(ctx, connector.PollRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("A poll: %v", err)
	}
	waitWalsenderCount(t, probe, 1, 10*time.Second)

	// B: a second connector on the same slot → START_REPLICATION 55006.
	b := NewPostgresConnector(cfgA, slog.New(slog.DiscardHandler))
	if err := b.Open(ctx, cfgA); err != nil {
		t.Fatalf("B open: %v", err)
	}
	_, err = b.Poll(ctx, connector.PollRequest{Tables: []string{"game.items"}})
	if err == nil {
		t.Fatal("B poll must fail while slot is held by A")
	}
	if !strings.Contains(err.Error(), "is active for PID") && !strings.Contains(err.Error(), "55006") {
		t.Fatalf("B poll error = %v, want slot-active 55006", err)
	}

	// Core assertion: B's failed connection must be discarded immediately —
	// the walsender count falls back to 1 (only A remains). In the leaking
	// shape B's startup sender lingers forever and this assertion times out.
	waitWalsenderCount(t, probe, 1, 5*time.Second)

	// A still holds the slot (B's failure does not affect the in-flight
	// stream).
	var active bool
	if err := probe.QueryRow(`SELECT active FROM pg_replication_slots WHERE slot_name = $1`, slot).Scan(&active); err != nil || !active {
		t.Fatalf("slot %s active = %v err = %v, want held by A", slot, active, err)
	}

	// Teardown: drop the slot only after A has exited (the persistent slot is
	// kept for position recovery and is not dropped with the connection).
	drainA(eventsA)
	cancel()
	_ = a.Close(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := probe.Exec(`SELECT pg_drop_replication_slot($1) WHERE EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name = $1)`, slot)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Logf("drop slot %s: %v (leftover, cleanup best effort)", slot, err)
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// drainA consumes A's event channel (in the background): without draining,
// backpressure against the capacity of 64 would stall the pump. It does not
// affect this test's assertions, but it avoids a dangling goroutine at
// teardown.
func drainA(events <-chan connector.ChangeEvent) {
	go func() {
		for range events {
		}
	}()
}

// waitWalsenderCount waits until pg_stat_replication reaches n rows (the full
// walsender set; the probe connection itself does not appear in that view).
func waitWalsenderCount(t *testing.T, db *sql.DB, n int, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM pg_stat_replication`).Scan(&count); err == nil && count == n {
			return
		}
		if time.Now().After(deadline) {
			rows, qerr := db.Query(`SELECT pid, state FROM pg_stat_replication ORDER BY pid`)
			detail := fmt.Sprintf("walsender count never reached %d", n)
			if qerr == nil {
				defer func() { _ = rows.Close() }()
				for rows.Next() {
					var pid int
					var state string
					_ = rows.Scan(&pid, &state)
					detail += fmt.Sprintf("; pid=%d state=%s", pid, state)
				}
			}
			t.Fatalf("%s", detail)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

package pg

import (
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// Replication identifier whitelist (slot/publication names are concatenated
// into SQL, so closed-set validation eliminates the injection surface).
func TestValidateReplicationIdent(t *testing.T) {
	for _, ok := range []string{"croupier_cap", "slot1", "a"} {
		if err := validateReplicationIdent("slot name", ok); err != nil {
			t.Fatalf("validate(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Upper", "with-dash", "with space", "quote'", "a;DROP TABLE x", strings.Repeat("a", 64)} {
		if err := validateReplicationIdent("slot name", bad); err == nil {
			t.Fatalf("validate(%q) accepted, want error", bad)
		}
	}
}

// Start-LSN decision: resume from a checkpoint position / empty From uses the
// slot's confirmed position / invalid shapes fail early (before replication
// is started).
func TestResolveStartLSN(t *testing.T) {
	// Decimal checkpoint string → LSN.
	lsn, err := resolveStartLSN(connector.Position{Kind: "lsn", Value: "12345678901"}, "")
	if err != nil {
		t.Fatalf("lsn checkpoint: %v", err)
	}
	if lsn != 12345678901 {
		t.Fatalf("lsn checkpoint = %d, want 12345678901", lsn)
	}
	// The "X/Y" hex form is accepted too (the server's native shape).
	lsn, err = resolveStartLSN(connector.Position{Kind: "lsn", Value: "3/1"}, "")
	if err != nil {
		t.Fatalf("lsn hex: %v", err)
	}
	if lsn != 0x3_00000001 {
		t.Fatalf("lsn hex = %d, want %d", lsn, 0x3_00000001)
	}
	// Empty From → slot confirmed position.
	lsn, err = resolveStartLSN(connector.Position{}, "0/16B37D0")
	if err != nil {
		t.Fatalf("confirmed: %v", err)
	}
	if lsn == 0 {
		t.Fatalf("confirmed lsn = 0")
	}
	// Error paths.
	if _, err := resolveStartLSN(connector.Position{Kind: "lsn", Value: "not-an-lsn"}, ""); err == nil {
		t.Fatal("bad checkpoint accepted")
	}
	if _, err := resolveStartLSN(connector.Position{Kind: "gtid", Value: "0-1-5"}, ""); err == nil {
		t.Fatal("gtid position accepted by pg source")
	}
	if _, err := resolveStartLSN(connector.Position{}, ""); err == nil {
		t.Fatal("empty position without confirmed accepted")
	}
}

// Open credential red line: a missing environment variable reports an error
// naming only the variable, never echoing its value.
func TestPostgresConnectorOpenMissingEnv(t *testing.T) {
	t.Setenv("CROUPIER_CAPTURE_PG_DSN_MISSING", "")
	c := NewPostgresConnector(connector.SourceConfig{
		SourceID:   "pg-test",
		SourceType: "postgres",
		DSNEnv:     "CROUPIER_CAPTURE_PG_DSN_MISSING",
	}, nil)
	if err := c.Open(t.Context(), c.cfg); err == nil {
		t.Fatal("open without env accepted")
	} else if !strings.Contains(err.Error(), "CROUPIER_CAPTURE_PG_DSN_MISSING") {
		t.Fatalf("error should name the env var, got: %v", err)
	}
	// dsnEnv missing.
	c2 := NewPostgresConnector(connector.SourceConfig{SourceID: "pg-test", SourceType: "postgres"}, nil)
	if err := c2.Open(t.Context(), c2.cfg); err == nil {
		t.Fatal("open without dsnEnv accepted")
	}
}

// Poll contract guard: rejects before Open; rejects Options missing
// slotName/publication (fails before any I/O is started); Discover/Snapshot/
// Checkpoint on a non-open connection are rejected the same way.
func TestPostgresConnectorContractGuards(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{
		SourceID:   "pg-test",
		SourceType: "postgres",
		DSNEnv:     "CROUPIER_CAPTURE_PG_DSN_MISSING",
		Options:    map[string]string{"slotName": "cap_slot", "publication": "cap_pub"},
	}, nil)
	if _, err := c.Poll(t.Context(), connector.PollRequest{}); err == nil {
		t.Fatal("poll before open accepted")
	}
	if _, err := c.Discover(t.Context(), connector.DiscoveryRequest{}); err == nil {
		t.Fatal("discover before open accepted")
	}
	if _, err := c.Snapshot(t.Context(), connector.SnapshotRequest{}); err == nil {
		t.Fatal("snapshot before open accepted")
	}
}

// Options contract: slotName/publication are required and must pass the
// whitelist (validated before Poll starts I/O; the unit test exercises the
// pure function directly).
func TestPostgresReplicationOptions(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	if _, _, err := c.replicationOptions(); err == nil || !strings.Contains(err.Error(), "slotName") {
		t.Fatalf("missing slotName: %v", err)
	}
	c.cfg.Options = map[string]string{"slotName": "cap_slot"}
	if _, _, err := c.replicationOptions(); err == nil || !strings.Contains(err.Error(), "publication") {
		t.Fatalf("missing publication: %v", err)
	}
	c.cfg.Options["publication"] = "CAP-PUB"
	if _, _, err := c.replicationOptions(); err == nil {
		t.Fatal("uppercase publication accepted")
	}
	c.cfg.Options["publication"] = "cap_pub"
	if slot, pub, err := c.replicationOptions(); err != nil || slot != "cap_slot" || pub != "cap_pub" {
		t.Fatalf("valid options: slot=%q pub=%q err=%v", slot, pub, err)
	}
}

// Snapshot contract guard: both not-open and an empty table list are
// rejected explicitly.
func TestPostgresSnapshotErrUnsupported(t *testing.T) {
	c := NewPostgresConnector(connector.SourceConfig{}, nil)
	for _, req := range []connector.SnapshotRequest{{}, {Tables: []string{}}} {
		if _, err := c.Snapshot(t.Context(), req); err == nil {
			t.Fatal("snapshot accepted, want error")
		}
	}
	if _, err := c.Snapshot(t.Context(), connector.SnapshotRequest{Tables: []string{"game.items"}}); err == nil {
		t.Fatal("snapshot before open accepted")
	}
}

func TestPostgresCapabilities(t *testing.T) {
	caps := PostgresCapabilities()
	if !caps.BeforeImage && !caps.AfterImage {
		t.Fatalf("capabilities = %+v", caps)
	}
	if !caps.TransactionMetadata || !caps.Snapshot || !caps.ResumableCheckpoint || !caps.SchemaHistory {
		t.Fatalf("capabilities = %+v", caps)
	}
	if caps.Pushdown {
		t.Fatalf("capabilities = %+v", caps)
	}
}

func TestPostgresAckCheckpoint(t *testing.T) {
	want := connector.Position{Kind: "lsn", Value: "12345678901"}
	c := NewPostgresConnector(connector.SourceConfig{SourceID: "pg-ack"}, nil)
	if err := c.AckCheckpoint(t.Context(), want); err != nil {
		t.Fatalf("ack checkpoint: %v", err)
	}
	got, err := c.Checkpoint(t.Context())
	if err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if got != want {
		t.Fatalf("checkpoint = %+v, want %+v", got, want)
	}
}

// Recognition and remediation hint for the "slot older than publication"
// mid-stream error (a livelock shape hit in real E2E: START_REPLICATION
// succeeds but the change callback's history snapshot cannot see the
// publication created afterwards, so every reconnect re-reads the same old
// position).
func TestPublicationPrematureHint(t *testing.T) {
	hint, ok := publicationPrematureHint(`publication "cap_e2e_pub" does not exist`)
	if !ok {
		t.Fatal("premature publication error not recognized")
	}
	if !strings.Contains(hint, "cap_e2e_pub") || !strings.Contains(hint, "pg_replication_slot_advance") {
		t.Fatalf("hint = %q, want publication name and remediation", hint)
	}

	for _, bad := range []string{
		"",
		"publication cap_e2e_pub does not exist", // no quotes: not this recognition surface
		`publication "" does not exist`,          // empty name
		`publication "a
b" does not exist`, // newline injection surface
		"replication slot \"cap_e2e_slot\" is active", // other errors must not false-positive
		`publication "cap_e2e_pub" is already exists`,
		"unknown failure",
	} {
		if _, ok := publicationPrematureHint(bad); ok {
			t.Fatalf("hint accepted %q, want no match", bad)
		}
	}
}

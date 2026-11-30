package source

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// Row-image keying: positional index keys (ColumnsMapped=false semantics); empty/malformed JSON is
// never fabricated.
func TestPositionImage(t *testing.T) {
	img := positionImage(json.RawMessage(`[1,"gold",null]`))
	if len(img) != 3 || string(img["0"]) != "1" || string(img["1"]) != `"gold"` || string(img["2"]) != "null" {
		t.Fatalf("image = %v", img)
	}
	if positionImage(nil) != nil {
		t.Fatal("nil image should stay nil")
	}
	if positionImage(json.RawMessage(`"scalar"`)) != nil {
		t.Fatal("non-array image should be nil, not fabricated")
	}
	if positionImage(json.RawMessage(`[1]`)) == nil {
		t.Fatal("valid image lost")
	}
}

// Closed-set operation conversion plus explicit exposure of unknown operations (no silent mapping).
func TestConnectorOperation(t *testing.T) {
	tests := map[Op]connector.Operation{
		OpInsert: connector.OpInsert,
		OpUpdate: connector.OpUpdate,
		OpDelete: connector.OpDelete,
	}
	for src, want := range tests {
		got, err := connectorOperation(src)
		if err != nil || got != want {
			t.Fatalf("op %v = %v, %v", src, got, err)
		}
	}
	if _, err := connectorOperation(Op("truncate")); err == nil {
		t.Fatal("unknown source op accepted")
	}
}

// Contract mapping: field alignment from source.ChangeEvent to connector.ChangeEvent (position
// kind=gtid, positional row-image keys, account/timestamp preserved).
func TestBridgeEvent(t *testing.T) {
	ce, err := bridgeEvent("mysql-itest", "mysql", ChangeEvent{
		SourceType: "mysql",
		Database:   "game",
		Table:      "items",
		Op:         OpUpdate,
		BeforeJSON: json.RawMessage(`[1,"copper"]`),
		AfterJSON:  json.RawMessage(`[1,"gold"]`),
		GTID:       "0-1-5",
		Account:    "probe_user",
		TsUnixMs:   1748736000000,
	})
	if err != nil {
		t.Fatalf("bridgeEvent: %v", err)
	}
	if ce.SourceID != "mysql-itest" || ce.SourceType != "mysql" || ce.Database != "game" || ce.Table != "items" {
		t.Fatalf("identity = %+v", ce)
	}
	if ce.Operation != connector.OpUpdate {
		t.Fatalf("op = %v", ce.Operation)
	}
	if ce.ColumnsMapped {
		t.Fatal("mysql binlog rows are positional, columnsMapped must be false")
	}
	if string(ce.Before["0"]) != "1" || string(ce.Before["1"]) != `"copper"` || len(ce.Before) != 2 {
		t.Fatalf("before = %v", ce.Before)
	}
	if string(ce.After["1"]) != `"gold"` {
		t.Fatalf("after = %v", ce.After)
	}
	if ce.Position.Kind != "gtid" || ce.Position.Value != "0-1-5" || !ce.Position.Valid() {
		t.Fatalf("position = %+v", ce.Position)
	}
	if ce.Account != "probe_user" || ce.TsUnixMs != 1748736000000 {
		t.Fatalf("account/ts = %q/%d", ce.Account, ce.TsUnixMs)
	}
	// Contract self-check gate: bridged events must pass connector.ChangeEvent.Validate.
	if err := ce.Validate(); err != nil {
		t.Fatalf("bridged event fails contract validation: %v", err)
	}
}

// Identity fallback: an empty sourceID defaults to the source type (contract events require a
// non-empty identity; never silently downgraded to empty).
func TestBridgeEventSourceIDFallback(t *testing.T) {
	ce, err := bridgeEvent("", "mysql", ChangeEvent{
		Database: "game", Table: "items", Op: OpDelete,
		BeforeJSON: json.RawMessage(`[7]`), GTID: "0-1-9", TsUnixMs: 1748736000000,
	})
	if err != nil {
		t.Fatalf("bridgeEvent: %v", err)
	}
	if ce.SourceID != "mysql" || ce.Operation != connector.OpDelete {
		t.Fatalf("event = %+v", ce)
	}
}

// Position kind is derived from the source type (truth for checkpoint restoration: mysql=gtid,
// postgres=lsn, mongodb=token).
func TestPositionKindOf(t *testing.T) {
	if got := PositionKindOf("mysql"); got != "gtid" {
		t.Fatalf("mysql kind = %q", got)
	}
	if got := PositionKindOf("postgres"); got != "lsn" {
		t.Fatalf("postgres kind = %q", got)
	}
	if got := PositionKindOf("mongodb"); got != "token" {
		t.Fatalf("mongodb kind = %q", got)
	}
	if got := PositionKindOf(""); got != "gtid" {
		t.Fatalf("unknown kind fallback = %q", got)
	}
}

// ProviderConnector: a Provider-style source pumps contract events through the bridge (second
// whitelist filter + unknown operations terminate the stream).
func TestProviderConnectorPoll(t *testing.T) {
	fp := &fakePumpSource{events: []ChangeEvent{
		{Database: "game", Table: "items", Op: OpInsert, AfterJSON: json.RawMessage(`[1,"a"]`), GTID: "g1", TsUnixMs: 1748736000000},
		{Database: "game", Table: "other", Op: OpInsert, AfterJSON: json.RawMessage(`[2]`), GTID: "g2", TsUnixMs: 1748736000001},
		{Database: "game", Table: "items", Op: Op("truncate"), GTID: "g3", TsUnixMs: 1748736000002},
		{Database: "game", Table: "items", Op: OpDelete, BeforeJSON: json.RawMessage(`[3]`), GTID: "g4", TsUnixMs: 1748736000003},
	}}
	p := NewProviderConnector(fp, "mysql", nil)
	ctx := t.Context()
	events, err := p.Poll(ctx, connector.PollRequest{Tables: []string{"game.items"}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	var got []connector.ChangeEvent
	for ev := range events {
		got = append(got, ev)
	}
	if len(got) != 1 || got[0].Position.Value != "g1" {
		t.Fatalf("events = %+v, want only g1 (whitelist drops g2, unknown op aborts before g4)", got)
	}
}

// fakePumpSource is a minimal Provider (closes the stream after pushing all events).
type fakePumpSource struct {
	events []ChangeEvent
}

func (f *fakePumpSource) Open(_ context.Context, _ Bookmark) (<-chan ChangeEvent, error) {
	ch := make(chan ChangeEvent, len(f.events))
	for _, ev := range f.events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

func (f *fakePumpSource) Bookmark() Bookmark { return Bookmark{} }
func (f *fakePumpSource) Close() error       { return nil }

// ProviderConnector guards: Open retains config (SourceID passthrough); operations without a Provider are rejected.
func TestProviderConnectorGuards(t *testing.T) {
	p := NewProviderConnector(nil, "mysql", nil)
	if _, err := p.Poll(t.Context(), connector.PollRequest{}); err == nil {
		t.Fatal("poll without provider accepted")
	}
	if _, err := p.Checkpoint(t.Context()); err == nil {
		t.Fatal("checkpoint without provider accepted")
	}
	if err := p.Open(t.Context(), connector.SourceConfig{SourceID: "leg"}); err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := p.Close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// Contract guards: reject calls before Open (no silent no-op); unsupported Snapshot fails explicitly.
func TestMySQLConnectorGuards(t *testing.T) {
	c := NewMySQLConnector(connector.SourceConfig{SourceID: "x"}, nil)
	if _, err := c.Discover(t.Context(), connector.DiscoveryRequest{}); err == nil {
		t.Fatal("discover before open accepted")
	}
	if _, err := c.Poll(t.Context(), connector.PollRequest{}); err == nil {
		t.Fatal("poll before open accepted")
	}
	if _, err := c.Checkpoint(t.Context()); err == nil {
		t.Fatal("checkpoint before open accepted")
	}
	if _, err := c.Snapshot(t.Context(), connector.SnapshotRequest{}); !errors.Is(err, connector.ErrUnsupportedSnapshot) {
		t.Fatalf("snapshot = %v, want ErrUnsupportedSnapshot", err)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatalf("close before open = %v", err)
	}
}

func TestProviderConnectorAckCheckpoint(t *testing.T) {
	want := connector.Position{Kind: "gtid", Value: "ack-1"}
	p := NewProviderConnector(&fakePumpSource{}, "mysql", nil)
	if err := p.AckCheckpoint(t.Context(), want); err != nil {
		t.Fatalf("ack checkpoint: %v", err)
	}
	got, err := p.Checkpoint(t.Context())
	if err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if got != want {
		t.Fatalf("checkpoint = %+v, want %+v", got, want)
	}
}

func TestMySQLConnectorAckCheckpoint(t *testing.T) {
	want := connector.Position{Kind: "gtid", Value: "ack-2"}
	const env = "CROUPIER_CAPTURE_MYSQL_DSN_TEST"
	t.Setenv(env, "probe_user:probe_pass@tcp(cdc-host:3307)/")
	cfg := connector.SourceConfig{
		SourceID:   "mysql-ack",
		SourceType: "mysql",
		DSNEnv:     env,
		Options:    map[string]string{"serverId": "424242", "tables": "game.items"},
	}
	c := NewMySQLConnector(cfg, nil)
	if err := c.Open(t.Context(), cfg); err != nil {
		t.Fatalf("open: %v", err)
	}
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

// Open credential and option parsing: DSNEnv is the only channel; serverId/tables are required.
func TestMySQLConnectorOpen(t *testing.T) {
	const env = "CROUPIER_CAPTURE_MYSQL_DSN_TEST"
	t.Setenv(env, "probe_user:probe_pass@tcp(127.0.0.1:3306)/")

	// dsnEnv missing.
	if err := NewMySQLConnector(connector.SourceConfig{}, nil).Open(t.Context(), connector.SourceConfig{}); err == nil {
		t.Fatal("open without dsnEnv accepted")
	}
	// env var not set (the error names the variable but never echoes its value).
	if err := NewMySQLConnector(connector.SourceConfig{DSNEnv: env + "_MISSING"}, nil).
		Open(t.Context(), connector.SourceConfig{DSNEnv: env + "_MISSING"}); err == nil ||
		!contains(err.Error(), env+"_MISSING") {
		t.Fatalf("missing env: %v", err)
	}
	// DSN parse failure.
	t.Setenv(env, "bad@@dsn")
	if err := NewMySQLConnector(connector.SourceConfig{DSNEnv: env, Options: map[string]string{"serverId": "1", "tables": "a.b"}}, nil).
		Open(t.Context(), connector.SourceConfig{DSNEnv: env, Options: map[string]string{"serverId": "1", "tables": "a.b"}}); err == nil {
		t.Fatal("malformed dsn accepted")
	}
	t.Setenv(env, "u:p@tcp(127.0.0.1:bad)/")
	if err := NewMySQLConnector(connector.SourceConfig{DSNEnv: env, Options: map[string]string{"serverId": "1", "tables": "a.b"}}, nil).
		Open(t.Context(), connector.SourceConfig{DSNEnv: env, Options: map[string]string{"serverId": "1", "tables": "a.b"}}); err == nil {
		t.Fatal("bad port accepted")
	}
	// serverId required; tables required.
	t.Setenv(env, "probe_user:probe_pass@tcp(127.0.0.1:3307)/")
	for _, opts := range []map[string]string{
		{"tables": "a.b"},
		{"serverId": "1"},
		{"serverId": "0", "tables": "a.b"},
	} {
		cfg := connector.SourceConfig{DSNEnv: env, Options: opts}
		if err := NewMySQLConnector(cfg, nil).Open(t.Context(), cfg); err == nil {
			t.Fatalf("open accepted incomplete options %v", opts)
		}
	}
}

// Successful Open path: the parsed DSN lands in the MySQLSource config (no connection is made).
func TestMySQLConnectorOpenSuccess(t *testing.T) {
	const env = "CROUPIER_CAPTURE_MYSQL_DSN_TEST"
	t.Setenv(env, "probe_user:probe_pass@tcp(cdc-host:3307)/")
	cfg := connector.SourceConfig{
		SourceID:   "mysql-itest",
		SourceType: "mysql",
		DSNEnv:     env,
		Options: map[string]string{
			"serverId": "424242",
			"flavor":   "mariadb",
			"tables":   "game.items, game.coin ",
		},
	}
	c := NewMySQLConnector(cfg, nil)
	if err := c.Open(t.Context(), cfg); err != nil {
		t.Fatalf("open: %v", err)
	}
	if c.cfg.SourceID != "mysql-itest" {
		t.Fatalf("cfg not stored: %+v", c.cfg)
	}
	pos, err := c.Checkpoint(t.Context())
	if err != nil {
		t.Fatalf("checkpoint after open: %v", err)
	}
	if pos != (connector.Position{}) {
		t.Fatalf("unconfirmed checkpoint = %+v, want zero position", pos)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

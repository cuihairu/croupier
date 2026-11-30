package source

// Additional tests for mysql_connector.go: Discover's DSN open failure and unreachable
// information_schema query branches, SnapshotWithProbe's guard chain (not open /
// missing probe / table-name shape) and open/transaction failure closure, the pure
// function branches of quote* and snapshotImage, and the Poll/Ack guards and bridge
// passthrough (fail fast on unreachable sources).
//
// Honest skips (structurally unreachable): the sql.Open failure branches of
// Discover/SnapshotWithProbe - the Open pre-guard rejects bad DSNs up front via the
// same ParseDSN, so no open-level bad DSN ever reaches these two places.
// Honest skips (need a real MySQL, covered by TEST_MYSQL_DSN integration tests):
// information_schema row-set parsing (the body of Discover), the success path and
// row-scan loop of the LOCK INSTANCE FOR BACKUP snapshot transaction, and the
// unlock-injection branch after a successful probe.

import (
	"context"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/stretchr/testify/require"
)

const connectorExtraDSNEnv = "CROUPIER_CAPTURE_MYSQL_DSN_EXTRA_CONNECTOR_TEST"

// openedConnector builds an already-open contract connector (no connection is made; the DSN points
// at an unreachable address).
func openedConnector(t *testing.T, dsn string) *MySQLConnector {
	t.Helper()
	t.Setenv(connectorExtraDSNEnv, dsn)
	cfg := connector.SourceConfig{
		SourceID:   "mysql-extra",
		SourceType: "mysql",
		DSNEnv:     connectorExtraDSNEnv,
		Options:    map[string]string{"serverId": "424242", "tables": "game.items"},
	}
	c := NewMySQLConnector(cfg, nil)
	require.NoError(t, c.Open(t.Context(), cfg))
	return c
}

func TestDiscoverQueryFailClosure(t *testing.T) {
	// valid shape but unreachable: information_schema query failure closure (the Tables whitelist
	// filter loop is assembled before the query runs)
	c := openedConnector(t, "u:p@tcp(127.0.0.1:1)/?timeout=1s")
	_, err := c.Discover(t.Context(), connector.DiscoveryRequest{Tables: []string{"game.items"}})
	require.ErrorContains(t, err, "discover columns")
}

func TestSnapshotWithProbeGuardChain(t *testing.T) {
	// not open
	fresh := NewMySQLConnector(connector.SourceConfig{DSNEnv: connectorExtraDSNEnv}, nil)
	_, err := fresh.SnapshotWithProbe(t.Context(), connector.SnapshotRequest{}, nil)
	require.ErrorContains(t, err, "not open")

	// missing consistency-probe closure
	c := openedConnector(t, "u:p@tcp(127.0.0.1:1)/")
	_, err = c.SnapshotWithProbe(t.Context(), connector.SnapshotRequest{}, nil)
	require.ErrorContains(t, err, "snapshot consistency probe is required")

	// table-name shape: must be database.table (a dotted name like "a.b.c" is caught
	// by quoteSnapshotTable in the row-scan stage; this guard only does the Cut split check)
	for _, table := range []string{"nodot", ".tbl", "db."} {
		_, err = c.SnapshotWithProbe(t.Context(),
			connector.SnapshotRequest{Tables: []string{table}},
			func(context.Context) (string, error) { return "g:1", nil })
		require.ErrorContains(t, err, "must be database.table", "table %q", table)
	}
}

func TestSnapshotWithProbeBeginFailClosure(t *testing.T) {
	// unreachable -> snapshot transaction begin failure (readonly repeatable-read BeginTx)
	c := openedConnector(t, "u:p@tcp(127.0.0.1:1)/?timeout=1s")
	_, err := c.SnapshotWithProbe(t.Context(),
		connector.SnapshotRequest{Tables: []string{"game.items"}},
		func(context.Context) (string, error) { return "g:1", nil })
	require.ErrorContains(t, err, "snapshot begin")
}

func TestQuoteSnapshotHelpers(t *testing.T) {
	require.Equal(t, "`game`", quoteSnapshotIdentifier("game"))
	require.Equal(t, "```we``ird`", quoteSnapshotIdentifier("`we`ird"))

	out, err := quoteSnapshotTable("game.items")
	require.NoError(t, err)
	require.Equal(t, "`game`.`items`", out)

	for _, table := range []string{"nodot", ".tbl", "db.", "a.b.c"} {
		_, err = quoteSnapshotTable(table)
		require.ErrorContains(t, err, "invalid snapshot table", "table %q", table)
	}
}

func TestSnapshotImagePositionalEncoding(t *testing.T) {
	image, err := snapshotImage([]any{int64(7), "sword", nil})
	require.NoError(t, err)
	require.JSONEq(t, "7", string(image["0"]))
	require.Equal(t, `"sword"`, string(image["1"]))
	require.JSONEq(t, "null", string(image["2"]))

	// non-serializable column -> error wrapping with the column index
	_, err = snapshotImage([]any{"ok", make(chan int)})
	require.ErrorContains(t, err, "column 1")
	require.True(t, strings.Contains(err.Error(), "chan"), "marshal failure must be surfaced")
}

func TestConnectorPollDelegatesAndFailsFast(t *testing.T) {
	// not-open guard
	fresh := NewMySQLConnector(connector.SourceConfig{DSNEnv: connectorExtraDSNEnv}, nil)
	require.ErrorContains(t, fresh.AckCheckpoint(t.Context(), connector.Position{Kind: "gtid", Value: "g:1"}),
		"not open")

	// after Open, Poll passes through to the bridge: an unreachable source fails fast at the probe
	c := openedConnector(t, "u:p@tcp(127.0.0.1:1)/?timeout=1s")
	_, err := c.Poll(t.Context(), connector.PollRequest{})
	require.ErrorContains(t, err, "probe current mysql position")

	// Ack passthrough: kind mismatch rejected at the bridge
	require.ErrorContains(t, c.AckCheckpoint(t.Context(), connector.Position{Kind: "lsn", Value: "1"}),
		"invalid mysql checkpoint")
}

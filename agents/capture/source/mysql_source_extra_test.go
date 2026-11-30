package source

// mysql.go supplemental tests: probe fallback wiring when NewMySQLSource only
// gets ExecSQL injected, MySQLCapabilities self-reported features, Open's
// unknown-flavor rejection and valid-bookmark parse path (unreachable source
// fails fast, no syncer leak), and Close's syncer release and idempotency.
//
// Honestly skipped (needs a real server): the successful tail of Open (event
// pump startup) and actual replication-stream teardown after Close — covered
// by the TEST_MYSQL_DSN integration tests.

import (
	"context"
	"database/sql"
	"testing"

	"github.com/go-mysql-org/go-mysql/replication"
	"github.com/stretchr/testify/require"
)

func TestNewMySQLSourceExecSQLOnlyWiring(t *testing.T) {
	// ExecSQL injected only: probe closure fallback wiring (each is independently optional)
	s := NewMySQLSource(MySQLConfig{
		ExecSQL: func(_ context.Context, _ string) (sql.Result, error) { return nil, nil },
	}, nil)
	require.NotNil(t, s.probe)
	require.NotNil(t, s.execSQL)

	// Probe injected only: consistency-lock connection fallback wiring
	s2 := NewMySQLSource(MySQLConfig{
		Probe: func(context.Context) (string, error) { return "g:1", nil },
	}, nil)
	require.NotNil(t, s2.probe)
	require.NotNil(t, s2.execSQL)
}

func TestMySQLCapabilitiesContract(t *testing.T) {
	caps := MySQLCapabilities()
	require.True(t, caps.AfterImage)
	require.True(t, caps.TransactionMetadata)
	require.True(t, caps.ResumableCheckpoint)
}

func TestOpenRejectsUnknownFlavor(t *testing.T) {
	s := NewMySQLSource(MySQLConfig{Flavor: "sqlite"}, nil)
	_, err := s.Open(t.Context(), Bookmark{})
	require.ErrorContains(t, err, "unknown mysql flavor")
}

func TestOpenValidBookmarkParsesThenFailsFast(t *testing.T) {
	const gtid = "3E11FA47-71CA-11E1-9E33-C80AA9429562:1-5"
	s := newTestSource(nil)
	_, err := s.Open(t.Context(), Bookmark{Position: gtid})
	require.Error(t, err, "unreachable source must fail fast after bookmark parse")
	require.Nil(t, s.syncer, "failed open must not leak syncer")
	// The position enters the snapshot before the connection is established
	// (Bookmark is observable at any time)
	require.Equal(t, "3e11fa47-71ca-11e1-9e33-c80aa9429562:1-5", s.Bookmark().Position, "gtid set normalizes to lowercase")
}

func TestCloseReleasesSyncerIdempotent(t *testing.T) {
	s := newTestSource(nil)
	require.NoError(t, s.Close(), "close without syncer is a no-op")

	s.syncer = replication.NewBinlogSyncer(replication.BinlogSyncerConfig{ServerID: 77})
	require.NoError(t, s.Close())
	require.Nil(t, s.syncer, "syncer must be released after close")
	require.NoError(t, s.Close(), "second close is a no-op")
}

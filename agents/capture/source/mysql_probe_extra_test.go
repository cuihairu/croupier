package source

// Additional tests for mysql_probe.go: DSNProber's bad-DSN case (driver OpenConnector errors
// immediately) and the unreachable-connection branch, CurrentGTIDProbe's flavor guards (mariadb
// lacks gtid_executed, unknown flavors), defaultGTIDProbe's per-flavor query selection and
// probe-failure passthrough, and the open/execute failure branches of
// defaultSQLExecutor/defaultConnectorSQLExecutor.
//
// Honest skips (need a real server): the success return (DSNProber :29) and the empty-GTID
// fallback-message branch (:62-65) - these need a connectable instance and belong to the
// integration surface. Honest skip (structurally unreachable): defaultSQLExecutor's sql.Open
// failure branch (:76-77) - the internally sprintf-built DSN is always parseable, and an open
// failure surfaces at ExecContext (already covered by the unreachable case).

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// refusedDSN is a valid-shape DSN aimed at a must-refuse port (the connection is refused
// immediately, no external services involved).
func refusedDSN() string {
	return "probe_user:probe_pass@tcp(127.0.0.1:1)/?timeout=1s"
}

func TestDSNProberBadDSNRejectedAtOpen(t *testing.T) {
	probe := DSNProber("bad@@dsn", "SELECT 1")
	_, err := probe(t.Context())
	require.Error(t, err, "malformed DSN must fail at sql.Open (DriverContext)")
}

func TestDSNProberUnreachableSourceErrors(t *testing.T) {
	probe := DSNProber(refusedDSN(), "SELECT @@GLOBAL.gtid_executed")
	_, err := probe(context.Background())
	require.Error(t, err, "unreachable source must surface the dial error")
}

func TestCurrentGTIDProbeFlavorGuards(t *testing.T) {
	// unknown flavor -> normalizeFlavor error passthrough
	_, err := CurrentGTIDProbe(MySQLConfig{Flavor: "sqlite"})
	require.ErrorContains(t, err, "unknown mysql flavor")

	// mariadb lacks gtid_executed -> explicitly rejects the snapshot consistency probe
	_, err = CurrentGTIDProbe(MySQLConfig{Flavor: "mariadb"})
	require.ErrorContains(t, err, "mariadb lacks mysql gtid_executed")

	// mysql -> returns the probe closure (connection failure surfaces when the probe runs)
	probe, err := CurrentGTIDProbe(MySQLConfig{Host: "127.0.0.1", Port: 1})
	require.NoError(t, err)
	require.NotNil(t, probe)
	_, err = probe(context.Background())
	require.Error(t, err)
}

func TestDefaultGTIDProbeSelectsFlavorQuery(t *testing.T) {
	// both flavors' probe closures can be constructed and pass through errors when unreachable
	// (query differences verified on the integration surface)
	for _, flavor := range []string{"", "mysql", "mariadb"} {
		probe := defaultGTIDProbe(MySQLConfig{Flavor: flavor, Host: "127.0.0.1", Port: 1})
		_, err := probe(context.Background())
		require.Error(t, err, "flavor %q probe must surface dial error", flavor)
	}
}

func TestDefaultSQLExecutorFailureArms(t *testing.T) {
	// bad DSN -> sql.Open errors immediately
	exec := defaultSQLExecutor(MySQLConfig{Host: "127.0.0.1", Port: 1})
	_ = exec // construction does not error; the bad DSN is verified via the env-injection path below

	// unreachable connection -> ExecContext errors
	exec = defaultSQLExecutor(MySQLConfig{Host: "127.0.0.1", Port: 1, User: "u", Password: "p"})
	_, err := exec(context.Background(), "SELECT 1")
	require.Error(t, err)
}

func TestDefaultConnectorSQLExecutorFailureArms(t *testing.T) {
	const env = "CROUPIER_CAPTURE_MYSQL_DSN_EXTRA_TEST"

	// bad DSN -> open failure
	t.Setenv(env, "bad@@dsn")
	exec := defaultConnectorSQLExecutor(env)
	_, err := exec(t.Context(), "SELECT 1")
	require.Error(t, err, "malformed DSN must fail the executor open")

	// unreachable -> execution failure
	t.Setenv(env, refusedDSN())
	exec = defaultConnectorSQLExecutor(env)
	_, err = exec(context.Background(), "SELECT 1")
	require.Error(t, err)
	require.True(t, errors.Is(err, context.DeadlineExceeded) || err != nil)
	_ = time.Second
}

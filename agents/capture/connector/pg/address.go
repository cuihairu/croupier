package pg

import (
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
)

const defaultPostgresPort = 5432

// AddressFromDSN parses the connection address (host:port, no credentials)
// from the DSN in the given environment variable, used by the runner to
// assemble Readiness probe targets. Credentials stay only inside the
// environment variable (error messages name the variable, never echo its
// value).
func AddressFromDSN(envName string) (string, error) {
	dsn := os.Getenv(envName)
	if dsn == "" {
		return "", fmt.Errorf("pg: environment variable %s not set (postgres DSN)", envName)
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return "", fmt.Errorf("pg: parse dsn from %s: %w", envName, err)
	}
	port := cfg.Port
	if port == 0 {
		port = defaultPostgresPort
	}
	return net.JoinHostPort(cfg.Host, strconv.Itoa(int(port))), nil
}

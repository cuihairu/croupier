package source

import (
	"fmt"
	"os"
	"strings"

	// go-sql-driver DSN parsing (same source as mysql_connector.go: only the
	// non-credential connection address is extracted, for readiness probes).
	drivermysql "github.com/go-sql-driver/mysql"
)

const defaultMySQLPort = 3306

// AddressFromDSN parses the connection address (host:port, non-credential)
// from the DSN in an environment variable. The runner uses it to assemble the
// readiness probe target — credentials stay only inside environment variables,
// never in config files or logs (error messages mention only the env var
// name).
//
// A unix socket address cannot be probed over TCP: return an empty string so
// the caller degrades (skips probing and logs) instead of fabricating a
// target that cannot be probed.
func AddressFromDSN(envName string) (string, error) {
	dsn := os.Getenv(envName)
	if dsn == "" {
		return "", fmt.Errorf("source: environment variable %s not set (mysql DSN)", envName)
	}
	dsnCfg, err := drivermysql.ParseDSN(dsn)
	if err != nil {
		return "", fmt.Errorf("source: parse dsn from %s: %w", envName, err)
	}
	if dsnCfg.Net == "unix" {
		// A unix socket address cannot be probed over TCP: the caller degrades
		// on the empty string (skips probing).
		return "", nil
	}
	addr := dsnCfg.Addr
	if !strings.Contains(addr, ":") {
		addr = fmt.Sprintf("%s:%d", addr, defaultMySQLPort)
	}
	return addr, nil
}

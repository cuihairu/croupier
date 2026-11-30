package healthprobe

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// DefaultDBTimeout is the DB probe hard timeout (aligned with the server-side dbmon probe's 5s hard timeout).
const DefaultDBTimeout = 5 * time.Second

// QueryModePing declaratively skips the read-only assertion (Ping only, for connectivity).
const QueryModePing = "NONE"

// DBChecker probes database source connectivity: stdlib database/sql only, core keeps zero
// external dependencies — the driver registers via blank import on the wiring side
// (server/agent dependency graphs already include mysql/pgx). Check runs one
// "connect + Ping + read-only assertion"; empty Query uses default SELECT 1; QueryModePing skips it.
type DBChecker struct {
	DSN     string
	Driver  string
	Timeout time.Duration
	Query   string
}

// NewDBChecker builds a DB probe.
func NewDBChecker(dsn, driver string, timeout time.Duration) *DBChecker {
	return &DBChecker{DSN: dsn, Driver: driver, Timeout: timeout}
}

// Check implements Checker.
func (c *DBChecker) Check(ctx context.Context) error {
	return c.CheckWith(ctx, nil)
}

// CheckWith runs the same connectivity verdict (Ping + read-only assertion) on the given connection;
// when db is nil it opens its own (same semantics as Check). The wiring side (dbmon diagnostic endpoint)
// folds verdict + diagnostic battery into one execution (one connection) — one probe implementation, no
// second connection set; Driver/DSN unused when db is provided (they only apply to opening a connection).
func (c *DBChecker) CheckWith(ctx context.Context, db *sql.DB) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultDBTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if db == nil {
		if strings.TrimSpace(c.Driver) == "" {
			return fmt.Errorf("db checker: driver required")
		}
		if strings.TrimSpace(c.DSN) == "" {
			return fmt.Errorf("db checker: dsn required")
		}
		var err error
		db, err = sql.Open(c.Driver, c.DSN)
		if err != nil {
			return fmt.Errorf("db open: %w", err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
	}

	if err := db.PingContext(cctx); err != nil {
		return fmt.Errorf("db ping: %w", err)
	}
	q := strings.TrimSpace(c.Query)
	if q == "" {
		q = "SELECT 1"
	}
	if strings.EqualFold(q, QueryModePing) {
		return nil
	}
	rows, err := db.QueryContext(cctx, q)
	if err != nil {
		return fmt.Errorf("db query: %w", err)
	}
	defer rows.Close()
	return rows.Err()
}

// Details implements Detailing: probe type details reported with the result.
func (c *DBChecker) Details() map[string]string {
	q := strings.TrimSpace(c.Query)
	if q == "" {
		q = "SELECT 1"
	}
	return map[string]string{"probeType": "db", "driver": c.Driver, "assertion": q}
}

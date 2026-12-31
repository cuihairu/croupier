package svc

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/vault"
	gsqlite "github.com/glebarez/sqlite"
	gmysql "gorm.io/driver/mysql"
	gpostgres "gorm.io/driver/postgres"
	gsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openDatabase(cfg config.Config, secrets vault.Resolver) (*gorm.DB, error) {
	driver, dsn, err := resolveDriverAndDSN(cfg, secrets)
	if err != nil {
		return nil, err
	}
	return openGorm(driver, dsn)
}

// ResolveDriverAndDSN exposes the effective driver/DSN resolution for CLI tools
// and other read-only utilities that must honor the same config/env behavior
// as the server runtime. No vault resolver (pass-through): vault:// references are returned verbatim,
// and the connection layer surfaces them as explicit errors (fail-closed).
func ResolveDriverAndDSN(cfg config.Config) (string, string) {
	driver, dsn, _ := resolveDriverAndDSN(cfg, nil)
	return driver, dsn
}

// OpenReadOnlyDatabase opens a database connection without auto-creating the
// physical database or running any migration. It is intended for diagnostics
// commands that must remain read-only.
func OpenReadOnlyDatabase(cfg config.Config) (*gorm.DB, error) {
	driver, dsn, err := resolveDriverAndDSN(cfg, nil)
	if err != nil {
		return nil, err
	}
	return openReadOnlyGorm(driver, dsn)
}

// resolveDriverAndDSN resolves the effective driver and DSN from config and
// environment overrides (DB_DRIVER, DATABASE_URL). secrets may be nil: when nil, vault://
// references are not expanded (pass-through, CLI surface). Expansion happens before the auto driver
// check — the scheme after expansion decides the driver.
func resolveDriverAndDSN(cfg config.Config, secrets vault.Resolver) (string, string, error) {
	driver := strings.ToLower(strings.TrimSpace(cfg.Database.Driver))
	dsn := strings.TrimSpace(cfg.Database.DataSource)

	// Allow env to override config for dev/CI.
	// See docs: DB_DRIVER, DATABASE_URL.
	if envDriver := strings.TrimSpace(os.Getenv("DB_DRIVER")); envDriver != "" {
		driver = strings.ToLower(envDriver)
	}
	if envDSN := strings.TrimSpace(os.Getenv("DATABASE_URL")); envDSN != "" {
		dsn = envDSN
	}

	// Expand in-value vault:// references (todo 4251): resolution failures are explicit errors (fail-closed;
	// the error carries only the reference path, no plaintext), and the reference string is never sent to the driver as a real DSN.
	if secrets != nil && vault.IsVaultRef(dsn) {
		resolved, rerr := secrets(context.Background(), dsn)
		if rerr != nil {
			return "", "", fmt.Errorf("database dataSource resolve: %w", rerr)
		}
		dsn = resolved
	}

	if driver == "" {
		driver = "auto"
	}
	if driver == "auto" {
		switch {
		case strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") || strings.HasPrefix(dsn, "pgx://"):
			driver = "postgres"
		case strings.HasPrefix(dsn, "mysql://"):
			driver = "mysql"
		case strings.HasPrefix(dsn, "sqlserver://"):
			driver = "sqlserver"
		default:
			driver = "sqlite"
		}
	}
	return driver, dsn, nil
}

// isMemorySQLiteDSN reports whether the DSN selects a private in-memory
// SQLite database (as opposed to a shared-cache or file-backed one).
func isMemorySQLiteDSN(dsn string) bool {
	return dsn == ":memory:" || strings.HasPrefix(dsn, "file::memory:") && !strings.Contains(dsn, "cache=shared")
}

// memoryDBSeq names each shared-cache memory database uniquely per openGorm
// call so separate callers never land on one process-global SQLite instance.
var memoryDBSeq atomic.Uint64

// openGorm opens a *gorm.DB for the given driver and DSN, auto-creating the
// physical database when it does not yet exist (for non-sqlite drivers).
// openMemorySQLite opens a shared-cache in-memory SQLite named by seq. Extracting it into a package-level
// variable makes the gorm.Open failure branch test-injectable (the DSN is built from a hardcoded template, always legal;
// production has no deterministic failure input; see the call-site comment in openGorm for the reasoning).
var openMemorySQLite = func(seq uint64) (*gorm.DB, error) {
	memDSN := fmt.Sprintf(
		"file:croupier_mem_%d?mode=memory&cache=shared&_pragma=busy_timeout(5000)",
		seq,
	)
	return gorm.Open(gsqlite.Open(memDSN), &gorm.Config{})
}

// setSQLiteQueryOnly turns on PRAGMA query_only on a read-only connection. Extracting it into a package-level
// variable makes the failure branch test-injectable (Ping already succeeded during gorm.Open; setting
// query_only on the same connection has no deterministic failure input; see the comment in openReadOnlyGorm).
var setSQLiteQueryOnly = func(db *gorm.DB) error {
	return db.Exec("PRAGMA query_only = ON").Error
}

// sqlOpen is the package-level seam over database/sql.Open: production always uses the real implementation,
// tests inject failure to drive createPostgresDatabase's signature-contract branch (the pgx stdlib
// OpenConnector does not parse the DSN and always succeeds for registered drivers; see the call-site comment).
var sqlOpen = sql.Open

func openGorm(driver, dsn string) (*gorm.DB, error) {

	switch driver {
	case "sqlite", "sqlite3":
		if dsn == "" {
			dsn = "data/croupier.db"
		}
		if isMemorySQLiteDSN(dsn) {
			// ":memory:" databases are per-connection: pooled connections
			// would each see a different empty database and break the
			// versioned migration executor (version table visibility).
			// Normalize to a *uniquely named* shared-cache memory database:
			// pooled connections see the same database, while separate
			// openGorm calls stay isolated. The anonymous
			// "file::memory:?cache=shared" URI maps to one process-global
			// database — under the CI Unit job's DATABASE_URL=":memory:"
			// override, every test in a binary then shared rows (bootstrap
			// games seeded by an earlier test surfaced in a later test's
			// queries; CI run 34736654564), and locally -count=2 reproduced
			// it as "table mem_probe already exists".
			db, err := openMemorySQLite(memoryDBSeq.Add(1))
			if err != nil {
				// Unreachability reasoning (class C): the DSN is built inside openMemorySQLite from a hardcoded
				// template plus an increasing seq, always a legal named shared-memory form; opening an in-memory
				// database has no external dependency and no deterministic failure input; errors only appear under
				// process-level resource exhaustion. err is a signature contract that must be handled, so it is passed through.
				return nil, err
			}
			return db, nil
		}
		if err := ensureSQLiteDir(dsn); err != nil {
			return nil, err
		}
		// File-backed sqlite always gets busy_timeout + WAL: background concurrent writes from heartbeats/registration
		// queue up instead of failing with immediate SQLITE_BUSY when they hit long write transactions such
		// as startup migrations (the real-dashboard fixture once died waiting 58s on a heartbeat Upsert lock).
		db, err := gorm.Open(gsqlite.Open(sqliteFileDSN(dsn)), &gorm.Config{})
		if err != nil {
			return nil, err
		}
		return db, nil
	case "postgres", "postgresql", "pg":
		if dsn == "" {
			return nil, fmt.Errorf("postgres DSN is required")
		}
		// Try to connect; create the database if it does not exist
		db, err := gorm.Open(gpostgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			// Check whether this is a database-does-not-exist error
			if strings.Contains(err.Error(), "database") && strings.Contains(err.Error(), "does not exist") {
				// Extract the database name from the DSN
				dbName := extractPostgresDatabaseName(dsn)
				if dbName == "" {
					return nil, fmt.Errorf("failed to extract database name from DSN: %w", err)
				}
				// Connect to the default postgres database.
				// The empty-string fallback was removed: both removeDBFromPostgresDSN paths (URL
				// regex replacement preserving the scheme prefix / dbname= equal-value replacement)
				// always return non-empty for non-empty input, and the dsn here already passed the non-empty and name-extraction checks.
				dsnWithoutDB := removeDBFromPostgresDSN(dsn, "postgres")
				// Create the database
				if err := createPostgresDatabase(dsnWithoutDB, dbName); err != nil {
					return nil, fmt.Errorf("failed to create database %s: %w", dbName, err)
				}
				// Reconnect
				db, err = gorm.Open(gpostgres.Open(dsn), &gorm.Config{})
				if err != nil {
					return nil, fmt.Errorf("failed to connect after creating database: %w", err)
				}
			} else {
				return nil, err
			}
		}
		return db, nil
	case "mysql":
		if dsn == "" {
			return nil, fmt.Errorf("mysql DSN is required")
		}
		// Try to connect; create the database if it does not exist
		db, err := gorm.Open(gmysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			// Check whether this is a database-does-not-exist error
			if strings.Contains(err.Error(), "Unknown database") {
				// Extract the database name from the DSN
				dbName := extractMySQLDatabaseName(dsn)
				if dbName == "" {
					return nil, fmt.Errorf("failed to extract database name from DSN: %w", err)
				}
				// Connect to the MySQL server (without selecting a database).
				// The empty-string fallback was removed: removeDBFromMySQLDSN is an equal-length `/dbname?` -> `/?`
				// replacement that returns its input verbatim on no match, always non-empty for non-empty input.
				dsnWithoutDB := removeDBFromMySQLDSN(dsn)
				// Create the database
				if err := createMySQLDatabase(dsnWithoutDB, dbName); err != nil {
					return nil, fmt.Errorf("failed to create database %s: %w", dbName, err)
				}
				// Reconnect
				db, err = gorm.Open(gmysql.Open(dsn), &gorm.Config{})
				if err != nil {
					return nil, fmt.Errorf("failed to connect after creating database: %w", err)
				}
			} else {
				return nil, err
			}
		}
		return db, nil
	case "sqlserver":
		if dsn == "" {
			return nil, fmt.Errorf("sqlserver DSN is required")
		}
		// Try to connect; create the database if it does not exist
		db, err := gorm.Open(gsqlserver.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			// Check whether this is a database-does-not-exist error
			if strings.Contains(err.Error(), "Could not locate database") || strings.Contains(err.Error(), "invalid database") {
				// Extract the database name from the DSN
				dbName := extractSQLServerDatabaseName(dsn)
				if dbName == "" {
					return nil, fmt.Errorf("failed to extract database name from DSN: %w", err)
				}
				// Connect to the master database.
				// The empty-string fallback was removed: replaceDBInSQLServerDSN is an equal-value database=X
				// replacement that returns its input verbatim on no match, always non-empty for non-empty input.
				dsnWithoutDB := replaceDBInSQLServerDSN(dsn, "master")
				// Create the database
				if err := createSQLServerDatabase(dsnWithoutDB, dbName); err != nil {
					return nil, fmt.Errorf("failed to create database %s: %w", dbName, err)
				}
				// Reconnect
				db, err = gorm.Open(gsqlserver.Open(dsn), &gorm.Config{})
				if err != nil {
					return nil, fmt.Errorf("failed to connect after creating database: %w", err)
				}
			} else {
				return nil, err
			}
		}
		return db, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func closeGormDB(db *gorm.DB) {
	if pool, err := db.DB(); err == nil {
		_ = pool.Close()
	}
}

func openReadOnlyGorm(driver, dsn string) (*gorm.DB, error) {
	silent := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}

	switch driver {
	case "sqlite", "sqlite3":
		if dsn == "" {
			dsn = "data/croupier.db"
		}
		if err := ensureSQLiteFileExists(dsn); err != nil {
			return nil, err
		}
		db, err := gorm.Open(gsqlite.Open(dsn), silent)
		if err != nil {
			return nil, err
		}
		if err := setSQLiteQueryOnly(db); err != nil {
			closeGormDB(db)
			// Unreachability reasoning (class C): connection and Ping validation already completed during
			// gorm.Open; setting query_only on the same connection (supported in SQLite 3.8.0+, and the
			// embedded driver version is far newer) has no deterministic failure input. err is a signature
			// contract, so it is passed through and exercised via the setSQLiteQueryOnly seam.
			return nil, err
		}
		return db, nil
	case "postgres", "postgresql", "pg":
		if dsn == "" {
			return nil, fmt.Errorf("postgres DSN is required")
		}
		return gorm.Open(gpostgres.Open(dsn), silent)
	case "mysql":
		if dsn == "" {
			return nil, fmt.Errorf("mysql DSN is required")
		}
		return gorm.Open(gmysql.Open(dsn), silent)
	case "sqlserver":
		if dsn == "" {
			return nil, fmt.Errorf("sqlserver DSN is required")
		}
		return gorm.Open(gsqlserver.Open(dsn), silent)
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func ensureSQLiteDir(dsn string) error {
	if dsn == "" || dsn == ":memory:" {
		return nil
	}

	// Common SQLite DSNs:
	// - data/croupier.db
	// - file:data/croupier.db?cache=shared
	// - sqlite:///abs/path/to.db
	// - :memory:
	dsn = strings.TrimPrefix(dsn, "sqlite:///")
	dsn = strings.TrimPrefix(dsn, "file:")
	if idx := strings.IndexByte(dsn, '?'); idx >= 0 {
		dsn = dsn[:idx]
	}
	if dsn == "" || dsn == ":memory:" {
		return nil
	}

	dir := filepath.Dir(dsn)
	if dir == "." || dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}

func ensureSQLiteFileExists(dsn string) error {
	// An empty DSN means "not configured", not "data/croupier.db configured but missing".
	// sqliteFilePath falls back to the conventional default path for empty input; Stat-ing that default here
	// would misreport an unconfigured data source as "database does not exist" — and openReadOnlyGorm
	// has already substituted the default before calling, so like ensureSQLiteDir this treats empty input as a no-op.
	if dsn == "" {
		return nil
	}
	path := sqliteFilePath(dsn)
	if path == "" || path == ":memory:" {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("sqlite database does not exist: %s", path)
		}
		return err
	}
	return nil
}

func sqliteFilePath(dsn string) string {
	if dsn == "" {
		return "data/croupier.db"
	}

	dsn = strings.TrimPrefix(dsn, "sqlite:///")
	dsn = strings.TrimPrefix(dsn, "file:")
	if idx := strings.IndexByte(dsn, '?'); idx >= 0 {
		dsn = dsn[:idx]
	}
	return dsn
}

// extractMySQLDatabaseName extracts the database name from a MySQL DSN
// e.g. "root:root@tcp(localhost:3306)/croupier?..." -> "croupier"
func extractMySQLDatabaseName(dsn string) string {
	// DSN format: user:password@tcp(host:port)/dbname?params
	re := regexp.MustCompile(`/([^/?]+)`)
	matches := re.FindStringSubmatch(dsn)
	if len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// removeDBFromMySQLDSN removes the database name from a MySQL DSN
// e.g. "root:root@tcp(localhost:3306)/croupier?..." -> "root:root@tcp(localhost:3306)/?..."
func removeDBFromMySQLDSN(dsn string) string {
	// Replace /dbname/ with /
	re := regexp.MustCompile(`/[^/?]+(\?)`)
	return re.ReplaceAllString(dsn, "/$1")
}

// validDBNamePattern is the strict whitelist for database names in DDL (C-009). Only [A-Za-z0-9_-]: no
// quotes/backticks/brackets/semicolons/whitespace, so no dialect's DDL can be terminated early.
// DefaultGameDBName's sanitize was the mitigation (pre C-009); this is the
// fix — the DDL surface is fail-closed and does not rely on dialect quoting (backticks/double quotes/
// brackets each have terminator characters; quoting is not escaping).
var validDBNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// validateDBName verifies the database name contains only whitelist characters. Illegal names (with
// injection characters) are rejected before entering CREATE DATABASE DDL; a hit is fail-closed.
func validateDBName(dbName string) error {
	if dbName == "" {
		return fmt.Errorf("database name must not be empty")
	}
	if !validDBNamePattern.MatchString(dbName) {
		return fmt.Errorf("database name '%s' contains invalid characters (only [A-Za-z0-9_-] allowed)", dbName)
	}
	return nil
}

// createMySQLDatabase creates a MySQL database
func createMySQLDatabase(dsn, dbName string) error {
	if err := validateDBName(dbName); err != nil {
		return err
	}
	// Create the database via the standard database/sql package
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	// Create the database (if it does not exist)
	_, err = db.Exec(fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", dbName))
	return err
}

// extractPostgresDatabaseName extracts the database name from a PostgreSQL DSN
// e.g. "host=localhost port=5432 user=postgres password=postgres dbname=croupier..." -> "croupier"
// e.g. "postgres://user:pass@localhost:5432/croupier?..." -> "croupier"
func extractPostgresDatabaseName(dsn string) string {
	// Try extracting from the URL form
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		// URL format: postgres://user:pass@host:port/dbname?params
		re := regexp.MustCompile(`//[^/]+/([^/?]+)`)
		matches := re.FindStringSubmatch(dsn)
		if len(matches) > 1 {
			return matches[1]
		}
	}
	// Try extracting from the key=value form
	re := regexp.MustCompile(`dbname=([^&\s]+)`)
	matches := re.FindStringSubmatch(dsn)
	if len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// removeDBFromPostgresDSN removes the database name from a PostgreSQL DSN, replacing it with the given database
func removeDBFromPostgresDSN(dsn, replacementDB string) string {
	// Handle the URL form
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		// Replace the database name. Query parameters need no re-attachment (the original re-attach branch was removed):
		// the db-name capture group is [^/?]+ and does not swallow '?', ReplaceAllString keeps unmatched
		// parts, so a dsn carrying "?query" necessarily yields a result carrying "?" too.
		re := regexp.MustCompile(`^(postgres(?:ql)?://[^/]+/)[^/?]+`)
		return re.ReplaceAllString(dsn, "${1}"+replacementDB)
	}
	// Handle the key=value form
	re := regexp.MustCompile(`dbname=[^&\s]+`)
	result := re.ReplaceAllString(dsn, "dbname="+replacementDB)
	return result
}

// createPostgresDatabase creates the PostgreSQL database. Concurrent creators
// are tolerated: if CREATE DATABASE fails because another process already
// created it, we verify existence and treat that as success.
func createPostgresDatabase(dsn, dbName string) error {
	if err := validateDBName(dbName); err != nil {
		return err
	}
	// pgx stdlib registers the "pgx" driver name (there is no lib/pq here).
	db, err := sqlOpen("pgx", dsn)
	if err != nil {
		// Unreachability reasoning (class C): for a registered driver sql.Open only calls OpenConnector,
		// and the pgx v5 stdlib Driver.OpenConnector does not parse the DSN (parsing is deferred to
		// connection establishment), so this always returns a nil error; the failure for a bad DSN happens
		// later in db.Exec (the connection triggers parsing), taking the CREATE-failure branch below. err is
		// a database/sql signature contract, passed through and exercised via the sqlOpen seam.
		return err
	}
	defer func() { _ = db.Close() }()

	// Create the database (if it does not exist); disable pooling to avoid idle-connection issues
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	if _, err := db.Exec(fmt.Sprintf("CREATE DATABASE %s WITH ENCODING 'UTF8'", quotePostgresIdentifier(dbName))); err != nil {
		// Two processes may race on first open of the same game database;
		// losing the race is fine as long as the database now exists.
		var exists bool
		probe := fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = '%s')", strings.ReplaceAll(dbName, "'", "''"))
		if probeErr := db.QueryRow(probe).Scan(&exists); probeErr == nil && exists {
			return nil
		}
		return err
	}
	return nil
}

// quotePostgresIdentifier quotes a PostgreSQL identifier (handles special characters)
func quotePostgresIdentifier(ident string) string {
	// PostgreSQL quotes identifiers with double quotes
	if strings.Contains(ident, "-") || strings.Contains(ident, " ") || strings.Contains(ident, ".") {
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	}
	return ident
}

// extractSQLServerDatabaseName extracts the database name from a SQL Server DSN
// e.g. "sqlserver://user:pass@localhost?database=croupier" -> "croupier"
func extractSQLServerDatabaseName(dsn string) string {
	// Try extracting from the URL form
	if strings.HasPrefix(dsn, "sqlserver://") {
		// URL format: sqlserver://user:pass@host?database=dbname
		re := regexp.MustCompile(`database=([^&\s]+)`)
		matches := re.FindStringSubmatch(dsn)
		if len(matches) > 1 {
			return matches[1]
		}
	}
	// Try the odbc form
	re := regexp.MustCompile(`database=([^;{\s]+)`)
	matches := re.FindStringSubmatch(dsn)
	if len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// replaceDBInSQLServerDSN replaces the database name in a SQL Server DSN
func replaceDBInSQLServerDSN(dsn, replacementDB string) string {
	re := regexp.MustCompile(`database=[^&\s;]+`)
	return re.ReplaceAllString(dsn, "database="+replacementDB)
}

// createSQLServerDatabase creates a SQL Server database
func createSQLServerDatabase(dsn, dbName string) error {
	if err := validateDBName(dbName); err != nil {
		return err
	}
	db, err := sql.Open("sqlserver", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	// Create the database (if it does not exist)
	_, err = db.Exec(fmt.Sprintf("IF NOT EXISTS (SELECT name FROM sys.databases WHERE name='%s') CREATE DATABASE [%s]", dbName, dbName))
	return err
}

// ============================================================================
// Per-game database helpers (used by internal/db/router)
// ============================================================================

// OpenGormForRouter is the DatabaseOpener callback for the router. It opens a
// *gorm.DB for the given driver and DSN without auto-creating the database
// (the router calls EnsureGameDatabase first).
func OpenGormForRouter(driver, dsn string) (*gorm.DB, error) {
	return openGorm(driver, dsn)
}

// DSNForDatabase returns a DSN that points at the given physical database
// name, derived from the meta DSN. For SQLite the database name is used as a
// sibling file (e.g. "data/croupier.db" + "game_demo_prod" →
// "data/game_demo_prod.db").
func DSNForDatabase(driver, metaDSN, dbName string) string {
	switch driver {
	case "sqlite", "sqlite3":
		return sqliteDSNForGame(metaDSN, dbName)
	case "postgres", "postgresql", "pg":
		return removeDBFromPostgresDSN(metaDSN, dbName)
	case "mysql":
		return replaceMySQLDSNDB(metaDSN, dbName)
	case "sqlserver":
		return replaceDBInSQLServerDSN(metaDSN, dbName)
	default:
		return removeDBFromPostgresDSN(metaDSN, dbName)
	}
}

// EnsureGameDatabase creates the physical database named dbName on the server
// reachable from metaDSN, then returns the DSN pointing at it. For SQLite
// this is a no-op (the file is created on open). For server-based drivers it
// connects to an admin database and runs CREATE DATABASE IF NOT EXISTS.
func EnsureGameDatabase(ctx context.Context, driver, metaDSN, dbName string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("ensure database %s: %w", dbName, err)
	}
	gameDSN := DSNForDatabase(driver, metaDSN, dbName)
	switch driver {
	case "sqlite", "sqlite3":
		if err := ensureSQLiteDir(gameDSN); err != nil {
			return "", err
		}
		return gameDSN, nil
	case "postgres", "postgresql", "pg":
		// Try connecting first; only create if missing. gorm.Open does not
		// take a context; cancellation is checked before and after the probe
		// so a cancelled/budgeted first open aborts promptly between steps.
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("ensure database %s: %w", dbName, err)
		}
		if _, err := gorm.Open(gpostgres.Open(gameDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}); err != nil {
			if strings.Contains(err.Error(), "database") && strings.Contains(err.Error(), "does not exist") {
				if err := ctx.Err(); err != nil {
					return "", fmt.Errorf("ensure database %s: %w", dbName, err)
				}
				adminDSN := removeDBFromPostgresDSN(metaDSN, "postgres")
				if err := createPostgresDatabase(adminDSN, dbName); err != nil {
					return "", fmt.Errorf("create postgres database %s: %w", dbName, err)
				}
			} else {
				return "", err
			}
		}
		return gameDSN, nil
	case "mysql":
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("ensure database %s: %w", dbName, err)
		}
		if _, err := gorm.Open(gmysql.Open(gameDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}); err != nil {
			if strings.Contains(err.Error(), "Unknown database") {
				if err := ctx.Err(); err != nil {
					return "", fmt.Errorf("ensure database %s: %w", dbName, err)
				}
				adminDSN := removeDBFromMySQLDSN(metaDSN)
				if err := createMySQLDatabase(adminDSN, dbName); err != nil {
					return "", fmt.Errorf("create mysql database %s: %w", dbName, err)
				}
			} else {
				return "", err
			}
		}
		return gameDSN, nil
	case "sqlserver":
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("ensure database %s: %w", dbName, err)
		}
		if _, err := gorm.Open(gsqlserver.Open(gameDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}); err != nil {
			if strings.Contains(err.Error(), "Could not locate database") || strings.Contains(err.Error(), "invalid database") {
				if err := ctx.Err(); err != nil {
					return "", fmt.Errorf("ensure database %s: %w", dbName, err)
				}
				adminDSN := replaceDBInSQLServerDSN(metaDSN, "master")
				if err := createSQLServerDatabase(adminDSN, dbName); err != nil {
					return "", fmt.Errorf("create sqlserver database %s: %w", dbName, err)
				}
			} else {
				return "", err
			}
		}
		return gameDSN, nil
	default:
		return gameDSN, fmt.Errorf("unsupported driver %q", driver)
	}
}

// sqliteDSNForGame replaces the file name in a SQLite meta DSN with a game DB
// file name, preserving the directory and query parameters.
//
//	e.g. "data/croupier.db" + "game_demo_prod" → "data/game_demo_prod.db"
//	     "file:data/croupier.db?cache=shared" + "game_demo_prod" → "file:data/game_demo_prod.db?cache=shared"
func sqliteDSNForGame(metaDSN, dbName string) string {
	if metaDSN == "" || metaDSN == ":memory:" {
		// In-memory meta: fall back to an in-memory game DB (tests only).
		return "file:" + dbName + "?mode=memory&cache=shared"
	}

	raw := metaDSN
	prefix := ""
	query := ""

	if strings.HasPrefix(raw, "sqlite:///") {
		prefix = "sqlite:///"
		raw = strings.TrimPrefix(raw, prefix)
	} else if strings.HasPrefix(raw, "file:") {
		prefix = "file:"
		raw = strings.TrimPrefix(raw, prefix)
	}
	if idx := strings.IndexByte(raw, '?'); idx >= 0 {
		query = raw[idx:]
		raw = raw[:idx]
	}

	dir := filepath.Dir(raw)
	if dir == "." || dir == "" {
		return prefix + dbName + ".db" + query
	}
	return prefix + filepath.ToSlash(filepath.Join(dir, dbName+".db")) + query
}

// replaceMySQLDSNDB swaps the database name in a MySQL DSN.
//
//	e.g. "user:pass@tcp(host:3306)/croupier_meta?param=1" + "game_demo_prod"
//	     → "user:pass@tcp(host:3306)/game_demo_prod?param=1"
func replaceMySQLDSNDB(dsn, dbName string) string {
	// Strip any "mysql://" scheme prefix for uniform handling.
	scheme := ""
	if strings.HasPrefix(dsn, "mysql://") {
		scheme = "mysql://"
		dsn = strings.TrimPrefix(dsn, scheme)
	}
	re := regexp.MustCompile(`/([^/?]*)(\?)`)
	if loc := re.FindStringSubmatchIndex(dsn); loc != nil {
		return dsn[:loc[2]] + dbName + dsn[loc[3]:]
	}
	// No query string: the path segment is everything after the last '/'.
	if idx := strings.LastIndexByte(dsn, '/'); idx >= 0 {
		return scheme + dsn[:idx+1] + dbName
	}
	return scheme + dsn + "/" + dbName
}

// sqliteFileDSN appends concurrency-write-resilience pragmas to a file-backed sqlite DSN (idempotent:
// DSNs that already carry _pragma are returned verbatim).
func sqliteFileDSN(dsn string) string {
	if strings.Contains(dsn, "_pragma=") {
		return dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "_pragma=busy_timeout(60000)&_pragma=journal_mode(WAL)"
}

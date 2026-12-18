// Package migrate implements the versioned database migration executor
// described in docs/architecture/database-migration-strategy.md.
//
// Contract:
//   - The first boot against a database that has no version table runs the
//     scoped legacy GORM AutoMigrate bridge exactly once (baseline), then
//     records the baseline migration version. This is the only path that may
//     execute AutoMigrate, and it is reserved for fresh/legacy databases.
//   - Every subsequent schema change MUST be a numbered SQL file under
//     migrations/ (or a registered Go migration) and is applied in order on
//     the next boot (catch-up).
//   - A cross-process session lock guards the whole sequence — version-table
//     probe, baseline bridge and catch-up — on MySQL/Postgres so concurrent
//     server processes can never run AutoMigrate or DDL in parallel against
//     the same database (SQLite is single-writer already).
package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	"gorm.io/gorm"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Scope identifies which logical database is being migrated. It exists for
// diagnostics; meta and game databases share the same execution contract.
type Scope string

const (
	ScopeMeta   Scope = "meta"
	ScopeGame   Scope = "game"
	ScopeSingle Scope = "single"
)

// VersionTableName is the table goose uses to record applied versions.
const VersionTableName = "goose_db_version"

// MinimumRequiredVersion is the lowest schema version required by this build.
// Bump it together with new migration files once the baseline era ends.
//
// 0001 baseline marker; 0002 openapi backfill; 0003 legacy cleanup;
// 0004 enum columns; 0005 game-support context columns; 0006 bug tracker; 0007 tool registry; 0008 game release; 0009 config namespace; 0010 ticket CSAT; 0011 hotpatch; 0012 db source registry; 0013 platform settings; 0015 agent sessions addr; 0016 function contract timeout_ms; 0017 admins login security; 0018 admins otp; 0019 announcements; 0017 admins login security columns; 0018 admins otp_enabled; 0021 function contract prev schemas; 0022 term dictionary display; 0023 component_templates params/digest columns; 0024 soft-delete residue cleanup; 0025 function contract execution_state; 0026 roles/admins soft-delete residue cleanup; 0027 menu_items table + page_specs.menu_id column; 0028 sdk_version_highwatermarks table; 0029 function_contract_versions table; 0030 function_version_floors table; 0031 function_contracts.removal_pending_at column; 0032 admin_otp_recovery_codes table (MFA backup recovery codes); 0033 admins password policy columns (must_change_password/password_expires_at); 0034 provider_metadata table (metadata EAV persistence); 0035 bug_ticket_links table (bug↔ticket M2M link #25); 0036 announcement_games table (announcement↔game M2M binding #45); 0037 email_verifications table + admins.email_verified (signup email verification #51c); 0038 cicd_integrations + cicd_builds tables (pluggable CI/CD provider #58); 0039 games soft-delete residue cleanup (game_id/alias_name physical unique index occupied by tombstone rows, same-name recreation returns 500); 0040 incident_categories + incidents tables + bugs category_id/subcategory columns + default category seeds (incident-reports batch 1); 0041 incident_reports + external_tokens tables + messages level/source/ref_type/ref_id/scope columns (backfill level=info) + task_schedules.kind column (backfill function); 0042 alerts handle_status/handled_by/handled_remark/handled_at columns (workflow state, backfill pending); 0043 alerts game_id/env columns (alert scope, 4862); 0044 agent_metrics_history.probe_json column (probe stats persistence); 0045 db_sources.owner_agent_id column (DB source probe ownership); 0046 probe_events table (synthetics probe event persistence, missing on live postgres); 0047 probe_events.target_category column (external probe target classification); 0048 page_execute_idempotencies table (D4 page binding execute server-side idempotency); 0049 audit_records.chain_version column (ARCH-008); 0050 approvals claim/dispatch columns (ARCH-002)
// (Go migrations registered in internal/svc/migrations.go). 0051 agent_metrics_history networks/processes/ports columns + agent_metrics_hourly table; 0052 provision_runs table; 0053 provision_runs.destroy_protected; 0054 provision_runs.destroy_approval_id; 0055 deploy_packages + deployments tables; 0056 agent_log_entries table; 0057 batch_ops table; 0058 cost_budgets table; 0059 provision_runs.cloud_init_extra; 0060 backups game/env/source columns; 0062 runbooks + runbook_runs tables; 0063 agent_metrics_hourly.agent_id VARCHAR(64); 0064 power_requests + power_request_targets tables (OPS power management); 0065 power_request_targets.status column (PWR-003 per-target progress marker); 0066 external_tokens.game_allowlist/env_allowlist columns (AUD-036 token binds game/env allowlist); 0067 admin_refresh_tokens table (AUD-052 persistent state for refresh token rotation); 0068 backups.idempotency_key column + unique index (AUD-053 backup creation idempotency key); 0069 business_operation_credentials table (GAME-009 approved protocol D2 / GAME-010 platform half: high-risk business operation game-side execution credentials); 0070 business_operation_credentials.request_payload column (GAME-009 D4 auto-retry params snapshot); 0071 retention_cohorts window_states/timezone/computed_at columns (DATA-005 per-window state so immature/unavailable never render as 0%). 0072 games.support_secret/support_secret_previous/support_secret_version columns (AUD-041 player-support token kid rotation).
const MinimumRequiredVersion int64 = 72

func dialectOf(gormDialect string) string {
	switch strings.ToLower(strings.TrimSpace(gormDialect)) {
	case "mysql", "mariadb":
		return "mysql"
	case "postgres", "postgresql":
		return "postgres"
	case "sqlserver", "mssql":
		return "mssql"
	case "sqlite", "sqlite3":
		return "sqlite3"
	default:
		return ""
	}
}

// sessionLockDeadline bounds how long we wait for a competing process to
// finish its own migration pass before failing startup.
const sessionLockDeadline = 60 * time.Second

// sessionLockCleanupBudget bounds one session-lock release attempt. The unlock
// runs under its own budget, independent of the (possibly cancelled/expired)
// migration context, but must never be allowed to outlive the migration pass it
// serves: AUD-098 observed an unbounded MySQL cleanup (RELEASE_LOCK) still
// running after the original migration call budget had expired.
const sessionLockCleanupBudget = 5 * time.Second

const mysqlMigrationLockName = "croupier_schema_migration"

// Application-lock resource name for SQL Server (sp_getapplock).
const sqlServerMigrationLockName = "croupier_schema_migration"

// Advisory lock keys for Postgres (two int32 components). Chosen so they spell
// "crou"+"pier" in ASCII; any stable constant pair works as long as every
// process uses the same one.
const (
	pgAdvisoryLockKey1 = 0x63726f75 // "crou"
	pgAdvisoryLockKey2 = 0x70696572 // "pier"
)

// acquireSessionLock takes a cross-process lock bound to a dedicated pooled
// connection. The returned release func must be called when migration work is
// done; it returns the unlock error so callers can join it with the original
// migration error instead of silently swallowing it (AUD-098).
// SQLite returns a no-op release because it is single-writer.
func acquireSessionLock(ctx context.Context, sqlDB *sql.DB, gooseDialect string) (func() error, error) {
	switch gooseDialect {
	case "mysql", "postgres", "mssql":
		// AUD-091: the lock holds one pooled connection for the ENTIRE migration
		// pass (version probe + baseline + goose catch-up), and every one of
		// those steps borrows a further connection from this SAME pool. A pool
		// capped at MaxOpenConns(1) therefore deadlocks: the lock connection is
		// checked out for the whole pass, so the version-table probe can never
		// borrow a second connection and blocks until the caller deadline (the
		// exact hang AUD-091 observed against a MySQL surrogate). Detect the
		// misconfiguration up front and fail with a clear configuration error
		// instead of waiting out the deadline. (SQLite is single-writer and
		// takes no session lock, so it is unaffected — and is normally run with
		// MaxOpenConns(1) anyway.)
		if max := sqlDB.Stats().MaxOpenConnections; max == 1 {
			return nil, fmt.Errorf("migrate: session lock requires a connection pool with at least 2 connections (MaxOpenConns=%d): the lock holds one connection for the whole migration pass while the version probe and goose migrations borrow another — raise the pool limit (db.SetMaxOpenConns >= 2) before migrating", max)
		}
	default:
		return func() error { return nil }, nil
	}

	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate: dial lock connection: %w", err)
	}

	acquire := func() (bool, error) {
		return tryAcquireLock(ctx, conn, gooseDialect)
	}

	deadline := time.Now().Add(sessionLockDeadline)
	for {
		ok, err := acquire()
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("migrate: acquire session lock: %w", err)
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			_ = conn.Close()
			return nil, errors.New("migrate: could not acquire migration lock (another process may be migrating)")
		}
		select {
		case <-ctx.Done():
			_ = conn.Close()
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}

	release := func() error {
		return releaseSessionLock(conn, gooseDialect, sessionLockCleanupBudget)
	}
	return release, nil
}

// discardConn poisons the underlying driver connection so database/sql closes
// it for good instead of returning it to the idle pool: putConn treats
// driver.ErrBadConn as "don't reuse" (it closes the driver connection and
// never touches freeConn). This Raw-with-ErrBadConn trick is the only
// discard mechanism the database/sql abstraction exposes. The logical Close
// afterwards is a no-op safety net (Raw's release path already closed the
// logical conn), so its ErrConnDone error is deliberately ignored.
func discardConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// releaseSessionLock runs the dialect-specific unlock statement under a fresh
// context bounded by budget — its own cleanup budget, never the migration ctx:
// cancellation there must not stop the unlock from being attempted, while the
// budget prevents a slow/unresponsive server from holding up cleanup
// indefinitely (the AUD-098 MySQL double-probe leak). The budget is a
// parameter so tests can shrink it below sessionLockCleanupBudget. The
// dialect is already filtered to mysql/postgres/mssql by acquireSessionLock,
// mirroring tryAcquireLock.
//
// Error classification boundary: database/sql does not let us distinguish a
// connection-level failure from a SQL-level unlock failure, so every unlock
// error is treated as "release unconfirmed" and the physical connection that
// owns the possibly-still-held lock is discarded rather than pooled. The
// worst case for a non-connection-level error is one healthy connection
// dropped and re-dialled on demand — the conservative side of the trade.
func releaseSessionLock(conn *sql.Conn, gooseDialect string, budget time.Duration) error {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	var unlockErr error
	switch gooseDialect {
	case "mysql":
		_, unlockErr = conn.ExecContext(cleanupCtx, "SELECT RELEASE_LOCK(?)", mysqlMigrationLockName)
	case "postgres":
		query := fmt.Sprintf("SELECT pg_advisory_unlock(%d, %d)", pgAdvisoryLockKey1, pgAdvisoryLockKey2)
		_, unlockErr = conn.ExecContext(cleanupCtx, query)
	case "mssql":
		query := fmt.Sprintf("EXEC sp_releaseapplock @Resource = N'%s', @LockOwner = 'Session'", sqlServerMigrationLockName)
		_, unlockErr = conn.ExecContext(cleanupCtx, query)
	}
	if unlockErr == nil {
		// Unlock confirmed on the owning connection; the physical connection
		// is clean, so conn.Close hands it back to the pool as before.
		return conn.Close()
	}
	discardConn(conn)
	return fmt.Errorf("migrate: release session lock: %w", unlockErr)
}

// tryAcquireLock performs one dialect-specific non-blocking lock acquisition on
// the bound connection. It is factored into a named function so the default
// fallback branch can be driven directly by unit tests with any dialect (the
// outer switch in acquireSessionLock already filters dialects to
// mysql/postgres/mssql, so that branch is unreachable via the closure path).
func tryAcquireLock(ctx context.Context, conn *sql.Conn, gooseDialect string) (bool, error) {
	switch gooseDialect {
	case "mysql":
		var result sql.NullInt64
		if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 0)", mysqlMigrationLockName).Scan(&result); err != nil {
			return false, err
		}
		return result.Valid && result.Int64 == 1, nil
	case "postgres":
		var ok bool
		query := fmt.Sprintf("SELECT pg_try_advisory_lock(%d, %d)", pgAdvisoryLockKey1, pgAdvisoryLockKey2)
		if err := conn.QueryRowContext(ctx, query).Scan(&ok); err != nil {
			return false, err
		}
		return ok, nil
	case "mssql":
		// sp_getapplock: session-scoped exclusive application lock on
		// the bound connection. Return codes: 0 = granted, 1 = granted
		// after wait; <0 = timeout/cancel/error. LockTimeout 0 →
		// immediate, -1 when held elsewhere. The resource name is a
		// compile-time constant — inlined because go-mssqldb does not
		// rewrite '?' placeholders inside multi-statement batches.
		var code sql.NullInt32
		query := fmt.Sprintf("DECLARE @r int; EXEC @r = sp_getapplock @Resource = N'%s', @LockMode = 'Exclusive', @LockOwner = 'Session', @LockTimeout = 0; SELECT @r", sqlServerMigrationLockName)
		if err := conn.QueryRowContext(ctx, query).Scan(&code); err != nil {
			return false, err
		}
		return code.Valid && code.Int32 >= 0, nil
	}
	return false, nil
}

// EnsureUpToDate brings the given database to the latest embedded migration
// version. When the database has never been migrated (no version table), the
// baseline callback runs first — pass the scoped legacy AutoMigrate function
// here. It returns the schema version after catch-up.
func EnsureUpToDate(ctx context.Context, db *gorm.DB, scope Scope, baseline func(*gorm.DB) error) (int64, error) {
	if db == nil {
		return 0, errors.New("migrate: nil gorm DB")
	}
	gormDialect := ""
	if db.Dialector != nil {
		gormDialect = db.Name()
	}
	gooseDialect := dialectOf(gormDialect)
	if gooseDialect == "" {
		return 0, fmt.Errorf("migrate: unsupported dialect %q", gormDialect)
	}
	// go:embed migrations/*.sql guarantees at compile time that the "migrations"
	// directory exists in the embedded filesystem (compilation fails outright
	// when no files match), so fs.Sub cannot error — ignore it.
	sub, _ := fs.Sub(embeddedMigrations, "migrations")
	return ensureUpToDate(ctx, db, sub, scope, baseline)
}

func ensureUpToDate(ctx context.Context, db *gorm.DB, fsys fs.FS, scope Scope, baseline func(*gorm.DB) error) (version int64, err error) {
	sqlDB, err := db.DB()
	if err != nil {
		return 0, fmt.Errorf("migrate: unwrap sql.DB: %w", err)
	}
	gormDialect := ""
	if db.Dialector != nil {
		gormDialect = db.Name()
	}
	gooseDialect := dialectOf(gormDialect)

	// Hold the cross-process lock across the version-table probe, the baseline
	// bridge and the catch-up run. Without it two processes racing on the same
	// fresh database would both fail the probe and both run AutoMigrate.
	// goose's own SessionLocker is intentionally not configured here: this
	// outer lock already serializes every process, and a second lock on a
	// different connection would self-deadlock.
	release, err := acquireSessionLock(ctx, sqlDB, gooseDialect)
	if err != nil {
		return 0, err
	}
	defer func() {
		// AUD-098: surface unlock failures without replacing the migration
		// error — when the release itself fails both survive in the result.
		if unlockErr := release(); unlockErr != nil {
			err = errors.Join(err, unlockErr)
		}
	}()

	hasVersions, err := versionTableExists(ctx, sqlDB, gooseDialect)
	if err != nil {
		return 0, err
	}
	if !hasVersions && baseline != nil {
		// One-time bridge: fresh database or pre-versioning legacy database.
		// This is the only sanctioned AutoMigrate path (see strategy doc).
		// AUD-090: the bridge inherits the caller's context so cancellation
		// and deadlines bound it exactly like the version probe and the
		// catch-up run already do. An already-expired context fails fast
		// here, before any legacy AutoMigrate statement executes; a context
		// cancelled mid-baseline surfaces through the statements themselves.
		// Both paths return before goose records any version, so the version
		// table stays absent and the next boot (the existing retry policy:
		// fail startup, retry on restart) re-probes no-version-table and
		// re-runs the idempotent bridge from scratch.
		if err := ctx.Err(); err != nil {
			return 0, fmt.Errorf("migrate: %s baseline: %w", scope, err)
		}
		if err := baseline(db.WithContext(ctx)); err != nil {
			return 0, fmt.Errorf("migrate: %s baseline: %w", scope, err)
		}
	}

	provider, err := goose.NewProvider(goose.Dialect(gooseDialect), sqlDB, fsys)
	if err != nil {
		return 0, fmt.Errorf("migrate: provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return 0, fmt.Errorf("migrate: %s up: %w", scope, err)
	}
	version, ok, err := CurrentVersion(ctx, sqlDB, gooseDialect)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errors.New("migrate: no recorded version after Up")
	}
	if version < MinimumRequiredVersion {
		return 0, fmt.Errorf("migrate: schema version %d below required %d", version, MinimumRequiredVersion)
	}
	return version, nil
}

// CurrentVersion reports the recorded schema version. ok is false when the
// database has never been migrated.
func CurrentVersion(ctx context.Context, sqlDB *sql.DB, gormDialect string) (int64, bool, error) {
	gooseDialect := dialectOf(gormDialect)
	exists, err := versionTableExists(ctx, sqlDB, gooseDialect)
	if err != nil || !exists {
		return 0, false, err
	}
	var maxVersion sql.NullInt64
	query := "SELECT COALESCE(MAX(version_id), 0) FROM " + VersionTableName
	if err := sqlDB.QueryRowContext(ctx, query).Scan(&maxVersion); err != nil {
		return 0, false, fmt.Errorf("migrate: read version: %w", err)
	}
	if !maxVersion.Valid || maxVersion.Int64 == 0 {
		return 0, false, nil
	}
	return maxVersion.Int64, true, nil
}

func versionTableExists(ctx context.Context, sqlDB *sql.DB, gooseDialect string) (bool, error) {
	var query string
	switch gooseDialect {
	case "sqlite3":
		query = "SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = '" + VersionTableName + "'"
	case "postgres":
		query = "SELECT COUNT(1) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = '" + VersionTableName + "'"
	case "mssql":
		query = "SELECT COUNT(1) FROM sys.objects WHERE type = 'U' AND name = '" + VersionTableName + "'"
	default:
		query = "SELECT COUNT(1) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = '" + VersionTableName + "'"
	}
	var count int
	if err := sqlDB.QueryRowContext(ctx, query).Scan(&count); err != nil {
		return false, fmt.Errorf("migrate: probe version table: %w", err)
	}
	return count > 0, nil
}

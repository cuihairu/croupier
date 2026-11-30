package svc

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// openRawSQLiteDBG opens a bare *sql.DB (glebarez sqlite driver) for direct testing of migration bodies.
func openRawSQLiteDBG(t *testing.T) *sql.DB {
	t.Helper()
	sqlDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "g.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB
}

// makeReadOnlySQLiteDBG turns on query_only over a single connection so that every later DDL/DML
// fails with "attempt to write a readonly database" while read probes (HasTable/HasColumn) keep working.
func makeReadOnlySQLiteDBG(t *testing.T, ddl ...string) *sql.DB {
	t.Helper()
	sqlDB := openRawSQLiteDBG(t)
	for _, stmt := range ddl {
		_, err := sqlDB.Exec(stmt)
		require.NoError(t, err)
	}
	// Single-connection pool: the PRAGMA lands on this one connection, which later migration writes must reuse.
	sqlDB.SetMaxOpenConns(1)
	_, err := sqlDB.Exec("PRAGMA query_only = ON")
	require.NoError(t, err)
	return sqlDB
}

// ---- db.go uncoverable-branch notes ----------------------------------------------
//
// L379-381 (removeDBFromPostgresDSN re-appending a "?" suffix): dead branch [removed]. The regex
// `[^/?]+` does not swallow '?', so ReplaceAllString always keeps an unmatched "?query" tail;
// when dsn contains '?', the result necessarily contains '?' too, so `!strings.Contains(result, "?")` is
// always false (the same-behavior case in coverage_gapfill_j_test.go can also only stop at the false condition).
//
// L396-398 (createPostgresDatabase sql.Open error): dead branch; the product code
// carries a class-C reasoning comment. The pgx v5 stdlib Driver.OpenConnector does not parse the DSN
// (parsing is deferred to Connect), so for a registered driver sql.Open always returns a nil error;
// the failure for a bad DSN happens later in db.Exec (the connection triggers parsing), taking the CREATE-failure branch.
//
// L95-97 (in-memory sqlite gorm.Open failure): the DSN is a hardcoded legal value with no injection gap
// [class-C reasoning comment added].
// The dsnWithoutDB=="" fallbacks for postgres/mysql/sqlserver [removed]: removeDB*/
// replaceDB* always return non-empty for non-empty input (equal-value replacement or verbatim return).
// L230-232 (openReadOnlyGorm PRAGMA failure): connection validation already finished during gorm.Open,
// and after success the same `PRAGMA query_only = ON` has no deterministic failure input [class-C
// reasoning comment added].

// 0021/0022/0023/0024 migration bodies failing at the wrapGorm stage: on a closed *sql.DB every
// dialect probe query in probeDialect errors.
func TestGoMigrationBodiesProbeFailureG(t *testing.T) {
	closed := openRawSQLiteDBG(t)
	require.NoError(t, closed.Close())

	ctx := context.Background()
	for name, fn := range map[string]func(context.Context, *sql.DB) error{
		"0021": addContractPrevSchemaColumns,
		"0022": migrateTermDictionaryDisplayColumn,
		"0023": migrateComponentTemplateColumns,
		"0024": migrateSoftDeleteResidue,
	} {
		err := fn(ctx, closed)
		require.Error(t, err, "migration %s", name)
		assert.Contains(t, err.Error(), "probe dialect")
	}
}

// 0021: when the table exists but columns are missing, AddColumn fails on the query_only connection.
func TestAddContractPrevSchemaColumnsWriteFailureG(t *testing.T) {
	sqlDB := makeReadOnlySQLiteDBG(t,
		"CREATE TABLE function_contracts (id INTEGER PRIMARY KEY)")
	err := addContractPrevSchemaColumns(context.Background(), sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate: 0021")
	assert.Contains(t, err.Error(), "readonly database")
}

// 0022: term_dictionary exists without the display column; the AddColumn write fails.
func TestMigrateTermDictionaryDisplayWriteFailureG(t *testing.T) {
	sqlDB := makeReadOnlySQLiteDBG(t,
		"CREATE TABLE term_dictionary (id INTEGER PRIMARY KEY)")
	err := migrateTermDictionaryDisplayColumn(context.Background(), sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate: 0022")
	assert.Contains(t, err.Error(), "readonly database")
}

// 0023: component_templates exists without params/digest; the AddColumn write fails.
func TestMigrateComponentTemplateColumnsWriteFailureG(t *testing.T) {
	sqlDB := makeReadOnlySQLiteDBG(t,
		"CREATE TABLE component_templates (id INTEGER PRIMARY KEY)")
	err := migrateComponentTemplateColumns(context.Background(), sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate: 0023")
	assert.Contains(t, err.Error(), "readonly database")
}

// 0024: table exists without a deleted_at column (a soft-delete shape this database never had) -> skip the table.
func TestMigrateSoftDeleteResidueSkipsTableWithoutDeletedAtG(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	_, err := sqlDB.Exec("CREATE TABLE page_specs (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	require.NoError(t, migrateSoftDeleteResidue(context.Background(), sqlDB))
}

// 0024: table has a deleted_at column, but the DELETE fails on the query_only connection.
func TestMigrateSoftDeleteResidueDeleteFailureG(t *testing.T) {
	sqlDB := makeReadOnlySQLiteDBG(t,
		"CREATE TABLE page_specs (id INTEGER PRIMARY KEY, deleted_at DATETIME)",
		"INSERT INTO page_specs (deleted_at) VALUES ('2024-01-01 00:00:00')")
	err := migrateSoftDeleteResidue(context.Background(), sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate: 0024 purge soft-deleted rows from page_specs")
}

// saveLocked: store a non-JSON-serializable value (chan) in Audit metadata so the Update
// persistence fails and returns an error.
func TestOpsStateStoreSaveMarshalFailureG(t *testing.T) {
	store := NewOpsStateStore(t.TempDir())
	_, err := store.Update(func(state *OpsState) {
		state.Audit.Entries = []OpsAuditEntry{{
			ID:       "op-1",
			Action:   "purge",
			Metadata: map[string]interface{}{"bad": make(chan int)},
		}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "json: unsupported type")

	// The state itself is still in memory; Snapshot can read it back.
	snap := store.Snapshot()
	require.Len(t, snap.Audit.Entries, 1)
	assert.Equal(t, "op-1", snap.Audit.Entries[0].ID)
}

// toAbs: after the working directory is removed, filepath.Abs fails and the relative path is returned verbatim.
// Only briefly breaks cwd during the sequential test phase (parallel cases are all parked at t.Parallel() then,
// and it is restored immediately afterwards); no external state is touched.
func TestToAbsFallsBackWhenGetwdFailsG(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	sub := filepath.Join(t.TempDir(), "gone")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.Chdir(sub))
	defer func() { require.NoError(t, os.Chdir(wd)) }()
	require.NoError(t, os.Remove(sub))

	assert.Equal(t, "relative/path.db", toAbs("relative/path.db"))
}

// ---- remaining uncoverable-branch notes -------------------------------------------------
//
// game_seed.go L245-247 (buildGameFromSeed SetEnvs error) [removed]:
// model.Game.SetEnvs only does json.Marshal([]GameEnv); all fields are strings, so
// no constructible failure input exists.
// game_seed.go L321-322 (humanizeGameID empty-token continue) [removed]:
// strings.Fields never produces empty tokens.
// game_seed.go resolveGamesConfigPath base=="" fallbacks x2 [removed]:
// all three exits of resolveBootstrapBaseDir are non-empty.
//
// migrations.go L87-88 (init panic on goose registration failure): init runs at package load
// with a fixed legal migration list, exactly once, and has no test injection point [class-C
// reasoning comment added].
//
// ops_state_store.go L266-269 (cloneOpsState Unmarshal failure) [removed]:
// the input is the product of a json.Marshal that just succeeded in the same function; every struct field
// is statically typed and round-trips losslessly.
//
// service_context.go:
//   - L279-283 (audit.NewSQLAuditStore error) [removed]: this constructor only errors on
//     a nil db, while the db here comes from openDatabase (a failure panics at the start).
//   - L470-472 / L476-478 / L479-481 (seedBootstrapPermissions/Roles/
//     Admins error logs) [removed]: every path in those three functions returns nil.
//   - L482-484 (seedBootstrapGames error log) [test added, see
//     TestNewServiceContext_SeedGamesCountFailureG below]: the only error source is a games-table
//     Count failure mid-boot; breaking the schema would panic earlier in BackfillEnvBindings,
//     but the Option injection point sits between the two, so a query callback can inject the error precisely.
//   - L512-513 (development fallback after a JWT secret error) [removed]: jwtutil.
//     ResolveSecret's dev check is equivalent line-by-line to svc.isDevelopmentConfig, so
//     with err!=nil it always judges non-development and panics, never reaching the fallback.
//   - L725-727 (resolveBootstrapAuthDir empty-base fallback) [removed]:
//     resolveBootstrapBaseDir always ends with the non-empty result of runtime.DefaultBootstrapDataDir()
//     .
//   - L1004-1006 (derivePermissionResourceAction empty-action fallback)
//     [removed]: action starts as "*" and splitPermissionCode never returns an empty action.
//   - L1228-1229 (initObjectStore unknown driver): objstore.Validate's
//     default branch rejects unknown drivers ahead of the switch [class-C reasoning comment added].

// seedBootstrapGames count-games failure (the error-log branch inside NewServiceContext):
// BackfillEnvBindings runs right after migrations and is sensitive to the schema (a broken table
// panics outright), so DROP TABLE/views cannot inject; the Option application point sits
// after BackfillEnvBindings and before the seed, which is exactly where a query callback can replace
// the games-table count(*) with a failure — ordinary SELECTs are unaffected and the rest of boot proceeds.
func TestNewServiceContext_SeedGamesCountFailureG(t *testing.T) {
	cfg := newSvcConfig(t, false)
	opt := func(sc *ServiceContext) {
		require.NotNil(t, sc.DB)
		require.NoError(t, sc.DB.Callback().Query().After("gorm:query").Register("g:games_count_boom", func(tx *gorm.DB) {
			if tx.Statement == nil || tx.Statement.Table != "games" {
				return
			}
			// Statement.SQL is populated during the BuildQuerySQL stage of gorm:query;
			// use the statement text to tell count from Find so other games queries are not hit
			// (case-insensitive, guarding against a gorm upgrade changing count's casing).
			if strings.Contains(strings.ToLower(tx.Statement.SQL.String()), "count(*)") {
				tx.Error = errors.New("injected games count failure")
			}
		}))
	}

	ctx := NewServiceContext(cfg, opt)
	require.NotNil(t, ctx)

	// The count failure makes seedBootstrapGames return early: the default bootstrap game is not created.
	games, err := ctx.GameModel.ListAll(context.Background())
	require.NoError(t, err)
	assert.Empty(t, games, "count 注错后 seed 应中断，不应创建引导 game")
}

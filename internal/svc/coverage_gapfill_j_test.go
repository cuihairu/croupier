package svc

// Coverage gap-fill: only for reachable branches that are not yet covered. Product code and
// existing tests are not modified.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ---- db.go pure functions / DSN handling ---------------------------------------------

// L379-381: removeDBFromPostgresDSN preserves URL query parameters.
func TestRemoveDBFromPostgresDSN_KeepsQueryParams(t *testing.T) {
	out := removeDBFromPostgresDSN("postgres://u:p@h:5432/game_x?sslmode=disable&x=1", "postgres")
	assert.Equal(t, "postgres://u:p@h:5432/postgres?sslmode=disable&x=1", out)

	// Do not append again when the result already contains '?'.
	out2 := removeDBFromPostgresDSN("postgres://u@h/db?sslmode=disable", "postgres")
	assert.Equal(t, "postgres://u@h/postgres?sslmode=disable", out2)
}

// L339-341: createMySQLDatabase sql.Open DSN parse failure.
func TestCreateMySQLDatabase_BadDSN(t *testing.T) {
	err := createMySQLDatabase("://bad-dsn", "db")
	require.Error(t, err)
}

// L396-398: createPostgresDatabase sql.Open DSN parse failure.
func TestCreatePostgresDatabase_BadDSN(t *testing.T) {
	err := createPostgresDatabase("://bad-dsn", "db")
	require.Error(t, err)
}

// L458-460: createSQLServerDatabase sql.Open DSN parse failure.
func TestCreateSQLServerDatabase_BadDSN(t *testing.T) {
	err := createSQLServerDatabase("://bad-dsn", "db")
	require.Error(t, err)
}

// ---- migrations.go -------------------------------------------------------

// L333-335: execution_logs table creation fails (a same-named view occupies the slot, HasTable is
// false while CreateTable collides).
func TestExecutionLogsMigration_CreateTableError(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE VIEW execution_logs AS SELECT 1 AS id").Error)

	m := executionLogsTableMigration()
	require.NotNil(t, m.UpFnNoTxContext)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	err = m.UpFnNoTxContext(context.Background(), sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "0020 create execution_logs")
}

// ---- fanout.go -----------------------------------------------------------

// L138-140: currentVersionOf db.DB() failure (ConnPool is not *sql.DB).
func TestCurrentVersionOf_InvalidConnPool(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/f.db"), &gorm.Config{})
	require.NoError(t, err)
	db.ConnPool = stubConnPool{}
	if db.Statement != nil {
		db.Statement.ConnPool = stubConnPool{}
	}
	_, _, err = currentVersionOf(context.Background(), db, "sqlite")
	require.Error(t, err)
}

type stubConnPool struct{}

func (stubConnPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return nil, errors.New("not supported")
}
func (p stubConnPool) Prepare(query string) (*sql.Stmt, error) {
	return nil, errors.New("not supported")
}
func (p stubConnPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return nil, errors.New("not supported")
}
func (p stubConnPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	return nil, errors.New("not supported")
}
func (p stubConnPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	return nil
}
func (p stubConnPool) Close() error            { return nil }
func (p stubConnPool) Begin() (*sql.Tx, error) { return nil, errors.New("not supported") }

// ---- game_seed.go --------------------------------------------------------

// L149-152: resolveGamesConfigPath finds games.json in the base directory.
// (The empty-base fallback at L143-148 is unreachable: resolveBootstrapBaseDir ends with
// a runtime.DefaultBootstrapDataDir() fallback, always returning non-empty.)
func TestResolveGamesConfigPath_BaseDirGamesJSON(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{}
	cfg.Auth.UsersConfig = filepath.Join(dir, "users.json")

	// No games.json -> empty.
	assert.Equal(t, "", resolveGamesConfigPath(cfg))

	// games.json present in the base directory -> hit.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "games.json"), []byte(`{}`), 0o644))
	assert.Equal(t, filepath.Join(dir, "games.json"), resolveGamesConfigPath(cfg))
}

// L213-215: buildGameFromSeed falls back to humanize when no alias input is given.
func TestBuildGameFromSeed_AliasHumanizeFallback(t *testing.T) {
	game, err := buildGameFromSeed(bootstrapGameSeedEntry{GameID: "player_mgr"}, nil, 0)
	require.NoError(t, err)
	assert.Equal(t, "Player Mgr", game.AliasName)
}

// ---- admin_manager.go ----------------------------------------------------

// The loadDefaultAdmins error-propagation branch at L93-96 is unreachable: file reads and
// JSON parse failures are both tolerated (continue tries the next config file) and it always returns nil.

// ---- service_context.go --------------------------------------------------

// L605-607: reg.MigrateAgentSessions failure inside autoMigrate.
// Note: agent_sessions itself is in the full model list of model.AutoMigrate, so occupying it directly
// would fail first at L596 (failed to migrate server models); while
// agent_registration_operations is managed only by platform/registry's
// MigrateAgentSessions, so using it as the placeholder hits L605 precisely.
func TestAutoMigrateServerModels_AgentSessionsError(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open("file:"+t.TempDir()+"/s.db?_pragma=synchronous(OFF)"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrateMeta(db))
	require.NoError(t, db.Migrator().DropTable("agent_registration_operations"))
	require.NoError(t, db.Exec("CREATE VIEW agent_registration_operations AS SELECT 1 AS id").Error)

	err = autoMigrate(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to migrate agent sessions")
}

// L641-643: MigrateAgentSessions failure inside autoMigrateMeta.
func TestAutoMigrateMeta_AgentSessionsError(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/s2.db"), &gorm.Config{})
	require.NoError(t, err)
	// Run a full migration once first.
	require.NoError(t, autoMigrateMeta(db))
	// agent_registration_operations is not in MetaModels: after swapping in a same-named view,
	// migrateModels is a no-op for MetaModels, but MigrateAgentSessions fails to create its table.
	require.NoError(t, db.Migrator().DropTable("agent_registration_operations"))
	require.NoError(t, db.Exec("CREATE VIEW agent_registration_operations AS SELECT 1 AS id").Error)

	err = autoMigrateMeta(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to migrate agent sessions")
}

// L1461-1467: Find error and data mapping of the listGameEnvScopes closure.
func TestListGameEnvScopes(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/scopes.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.GameEnvBinding{}))

	// Empty table -> empty scopes (loop body not executed).
	scopes, err := listGameEnvScopes(db)(context.Background())
	require.NoError(t, err)
	assert.Empty(t, scopes)

	// With data -> mapping (append loop executed).
	require.NoError(t, db.Create(&model.GameEnvBinding{GameID: "demo", Env: "prod", DatabaseName: "game_demo_prod"}).Error)
	scopes, err = listGameEnvScopes(db)(context.Background())
	require.NoError(t, err)
	require.Len(t, scopes, 1)
	assert.Equal(t, "demo", scopes[0].GameID)
	assert.Equal(t, "prod", scopes[0].Env)

	// Table missing -> Find error.
	require.NoError(t, db.Migrator().DropTable("game_envs"))
	_, err = listGameEnvScopes(db)(context.Background())
	require.Error(t, err)
}

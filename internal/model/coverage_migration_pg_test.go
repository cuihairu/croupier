// Coverage targets: postgres self-healing loop branches in migration.go (AutoMigrate / migrateModels),
// tryFixPostgresMissingConstraint's rename-success path, tryRenamePostgresDefaultUniqueConstraint's
// RENAME execution path, postgresHasConstraint's successful return, columnIsInteger's postgres
// probe success branch, dropLegacyPageUniqueIndexes' postgres DropIndex failure branch, and the error
// exits of migrateFunctionOpenAPIColumns / MigrateTermDictionaryDisplay in the AutoMigrate main loop.
package model

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// scriptPostgresMigrator wraps a real sqlite migrator: AutoMigrate / DropIndex can be scripted to
// return specified results; other methods keep their original behavior.
type scriptPostgresMigrator struct {
	gorm.Migrator
	// The script is active when autoMigrateScript is non-nil: each call pops one item;
	// a non-nil error is returned, and a false success when the script runs out or the item is nil.
	autoMigrateScript []error
	dropIndexErr      error
}

func (m *scriptPostgresMigrator) AutoMigrate(dst ...interface{}) error {
	if m.autoMigrateScript != nil {
		if len(m.autoMigrateScript) == 0 {
			return nil
		}
		err := m.autoMigrateScript[0]
		m.autoMigrateScript = m.autoMigrateScript[1:]
		return err
	}
	return m.Migrator.AutoMigrate(dst...)
}

func (m *scriptPostgresMigrator) DropIndex(value interface{}, name string) error {
	if m.dropIndexErr != nil {
		return m.dropIndexErr
	}
	return m.Migrator.DropIndex(value, name)
}

type scriptPostgresDialector struct {
	gorm.Dialector
	mig *scriptPostgresMigrator
}

func (d *scriptPostgresDialector) Name() string { return "postgres" }

func (d *scriptPostgresDialector) Migrator(db *gorm.DB) gorm.Migrator { return d.mig }

// asScriptedPostgres renames the sqlite db's dialect to postgres and takes over AutoMigrate / DropIndex,
// driving the branches of the self-healing retry loop.
func asScriptedPostgres(t *testing.T, db *gorm.DB, script []error, dropIndexErr error) *gorm.DB {
	t.Helper()
	mig := &scriptPostgresMigrator{
		Migrator:          db.Migrator(),
		autoMigrateScript: script,
		dropIndexErr:      dropIndexErr,
	}
	db.Dialector = &scriptPostgresDialector{Dialector: db.Dialector, mig: mig}
	return db
}

func pgConstraintMissingErr() error {
	return fmt.Errorf(`ERROR: constraint "uni_functions_function_id" of relation "functions" does not exist`)
}

// swapConnPool replaces gorm's connection pool with sqlmock's *sql.DB so raw SQL (the pg_constraint
// probe, etc.) hits the mock.
func swapConnPool(db *gorm.DB, sqlDB *sql.DB) {
	db.ConnPool = sqlDB
	if db.Statement != nil {
		db.Statement.ConnPool = sqlDB
	}
}

// migrateModels: first failure hits missing uni_ constraint (self-healable) -> continue,
// second succeeds -> return nil.
func TestMigrateModelsScriptedPostgresLoopRecovers(t *testing.T) {
	db := asScriptedPostgres(t, newMigrationTestDB(t), []error{pgConstraintMissingErr()}, nil)
	require.NoError(t, migrateModels(db, MetaModels()))
}

// migrateModels: an unfixable error returns directly.
func TestMigrateModelsScriptedPostgresLoopUnfixable(t *testing.T) {
	db := asScriptedPostgres(t, newMigrationTestDB(t), []error{errors.New("disk exploded")}, nil)
	err := migrateModels(db, MetaModels())
	require.Error(t, err)
	assert.EqualError(t, err, "disk exploded")
}

// migrateModels: 5 consecutive self-healable failures exhaust the budget, returning lastErr.
func TestMigrateModelsScriptedPostgresLoopExhausted(t *testing.T) {
	script := make([]error, 5)
	for i := range script {
		script[i] = pgConstraintMissingErr()
	}
	db := asScriptedPostgres(t, newMigrationTestDB(t), script, nil)
	err := migrateModels(db, MetaModels())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uni_functions_function_id")
}

// AutoMigrate: first self-healable failure in the postgres main loop -> continue, second success walks full chain.
func TestAutoMigrateScriptedPostgresLoopRecovers(t *testing.T) {
	db := asScriptedPostgres(t, newMigrationTestDB(t), []error{pgConstraintMissingErr()}, nil)
	require.NoError(t, AutoMigrate(db))
}

// AutoMigrate: the postgres main loop returns immediately on an unfixable error.
func TestAutoMigrateScriptedPostgresLoopUnfixable(t *testing.T) {
	db := asScriptedPostgres(t, newMigrationTestDB(t), []error{errors.New("fatal")}, nil)
	err := AutoMigrate(db)
	require.Error(t, err)
	assert.EqualError(t, err, "fatal")
}

// AutoMigrate: the postgres main loop returns lastErr after 5 self-healable failures exhaust the budget.
func TestAutoMigrateScriptedPostgresLoopExhausted(t *testing.T) {
	script := make([]error, 5)
	for i := range script {
		script[i] = pgConstraintMissingErr()
	}
	db := asScriptedPostgres(t, newMigrationTestDB(t), script, nil)
	err := AutoMigrate(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uni_functions_function_id")
}

// Design-debt regression (unreachable AutoMigrate fallback retry removed): loop exhaustion always leaves lastErr
// non-nil; return it directly without a 6th autoMigrateAllModels fallback retry outside the loop. The script
// presets 6 self-healable errors: the first 5 feed the loop exhaustion, the 6th is a sentinel — if the fallback
// retry still existed it would be consumed; the assertion verifies it
// must remain.
func TestAutoMigrateScriptedPostgresLoopExhaustedSkipsFallbackRetry(t *testing.T) {
	script := make([]error, 6)
	for i := range script {
		script[i] = pgConstraintMissingErr()
	}
	db := newMigrationTestDB(t)
	mig := &scriptPostgresMigrator{Migrator: db.Migrator(), autoMigrateScript: script}
	db.Dialector = &scriptPostgresDialector{Dialector: db.Dialector, mig: mig}

	err := AutoMigrate(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uni_functions_function_id")
	assert.Len(t, mig.autoMigrateScript, 1,
		"循环耗尽后必须直接返回 lastErr，禁止第 6 次 AutoMigrate 兜底重试")
}

// AutoMigrate: an enum column-type swap failure (a UNIQUE column can't be DROPPED) returns before entering the
// postgres main loop.
func TestAutoMigrateEnumSwapFailurePropagatesEarly(t *testing.T) {
	db := newMigrationTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE messages (id INTEGER PRIMARY KEY, status TEXT UNIQUE)`).Error)
	err := AutoMigrate(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "drop legacy column messages.status")
}

// AutoMigrate: after the postgres main loop succeeds, migrateFunctionOpenAPIColumns errors
// (generated columns cannot be backfilled).
func TestAutoMigrateScriptedPostgresOpenAPIColumnsError(t *testing.T) {
	db := asScriptedPostgres(t, newMigrationTestDB(t), []error{}, nil)
	require.NoError(t, db.Exec(`
		CREATE TABLE functions (
			id INTEGER PRIMARY KEY,
			open_api_spec TEXT GENERATED ALWAYS AS ('x') VIRTUAL,
			openapi_operation TEXT
		)`).Error)
	err := AutoMigrate(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "backfill open_api_spec")
}

// AutoMigrate: after the postgres main loop succeeds, MigrateTermDictionaryDisplay errors
// (an old column exists but the missing id column causes a scan failure).
func TestAutoMigrateScriptedPostgresTermDictionaryError(t *testing.T) {
	db := asScriptedPostgres(t, newMigrationTestDB(t), []error{}, nil)
	require.NoError(t, db.Exec(`CREATE TABLE term_dictionary (display_zh TEXT, display_en TEXT)`).Error)
	err := AutoMigrate(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "scan legacy term_dictionary rows")
}

// dropLegacyPageUniqueIndexes: postgres DropIndex failure is wrapped and returned.
func TestDropLegacyPageUniqueIndexesScriptedDropIndexError(t *testing.T) {
	db := newMigrationTestDB(t)
	require.NoError(t, db.AutoMigrate(&PageSpec{}))
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX uni_page_specs_page_key ON page_specs (game_id, env, page_key)`).Error)
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX page_specs_page_key_key ON page_specs (game_id, env, page_key)`).Error)

	db = asScriptedPostgres(t, db, nil, errors.New("drop rejected"))
	err := dropLegacyPageUniqueIndexes(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "drop legacy page index uni_page_specs_page_key")
}

// tryRenamePostgresDefaultUniqueConstraint: legacy <table>_<col>_key exists and expected
// uni_<table>_<col> doesn't -> perform RENAME and return true.
func TestTryRenamePostgresLegacyKeySuccess(t *testing.T) {
	db := newMigrationTestDB(t)
	db.Dialector = &fakePostgresDialectorV9{Dialector: db.Dialector}
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	swapConnPool(db, sqlDB)

	constraintQuery := regexp.QuoteMeta("pg_constraint")
	mock.ExpectQuery(constraintQuery).WithArgs("functions", "functions_function_id_key").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(constraintQuery).WithArgs("functions", "uni_functions_function_id").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(regexp.QuoteMeta(`ALTER TABLE "functions" RENAME CONSTRAINT "functions_function_id_key" TO "uni_functions_function_id"`)).
		WillReturnResult(sqlmock.NewResult(0, 0))

	assert.True(t, tryRenamePostgresDefaultUniqueConstraint(db, "functions", "uni_functions_function_id"))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// tryFixPostgresMissingConstraint: rename path succeeds -> return true directly.
func TestTryFixPostgresMissingConstraintRenameSucceeds(t *testing.T) {
	db := newMigrationTestDB(t)
	db.Dialector = &fakePostgresDialectorV9{Dialector: db.Dialector}
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	swapConnPool(db, sqlDB)

	constraintQuery := regexp.QuoteMeta("pg_constraint")
	mock.ExpectQuery(constraintQuery).WithArgs("functions", "functions_function_id_key").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(constraintQuery).WithArgs("functions", "uni_functions_function_id").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(regexp.QuoteMeta(`ALTER TABLE "functions" RENAME CONSTRAINT`)).
		WillReturnResult(sqlmock.NewResult(0, 0))

	assert.True(t, tryFixPostgresMissingConstraint(db, pgConstraintMissingErr()))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// postgresHasConstraint: query succeeds with both exists / not-exists outcomes.
func TestPostgresHasConstraintQuerySucceeds(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	constraintQuery := regexp.QuoteMeta("pg_constraint")
	mock.ExpectQuery(constraintQuery).WithArgs("t", "t_c_key").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(constraintQuery).WithArgs("t", "uni_t_c").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))

	assert.True(t, postgresHasConstraint(sqlDB, "t", "t_c_key"))
	assert.False(t, postgresHasConstraint(sqlDB, "t", "uni_t_c"))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// columnIsInteger: postgres probe succeeds — integer family returns true, others false.
func TestColumnIsIntegerPostgresProbeSucceeds(t *testing.T) {
	db := newMigrationTestDB(t)
	db.Dialector = &fakePostgresDialectorV9{Dialector: db.Dialector}
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	swapConnPool(db, sqlDB)

	probe := regexp.QuoteMeta("information_schema.columns")
	mock.ExpectQuery(probe).WithArgs("t", "num").
		WillReturnRows(sqlmock.NewRows([]string{"data_type"}).AddRow("integer"))
	mock.ExpectQuery(probe).WithArgs("t", "txt").
		WillReturnRows(sqlmock.NewRows([]string{"data_type"}).AddRow("character varying"))

	assert.True(t, columnIsInteger(db, "t", "num"))
	assert.False(t, columnIsInteger(db, "t", "txt"))
	assert.NoError(t, mock.ExpectationsWereMet())
}

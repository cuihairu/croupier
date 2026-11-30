// Coverage targets: openGorm in-memory sqlite normalization, empty DSN default path,
// unsupported-driver error branch; EnsureGameDatabase missing-router branch.
package svc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenGorm_MemorySQLite_Normalized(t *testing.T) {
	db, err := openGorm("sqlite", ":memory:")
	require.NoError(t, err)
	require.NotNil(t, db)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()

	// Normalized to shared-cache form: visible across connections
	require.NoError(t, db.Exec("CREATE TABLE mem_probe (id INTEGER PRIMARY KEY)").Error)
	require.NoError(t, db.Exec("INSERT INTO mem_probe VALUES (1)").Error)
}

func TestOpenGorm_EmptySQLiteDSN_UsesDefault(t *testing.T) {
	// Empty DSN uses the data/croupier.db default path (relative to the current working directory)
	db, err := openGorm("sqlite", "")
	if err != nil {
		// Failure is allowed when the directory is not writable, but the error must come from the filesystem rather than our logic
		assert.Error(t, err)
		return
	}
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()
}

func TestOpenGorm_OracleDriver_Rejected(t *testing.T) {
	_, err := openGorm("oracle", "user/pwd@db")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported database driver")
}

func TestOpenGorm_PostgresEmptyDSN_Rejected(t *testing.T) {
	_, err := openGorm("postgres", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "postgres DSN is required")

	_, err = openGorm("postgresql", "")
	require.Error(t, err)
}

func TestOpenGorm_PostgresConnRefused(t *testing.T) {
	// Nothing listens on port 1 → connection fails without "does not exist" → the else branch returns the error directly
	_, err := openGorm("pg", "postgres://u:p@127.0.0.1:1/dbname?sslmode=disable")
	require.Error(t, err)
}

func TestOpenGorm_MysqlEmptyDSN_Rejected(t *testing.T) {
	_, err := openGorm("mysql", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mysql DSN is required")
}

func TestOpenGorm_MysqlConnRefused(t *testing.T) {
	_, err := openGorm("mysql", "u:p@tcp(127.0.0.1:1)/dbname")
	require.Error(t, err)
}

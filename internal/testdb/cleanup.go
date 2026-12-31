// Package testdb provides database lifecycle helpers for tests.
package testdb

import (
	"testing"

	"gorm.io/gorm"
)

// CloseOnCleanup closes an owned connection pool after all subtests finish.
// Register it immediately after opening the database so the pool is closed
// before t.TempDir removes SQLite files, including on Windows.
func CloseOnCleanup(t testing.TB, db *gorm.DB) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
}

package backupexec

// runbackup_putfail_gap_test.go covers the object-store Put failure branch of
// Executor.RunBackup: when the dump succeeds but the upload fails, the backup
// must be persisted with status=failed and an error must be returned.
//
// Remaining uncovered branches in this package: none (the open failure branch
// is covered in runbackup_openfail_gap_test.go).

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

func TestRunBackup_StorePutFails_I(t *testing.T) {
	m, db := newBackupTestModel(t)
	createBackupRow(t, m, "bk-putfail")

	dir := t.TempDir()
	src := filepath.Join(dir, "game.db")
	writeSQLiteDB(t, src)

	putErr := errors.New("object store unavailable")
	store := newFakeObjStore(putErr)
	e := New("sqlite", src, m, store, "backups/")

	err := e.RunBackup(context.Background(), "bk-putfail", "daily", "full")
	require.ErrorIs(t, err, putErr, "Put failure must propagate")

	// the failure must be persisted: status=failed, ErrorMessage carries the reason,
	// no Location; completed_at is written only on success and stays empty on the
	// failure path.
	var got model.Backup
	require.NoError(t, db.Where("backup_id = ?", "bk-putfail").First(&got).Error)
	assert.Equal(t, "failed", got.Status)
	assert.Empty(t, got.Location)
	assert.Equal(t, int64(0), got.Size)
	assert.Contains(t, got.ErrorMessage, "object store unavailable")
	assert.Nil(t, got.CompletedAt, "failed backup must not be marked completed")
}

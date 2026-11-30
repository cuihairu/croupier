package backupexec

// runbackup_openfail_gap_test.go covers the os.Open failure branch of
// Executor.RunBackup (where executor.go RunBackup opens the dump artifact):
// when the dump succeeds but opening the artifact fails, status=failed must
// be persisted and the error returned. On the normal path the dump has just
// passed CreateTemp/write/Stat, so os.Open on the same temp file has no
// realistic failure mode; the openFile injection seam reaches it (same
// test-double pattern as execCommand).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

func TestRunBackup_OpenDumpFails(t *testing.T) {
	m, db := newBackupTestModel(t)
	createBackupRow(t, m, "bk-openfail")

	dir := t.TempDir()
	src := filepath.Join(dir, "game.db")
	writeSQLiteDB(t, src)

	store := newFakeObjStore(nil)
	e := New("sqlite", src, m, store, "backups/")
	openErr := errors.New("open dump file failed")
	e.openFile = func(name string) (*os.File, error) { return nil, openErr }

	err := e.RunBackup(context.Background(), "bk-openfail", "daily", "full")
	require.ErrorIs(t, err, openErr, "open failure must propagate")

	// An open failure must also persist failed, and the object store must
	// not receive any upload.
	var got model.Backup
	require.NoError(t, db.Where("backup_id = ?", "bk-openfail").First(&got).Error)
	assert.Equal(t, "failed", got.Status)
	assert.Empty(t, got.Location)
	assert.Contains(t, got.ErrorMessage, "open dump file failed")
	assert.Nil(t, got.CompletedAt, "failed backup must not be marked completed")
	assert.Empty(t, store.putKeys, "no object may be uploaded when open fails")
}

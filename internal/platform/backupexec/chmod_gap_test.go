package backupexec

import (
	"context"
	"os"
	"runtime"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunBackup_DumpSHAFailure(t *testing.T) {
	// Windows chmod controls only the read-only attribute; root can bypass
	// Unix permissions. A directory also passes Stat but fails when hashed.
	useDir := runtime.GOOS == "windows" || os.Geteuid() == 0
	var target string
	m, db := newBackupTestModel(t)
	createBackupRow(t, m, "bk-chmod")

	e := New("mysql", "root:root@tcp(127.0.0.1:3306)/none", m, newFakeObjStore(nil), "backups/")
	e.execCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		for _, a := range args {
			const prefix = "--result-file="
			if len(a) > len(prefix) && a[:len(prefix)] == prefix {
				target = a[len(prefix):]
				if useDir {
					require.NoError(t, os.Remove(target))
					require.NoError(t, os.Mkdir(target, 0o700))
				} else {
					require.NoError(t, os.Chmod(target, 0))
				}
			}
		}
		return nil, nil
	}

	err := e.RunBackup(context.Background(), "bk-chmod", "daily", "full")
	var pe *os.PathError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, target, pe.Path)
	if useDir {
		assert.Equal(t, "read", pe.Op)
	} else {
		assert.Equal(t, "open", pe.Op)
		assert.ErrorIs(t, err, os.ErrPermission)
	}
	assert.NoFileExists(t, target)
	assert.NoDirExists(t, target)

	var got model.Backup
	require.NoError(t, db.Where("backup_id = ?", "bk-chmod").First(&got).Error)
	assert.Equal(t, "failed", got.Status)
	assert.Equal(t, err.Error(), got.ErrorMessage)
}

// Coverage: finish warns when the DB update fails, CreateTemp failure
// (unwritable TMPDIR), Stat failure after the dump temp file is removed
// externally mid-dump, dumpSQLite ReadFrom failure when the source is a
// directory, and fileSHA256 WriteTo failure on a directory.
package backupexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// finish: UpdateByBackupID failure → log a warning only; the return path is unaffected.
func TestRunBackup_FinishUpdateFailureWarns_V8(t *testing.T) {
	m, db := newBackupTestModel(t)
	createBackupRow(t, m, "bk-finish-fail")

	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("v8:update_err", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "backups" {
			_ = tx.AddError(errors.New("injected update failure"))
		}
	}))

	// dump stage fails → finish runs the failed update → the Update error is
	// swallowed and turned into a warning.
	e := New("mysql", "garbage", m, newFakeObjStore(nil), "")
	err := e.RunBackup(context.Background(), "bk-finish-fail", "n", "full")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dump failed")
}

// dump: CreateTemp failure (TMPDIR points at a nonexistent directory).
func TestDump_CreateTempFailure_V8(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir")
	t.Setenv("TMPDIR", missing)
	t.Setenv("TMP", missing) // Windows GetTempPath checks TMP before TEMP.
	t.Setenv("TEMP", missing)
	e := New("sqlite", "whatever", nil, nil, "")
	_, _, _, err := e.dump(context.Background(), "bk-tmp-fail")
	require.Error(t, err)
	require.ErrorIs(t, err, os.ErrNotExist)
	var pe *os.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, missing, filepath.Dir(pe.Path))
}

// dump: command succeeds but the output file was removed → Stat fails.
func TestDump_StatFailureAfterCommand_V8(t *testing.T) {
	e := New("mysql", "u:pw@tcp(127.0.0.1:3306)/db", nil, nil, "")
	e.execCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		for _, a := range args {
			if v, ok := stringsCutPrefix(a, "--result-file="); ok {
				// Simulate an external actor deleting the exported file.
				_ = os.Remove(v)
			}
		}
		return nil, nil
	}
	_, _, _, err := e.dump(context.Background(), "bk-stat-fail")
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// dumpSQLite: source path is a directory → ReadFrom fails reading it.
func TestDumpSQLite_SourceIsDir_V8(t *testing.T) {
	e := New("sqlite", t.TempDir(), nil, nil, "")
	_, _, _, err := e.dump(context.Background(), "bk-dir-src")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is a directory")
}

// fileSHA256: path is a directory → WriteTo fails reading it.
func TestFileSHA256_DirWriteToFailure_V8(t *testing.T) {
	dir := t.TempDir()
	_, err := fileSHA256(dir)
	var pe *os.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, "read", pe.Op)
	assert.Equal(t, dir, pe.Path)
}

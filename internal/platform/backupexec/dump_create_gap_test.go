package backupexec

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The os.Create(out) failure branch of dumpPostgres (executor.go:163):
// call the unexported method directly with an out path whose parent directory
// does not exist (valid DSN, the CreateTemp step bypassed), yielding a
// deterministic ENOENT.
func TestDumpPostgres_CreateOutputFileFailure(t *testing.T) {
	e := New("postgres", "host=127.0.0.1 port=5432 user=postgres dbname=demo", nil, nil, "")
	out := filepath.Join(t.TempDir(), "missing-dir", "out.sql")

	err := e.dumpPostgres(context.Background(), out)
	require.ErrorIs(t, err, os.ErrNotExist)
	var pe *os.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, out, pe.Path)
	assert.Equal(t, "open", pe.Op)
}

// The unwritable-output-target branch of dumpSQLite (after AUD-009 this is the
// write-side failure of VACUUM INTO): the source database genuinely exists,
// but the parent directory of out is missing → SQLite cannot open the target
// database → deterministic failure, never leaving behind an artifact where an
// empty database poses as success.
func TestDumpSQLite_OutputTargetUnwritable(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.db")
	writeSQLiteDB(t, src)

	e := New("sqlite", src, nil, nil, "")
	out := filepath.Join(t.TempDir(), "missing-dir", "out.sqlite")

	err := e.dumpSQLite(context.Background(), out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unable to open database")
}

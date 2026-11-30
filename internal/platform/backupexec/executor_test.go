package backupexec

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMySQLDSN(t *testing.T) {
	cases := []struct {
		dsn            string
		host, port, db string
		user, pass     string
	}{
		{"user:pass@tcp(localhost:3306)/mydb?charset=utf8", "localhost", "3306", "mydb", "user", "pass"},
		{"root@tcp(db.internal:3307)/game_demo_prod", "db.internal", "3307", "game_demo_prod", "root", ""},
		{"mysql://u:p@host:3309/dbname", "host", "3309", "dbname", "u", "p"},
	}
	for _, tc := range cases {
		host, port, user, pass, db, err := parseMySQLDSN(tc.dsn)
		require.NoError(t, err, tc.dsn)
		assert.Equal(t, tc.host, host, tc.dsn)
		assert.Equal(t, tc.port, port, tc.dsn)
		assert.Equal(t, tc.user, user, tc.dsn)
		assert.Equal(t, tc.pass, pass, tc.dsn)
		assert.Equal(t, tc.db, db, tc.dsn)
	}
	_, _, _, _, _, err := parseMySQLDSN("garbage")
	assert.Error(t, err)
}

func TestParsePostgresDSN(t *testing.T) {
	// URL form.
	host, port, user, pass, db, err := parsePostgresDSN("postgres://u:pw@pg.internal:5433/croupier_meta?sslmode=disable")
	require.NoError(t, err)
	assert.Equal(t, "pg.internal", host)
	assert.Equal(t, "5433", port)
	assert.Equal(t, "u", user)
	assert.Equal(t, "pw", pass)
	assert.Equal(t, "croupier_meta", db)

	// key=value form.
	host, port, user, _, db, err = parsePostgresDSN("host=localhost user=postgres password=x dbname=croupier port=5433")
	require.NoError(t, err)
	assert.Equal(t, "localhost", host)
	assert.Equal(t, "5433", port)
	assert.Equal(t, "postgres", user)
	assert.Equal(t, "croupier", db)

	// Missing required fields.
	_, _, _, _, _, err = parsePostgresDSN("host=localhost")
	assert.Error(t, err)
}

// writeSQLiteDB creates a real SQLite database (with a demo table) at path and
// returns the row count. VACUUM INTO only works on a valid database file (older
// tests faked the sqlite file with plain text; after the fix this precondition
// must be a real database).
func writeSQLiteDB(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Ping())
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS demo (id INTEGER PRIMARY KEY, name TEXT)")
	require.NoError(t, err)
	n := 3
	for i := 0; i < n; i++ {
		_, err = db.Exec("INSERT INTO demo (name) VALUES (?)", fmt.Sprintf("row-%d", i))
		require.NoError(t, err)
	}
	return n
}

// countSQLiteRows opens the database and counts demo-table rows (restore
// verification: the snapshot must be readable back as a database).
func countSQLiteRows(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM demo").Scan(&n))
	return n
}

// newTestExecutorWithSQLite creates a real SQLite source database and returns
// the executor + source path.
func newTestExecutorWithSQLite(t *testing.T, dsn string) (*Executor, string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src.db")
	writeSQLiteDB(t, src)
	return New("sqlite", src, nil, nil, "backups"), src
}

// TestDumpSQLite_ConcurrentWriterDuringDump: concurrent writes during the dump
// must not break snapshot consistency (VACUUM INTO takes a consistent snapshot
// in a read transaction, and WAL writers do not block it). Asserts the snapshot
// contains at least the rows committed before the dump started, and that it is
// a readable, valid database.
func TestDumpSQLite_ConcurrentWriterDuringDump(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "wal.db")

	writer, err := sql.Open("sqlite", src)
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.Close() })
	_, err = writer.Exec("PRAGMA journal_mode=WAL")
	require.NoError(t, err)
	_, err = writer.Exec("CREATE TABLE demo (id INTEGER PRIMARY KEY, name TEXT)")
	require.NoError(t, err)
	for i := 0; i < 5; i++ {
		_, err = writer.Exec("INSERT INTO demo (name) VALUES (?)", fmt.Sprintf("pre-%d", i))
		require.NoError(t, err)
	}

	e := New("sqlite", src, nil, nil, "backups")
	type dumpRes struct {
		path string
		err  error
	}
	resCh := make(chan dumpRes, 1)
	go func() {
		p, _, _, derr := e.dump(context.Background(), "bk-conc")
		resCh <- dumpRes{path: p, err: derr}
	}()

	// Concurrent writes while the dump is in flight (a WAL writer runs in
	// parallel with the VACUUM INTO read transaction; lock contention yielding
	// SQLITE_BUSY is expected — logged, full success not required).
	for i := 0; i < 20; i++ {
		if _, werr := writer.Exec("INSERT INTO demo (name) VALUES (?)", fmt.Sprintf("conc-%d", i)); werr != nil {
			t.Logf("concurrent insert %d: %v", i, werr)
		}
	}
	res := <-resCh
	require.NoError(t, res.err)
	defer func() { _ = os.Remove(res.path) }()
	assert.GreaterOrEqual(t, countSQLiteRows(t, res.path), 5,
		"快照必须至少包含 dump 开始前已提交的行")
}

func TestDumpSQLite_Snapshot(t *testing.T) {
	e, src := newTestExecutorWithSQLite(t, "")
	defer func() { _ = os.Remove(src) }()

	// Direct dump test: the snapshot is a self-contained database that can be
	// opened and read back in full.
	path, size, checksum, err := e.dump(context.Background(), "bk-test")
	require.NoError(t, err)
	defer func() { _ = os.Remove(path) }()
	assert.Greater(t, size, int64(0))
	assert.Len(t, checksum, 64) // sha256 hex
	assert.Equal(t, 3, countSQLiteRows(t, path))
}

// TestDumpSQLite_WalCommittedRowsIncluded is an AUD-009 regression: in WAL mode
// a committed transaction may not have been checkpointed into the main file
// yet, so copying the main file directly silently drops rows (audit evidence:
// source had 1 row, backup had 0). The snapshot must include those rows. The
// write connection stays open throughout, keeping the -wal frames from being
// checkpointed back into the main file (the shape of a long-lived connection on
// a real server).
func TestDumpSQLite_WalCommittedRowsIncluded(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "wal.db")

	writer, err := sql.Open("sqlite", src)
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.Close() })
	_, err = writer.Exec("PRAGMA journal_mode=WAL")
	require.NoError(t, err)
	_, err = writer.Exec("CREATE TABLE demo (id INTEGER PRIMARY KEY, name TEXT)")
	require.NoError(t, err)
	for i := 0; i < 5; i++ {
		_, err = writer.Exec("INSERT INTO demo (name) VALUES (?)", fmt.Sprintf("row-%d", i))
		require.NoError(t, err)
	}
	// Precondition evidence: the uncheckpointed frames really do live in -wal
	// (the main file does not contain these rows).
	walInfo, err := os.Stat(src + "-wal")
	require.NoError(t, err, "WAL file should exist")
	require.Greater(t, walInfo.Size(), int64(0), "uncheckpointed frames should live in the WAL")

	e := New("sqlite", src, nil, nil, "backups")
	path, _, _, err := e.dump(context.Background(), "bk-wal")
	require.NoError(t, err)
	defer func() { _ = os.Remove(path) }()
	assert.Equal(t, 5, countSQLiteRows(t, path), "快照必须包含 WAL 中已提交的全部行")
}

func TestDumpUnsupportedDriver(t *testing.T) {
	e := New("sqlserver", "whatever", nil, nil, "backups")
	_, _, _, err := e.dump(context.Background(), "bk-x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported backup driver")
}

func TestMySQLCommandArgs_NoShellInjection(t *testing.T) {
	// Verified by injecting execCommand: the password only travels via
	// environment variables, and the arguments never pass through a shell.
	e := New("mysql", "u:secret@tcp(h:3306)/db", nil, nil, "")
	var gotName string
	var gotArgs []string
	e.execCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		gotName, gotArgs = name, args
		// Trigger the --result-file write-out.
		for _, a := range args {
			if v, ok := stringsCutPrefix(a, "--result-file="); ok {
				_ = os.WriteFile(v, []byte("dump"), 0o600)
			}
		}
		return nil, nil
	}
	_, _, _, err := e.dump(context.Background(), "bk-m")
	require.NoError(t, err)
	assert.Equal(t, "mysqldump", gotName)
	joined := fmt.Sprint(gotArgs)
	assert.NotContains(t, joined, "secret") // the password must not appear in the command-line args
}

func stringsCutPrefix(s, p string) (string, bool) {
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):], true
	}
	return "", false
}

func TestObjectKey(t *testing.T) {
	e := New("mysql", "", nil, nil, "backups/")
	assert.Regexp(t, `^backups/\d{8}/full-bk1\.sql$`, e.objectKey("bk1", "full"))

	e2 := New("sqlite", "", nil, nil, "")
	assert.Regexp(t, `^backups/\d{8}/full-bk2\.sqlite$`, e2.objectKey("bk2", "full"))
}

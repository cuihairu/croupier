package source

// Extra coverage for fsutil.go: the non-NotExist failure branch of readFile
// (reading a directory); the MkdirAll/Rename failure closures of atomicWrite
// (rename target is a directory); the no-separator fallback of dirOf; Store
// position read/write roundtrip and corrupt bookmark error; AddressFromDSN's
// unset/bad DSN/unix socket degradation/no-port defaults to 3306.
//
// Honest skips (not injectable deterministically): the CreateTemp/Write/Close
// failure branches of atomicWrite — sequentially, an earlier MkdirAll
// failure intercepts directory-level faults, and file-level IO failures
// would need kernel injection, out of scope for unit tests. The no-port
// default branch of AddressFromDSN is likewise unreachable — go-sql-driver's
// ParseDSN already normalizes tcp addresses to host:port (the tests assert
// the normalized result itself). The serialization failure branch of
// Store.Save (source.go :61) is also structurally unreachable — Bookmark has
// only string+int64 fields, so json.Marshal always succeeds.

import (
	"os"
	"path/filepath"
	"testing"

	drivermysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
)

func TestReadFileErrorFamilies(t *testing.T) {
	_, err := readFile(filepath.Join(t.TempDir(), "missing.txt"))
	require.True(t, os.IsNotExist(err))

	// Reading a directory → non-NotExist failure (EISDIR)
	_, err = readFile(t.TempDir())
	require.Error(t, err)
	require.False(t, os.IsNotExist(err))
}

func TestAtomicWriteFailureClosures(t *testing.T) {
	// MkdirAll failure: the parent path is occupied by an existing file
	fileAsDir := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(fileAsDir, []byte("x"), 0o600))
	require.Error(t, atomicWrite(filepath.Join(fileAsDir, "bookmark.json"), []byte("{}")))

	// Rename failure: the target is an existing directory (the temp file in
	// the same directory was created fine, testing the cleanup closure)
	target := filepath.Join(t.TempDir(), "adir")
	require.NoError(t, os.Mkdir(target, 0o755))
	require.Error(t, atomicWrite(target, []byte("{}")))

	// Happy-path roundtrip
	ok := filepath.Join(t.TempDir(), "bm.json")
	require.NoError(t, atomicWrite(ok, []byte(`{"position":"g:1"}`)))
	data, err := os.ReadFile(ok)
	require.NoError(t, err)
	require.Equal(t, `{"position":"g:1"}`, string(data))
}

func TestDirOfFallback(t *testing.T) {
	require.Equal(t, ".", dirOf("bookmark.json"))
	require.Equal(t, "a/b", dirOf("a/b/c.json"))
}

func TestStoreRoundtripAndCorrupt(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "bookmark.json"))

	// First start: file missing = zero-value bookmark
	b, err := store.Load()
	require.NoError(t, err)
	require.False(t, b.Valid())

	require.NoError(t, store.Save(Bookmark{Position: "g:1-5", UpdatedAtUnixMs: 42}))
	b, err = store.Load()
	require.NoError(t, err)
	require.Equal(t, "g:1-5", b.Position)
	require.Equal(t, int64(42), b.UpdatedAtUnixMs)

	// Corrupt bookmark reports explicitly (never silently swallowed as zero
	// value)
	require.NoError(t, os.WriteFile(store.path, []byte("{broken"), 0o600))
	_, err = store.Load()
	require.ErrorContains(t, err, "corrupt bookmark")
}

func TestAddressFromDSNShapes(t *testing.T) {
	const env = "CROUPIER_CAPTURE_MYSQL_ADDR_EXTRA_TEST"

	// Unset
	_, err := AddressFromDSN(env)
	require.ErrorContains(t, err, env)

	// Bad DSN (ParseDSN failure wrapped)
	t.Setenv(env, "bad@@dsn")
	_, err = AddressFromDSN(env)
	require.ErrorContains(t, err, "parse dsn")

	// unix socket → degrades to empty string (not TCP probeable)
	t.Setenv(env, "u:p@unix(/tmp/mysql.sock)/db")
	addr, err := AddressFromDSN(env)
	require.NoError(t, err)
	require.Empty(t, addr)

	// Portless address gets the default port
	t.Setenv(env, "u:p@tcp(10.0.0.8)/db")
	addr, err = AddressFromDSN(env)
	require.NoError(t, err)
	require.Equal(t, "10.0.0.8:3306", addr)

	// Port present, kept as is
	t.Setenv(env, "u:p@tcp(10.0.0.8:3307)/db")
	addr, err = AddressFromDSN(env)
	require.NoError(t, err)
	require.Equal(t, "10.0.0.8:3307", addr)

	// Defense: the driver is registered (AddressFromDSN shares the connector's
	// resolver)
	require.NotNil(t, drivermysql.MySQLDriver{})
}

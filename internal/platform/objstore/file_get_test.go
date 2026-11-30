package objstore

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFileStore_Get_RoundTrip verifies that the Get read path returns the
// original content written by Put.
func TestFileStore_Get_RoundTrip(t *testing.T) {
	st := newFileStore(t)
	ctx := context.Background()
	payload := []byte("SELECT 1;\n-- file round-trip\n")

	require.NoError(t, st.Put(ctx, "backups/demo.sql", strings.NewReader(string(payload)), int64(len(payload)), "application/sql"))

	r, err := st.Get(ctx, "backups/demo.sql")
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, payload, got)
}

// TestFileStore_Get_NotFound verifies that a missing object returns an error
// wrapping os.ErrNotExist.
func TestFileStore_Get_NotFound(t *testing.T) {
	st := newFileStore(t)
	_, err := st.Get(context.Background(), "missing.sql")
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err), "expected os.ErrNotExist, got %v", err)
}

// TestFileStore_Get_PathTraversalNeutralized verifies that Get passes through
// the same path gate as Put/Delete: sanitizeKey resolves ".." segments back
// inside the base directory (../../etc/passwd → etc/passwd), so the real
// /etc/passwd on the system is never read. If traversal took effect, os.Open
// would succeed on the real file; here it must fail as not-exist.
func TestFileStore_Get_PathTraversalNeutralized(t *testing.T) {
	st := newFileStore(t)
	_, err := st.Get(context.Background(), "../../etc/passwd")
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err), "traversal key must resolve inside base (not-exist), got %v", err)
}

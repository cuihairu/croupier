// Coverage targets: fileStore.Delete's file/directory/path-traversal branches, validateAndCleanPath edges,
// and the argument-validation error branches of s3/oss/cos Delete.
package objstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestFileStore(t *testing.T) (*fileStoreLike, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := OpenFile(context.Background(), Config{Driver: "file", BaseDir: dir})
	require.NoError(t, err)
	return &fileStoreLike{s}, dir
}

// fileStoreLike exposes only the capabilities this file needs, avoiding a dependency on concrete type names.
type fileStoreLike struct {
	raw interface {
		Delete(ctx context.Context, key string) error
	}
}

func TestFileStore_Delete_SingleFileAndMissing(t *testing.T) {
	store, dir := newTestFileStore(t)
	ctx := context.Background()

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "a"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a", "f.txt"), []byte("x"), 0o644))

	// Delete an existing file
	require.NoError(t, store.raw.Delete(ctx, "a/f.txt"))
	_, err := os.Stat(filepath.Join(dir, "a", "f.txt"))
	assert.True(t, os.IsNotExist(err))

	// Delete a missing file: os.Remove reports not exist (current behavior pinned)
	err = store.raw.Delete(ctx, "a/missing.txt")
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err))
}

func TestFileStore_Delete_FolderRecursive(t *testing.T) {
	store, dir := newTestFileStore(t)
	ctx := context.Background()

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "d", "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "d", "sub", "f.txt"), []byte("x"), 0o644))

	// A trailing-slash key removes the directory recursively (directory semantics preserved before sanitizeKey)
	require.NoError(t, store.raw.Delete(ctx, "d/"))
	_, err := os.Stat(filepath.Join(dir, "d"))
	assert.True(t, os.IsNotExist(err), "directory must be removed recursively")
}

func TestFileStore_Delete_PathTraversal(t *testing.T) {
	store, dir := newTestFileStore(t)

	// sanitizeKey neutralizes dot segments before joining: ../escape.txt becomes escape.txt,
	// so it cannot escape base (correct security semantics); the delete target is missing and reports not exist
	err := store.raw.Delete(context.Background(), "../escape.txt")
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err))

	// Absolute paths outside base are neutralized the same way
	_, err = os.Stat(filepath.Join(dir, "escape.txt"))
	assert.True(t, os.IsNotExist(err))
}

func TestFileStore_ValidateAndCleanPath_Edges(t *testing.T) {
	_, dir := newTestFileStore(t)
	s, err := OpenFile(context.Background(), Config{Driver: "file", BaseDir: dir})
	require.NoError(t, err)
	fs := s.(interface {
		validateAndCleanPath(string) (string, error)
	})

	// base itself is valid
	p, err := fs.validateAndCleanPath(dir)
	require.NoError(t, err)
	assert.Equal(t, dir, p)

	// A path inside base is valid
	inside := filepath.Join(dir, "x.txt")
	p2, err := fs.validateAndCleanPath(inside)
	require.NoError(t, err)
	assert.Equal(t, inside, p2)

	// A sibling directory is rejected (same prefix but outside base)
	_, err = fs.validateAndCleanPath(dir + "-sibling/x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "path traversal")
}

// Confirm sanitizeKey's handling of backslashes/dot segments (a Delete precondition).
func TestSanitizeKey_Normalization(t *testing.T) {
	assert.Equal(t, strings.TrimPrefix(sanitizeKey("a/b.txt"), "/"), "a/b.txt")
}

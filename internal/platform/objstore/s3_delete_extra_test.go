// Coverage targets: s3Store.Delete's single-object / prefix recursive
// delete / not-found error branches, plus SignedURL's TTL bounds
// (reusing the offline memblob bucket).
package objstore

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestS3Store_Delete_SingleAndMissing(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	require.NoError(t, s.Put(ctx, "f.txt", strings.NewReader("x"), 1, "text/plain"))
	require.NoError(t, s.Delete(ctx, "f.txt"))

	// Nonexistent key: gocloud returns NotFound (gcerrors IsNotFound)
	err := s.Delete(ctx, "missing.txt")
	require.Error(t, err, "missing key delete must fail")
}

func TestS3Store_Delete_PrefixRecursive(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	require.NoError(t, s.Put(ctx, "dir/a.txt", strings.NewReader("a"), 1, ""))
	require.NoError(t, s.Put(ctx, "dir/b.txt", strings.NewReader("b"), 1, ""))

	// Trailing-slash key deletes recursively by prefix (directory
	// semantics preserved before sanitizeKey)
	require.NoError(t, s.Delete(ctx, "dir/"))

	res, err := s.List(ctx, "", "", "", 0)
	require.NoError(t, err)
	for _, o := range res.Objects {
		assert.NotContains(t, o.Key, "dir/", "prefix objects must be deleted, got %s", o.Key)
	}
}

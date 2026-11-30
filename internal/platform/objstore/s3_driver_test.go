package objstore

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/memblob"
)

// newMemS3Store builds an s3Store backed by a memblob in-memory bucket for offline testing of S3 driver logic.
func newMemS3Store(t *testing.T) *s3Store {
	t.Helper()
	bk, err := blob.OpenBucket(context.Background(), "mem://")
	require.NoError(t, err)
	t.Cleanup(func() { _ = bk.Close() })
	return &s3Store{bk: bk, ttl: 15 * time.Minute}
}

func TestS3Store_PutNestedCreatesDirMarkers(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	require.NoError(t, s.Put(ctx, "a/b/c.txt", strings.NewReader("hello"), 5, "text/plain"))

	res, err := s.List(ctx, "", "", "", 0)
	require.NoError(t, err)
	keys := make([]string, 0, len(res.Objects))
	for _, o := range res.Objects {
		keys = append(keys, o.Key)
	}
	assert.ElementsMatch(t, []string{"a/", "a/b/", "a/b/c.txt"}, keys)

	var target *ObjectInfo
	for i := range res.Objects {
		if res.Objects[i].Key == "a/b/c.txt" {
			target = &res.Objects[i]
		}
	}
	require.NotNil(t, target)
	assert.Equal(t, int64(5), target.Size)
}

func TestS3Store_PutRootKey(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	require.NoError(t, s.Put(ctx, "root.txt", strings.NewReader("data"), 4, ""))
	res, err := s.List(ctx, "", "", "", 0)
	require.NoError(t, err)
	require.Len(t, res.Objects, 1)
	assert.Equal(t, "root.txt", res.Objects[0].Key)
}

func TestS3Store_SignedURL_PublicURL(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)
	s.publicURL = "https://cdn.example.com/"

	u, err := s.SignedURL(ctx, "path/file.txt", "GET", 0)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example.com/path/file.txt", u)
}

func TestS3Store_SignedURL_NotSupportedByMemblob(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	_, err := s.SignedURL(ctx, "file.txt", "GET", time.Minute)
	require.Error(t, err)
}

func TestS3Store_DeleteSingleObject(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	require.NoError(t, s.Put(ctx, "file.txt", strings.NewReader("x"), 1, ""))
	require.NoError(t, s.Delete(ctx, "file.txt"))

	res, err := s.List(ctx, "", "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, res.Objects)
}

// TestS3Store_DeleteFolderKeySanitized documents the current behavior:
// sanitizeKey strips the trailing slash, so Delete("dir/") actually deletes
// the object "dir" (not a recursive prefix deletion).
// Trailing-slash keys go through recursive prefix deletion (historically
// sanitizeKey ate the trailing slash and yielded NotFound; fixed).
func TestS3Store_DeleteFolderKeySanitized(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	require.NoError(t, s.CreatePrefix(ctx, "dir"))
	require.NoError(t, s.Put(ctx, "dir/f1.txt", strings.NewReader("1"), 1, ""))

	require.NoError(t, s.Delete(ctx, "dir/"))

	res, err := s.List(ctx, "", "", "", 0)
	require.NoError(t, err)
	for _, o := range res.Objects {
		assert.NotContains(t, o.Key, "dir/", "prefix must be deleted, got %s", o.Key)
	}
}

func TestS3Store_ListDelimiter(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)
	require.NoError(t, s.Put(ctx, "a/one.txt", strings.NewReader("1"), 1, ""))
	require.NoError(t, s.Put(ctx, "a/two.txt", strings.NewReader("2"), 1, ""))
	require.NoError(t, s.Put(ctx, "top.txt", strings.NewReader("3"), 1, ""))

	res, err := s.List(ctx, "", "", "/", 0)
	require.NoError(t, err)
	assert.Contains(t, res.Prefixes, "a/")
	assert.Len(t, res.Objects, 1)
	assert.Equal(t, "top.txt", res.Objects[0].Key)
}

func TestS3Store_ListMarkerAndLimit(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)
	for _, k := range []string{"f1.txt", "f2.txt", "f3.txt"} {
		require.NoError(t, s.Put(ctx, k, strings.NewReader("x"), 1, ""))
	}

	res, err := s.List(ctx, "", "f1.txt", "", 1)
	require.NoError(t, err)
	require.Len(t, res.Objects, 1)
	assert.Equal(t, "f2.txt", res.Objects[0].Key)
	assert.True(t, res.IsTruncated)
	assert.Equal(t, "f2.txt", res.NextMarker)
}

func TestS3Store_RenamePrefix(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)
	// Write raw objects directly (bypassing Put's directory-marker logic) to test the rename move itself
	for _, k := range []string{"old/1.txt", "old/2.txt"} {
		w, err := s.bk.NewWriter(ctx, k, nil)
		require.NoError(t, err)
		_, err = w.Write([]byte("data"))
		require.NoError(t, err)
		require.NoError(t, w.Close())
	}

	require.NoError(t, s.RenamePrefix(ctx, "old", "new"))

	res, err := s.List(ctx, "new/", "", "", 0)
	require.NoError(t, err)
	keys := make([]string, 0, len(res.Objects))
	for _, o := range res.Objects {
		keys = append(keys, o.Key)
	}
	assert.ElementsMatch(t, []string{"new/1.txt", "new/2.txt"}, keys)

	oldRes, err := s.List(ctx, "old/", "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, oldRes.Objects)
}

func TestOpenS3_DefaultTTLAndFastFailure(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")

	st, err := OpenS3(context.Background(), Config{
		Bucket:   "bkt",
		Region:   "us-east-1",
		Endpoint: "http://127.0.0.1:1", // unreachable endpoint to trigger fast failure
	})
	require.NoError(t, err)
	s, ok := st.(*s3Store)
	require.True(t, ok)
	assert.Equal(t, 15*time.Minute, s.ttl)

	err = s.Put(context.Background(), "k", strings.NewReader("v"), 1, "")
	require.Error(t, err)
}

func TestOpenS3_TTLFromConfig(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")

	st, err := OpenS3(context.Background(), Config{
		Bucket:       "bkt",
		Region:       "us-east-1",
		Endpoint:     "http://127.0.0.1:1",
		SignedURLTTL: 5 * time.Minute,
	})
	require.NoError(t, err)
	s, ok := st.(*s3Store)
	require.True(t, ok)
	assert.Equal(t, 5*time.Minute, s.ttl)
}

func TestS3Store_PutReaderError(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)

	err := s.Put(ctx, "bad.txt", &failingReadSeeker{err: errors.New("boom")}, 1, "")
	require.Error(t, err)
}

// failingReadSeeker is a ReadSeeker that always fails, used to cover the read-error branch.
type failingReadSeeker struct {
	err error
}

func (f *failingReadSeeker) Read([]byte) (int, error)       { return 0, f.err }
func (f *failingReadSeeker) Seek(int64, int) (int64, error) { return 0, nil }

// TestS3Store_Get_RoundTrip verifies the Get read path (memblob in-memory bucket) returns exactly what Put wrote.
func TestS3Store_Get_RoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newMemS3Store(t)
	payload := []byte("SELECT 1;\n-- s3 round-trip\n")

	require.NoError(t, s.Put(ctx, "backups/demo.sql", strings.NewReader(string(payload)), int64(len(payload)), "application/sql"))

	r, err := s.Get(ctx, "backups/demo.sql")
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, payload, got)
}

// TestS3Store_Get_NotFound verifies that Get returns an error for a nonexistent object.
func TestS3Store_Get_NotFound(t *testing.T) {
	s := newMemS3Store(t)
	_, err := s.Get(context.Background(), "missing.sql")
	require.Error(t, err)
}

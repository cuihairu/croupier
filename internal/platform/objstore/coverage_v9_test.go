// Coverage targets: s3Store error branches (closed bucket / fileblob
// permissions), OpenS3 open failure, fileStore base="/" path traversal branches
// and List Rel error, OpenOSS open failure, OSS List delimiter option, COS
// SignedURL empty key and default TTL branches.
package objstore

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"
	"gocloud.dev/blob/fileblob"
	_ "gocloud.dev/blob/memblob"
)

// newClosedS3StoreV9 returns an s3Store whose underlying bucket is closed, so
// all driver operations fail.
func newClosedS3StoreV9(t *testing.T) *s3Store {
	t.Helper()
	bk, err := blob.OpenBucket(context.Background(), "mem://")
	require.NoError(t, err)
	require.NoError(t, bk.Close())
	return &s3Store{bk: bk, ttl: 15 * time.Minute}
}

func TestS3StoreClosedBucketErrorsV9(t *testing.T) {
	ctx := context.Background()
	s := newClosedS3StoreV9(t)

	require.Error(t, s.Put(ctx, "a.txt", strings.NewReader("x"), 1, ""))
	_, err := s.List(ctx, "", "", "", 0)
	require.Error(t, err)
	require.Error(t, s.Delete(ctx, "dir/"))
	require.Error(t, s.CreatePrefix(ctx, "p"))
	require.Error(t, s.RenamePrefix(ctx, "old", "new"))

	// expiry<=0 falls back to the default TTL branch (memblob does not support
	// signing, so this still ultimately errors)
	_, err = s.SignedURL(ctx, "k.txt", "GET", 0)
	require.Error(t, err)
}

func TestOpenS3InvalidBucketNameV9(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")

	_, err := OpenS3(context.Background(), Config{
		Bucket:   "bad bucket",
		Region:   "us-east-1",
		Endpoint: "http://127.0.0.1:1",
	})
	require.Error(t, err)
}

// newFileBlobS3StoreV9 constructs a fileblob-backed s3Store for injecting
// permission-related errors.
func newFileBlobS3StoreV9(t *testing.T) (*s3Store, string) {
	t.Helper()
	root := t.TempDir()
	bk, err := fileblob.OpenBucket(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = bk.Close() })
	return &s3Store{bk: bk, ttl: 15 * time.Minute}, root
}

func TestS3StoreDeletePrefixDeleteFailureV9(t *testing.T) {
	s, root := newFileBlobS3StoreV9(t)
	oldDir := filepath.Join(root, "old")
	require.NoError(t, os.MkdirAll(oldDir, 0o755))
	src := filepath.Join(oldDir, "1.txt")
	require.NoError(t, os.WriteFile(src, []byte("data"), 0o644))

	// Listing must succeed but deleting this object must fail.
	switch {
	case runtime.GOOS == "windows":
		// Go opens files without FILE_SHARE_DELETE.
		f, err := os.Open(src)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, f.Close()) })
	case os.Geteuid() == 0:
		// Root bypasses chmod. Block deletion of fileblob's metadata instead.
		src += ".attrs"
		require.NoError(t, os.MkdirAll(filepath.Join(src, "child"), 0o755))
	default:
		require.NoError(t, os.Chmod(oldDir, 0o555))
		t.Cleanup(func() { _ = os.Chmod(oldDir, 0o755) })
	}

	err := s.Delete(context.Background(), "old/")
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	require.Equal(t, "remove", pathErr.Op)
	require.Equal(t, src, pathErr.Path)
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		require.ErrorIs(t, err, os.ErrPermission)
	}
}

func TestS3StoreRenamePrefixReadFailureV9(t *testing.T) {
	s, root := newFileBlobS3StoreV9(t)
	src := filepath.Join(root, "old", "1.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(src), 0o755))
	require.NoError(t, os.WriteFile(src, []byte("data"), 0o644))

	// List can enumerate the object, but NewReader cannot open it.
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		// chmod cannot deny reads here. fileblob reads the sidecar on open.
		require.NoError(t, os.WriteFile(src+".attrs", []byte("{invalid"), 0o644))
	} else {
		require.NoError(t, os.Chmod(src, 0o000))
		t.Cleanup(func() { _ = os.Chmod(src, 0o644) })
	}

	err := s.RenamePrefix(context.Background(), "old", "new")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to read object")
}

func TestS3StoreRenamePrefixWriteFailureV9(t *testing.T) {
	s, root := newFileBlobS3StoreV9(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "old"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "old", "1.txt"), []byte("data"), 0o644))

	// Block creation of the destination directory so NewWriter fails.
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		require.NoError(t, os.WriteFile(filepath.Join(root, "new"), []byte("block"), 0o644))
	} else {
		require.NoError(t, os.Chmod(root, 0o555))
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	}

	err := s.RenamePrefix(context.Background(), "old", "new")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to create writer")
}

func TestS3StoreRenamePrefixCloseFailureV9(t *testing.T) {
	s, root := newFileBlobS3StoreV9(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "old"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "old", "1.txt"), []byte("data"), 0o644))

	// Canceled ctx: fileblob Writer.Close checks ctx and reports an error
	cctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := s.RenamePrefix(cctx, "old", "new")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to write object")
}

func TestFileStoreRootBaseTraversalV9(t *testing.T) {
	st, err := OpenFile(context.Background(), Config{BaseDir: "/"})
	require.NoError(t, err)
	ctx := context.Background()

	require.Error(t, st.Put(ctx, "zz-put.txt", strings.NewReader("x"), 1, ""))
	require.Error(t, st.Delete(ctx, "zz-file.txt"))
	require.Error(t, st.Delete(ctx, "zz-dir/"))
	_, err = st.List(ctx, "zz-prefix", "", "", 0)
	require.Error(t, err)
	require.Error(t, st.CreatePrefix(ctx, "zz-prefix"))

	// Old prefix fails validation
	err = st.RenamePrefix(ctx, "zz-old", "zz-new")
	require.Error(t, err)
	require.Contains(t, err.Error(), "path traversal detected")

	// Empty old prefix (equal to the base itself) passes validation; the new
	// prefix fails validation
	err = st.RenamePrefix(ctx, "", "zz-new")
	require.Error(t, err)
	require.Contains(t, err.Error(), "path traversal detected")
}

func TestFileStoreListRelativeBaseRelErrorV9(t *testing.T) {
	rel := "filestore_relbase_v9"
	require.NoError(t, os.MkdirAll(rel, 0o755))
	t.Cleanup(func() { _ = os.RemoveAll(rel) })
	require.NoError(t, os.WriteFile(filepath.Join(rel, "f.txt"), []byte("x"), 0o644))

	// Relative base + absolute walk path: filepath.Rel fails
	s := &fileStore{base: rel}
	_, err := s.List(context.Background(), "", "", "", 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Rel:")
}

func TestOpenOSSInvalidEndpointAndBucketV9(t *testing.T) {
	_, err := OpenOSS(context.Background(), Config{
		Endpoint:  "http://a b",
		AccessKey: "ak",
		SecretKey: "sk",
		Bucket:    "bkt",
	})
	require.Error(t, err)

	_, err = OpenOSS(context.Background(), Config{
		Endpoint:  "http://oss.example.com",
		AccessKey: "ak",
		SecretKey: "sk",
		Bucket:    "UP",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "bucket name")
}

func TestOSSStoreListDelimiterOptionV9(t *testing.T) {
	st, f := newOSSStore(t)
	f.mu.Lock()
	f.objects["dir/a.txt"] = ""
	f.mu.Unlock()

	res, err := st.List(context.Background(), "dir/", "", "/", 10)
	require.NoError(t, err)
	require.Len(t, res.Objects, 1)
	require.Contains(t, res.Prefixes, "dir/sub/")
}

func TestCOSStoreSignedURLEmptyKeyV9(t *testing.T) {
	f := newFakeCOSServer(t)
	st, err := OpenCOS(context.Background(), Config{
		Endpoint:  f.srv.URL,
		AccessKey: "ak",
		SecretKey: "sk",
		Bucket:    "test-bucket",
	})
	require.NoError(t, err)

	// expiry<=0 falls back to the default TTL, and an empty key makes
	// GetPresignedURL fail
	_, err = st.SignedURL(context.Background(), "", "GET", 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "object key is empty")
}

package objstore

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cos "github.com/tencentyun/cos-go-sdk-v5"
)

// fakeCOSServer is a minimal fake COS HTTP server covering the endpoints
// used by cosStore.
type fakeCOSServer struct {
	t       *testing.T
	mu      sync.Mutex
	objects map[string]string // key -> contentType
	bodies  map[string][]byte // key -> content (used by the GET read path)
	failOps map[string]bool   // "PUT"|"DELETE"|"LIST"|"COPY"|"GET"
	srv     *httptest.Server
	copied  [][2]string // records of copy (src,dst)
}

func newFakeCOSServer(t *testing.T) *fakeCOSServer {
	t.Helper()
	f := &fakeCOSServer{
		t:       t,
		objects: map[string]string{},
		bodies:  map[string][]byte{},
		failOps: map[string]bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { f.handle(w, r) })
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCOSServer) key(r *http.Request) string {
	p := strings.Trim(r.URL.Path, "/")
	p = strings.TrimPrefix(p, "test-bucket/")
	return p
}

func (f *fakeCOSServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.key(r)

	// bucket-level List (GET on the root path, no concrete object key)
	if r.Method == http.MethodGet && (key == "" || strings.HasSuffix(key, "/")) && !strings.Contains(r.URL.Path, ".") {
		if f.failOps["LIST"] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.writeList(w, r.URL.Query().Get("prefix"))
		return
	}

	switch r.Method {
	case http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		if f.failOps["PUT"] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if src := r.Header.Get("x-cos-copy-source"); src != "" {
			if f.failOps["COPY"] {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			f.copied = append(f.copied, [2]string{src, key})
			srcKey := strings.TrimPrefix(src, "/")
			f.objects[key] = f.objects[srcKey]
			f.bodies[key] = f.bodies[srcKey]
			_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><CopyObjectResult><ETag>abc</ETag><LastModified>2024-01-01T07:23:42.000Z</LastModified></CopyObjectResult>`)
			return
		}
		f.objects[key] = r.Header.Get("Content-Type")
		f.bodies[key] = data
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		if f.failOps["GET"] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if data, ok := f.bodies[key]; ok {
			w.Header().Set("Content-Type", f.objects[key])
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case http.MethodDelete:
		if f.failOps["DELETE"] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		delete(f.objects, key)
		delete(f.bodies, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeCOSServer) writeList(w http.ResponseWriter, prefix string) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult>`)
	fmt.Fprintf(&b, "<Name>test-bucket</Name><Prefix>%s</Prefix><MaxKeys>1000</MaxKeys>", prefix)
	truncated := strings.HasPrefix(prefix, "trunc/")
	if truncated {
		b.WriteString("<IsTruncated>true</IsTruncated><NextMarker>next-marker</NextMarker>")
	} else {
		b.WriteString("<IsTruncated>false</IsTruncated>")
	}
	keys := make([]string, 0, len(f.objects))
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		lastMod := "2024-01-01T00:00:00Z"
		if k == "badtime.txt" {
			lastMod = "not-a-timestamp" // triggers the time-parse failure branch
		}
		fmt.Fprintf(&b, "<Contents><Key>%s</Key><LastModified>%s</LastModified><ETag>&quot;etag-%s&quot;</ETag><Size>4</Size></Contents>", k, lastMod, k)
	}
	if strings.HasPrefix(prefix, "dir/") {
		b.WriteString("<CommonPrefixes><Prefix>dir/sub/</Prefix></CommonPrefixes>")
	}
	b.WriteString("</ListBucketResult>")
	_, _ = w.Write([]byte(b.String()))
}

func newCOSStore(t *testing.T) (Store, *fakeCOSServer) {
	t.Helper()
	f := newFakeCOSServer(t)
	st, err := OpenCOS(context.Background(), Config{
		Endpoint:  f.srv.URL,
		AccessKey: "ak",
		SecretKey: "sk",
		Bucket:    "test-bucket",
	})
	require.NoError(t, err)
	// The fake server returns no CRC headers, so disable the SDK's CRC64 check
	cs, ok := st.(*cosStore)
	require.True(t, ok)
	cs.cli.Conf.EnableCRC = false
	return st, f
}

func TestOpenCOS_ConfigBranches(t *testing.T) {
	t.Run("invalid endpoint url", func(t *testing.T) {
		_, err := OpenCOS(context.Background(), Config{Endpoint: "://bad-url", Bucket: "b"})
		require.Error(t, err)
	})
	t.Run("region required when endpoint empty", func(t *testing.T) {
		_, err := OpenCOS(context.Background(), Config{Bucket: "b"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "region required")
	})
	t.Run("region based url", func(t *testing.T) {
		st, err := OpenCOS(context.Background(), Config{
			Bucket:    "mybucket",
			Region:    "ap-guangzhou",
			AccessKey: "ak",
			SecretKey: "sk",
		})
		require.NoError(t, err)
		cs, ok := st.(*cosStore)
		require.True(t, ok)
		assert.Equal(t, 15*time.Minute, cs.ttl)
		assert.Equal(t, "https://mybucket.cos.ap-guangzhou.myqcloud.com", cs.cli.BaseURL.BucketURL.String())
	})
	t.Run("custom ttl", func(t *testing.T) {
		st, err := OpenCOS(context.Background(), Config{
			Bucket:       "mybucket",
			Region:       "ap-guangzhou",
			SignedURLTTL: 5 * time.Minute,
		})
		require.NoError(t, err)
		cs, ok := st.(*cosStore)
		require.True(t, ok)
		assert.Equal(t, 5*time.Minute, cs.ttl)
	})
}

func TestCOSStore_PutAndError(t *testing.T) {
	st, f := newCOSStore(t)
	ctx := context.Background()

	require.NoError(t, st.Put(ctx, "dir/a.txt", strings.NewReader("data"), 4, "text/plain"))
	f.mu.Lock()
	ct := f.objects["dir/a.txt"]
	f.mu.Unlock()
	assert.Equal(t, "text/plain", ct)

	f.failOps["PUT"] = true
	require.Error(t, st.Put(ctx, "x.txt", strings.NewReader("d"), 1, ""))
}

func TestCOSStore_SignedURL(t *testing.T) {
	st, _ := newCOSStore(t)
	ctx := context.Background()

	for _, m := range []string{"GET", "PUT", "DELETE", "HEAD", ""} {
		u, err := st.SignedURL(ctx, "obj.txt", m, time.Hour)
		require.NoError(t, err)
		assert.Contains(t, u, "obj.txt")
		assert.Contains(t, u, "q-sign-algorithm=")
	}
}

func TestCOSStore_SignedURL_PublicURLAndDefaultTTL(t *testing.T) {
	f := newFakeCOSServer(t)
	st, err := OpenCOS(context.Background(), Config{
		Endpoint:  f.srv.URL,
		AccessKey: "ak",
		SecretKey: "sk",
		Bucket:    "test-bucket",
		PublicURL: "https://cdn.example.com/",
	})
	require.NoError(t, err)

	u, err := st.SignedURL(context.Background(), "k.txt", "GET", 0)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example.com/k.txt", u)
}

// TestCOSStore_Delete documents current behavior: after sanitizeKey strips
// the trailing slash, Delete("dir/") degenerates into deleting the single
// object "dir" and does not recursively delete the prefix.
func TestCOSStore_Delete(t *testing.T) {
	st, f := newCOSStore(t)
	ctx := context.Background()
	require.NoError(t, st.Put(ctx, "dir/a.txt", strings.NewReader("d"), 1, ""))
	require.NoError(t, st.Put(ctx, "dir/b.txt", strings.NewReader("d"), 1, ""))

	require.NoError(t, st.Delete(ctx, "dir/"))
	f.mu.Lock()
	count := 0
	for k := range f.objects {
		if strings.HasPrefix(k, "dir/") {
			count++
		}
	}
	f.mu.Unlock()
	assert.Equal(t, 2, count, "prefix objects should remain (folder branch unreachable)")

	require.NoError(t, st.Delete(ctx, "dir/a.txt"))
	f.mu.Lock()
	_, exists := f.objects["dir/a.txt"]
	f.mu.Unlock()
	assert.False(t, exists)

	f.failOps["DELETE"] = true
	require.Error(t, st.Delete(ctx, "x.txt"))
}

func TestCOSStore_List(t *testing.T) {
	st, f := newCOSStore(t)
	ctx := context.Background()
	f.mu.Lock()
	f.objects["dir/a.txt"] = ""
	f.objects["dir/b.txt"] = ""
	f.objects["badtime.txt"] = ""
	f.mu.Unlock()

	res, err := st.List(ctx, "dir/", "", "", 0)
	require.NoError(t, err)
	assert.Len(t, res.Objects, 2)
	assert.Equal(t, int64(4), res.Objects[0].Size)
	assert.Equal(t, "etag-dir/a.txt", res.Objects[0].ETag)
	assert.False(t, res.IsTruncated)
	assert.Contains(t, res.Prefixes, "dir/sub/")

	// badtime.txt's time-parse failure is skipped
	resAll, err := st.List(ctx, "", "", "", 0)
	require.NoError(t, err)
	for _, o := range resAll.Objects {
		assert.NotEqual(t, "badtime.txt", o.Key)
	}

	resT, err := st.List(ctx, "trunc/", "", "", 0)
	require.NoError(t, err)
	assert.True(t, resT.IsTruncated)
	assert.Equal(t, "next-marker", resT.NextMarker)

	f.failOps["LIST"] = true
	_, err = st.List(ctx, "", "", "", 0)
	require.Error(t, err)
}

func TestCOSStore_CreatePrefixAndError(t *testing.T) {
	st, f := newCOSStore(t)
	ctx := context.Background()

	require.NoError(t, st.CreatePrefix(ctx, "folder"))

	f.failOps["PUT"] = true
	require.Error(t, st.CreatePrefix(ctx, "folder2"))
}

// TestCOSStore_RenamePrefix note: the product code passes the target and
// source arguments of Object.Copy(ctx, name, sourceURL) swapped (oldKey as
// name, newKey as source), which semantically copies from new back to old.
// This test only verifies the copy+delete flow works end to end; the
// argument-order issue is filed separately as a bug.
func TestCOSStore_RenamePrefix(t *testing.T) {
	st, f := newCOSStore(t)
	ctx := context.Background()
	f.mu.Lock()
	f.objects["old/1.txt"] = ""
	f.objects["new/1.txt"] = ""
	f.mu.Unlock()

	require.NoError(t, st.RenamePrefix(ctx, "old", "new"))
	require.NotEmpty(t, f.copied)
}

func TestCOSStore_RenamePrefixErrors(t *testing.T) {
	t.Run("list error", func(t *testing.T) {
		st, f := newCOSStore(t)
		f.failOps["LIST"] = true
		err := st.RenamePrefix(context.Background(), "old", "new")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to list objects")
	})
	t.Run("copy error", func(t *testing.T) {
		st, f := newCOSStore(t)
		f.mu.Lock()
		f.objects["old/1.txt"] = ""
		f.objects["new/1.txt"] = ""
		f.mu.Unlock()
		f.failOps["COPY"] = true
		err := st.RenamePrefix(context.Background(), "old", "new")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to copy object")
	})
	t.Run("delete error", func(t *testing.T) {
		st, f := newCOSStore(t)
		f.mu.Lock()
		f.objects["old/1.txt"] = ""
		f.objects["new/1.txt"] = ""
		f.mu.Unlock()
		f.failOps["DELETE"] = true
		err := st.RenamePrefix(context.Background(), "old", "new")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to delete old object")
	})
}

// Ensure cosStore implements the Store interface
var _ Store = (*cosStore)(nil)

// TestCOSStore_Get_RoundTrip verifies the Get read path returns the original
// content written by Put.
func TestCOSStore_Get_RoundTrip(t *testing.T) {
	st, _ := newCOSStore(t)
	ctx := context.Background()
	payload := []byte("SELECT 1;\n-- cos round-trip\n")

	require.NoError(t, st.Put(ctx, "backups/demo.sql", strings.NewReader(string(payload)), int64(len(payload)), "application/sql"))

	r, err := st.Get(ctx, "backups/demo.sql")
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, payload, got)
}

// TestCOSStore_Get_NotFound verifies a missing object returns an error (404
// from the SDK side).
func TestCOSStore_Get_NotFound(t *testing.T) {
	st, _ := newCOSStore(t)
	_, err := st.Get(context.Background(), "missing.sql")
	require.Error(t, err)
}

// TestCOSStore_Get_FailOps verifies the Get failure branch (server-side 500).
func TestCOSStore_Get_FailOps(t *testing.T) {
	st, f := newCOSStore(t)
	f.failOps["GET"] = true
	_, err := st.Get(context.Background(), "x.txt")
	require.Error(t, err)
}

// Prevent an unused import (cos is only used in type-assertion context)
var _ = cos.AuthorizationTransport{}

package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var watchDBSeq uint64

func newWatchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := fmt.Sprintf("cfg_watch_%d", atomic.AddUint64(&watchDBSeq, 1))
	db, err := gorm.Open(gsqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", name)), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	return db
}

// lockedResponseWriter serializes writes from the SSE handler goroutine with
// reads from the test goroutine, eliminating the data race between Write and
// Body.String on httptest.ResponseRecorder. It implements the full
// gin.ResponseWriter: CloseNotify/Hijack/Pusher are not promoted from httptest
// ResponseRecorder, and the SSE path under test never reaches them, so they
// return unsupported semantics.
type lockedResponseWriter struct {
	*httptest.ResponseRecorder
	mu sync.Mutex
}

func (w *lockedResponseWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Write(b)
}

func (w *lockedResponseWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ResponseRecorder.WriteHeader(code)
}

func (w *lockedResponseWriter) CloseNotify() <-chan bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	cn, ok := any(w.ResponseRecorder).(http.CloseNotifier)
	if !ok {
		return nil
	}
	return cn.CloseNotify()
}

func (w *lockedResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("lockedResponseWriter: hijack not supported")
}

func (w *lockedResponseWriter) Pusher() http.Pusher {
	return nil
}

func (w *lockedResponseWriter) Size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Body.Len()
}

// These methods do not exist (or have private semantics) on this toolchain's
// httptest.ResponseRecorder; implement them from the recorder's actual state to
// complete the gin.ResponseWriter contract.
func (w *lockedResponseWriter) Status() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Code
}

func (w *lockedResponseWriter) Written() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Code != 0
}

// WriteHeaderNow has no buffering semantics on the recorder, so a no-op suffices.
func (w *lockedResponseWriter) WriteHeaderNow() {}

func (w *lockedResponseWriter) body() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Body.String()
}

func TestParseNamespaces(t *testing.T) {
	ns, err := parseNamespaces("")
	require.NoError(t, err)
	assert.Equal(t, []string{"runtime"}, ns)

	ns, err = parseNamespaces("runtime, iap, gameplay")
	require.NoError(t, err)
	assert.Equal(t, []string{"runtime", "iap", "gameplay"}, ns)

	_, err = parseNamespaces("secret")
	require.Error(t, err)
}

func TestWatchSnapshotAndDiff(t *testing.T) {
	db := newWatchTestDB(t)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "runtime", Key: "login.captcha", Version: 3, Value: "true", Format: "json",
	}).Error)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "iap", Key: "shop.enabled", Version: 1, Value: "true", Format: "json",
	}).Error)

	svcCtx := &svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)}
	ws := NewWatchService(svcCtx)

	snap := ws.currentVersions(context.Background(), []string{"runtime", "iap"})
	assert.Equal(t, 3, snap["runtime/login.captcha"])
	assert.Equal(t, 1, snap["iap/shop.enabled"])

	// No change → empty diff; version bump → single-entry diff.
	now := copyVersions(snap)
	assert.Empty(t, diffVersions(snap, now))
	now["runtime/login.captcha"] = 4
	changed := diffVersions(snap, now)
	assert.Equal(t, map[string]int{"runtime/login.captcha": 4}, changed)
}

func TestWatchHandler_SSEHeaders(t *testing.T) {
	db := newWatchTestDB(t)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "runtime", Key: "login.captcha", Version: 2, Value: "true", Format: "json",
	}).Error)
	svcCtx := &svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)}
	h := NewWatchHandler(NewWatchService(svcCtx))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	// Cancel quickly: the loop heartbeats every 5s; return after snapshot.
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodGet, "/configs/watch?namespaces=runtime", nil).WithContext(ctx)

	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	h.Watch(c)

	assert.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
	assert.Contains(t, w.Body.String(), "event: snapshot")
	assert.Contains(t, w.Body.String(), "login.captcha")
}

func TestPublicHandler_List(t *testing.T) {
	db := newWatchTestDB(t)
	// Latest per key wins: v1 then v2 of the same key.
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "iap", Key: "shop.enabled", Version: 1, Value: "false", Format: "json", GameID: "g1", Env: "prod",
	}).Error)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "iap", Key: "shop.enabled", Version: 2, Value: "true", Format: "json", GameID: "g1", Env: "prod",
	}).Error)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "runtime", Key: "other.key", Version: 1, Value: "1", Format: "json", GameID: "g1", Env: "prod",
	}).Error)

	svcCtx := &svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)}
	h := NewPublicHandler(NewPublicService(svcCtx))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/public/configs?ns=iap&gameId=g1&env=prod", nil)
	h.List(c)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"key":"shop.enabled"`)
	assert.Contains(t, body, `"value":"true"`)
	assert.Contains(t, body, `"version":2`)
	assert.NotContains(t, body, "other.key", "ns filter must exclude other namespaces")

	// Invalid namespace → 400.
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodGet, "/public/configs?ns=secret&gameId=g1&env=prod", nil)
	h.List(c2)
	assert.Equal(t, http.StatusBadRequest, w2.Code)
}

// AUD-037: a public endpoint missing gameId/env or given only one of them → 400,
// never falling back to a global read.
func TestPublicHandler_List_RequiresScope(t *testing.T) {
	db := newWatchTestDB(t)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "iap", Key: "shop.enabled", Version: 1, Value: "true", Format: "json", GameID: "g1", Env: "prod",
	}).Error)
	svcCtx := &svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)}
	h := NewPublicHandler(NewPublicService(svcCtx))
	gin.SetMode(gin.TestMode)

	for _, target := range []string{
		"/public/configs?ns=iap",
		"/public/configs?ns=iap&gameId=g1",
		"/public/configs?ns=iap&env=prod",
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, target, nil)
		h.List(c)
		require.Equal(t, http.StatusBadRequest, w.Code, "url=%s body=%s", target, w.Body.String())
	}
}

// AUD-037: cross-scope negative case — requesting another game's or env's scope
// returns empty, without leaking another party's config.
func TestPublicHandler_List_CrossScopeEmpty(t *testing.T) {
	db := newWatchTestDB(t)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "iap", Key: "shop.enabled", Version: 1, Value: "true", Format: "json", GameID: "g1", Env: "prod",
	}).Error)
	svcCtx := &svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)}
	h := NewPublicHandler(NewPublicService(svcCtx))
	gin.SetMode(gin.TestMode)

	// Declaring g2/prod → cannot see the g1/prod row.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/public/configs?ns=iap&gameId=g2&env=prod", nil)
	h.List(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "shop.enabled", "cross-game scope must not leak other game config")

	// Declaring g1/staging → cannot see the g1/prod row.
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodGet, "/public/configs?ns=iap&gameId=g1&env=staging", nil)
	h.List(c2)
	require.Equal(t, http.StatusOK, w2.Code)
	assert.NotContains(t, w2.Body.String(), "shop.enabled", "cross-env scope must not leak other env config")
}

func copyVersions(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Polling loop branches: no change → ping heartbeat; version change → changed event; cancellation → return.
func TestWatchHandler_Loop_PingChangedDone(t *testing.T) {
	db := newWatchTestDB(t)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "runtime", Key: "k1", Version: 1, Value: "v", Format: "json",
	}).Error)
	svcCtx := &svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)}
	h := NewWatchHandler(NewWatchService(svcCtx))
	h.interval = 10 * time.Millisecond

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodGet, "/configs/watch?namespaces=runtime", nil).WithContext(ctx)
	// SSE long connection: the handler goroutine writes to the recorder while the test polls the body; serialization is required.
	lw := &lockedResponseWriter{ResponseRecorder: w}
	c.Writer = lw

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.Watch(c)
	}()

	// Wait a few ticks: no change in the early rounds → ping
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(lw.body(), ": ping") {
		time.Sleep(5 * time.Millisecond)
	}

	// Version bump → the next tick emits changed
	require.NoError(t, db.Create(&model.ConfigVersion{
		Namespace: "runtime", Key: "k1", Version: 2, Value: "v2", Format: "json",
	}).Error)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(lw.body(), "event: changed") {
		time.Sleep(5 * time.Millisecond)
	}
	assert.Contains(t, lw.body(), "event: changed", lw.body())
	assert.Contains(t, lw.body(), `"runtime/k1":2`)

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel 后 Watch 未返回")
	}
}

// currentVersions: query failure → warn and return an empty map (no panic).
func TestWatchService_CurrentVersions_DBError(t *testing.T) {
	db := newWatchTestDB(t)
	require.NoError(t, db.Migrator().DropTable("config_versions"))
	ws := NewWatchService(&svc.ServiceContext{ConfigVersionModel: model.NewConfigVersionModel(db)})
	out := ws.currentVersions(context.Background(), []string{"runtime"})
	assert.Empty(t, out)
}

// parseNamespaces deduplicates repeated entries.
func TestParseNamespaces_Dedup(t *testing.T) {
	ns, err := parseNamespaces("runtime,runtime")
	require.NoError(t, err)
	assert.Equal(t, []string{"runtime"}, ns)
}

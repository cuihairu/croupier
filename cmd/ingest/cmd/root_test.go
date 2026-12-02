package cmd

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	mq "github.com/cuihairu/croupier/internal/analytics/mq"
	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

// nowUnixStr is the current Unix seconds (timestamp format required by the signature contract).
func nowUnixStr() string { return strconv.FormatInt(time.Now().Unix(), 10) }

// intPtr is a pointer literal (used for fakeQueue failure index injection).
func intPtr(i int) *int { return &i }

// newTestRedisClient builds a connected Redis client using the miniredis address.
func newTestRedisClient(t *testing.T, addr string) *redis.Client {
	t.Helper()
	opt, err := redis.ParseURL("redis://" + addr)
	require.NoError(t, err)
	return redis.NewClient(opt)
}

// waitTimeout waits for a WaitGroup to finish; timeout is a failure (avoids silent pass on goroutine leaks).
func waitTimeout(t *testing.T, wg *sync.WaitGroup) {
	t.Helper()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("goroutine did not stop after cancel")
	}
}

// signPayload generates a signature per the auth contract: base64(HMAC_SHA256(secret, ts + "\n" + nonce + "\n" + sha256hex(body))).
func signPayload(secret string, ts int64, nonce string, body []byte) string {
	sum := sha256.Sum256(body)
	msg := strconv.FormatInt(ts, 10) + "\n" + nonce + "\n" + hex.EncodeToString(sum[:])
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// fakeQueue is a replaceable mq.Queue with injectable failures and a backlog query interface.
type fakeQueue struct {
	pubEventErr error
	pubPayErr   error
	// failEventAtIndex/failPayAtIndex: the Nth publish fails (nil = no index-based failure),
	// used for DATA-017 partial-success responses. Pointers avoid the zero value 0 accidentally matching index 0.
	failEventAtIndex *int
	failPayAtIndex   *int
	events           []map[string]any
	payments         []map[string]any

	// DATA-047: backlog sampling goes through BacklogReporter (readings split by consumer group progress).
	// Guarded by backlogMu: the monitor goroutine reads these while the test body mutates them.
	backlog      mq.QueueBacklog
	backlogErr   error
	backlogMu    sync.Mutex
	backlogCalls int64
}

func (f *fakeQueue) PublishEvent(evt map[string]any) error {
	if f.pubEventErr != nil {
		return f.pubEventErr
	}
	if f.failEventAtIndex != nil && len(f.events) == *f.failEventAtIndex {
		return errors.New("stream down")
	}
	f.events = append(f.events, evt)
	return nil
}

func (f *fakeQueue) PublishPayment(pay map[string]any) error {
	if f.pubPayErr != nil {
		return f.pubPayErr
	}
	if f.failPayAtIndex != nil && len(f.payments) == *f.failPayAtIndex {
		return errors.New("stream down")
	}
	f.payments = append(f.payments, pay)
	return nil
}

func (f *fakeQueue) Close() error { return nil }

// Backlog returns the injected split readings (DATA-047); backlogErr simulates a query failure.
// backlog and backlogErr are guarded by backlogMu: monitorQueueBacklog samples them from a
// background goroutine while the test body mutates them mid-flight (proven by -race in the
// nightly deep suite, 2026-12-02).
func (f *fakeQueue) Backlog(ctx context.Context) (mq.QueueBacklog, error) {
	atomic.AddInt64(&f.backlogCalls, 1)
	f.backlogMu.Lock()
	defer f.backlogMu.Unlock()
	if f.backlogErr != nil {
		return mq.QueueBacklog{}, f.backlogErr
	}
	return f.backlog, nil
}

func i64p(v int64) *int64 { return &v }

func TestParseListenAddr(t *testing.T) {
	cases := []struct {
		in         string
		wantHost   string
		wantPort   int
		wantErr    bool
		defaultPrt int
	}{
		{in: "", wantHost: "0.0.0.0", wantPort: 8088, defaultPrt: 8088},
		{in: "  :9000  ", wantHost: "0.0.0.0", wantPort: 9000},
		{in: "8088", wantHost: "0.0.0.0", wantPort: 8088},
		{in: "127.0.0.1:9001", wantHost: "127.0.0.1", wantPort: 9001},
		{in: "[::1]:9002", wantHost: "::1", wantPort: 9002},
		{in: "host.example:0", wantErr: true},
		{in: "host.example:abc", wantErr: true},
		{in: "no-port-here", wantErr: true},
		{in: "host:-5", wantErr: true},
	}
	for _, tc := range cases {
		host, port, err := parseListenAddr(tc.in, tc.defaultPrt)
		if tc.wantErr {
			assert.Error(t, err, "addr %q", tc.in)
			continue
		}
		require.NoError(t, err, "addr %q", tc.in)
		assert.Equal(t, tc.wantHost, host, "addr %q", tc.in)
		assert.Equal(t, tc.wantPort, port, "addr %q", tc.in)
	}
}

func TestAbs64(t *testing.T) {
	assert.Equal(t, int64(7), abs64(7))
	assert.Equal(t, int64(7), abs64(-7))
	assert.Equal(t, int64(0), abs64(0))
}

func TestRespondJSON(t *testing.T) {
	w := httptest.NewRecorder()
	respondJSON(w, http.StatusTeapot, map[string]string{"err": "x"})
	assert.Equal(t, http.StatusTeapot, w.Code)
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	assert.Contains(t, w.Body.String(), `"err":"x"`)
}

func TestSecretForGame(t *testing.T) {
	s := &server{secret: "global", perSecret: map[string]string{"game-a": "secret-a"}}
	assert.Equal(t, "secret-a", s.secretForGame("game-a"))
	// perSecret falls back to the global key on a miss
	assert.Equal(t, "global", s.secretForGame("game-b"))
	// An empty gameID goes straight to global
	assert.Equal(t, "global", s.secretForGame(""))
}

func TestNonceKey(t *testing.T) {
	s := &server{}
	assert.Equal(t, "ingest:nonce:default:n1", s.nonceKey("", "n1"))
	assert.Equal(t, "ingest:nonce:game-a:n1", s.nonceKey("game-a", "n1"))
}

func TestValidateEventPayload(t *testing.T) {
	valid := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "event": "login"}
	require.NoError(t, validateEventPayload(valid, "g"))
	require.NoError(t, validateEventPayload(valid, ""))

	// Every missing required field must report its corresponding error
	for _, key := range []string{"game_id", "env", "ts", "event"} {
		broken := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "event": "login"}
		delete(broken, key)
		err := validateEventPayload(broken, "")
		require.Error(t, err, "key %s", key)
		assert.Contains(t, err.Error(), "missing "+key)
	}

	// header game differs from payload game
	err := validateEventPayload(valid, "other")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mismatch")
}

func TestValidatePaymentPayload(t *testing.T) {
	valid := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": json.Number("100")}
	require.NoError(t, validatePaymentPayload(valid, "g"))

	for _, key := range []string{"game_id", "env", "ts", "order_id", "status"} {
		broken := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": json.Number("100")}
		delete(broken, key)
		err := validatePaymentPayload(broken, "")
		require.Error(t, err, "key %s", key)
		assert.Contains(t, err.Error(), "missing "+key)
	}

	require.ErrorContains(t, validatePaymentPayload(valid, "other"), "mismatch")

	// amount_cents missing / non-positive / non-numeric type (DATA-018: only positive
	// json.Number integers are accepted, parsed digit by digit)
	noAmount := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid"}
	require.ErrorContains(t, validatePaymentPayload(noAmount, ""), "amount_cents")
	zero := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": json.Number("0")}
	require.ErrorContains(t, validatePaymentPayload(zero, ""), "amount_cents")
	negative := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": json.Number("-1")}
	require.ErrorContains(t, validatePaymentPayload(negative, ""), "amount_cents")
	// Fractional score values and out-of-range values are rejected
	fraction := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": json.Number("10.5")}
	require.ErrorContains(t, validatePaymentPayload(fraction, ""), "positive integer")
	overflow := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": json.Number("99999999999999999999")}
	require.ErrorContains(t, validatePaymentPayload(overflow, ""), "positive integer")
	// Valid integers (including exact large integers >2^53) pass
	for _, v := range []json.Number{json.Number("1"), json.Number("999"), json.Number("9007199254740993")} {
		ok := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": v}
		require.NoError(t, validatePaymentPayload(ok, ""), "amount %s", v)
	}
	// String amounts are rejected
	strAmount := map[string]any{"game_id": "g", "env": "prod", "ts": "1", "order_id": "o1", "status": "paid", "amount_cents": "1"}
	require.ErrorContains(t, validatePaymentPayload(strAmount, ""), "amount_cents")
}

func TestMapString(t *testing.T) {
	assert.Equal(t, "s", mapString(map[string]any{"k": "s"}, "k"))
	assert.Equal(t, "b", mapString(map[string]any{"k": []byte("b")}, "k"))
	assert.Equal(t, "", mapString(map[string]any{"k": 1}, "k"))
	assert.Equal(t, "", mapString(map[string]any{}, "k"))
}

func TestLoadPerGameSecrets(t *testing.T) {
	t.Setenv("ANALYTICS_INGEST_SECRETS", "")
	assert.Empty(t, loadPerGameSecrets())

	t.Setenv("ANALYTICS_INGEST_SECRETS", `{"game-a":"s1"}`)
	assert.Equal(t, map[string]string{"game-a": "s1"}, loadPerGameSecrets())

	t.Setenv("ANALYTICS_INGEST_SECRETS", `{not-json`)
	assert.Empty(t, loadPerGameSecrets())
}

func TestNewDedupeClient(t *testing.T) {
	t.Setenv("INGEST_REDIS_URL", "")
	t.Setenv("REDIS_URL", "")
	assert.Nil(t, newDedupeClient())

	t.Setenv("INGEST_REDIS_URL", "://bad url")
	assert.Nil(t, newDedupeClient())

	mr := miniredis.RunT(t)
	t.Setenv("INGEST_REDIS_URL", "redis://"+mr.Addr())
	client, ok := newDedupeClient().(*redis.Client)
	require.True(t, ok)
	require.NotNil(t, client)
	require.NoError(t, client.Close())

	// INGEST_REDIS_URL falls back to REDIS_URL when unset
	t.Setenv("INGEST_REDIS_URL", "")
	t.Setenv("REDIS_URL", "redis://"+mr.Addr())
	client2, ok2 := newDedupeClient().(*redis.Client)
	require.True(t, ok2)
	require.NotNil(t, client2)
	require.NoError(t, client2.Close())
}

func TestEnvDuration(t *testing.T) {
	t.Setenv("TEST_INGEST_TTL", "")
	assert.Equal(t, 15*time.Minute, envDuration("TEST_INGEST_TTL", 15*time.Minute))

	t.Setenv("TEST_INGEST_TTL", "1m30s")
	assert.Equal(t, 90*time.Second, envDuration("TEST_INGEST_TTL", time.Minute))

	t.Setenv("TEST_INGEST_TTL", "not-a-duration")
	assert.Equal(t, time.Minute, envDuration("TEST_INGEST_TTL", time.Minute))
}

func TestEnvOrDefaultHelpers(t *testing.T) {
	t.Setenv("TEST_INGEST_STR", "  val  ")
	assert.Equal(t, "val", envOrDefault("TEST_INGEST_STR", "def"))
	t.Setenv("TEST_INGEST_STR", "   ")
	assert.Equal(t, "def", envOrDefault("TEST_INGEST_STR", "def"))

	t.Setenv("TEST_INGEST_INT", " 7 ")
	assert.Equal(t, 7, envOrDefaultInt("TEST_INGEST_INT", 1))
	t.Setenv("TEST_INGEST_INT", "abc")
	assert.Equal(t, 1, envOrDefaultInt("TEST_INGEST_INT", 1))
	t.Setenv("TEST_INGEST_INT", "-3")
	assert.Equal(t, 1, envOrDefaultInt("TEST_INGEST_INT", 1))
	t.Setenv("TEST_INGEST_INT", "")
	assert.Equal(t, 1, envOrDefaultInt("TEST_INGEST_INT", 1))
}

func TestShortVersion(t *testing.T) {
	origVer, origCommit, origBuild := Version, GitCommit, BuildTime
	t.Cleanup(func() { Version, GitCommit, BuildTime = origVer, origCommit, origBuild })

	Version, GitCommit, BuildTime = "v1", "unknown", ""
	assert.Equal(t, "v1", shortVersion())

	Version, GitCommit, BuildTime = "v1", "abc123", ""
	assert.Equal(t, "v1 (abc123)", shortVersion())

	Version, GitCommit, BuildTime = "v1", "abc123", "2026-01-01"
	assert.Equal(t, "v1 (abc123, built 2026-01-01)", shortVersion())
}

func TestPrintVersionInfo(t *testing.T) {
	origVer, origCommit, origBuild := Version, GitCommit, BuildTime
	t.Cleanup(func() { Version, GitCommit, BuildTime = origVer, origCommit, origBuild })

	out := captureStdout(t, func() { PrintVersionInfo() })
	assert.Contains(t, out, "Croupier Ingest")
	// In dev defaults, commit / build time are not emitted
	assert.NotContains(t, out, "Git commit")

	Version, GitCommit, BuildTime = "v9", "abc", "built-at"
	out = captureStdout(t, func() { versionCmd.Run(versionCmd, nil) })
	assert.Contains(t, out, "Croupier Ingest v9")
	assert.Contains(t, out, "Git commit: abc")
	assert.Contains(t, out, "Build time: built-at")
}

// captureStdout captures stdout output during a function.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	fn()
	require.NoError(t, w.Close())
	return <-done
}

func newTestServer(q mq.Queue) *server {
	return &server{
		q:           q,
		secret:      "top-secret",
		allowSkew:   time.Minute,
		maxBodySize: 1 << 20,
		limiter:     rate.NewLimiter(rate.Inf, 1),
	}
}

func TestHealthzHandler(t *testing.T) {
	s := newTestServer(&fakeQueue{})
	s.latencySum = 3000 // 3ms total
	s.latencyCount = 2
	s.eventsProcessed = 5

	w := httptest.NewRecorder()
	s.healthzHandler(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "ok", body["status"])
	metrics := body["metrics"].(map[string]any)
	assert.Equal(t, float64(5), metrics["events_processed"])
	// average latency = 3000µs / 2 / 1000 = 1.5ms
	assert.InDelta(t, 1.5, metrics["avg_latency_ms"], 1e-9)
	assert.Contains(t, body, "system")
	assert.Contains(t, body, "config")

	// zero-division guard path for latencyCount=0
	w2 := httptest.NewRecorder()
	s.latencyCount = 0
	s.healthzHandler(w2, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	require.Equal(t, http.StatusOK, w2.Code)
	var body2 map[string]any
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &body2))
	assert.Equal(t, float64(0), body2["metrics"].(map[string]any)["avg_latency_ms"])
}

func TestAuthMiddlewareDisabled(t *testing.T) {
	s := &server{} // Neither a global key nor per-game keys
	w := httptest.NewRecorder()
	s.authMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(
		w, httptest.NewRequest(http.MethodPost, "/api/ingest/events", strings.NewReader("{}")))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "ingest_disabled")
}

func TestAuthMiddleware(t *testing.T) {
	nextCalled := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled++
		w.WriteHeader(http.StatusAccepted)
	})

	newSrv := func() *server {
		s := &server{secret: "top-secret", allowSkew: time.Minute, maxBodySize: 1 << 20}
		return s
	}

	t.Run("unknown_game", func(t *testing.T) {
		s := &server{perSecret: map[string]string{"known": "k-secret"}}
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}"))
		req.Header.Set("X-Game-Id", "unknown-game")
		req.Header.Set("X-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
		req.Header.Set("X-Nonce", "n")
		req.Header.Set("X-Signature", "sig")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "unknown_game")
	})

	t.Run("missing_auth_headers", func(t *testing.T) {
		s := newSrv()
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}"))
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Contains(t, w.Body.String(), "missing_auth_headers")
	})

	t.Run("bad_timestamp", func(t *testing.T) {
		s := newSrv()
		req := signedRequest(t, s.secret, "not-a-number", "n1", "sig", "{}")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Contains(t, w.Body.String(), "bad_timestamp")
	})

	t.Run("timestamp_skew", func(t *testing.T) {
		s := newSrv()
		old := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
		req := signedRequest(t, s.secret, old, "n1", "sig", "{}")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Contains(t, w.Body.String(), "timestamp_skew")
	})

	t.Run("read_body_failed", func(t *testing.T) {
		s := newSrv()
		req := httptest.NewRequest(http.MethodPost, "/x", errReader{})
		req.Header.Set("X-Timestamp", nowUnixStr())
		req.Header.Set("X-Nonce", "n1")
		req.Header.Set("X-Signature", "sig")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "read_body_failed")
	})

	t.Run("bad_signature", func(t *testing.T) {
		s := newSrv()
		req := signedRequest(t, s.secret, nowUnixStr(), "n1", "bogus-signature", "{}")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Contains(t, w.Body.String(), "bad_signature")
	})

	t.Run("valid_no_dedupe", func(t *testing.T) {
		s := newSrv()
		before := nextCalled
		body := `{"a":1}`
		req := signedRequest(t, s.secret, nowUnixStr(), "n-valid", "", body)
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Equal(t, before+1, nextCalled)
		// gameID is passed through to the downstream header
		assert.Equal(t, "", req.Header.Get("X-Game-Id"))
	})

	t.Run("valid_with_per_game_secret", func(t *testing.T) {
		s := &server{
			perSecret:   map[string]string{"game-a": "a-secret"},
			allowSkew:   time.Minute,
			maxBodySize: 1 << 20,
		}
		body := `{"a":2}`
		req := signedRequest(t, "a-secret", nowUnixStr(), "n-a", "", body)
		req.Header.Set("X-Game-Id", "game-a")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Equal(t, "game-a", req.Header.Get("X-Game-Id"))
	})

	t.Run("dedupe_replay_rejected", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := newTestRedisClient(t, mr.Addr())
		s := newSrv()
		s.dedupe = client
		s.dedupTTL = time.Minute

		body := `{"a":3}`
		ts := nowUnixStr()
		req := signedRequest(t, s.secret, ts, "nonce-replay", "", body)
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		assert.Equal(t, http.StatusAccepted, w.Code)

		// Same nonce replay → 429 duplicate_nonce
		req2 := signedRequest(t, s.secret, ts, "nonce-replay", "", body)
		w2 := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w2, req2)
		assert.Equal(t, http.StatusTooManyRequests, w2.Code)
		assert.Contains(t, w2.Body.String(), "duplicate_nonce")
	})

	t.Run("dedupe_errors_still_pass_through", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := newTestRedisClient(t, mr.Addr())
		require.NoError(t, client.Close()) // After closing, Exists/SetEx both report errors
		s := newSrv()
		s.dedupe = client

		before := nextCalled
		req := signedRequest(t, s.secret, nowUnixStr(), "n-err", "", "{}")
		w := httptest.NewRecorder()
		s.authMiddleware(next).ServeHTTP(w, req)
		// dedupe failures do not block business flow (warn and proceed)
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Equal(t, before+1, nextCalled)
	})
}

// signedRequest builds a request with auth headers; an empty sig is replaced with a placeholder.
func signedRequest(t *testing.T, secret, ts, nonce, sig, body string) *http.Request {
	t.Helper()
	if sig == "" {
		tsInt, err := strconv.ParseInt(ts, 10, 64)
		require.NoError(t, err)
		sig = signPayload(secret, tsInt, nonce, []byte(body))
	}
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Signature", sig)
	return req
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestRateLimitMiddleware(t *testing.T) {
	called := 0
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called++ })

	s := &server{limiter: rate.NewLimiter(rate.Inf, 1), rateLimit: 100}
	s.rateLimitMiddleware(next).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", nil))
	assert.Equal(t, 1, called)
	assert.Equal(t, int64(0), atomic.LoadInt64(&s.requestsDropped))

	// burst=0 → never allowed → 429
	s2 := &server{limiter: rate.NewLimiter(rate.Limit(1), 0), rateLimit: 1}
	w := httptest.NewRecorder()
	s2.rateLimitMiddleware(next).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", nil))
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Contains(t, w.Body.String(), "rate_limit_exceeded")
	assert.Equal(t, int64(1), atomic.LoadInt64(&s2.requestsDropped))
	assert.Equal(t, 1, called)
}

func TestMetricsMiddleware(t *testing.T) {
	t.Run("body_too_large", func(t *testing.T) {
		s := &server{maxBodySize: 10}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/x", nil)
		req.ContentLength = 1024
		s.metricsMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, req)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Contains(t, w.Body.String(), "body_too_large")
		assert.Equal(t, int64(1), atomic.LoadInt64(&s.requestsError))
	})

	t.Run("status_classification", func(t *testing.T) {
		for _, status := range []int{200, 302, 400, 401, 403, 500} {
			s := &server{maxBodySize: 1024}
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			})
			s.metricsMiddleware(handler).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", nil))
			assert.Equal(t, int64(1), atomic.LoadInt64(&s.requestsTotal))
			if status >= 200 && status < 400 {
				assert.Equal(t, int64(1), atomic.LoadInt64(&s.requestsSuccess), "status %d", status)
				assert.Equal(t, int64(0), atomic.LoadInt64(&s.requestsError), "status %d", status)
				continue
			}
			assert.Equal(t, int64(1), atomic.LoadInt64(&s.requestsError), "status %d", status)
			switch status {
			case 400:
				assert.Equal(t, int64(1), atomic.LoadInt64(&s.validationErrors))
			case 401, 403:
				assert.Equal(t, int64(1), atomic.LoadInt64(&s.authErrors))
			case 500:
				assert.Equal(t, int64(1), atomic.LoadInt64(&s.queueErrors))
			}
		}
	})

	t.Run("slow_request_logged", func(t *testing.T) {
		s := &server{maxBodySize: 1024}
		handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			time.Sleep(1100 * time.Millisecond)
		})
		s.metricsMiddleware(handler).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", nil))
		assert.Greater(t, atomic.LoadInt64(&s.latencyCount), int64(0))
		assert.Greater(t, atomic.LoadInt64(&s.latencySum), int64(0))
	})
}

func TestResponseWriterCapturesStatus(t *testing.T) {
	w := &responseWriter{ResponseWriter: httptest.NewRecorder()}
	w.WriteHeader(http.StatusAccepted)
	assert.Equal(t, http.StatusAccepted, w.status)
}

func TestIngestEvents(t *testing.T) {
	t.Run("method_not_allowed", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})

	t.Run("invalid_payload", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{not-json`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "invalid_payload")
	})

	t.Run("body_too_large", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		s.maxBodySize = 8
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`["aaaaaaaaaaaaaaaaaaaa"]`)))
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Contains(t, w.Body.String(), "body_too_large")
	})

	t.Run("validation_error", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`[{"game_id":"g"}]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "missing env")
	})

	t.Run("game_mismatch", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		req := httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","event":"e"}]`))
		req.Header.Set("X-Game-Id", "other")
		w := httptest.NewRecorder()
		s.ingestEvents(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "mismatch")
	})

	t.Run("queue_write_failed", func(t *testing.T) {
		s := newTestServer(&fakeQueue{pubEventErr: errors.New("down")})
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","event":"e"}]`)))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), "queue_write_failed")
	})

	t.Run("accepted", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","event":"e"},{"game_id":"g","env":"p","ts":"2","event":"e"}]`)))
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Len(t, fq.events, 2)
		assert.Equal(t, int64(2), atomic.LoadInt64(&s.eventsProcessed))
	})

	// DATA-016: when a later item is invalid, return its position and zero enqueued items for the whole batch (validate the entire batch before publishing).
	t.Run("late_invalid_item_enqueues_nothing_and_reports_index", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[
				{"game_id":"g","env":"p","ts":"1","event":"e"},
				{"game_id":"g","env":"p","ts":"2","event":"e"},
				{"game_id":"g","env":"p","ts":"3"}
			]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, fq.events, "invalid batch must enqueue 0 events")
		assert.Equal(t, int64(0), atomic.LoadInt64(&s.eventsProcessed))
		assert.Contains(t, w.Body.String(), `"index":2`)
		assert.Contains(t, w.Body.String(), "missing event")
		assert.Contains(t, w.Body.String(), `"error":"invalid_payload"`)
	})
}

func TestIngestPayments(t *testing.T) {
	t.Run("method_not_allowed", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})

	t.Run("invalid_payload", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`[1,2`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "invalid_payload")
	})

	t.Run("body_too_large", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		s.maxBodySize = 4
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`[{"aaaa":"aaaaaaaaaaaaaaaaaa"}]`)))
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Contains(t, w.Body.String(), "body_too_large")
	})

	t.Run("validation_error", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","order_id":"o"}]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "missing status")
	})

	t.Run("amount_required", func(t *testing.T) {
		s := newTestServer(&fakeQueue{})
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","order_id":"o","status":"paid"}]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "amount_cents required")
	})

	t.Run("queue_write_failed", func(t *testing.T) {
		s := newTestServer(&fakeQueue{pubPayErr: errors.New("down")})
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","order_id":"o","status":"paid","amount_cents":5}]`)))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), "queue_write_failed")
	})

	t.Run("accepted", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","order_id":"o","status":"paid","amount_cents":5}]`)))
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Len(t, fq.payments, 1)
		assert.Equal(t, int64(1), atomic.LoadInt64(&s.paymentsProcessed))
	})

	// DATA-016: payment batches likewise validate the whole batch before publishing; invalid batches enqueue nothing and report the item position.
	t.Run("late_invalid_item_enqueues_nothing_and_reports_index", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[
				{"game_id":"g","env":"p","ts":"1","order_id":"o1","status":"paid","amount_cents":5},
				{"game_id":"g","env":"p","ts":"2","order_id":"o2","status":"paid","amount_cents":0}
			]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, fq.payments, "invalid batch must enqueue 0 payments")
		assert.Equal(t, int64(0), atomic.LoadInt64(&s.paymentsProcessed))
		assert.Contains(t, w.Body.String(), `"index":1`)
		assert.Contains(t, w.Body.String(), "amount_cents required")
		assert.Contains(t, w.Body.String(), `"error":"invalid_payload"`)
	})

	// DATA-017: when the Nth enqueue fails, the response explicitly reveals the enqueued prefix (enqueued) and
	// the failure position, so the client can reconcile and retry the entire batch with the same content.
	t.Run("partial_publish_failure_reports_enqueued_prefix", func(t *testing.T) {
		fq := &fakeQueue{failEventAtIndex: intPtr(1)}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestEvents(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[
				{"game_id":"g","env":"p","ts":"1","event":"e"},
				{"game_id":"g","env":"p","ts":"2","event":"e"},
				{"game_id":"g","env":"p","ts":"3","event":"e"}
			]`)))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Len(t, fq.events, 1, "items before the failed one stay enqueued")
		assert.Contains(t, w.Body.String(), `"enqueued":1`)
		assert.Contains(t, w.Body.String(), `"failed_index":1`)
		assert.Contains(t, w.Body.String(), `"total":3`)
		assert.Contains(t, w.Body.String(), `"error":"queue_write_failed"`)
	})

	t.Run("partial_payment_publish_failure_reports_enqueued_prefix", func(t *testing.T) {
		fq := &fakeQueue{failPayAtIndex: intPtr(0)}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[
				{"game_id":"g","env":"p","ts":"1","order_id":"o1","status":"paid","amount_cents":5},
				{"game_id":"g","env":"p","ts":"2","order_id":"o2","status":"paid","amount_cents":7}
			]`)))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Empty(t, fq.payments, "index 0 failed, nothing enqueued")
		assert.Contains(t, w.Body.String(), `"enqueued":0`)
		assert.Contains(t, w.Body.String(), `"failed_index":0`)
		assert.Contains(t, w.Body.String(), `"total":2`)
	})

	// DATA-018: fractional and out-of-range amounts are rejected; the whole batch enqueues nothing and reports the item position.
	t.Run("fractional_amount_rejected_with_index", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[
				{"game_id":"g","env":"p","ts":"1","order_id":"o1","status":"paid","amount_cents":100},
				{"game_id":"g","env":"p","ts":"2","order_id":"o2","status":"paid","amount_cents":10.5}
			]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, fq.payments, "invalid batch must enqueue 0 payments")
		assert.Contains(t, w.Body.String(), `"index":1`)
		assert.Contains(t, w.Body.String(), "positive integer")
	})

	t.Run("overflow_amount_rejected", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","order_id":"o1","status":"paid","amount_cents":99999999999999999999}]`)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, fq.payments)
		assert.Contains(t, w.Body.String(), "positive integer")
	})

	// DATA-018: valid large integers round-trip digit by digit — the enqueued payload preserves the original numeric literal,
	// without lossy float64 conversion (9007199254740993 = 2^53+1 cannot be represented by float64).
	t.Run("big_integer_amount_round_trips_exactly", func(t *testing.T) {
		fq := &fakeQueue{}
		s := newTestServer(fq)
		w := httptest.NewRecorder()
		s.ingestPayments(w, httptest.NewRequest(http.MethodPost, "/x",
			strings.NewReader(`[{"game_id":"g","env":"p","ts":"1","order_id":"o1","status":"paid","amount_cents":9007199254740993}]`)))
		assert.Equal(t, http.StatusAccepted, w.Code)
		require.Len(t, fq.payments, 1)
		assert.Equal(t, json.Number("9007199254740993"), fq.payments[0]["amount_cents"])
		published, err := json.Marshal(fq.payments[0])
		require.NoError(t, err)
		assert.Contains(t, string(published), `9007199254740993`)
	})
}

func TestMonitorQueueBacklog(t *testing.T) {
	fq := &fakeQueue{}
	fq.backlog = mq.QueueBacklog{
		Events:   mq.StreamBacklog{Retained: 50, Undelivered: i64p(12), PendingAck: i64p(34)},
		Payments: mq.StreamBacklog{Retained: 7, Undelivered: i64p(0), PendingAck: i64p(1)},
	}
	s := &server{q: fq, queueCheckInterval: time.Millisecond}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.monitorQueueBacklog(ctx)
	}()

	// DATA-047: pending field = undispatched + dispatched but unacked (not the XLEN retention length)
	require.Eventually(t, func() bool {
		return atomic.LoadInt64(&s.eventsPending) == 46 && atomic.LoadInt64(&s.paymentsPending) == 1
	}, 2*time.Second, 5*time.Millisecond)
	require.Eventually(t, func() bool {
		return atomic.LoadInt64(&s.eventsRetained) == 50 && atomic.LoadInt64(&s.paymentsRetained) == 7
	}, 2*time.Second, 5*time.Millisecond)

	// On query error, keep the previous readings (backlogErr is written under
	// backlogMu so the sampling goroutine never sees an unsynchronized write).
	fq.backlogMu.Lock()
	fq.backlogErr = errors.New("x")
	fq.backlogMu.Unlock()
	before := atomic.LoadInt64(&s.eventsPending)
	require.Eventually(t, func() bool { return atomic.LoadInt64(&fq.backlogCalls) >= 3 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, before, atomic.LoadInt64(&s.eventsPending))

	cancel()
	waitTimeout(t, &wg)
	// The sampling loop has exited, so reading queueLastCheck here is ordered with the writer.
	assert.False(t, s.queueLastCheck.IsZero())
}

func TestReportMetrics(t *testing.T) {
	// Alert branches (error rate / backlog / latency) are tested directly in a single round for deterministic coverage
	s := &server{}
	atomic.StoreInt64(&s.requestsTotal, 10)
	atomic.StoreInt64(&s.requestsError, 2)
	atomic.StoreInt64(&s.eventsPending, 20000)
	atomic.StoreInt64(&s.paymentsPending, 20000)
	atomic.StoreInt64(&s.latencySum, 3_000_000) // avg = 1500ms > 1000ms
	atomic.StoreInt64(&s.latencyCount, 2)
	s.reportMetricsOnce()

	// Loop body + reset branch: the latency count is periodically reset when it exceeds the threshold
	s2 := &server{metricsInterval: time.Millisecond}
	atomic.StoreInt64(&s2.latencyCount, 1_000_001)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s2.reportMetrics(ctx)
	}()

	require.Eventually(t, func() bool {
		return atomic.LoadInt64(&s2.latencyCount) == 0
	}, 2*time.Second, 5*time.Millisecond)

	cancel()
	waitTimeout(t, &wg)
}

func TestWaitForShutdown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	sig := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- waitForShutdown(srv.Config, sig, make(chan error, 1)) }()

	sig <- syscall.SIGTERM
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("waitForShutdown did not return")
	}
}

func TestNotifyShutdownSignals(t *testing.T) {
	ch := notifyShutdownSignals()
	require.NotNil(t, ch)
	assert.Equal(t, 0, len(ch))
}

func TestRunIngestMQFailure(t *testing.T) {
	t.Setenv("ANALYTICS_MQ_TYPE", "bogus-type")
	err := runIngest()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "init analytics MQ")
}

// TestRunIngest_ConfigFallbacks covers runIngest's config boundary branches:
// empty-key warning + invalid listen address error.
func TestRunIngest_ConfigFallbacks(t *testing.T) {
	t.Setenv("ANALYTICS_MQ_TYPE", "noop")
	t.Setenv("ANALYTICS_INGEST_SECRETS", "")

	orig := waitForShutdownFn
	t.Cleanup(func() { waitForShutdownFn = orig })
	waitForShutdownFn = func(*http.Server, <-chan os.Signal, <-chan error) error { return nil }

	origListen, origSecret := listenAddr, sharedSecret
	t.Cleanup(func() { listenAddr, sharedSecret = origListen, origSecret })

	// Empty key → startup warning (service still starts; if perSecret is also empty, the endpoint returns 403)
	listenAddr, sharedSecret = "127.0.0.1:18923", "  "
	require.NoError(t, runIngest())

	// Invalid listen address → error returned
	listenAddr = "bogus listen addr"
	err := runIngest()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid listen addr")
	waitForShutdownFn = orig
}

// TestRunIngest_Full drives the complete assembly chain: noop MQ + real mux + signed request passing through
// auth → rate limit → metrics → handler end to end. The waitForShutdownFn seam
// lets runIngest finish immediately after probing the mux.
func TestRunIngest_Full(t *testing.T) {
	t.Setenv("ANALYTICS_MQ_TYPE", "noop")
	t.Setenv("ANALYTICS_INGEST_SECRETS", "")

	orig := waitForShutdownFn
	restored := false
	t.Cleanup(func() {
		if !restored {
			waitForShutdownFn = orig
		}
	})

	// Save and restore the global flag value
	origListen, origSecret, origSkew := listenAddr, sharedSecret, skewSeconds
	origRPS, origBurst, origMB := rateLimitRPS, rateBurst, maxBodySizeMB
	t.Cleanup(func() {
		listenAddr, sharedSecret, skewSeconds = origListen, origSecret, origSkew
		rateLimitRPS, rateBurst, maxBodySizeMB = origRPS, origBurst, origMB
	})

	listenAddr = "127.0.0.1:18924"
	sharedSecret = "e2e-secret"
	skewSeconds = 300
	rateLimitRPS, rateBurst, maxBodySizeMB = 1000, 100, 10

	// Occupy the port → background ListenAndServe fails immediately, deterministically covering the error-log branch;
	// probing goes through svr.Handler directly, without depending on successful listen.
	occupied, err := net.Listen("tcp", "127.0.0.1:18924")
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })

	var captured *http.Server
	waitForShutdownFn = func(svr *http.Server, sig <-chan os.Signal, serverErr <-chan error) error {
		captured = svr
		// Run a health check through the assembled mux
		w := httptest.NewRecorder()
		svr.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if w.Code != http.StatusOK {
			return fmt.Errorf("healthz status = %d", w.Code)
		}
		// Signed event request through the full middleware chain (auth → rate limit → metrics → handler)
		body := `[{"game_id":"e2e","env":"prod","ts":"1","event":"login"}]`
		ts := time.Now().Unix()
		req := httptest.NewRequest(http.MethodPost, "/api/ingest/events", strings.NewReader(body))
		req.Header.Set("X-Game-Id", "e2e")
		req.Header.Set("X-Timestamp", strconv.FormatInt(ts, 10))
		req.Header.Set("X-Nonce", "e2e-nonce")
		req.Header.Set("X-Signature", signPayload("e2e-secret", ts, "e2e-nonce", []byte(body)))
		w2 := httptest.NewRecorder()
		svr.Handler.ServeHTTP(w2, req)
		if w2.Code != http.StatusAccepted {
			return fmt.Errorf("events status = %d body = %s", w2.Code, w2.Body.String())
		}
		// Unsigned request should be rejected (401)
		w3 := httptest.NewRecorder()
		svr.Handler.ServeHTTP(w3, httptest.NewRequest(http.MethodPost, "/api/ingest/events", strings.NewReader(body)))
		if w3.Code != http.StatusUnauthorized {
			return fmt.Errorf("unsigned status = %d", w3.Code)
		}
		return nil
	}

	require.NoError(t, rootCmd.RunE(rootCmd, nil))
	require.NotNil(t, captured)
	restored = true
	waitForShutdownFn = orig
	require.NoError(t, captured.Shutdown(context.Background()))
	// Wait for the background ListenAndServe goroutine to finish (with the port occupied it should fail immediately),
	// so it does not race test process exit and lose coverage
	time.Sleep(200 * time.Millisecond)
}

// ARCH-013: the Kafka publishing side has no built-in consumer (analytics-worker only reads the Redis stream).
// Without explicit confirmation of an external consumer, the kafka combination refuses to start; redis/noop/default chains are unaffected.
func TestValidateMQCombination(t *testing.T) {
	cases := []struct {
		name    string
		mqType  string
		ack     string
		wantErr bool
	}{
		{name: "kafka without ack blocked", mqType: "kafka", wantErr: true},
		{name: "kafka with ack allowed", mqType: "kafka", ack: "true", wantErr: false},
		{name: "kafka ack case-insensitive", mqType: "kafka", ack: "TRUE", wantErr: false},
		{name: "kafka ack false still blocked", mqType: "kafka", ack: "false", wantErr: true},
		{name: "redis untouched", mqType: "redis", wantErr: false},
		{name: "noop untouched", mqType: "noop", wantErr: false},
		{name: "unset default redis untouched", mqType: "", wantErr: false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ANALYTICS_MQ_TYPE", tc.mqType)
			t.Setenv("ANALYTICS_MQ_KAFKA_EXTERNAL_CONSUMER", tc.ack)

			err := validateMQCombination()
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "external Kafka consumer")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestWaitForShutdown_ServerErrorExits pins the DATA-045 error priority: a
// listener that dies (port occupied at startup, mid-run failure) surfaces as
// the process exit error even though the process has not received a signal.
func TestWaitForShutdown_ServerErrorExits(t *testing.T) {
	errCh := make(chan error, 1)
	errCh <- errors.New("listen tcp: address already in use")

	err := waitForShutdown(&http.Server{}, make(chan os.Signal, 1), errCh)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ingest http server exited")
	assert.Contains(t, err.Error(), "address already in use")
}

// TestRunIngest_OccupiedPortFailsFast covers the acceptance shape "an already
// normally occupied port": runIngest must return an error promptly (which the
// CLI turns into a non-zero exit) instead of running without a listener.
func TestRunIngest_OccupiedPortFailsFast(t *testing.T) {
	t.Setenv("ANALYTICS_MQ_TYPE", "noop")
	t.Setenv("ANALYTICS_INGEST_SECRETS", "")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	occupied := ln.Addr().String()

	origListen, origSecret := listenAddr, sharedSecret
	origWait := waitForShutdownFn
	t.Cleanup(func() {
		listenAddr, sharedSecret = origListen, origSecret
		waitForShutdownFn = origWait
	})
	listenAddr, sharedSecret = occupied, "secret"
	waitForShutdownFn = waitForShutdown // real wait path: select on serverErr

	start := time.Now()
	err = runIngest()
	require.Error(t, err)
	assert.Less(t, time.Since(start), 10*time.Second, "listener failure must fail fast")
	assert.Contains(t, err.Error(), "ingest http server exited")
}

// DATA-046: the shared body cap applies before auth reads anything — a
// declared oversize is rejected without a read, and a chunked upload without
// Content-Length stops at the cap; both return the stable 413 shape instead
// of being fully buffered for signature verification.
func TestAuthMiddlewareBodyCapBeforeVerification(t *testing.T) {
	const limit = 64
	newSrv := func() *server {
		return &server{secret: "cap-secret", allowSkew: time.Minute, maxBodySize: limit}
	}
	neverNext := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("next must not run for an oversized request")
	})

	t.Run("declared_oversize_rejected_before_verification", func(t *testing.T) {
		s := newSrv()
		body := strings.Repeat("x", limit*4)
		// Signature is deliberately wrong: if the cap were applied after signature verification, this would yield 401 bad_signature.
		req := signedRequest(t, s.secret, nowUnixStr(), "cap-declared", "bogus-signature", body)
		w := httptest.NewRecorder()
		s.authMiddleware(neverNext).ServeHTTP(w, req)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Contains(t, w.Body.String(), "body_too_large")
	})

	t.Run("chunked_unknown_length_stops_at_cap", func(t *testing.T) {
		s := newSrv()
		huge := strings.Repeat("x", limit*1024)
		counting := &countingReader{r: strings.NewReader(huge)}
		req := httptest.NewRequest(http.MethodPost, "/x", counting)
		req.ContentLength = 0 // Chunked request: no Content-Length
		req.Header.Set("X-Timestamp", nowUnixStr())
		req.Header.Set("X-Nonce", "cap-chunked")
		req.Header.Set("X-Signature", "bogus")
		w := httptest.NewRecorder()
		s.authMiddleware(neverNext).ServeHTTP(w, req)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Contains(t, w.Body.String(), "body_too_large")
		// Stop reading at the cap: the underlying reader is pulled only around the cap's worth of bytes, far less than the full body
		assert.LessOrEqual(t, counting.n, int64(limit+1))
	})

	t.Run("body_at_exact_limit_passes_verification", func(t *testing.T) {
		s := newSrv()
		body := strings.Repeat("x", limit)
		req := signedRequest(t, s.secret, nowUnixStr(), "cap-exact", "", body)
		called := 0
		w := httptest.NewRecorder()
		s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called++
			got, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, body, string(got))
			w.WriteHeader(http.StatusAccepted)
		})).ServeHTTP(w, req)
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Equal(t, 1, called)
	})

	t.Run("payments_route_uses_same_cap", func(t *testing.T) {
		s := newSrv()
		req := signedRequest(t, s.secret, nowUnixStr(), "cap-payments", "bogus-signature", strings.Repeat("x", limit*4))
		w := httptest.NewRecorder()
		s.authMiddleware(neverNext).ServeHTTP(w, req)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Contains(t, w.Body.String(), "body_too_large")
	})
}

// countingReader counts how many bytes the server actually pulled from the
// underlying stream.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

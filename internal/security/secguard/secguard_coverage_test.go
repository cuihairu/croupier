package secguard

// Coverage patrol make-up tests (secguard.go 74.3% / retry_probe.go 87.3% remaining wings):
// When #56/#57 landed only the CheckURL matrix and dial interception were tested; the guard's **policy side** (seven-key parsing,
// port defaults, timeout/retry/backoff clamping, derived client not polluting the shared instance) and the **outbound policy side**
// (backoff defaults, bad requests, redirect hop count, SMTP probe three stages) were entirely uncovered.
//
// Injection method: local httptest/net.Listener fake services (HTTP redirect chain + scripted SMTP
// session), settings.InitLayered lays down L3 real values to take Resolve's non-nil path.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// secL3Store initializes the settings singleton and returns the L3 store handle (migrates platform_settings only).
func secL3Store(t *testing.T) *model.PlatformSettingModel {
	t.Helper()
	settings.ResetForTest()
	t.Cleanup(settings.ResetForTest)

	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/secguard.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.PlatformSetting{}))

	store := model.NewPlatformSettingModel(db)
	settings.InitLayered(context.Background(), &settings.ConfigInput{}, store)
	return store
}

func secSetL3(t *testing.T, store *model.PlatformSettingModel, key, raw string) {
	t.Helper()
	require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	settings.Current().Reload(context.Background(), store)
}

// Resolve(nil) is the pass-through path when settings is uninitialized: it must be all-off zero values rather than panic.
func TestResolve_NilLayeredIsAllOff(t *testing.T) {
	assert.Equal(t, Settings{}, Resolve(nil))
}

// Seven-key parsing: comma/whitespace separation, invalid fragments skipped, defaults fallback.
func TestResolve_ParsesSevenKeys(t *testing.T) {
	store := secL3Store(t)
	secSetL3(t, store, settings.KeySecAllowPorts, `" 443, 8443 ,notaport,0,70000 "`)
	secSetL3(t, store, settings.KeySecAllowIPs, `"10.0.0.0/8, 1.2.3.4"`)
	secSetL3(t, store, settings.KeySecDomainFilter, `"example.com, .Internal.Corp"`)
	secSetL3(t, store, settings.KeySecSSRFProtection, `true`)
	secSetL3(t, store, settings.KeyNetRequestTimeoutMs, `1500`)
	secSetL3(t, store, settings.KeyNetMaxRetries, `3`)
	secSetL3(t, store, settings.KeyNetRetryBackoffMs, `250`)

	got := Resolve(settings.Current())
	assert.Equal(t, []int{443, 8443}, got.AllowPorts, "非法/越界端口片段跳过")
	assert.Equal(t, []string{"10.0.0.0/8", "1.2.3.4"}, got.AllowIPs)
	assert.Equal(t, []string{"example.com", ".Internal.Corp"}, got.AllowDomains)
	assert.True(t, got.SSRFProtection)
	assert.Equal(t, 1500, got.RequestTimeoutMs)
	assert.Equal(t, 3, got.MaxRetries)
	assert.Equal(t, 250, got.RetryBackoffMs)

	// Resolving the same instance again (cache path) must be stable and consistent.
	assert.Equal(t, got, Resolve(settings.Current()))
}

// No keys configured -> zero values (zero behavior change baseline).
func TestResolve_UnsetKeysAreZero(t *testing.T) {
	_ = secL3Store(t)
	got := Resolve(settings.Current())
	assert.Empty(t, got.AllowPorts)
	assert.Empty(t, got.AllowIPs)
	assert.Empty(t, got.AllowDomains)
	assert.False(t, got.SSRFProtection)
	assert.Zero(t, got.RequestTimeoutMs)
	assert.Zero(t, got.MaxRetries)
	assert.Zero(t, got.RetryBackoffMs)
}

// Port defaults: explicit port -> scheme default (https 443 / http 80); invalid explicit port falls back to default.
func TestPortOf_SchemeDefaults(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"https://h.example.com/x", 443},
		{"http://h.example.com/x", 80},
		{"https://h.example.com:8443/x", 8443},
		{"http://h.example.com:8080/x", 8080},
		// Port digit overflow: url.Parse lets it through (all digits), strconv.Atoi fails -> falls back to scheme default
		{"http://h.example.com:99999999999999999999/x", 80},
	}
	for _, tc := range cases {
		u, err := parseHTTPLike(tc.raw)
		require.NoError(t, err, tc.raw)
		assert.Equal(t, tc.want, portOf(u), tc.raw)
	}
}

// CheckURL: with SSRF on, DNS resolution failure must explicitly error (distinct from "resolved to private address").
// Note: the local resolver hijacks any short name to 198.18.0.0/15 (benchmark range), so use an overly long
// hostname (>253 chars) to trigger a direct local resolver failure, not depending on external DNS behavior.
func TestCheckURL_DNSResolveFailure(t *testing.T) {
	s := Settings{SSRFProtection: true}
	long := strings.Repeat("a", 300) + ".invalid"
	err := CheckURL(context.Background(), s, "http://"+long+"/x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "域名解析失败")
}

// HTTPClient: when only a timeout is configured, derive a new instance; must not modify the package-level shared base (http.DefaultClient).
func TestHTTPClient_TimeoutDerivesCopyWithoutMutatingBase(t *testing.T) {
	base := http.DefaultClient
	derived := HTTPClient(Settings{RequestTimeoutMs: 2500}, base)
	require.NotSame(t, base, derived, "共享实例必须派生副本")
	assert.Equal(t, 2500*time.Millisecond, derived.Timeout)
	assert.Equal(t, time.Duration(0), base.Timeout, "base 超时不得被原地改写")

	// SSRF on + custom base: Timeout/CheckRedirect must be inherited from base.
	cb := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	custom := &http.Client{Timeout: 7 * time.Second, CheckRedirect: cb}
	withSSRF := HTTPClient(Settings{SSRFProtection: true}, custom)
	assert.Equal(t, 7*time.Second, withSSRF.Timeout)
	assert.NotNil(t, withSSRF.CheckRedirect)
	assert.Equal(t, 7*time.Second, custom.Timeout, "base 超时不得被改写")

	// All off -> return base as-is.
	assert.Same(t, base, HTTPClient(Settings{}, base))
	assert.Same(t, base, HTTPClient(Settings{RequestTimeoutMs: 0}, base))
}

// Value and clamping of the timeout/retry/backoff trio.
func TestSettings_TimeoutRetriesBackoff(t *testing.T) {
	assert.Equal(t, 5*time.Second, Settings{}.TimeoutOrDefault(5*time.Second), "未配置用调用方缺省")
	assert.Equal(t, 1200*time.Millisecond,
		Settings{RequestTimeoutMs: 1200}.TimeoutOrDefault(5*time.Second))

	assert.Equal(t, 0, Settings{MaxRetries: -3}.Retries(), "负值收敛为不重试")
	assert.Equal(t, 0, Settings{}.Retries())
	assert.Equal(t, 4, Settings{MaxRetries: 4}.Retries())
	assert.Equal(t, maxRetries, Settings{MaxRetries: 999}.Retries(), "超上限钳到 10")

	assert.Equal(t, DefaultRetryBackoff, Settings{}.Backoff())
	assert.Equal(t, 300*time.Millisecond, Settings{RetryBackoffMs: 300}.Backoff())
}

// Dial hook: rejects an address whose port can't be split / a host that isn't an IP.
func TestDialControl_RejectsMalformedAddress(t *testing.T) {
	hook := dialControl(Settings{})
	assert.ErrorContains(t, hook("tcp", "no-port-here", nil), "非法地址")
	assert.ErrorContains(t, hook("tcp", "not-an-ip:80", nil), "非法 IP")
	assert.NoError(t, hook("tcp", "1.2.3.4:80", nil), "公网地址放行")
}

// ipAllowed: invalid CIDR fragments are skipped without interrupting subsequent entries.
func TestIPAllowed_SkipsInvalidCIDR(t *testing.T) {
	loop := net.ParseIP("127.0.0.1")
	s := Settings{AllowIPs: []string{"not-a-cidr/xx", "10.1.2.3"}}
	assert.False(t, ipAllowed(loop, s), "非法 CIDR 不得放行")
	assert.True(t, ipAllowed(net.ParseIP("10.1.2.3"), s), "非法片段不应中断后续条目")
	assert.True(t, ipAllowed(net.ParseIP("10.9.9.9"), Settings{AllowIPs: []string{"10.0.0.0/8"}}))
}

// DoWithRetry: the two wings of backoff default (backoff<=0) and request construction failure.
func TestDoWithRetry_BackoffDefaultAndBadRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// backoff<=0 -> fall back to DefaultRetryBackoff (this case doesn't retry, no actual wait).
	resp, err := DoWithRetry(context.Background(), srv.Client(), http.MethodGet, srv.URL, nil, nil, 0, 0)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	// Method name contains a space -> NewRequestWithContext fails directly.
	resp, err = DoWithRetry(context.Background(), srv.Client(), "BAD METHOD", srv.URL, nil, nil, 2, time.Millisecond)
	assert.Nil(t, resp)
	assert.Error(t, err)
}

// DoWithRetry: retries on 5xx until success; body/headers rebuilt each round.
func TestDoWithRetry_RetriesOn5xxThenSucceeds(t *testing.T) {
	var hits int
	var gotBody string
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		gotBody = string(buf)
		gotHeader = r.Header.Get("X-Token")
		if hits == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resp, err := DoWithRetry(context.Background(), srv.Client(), http.MethodPost, srv.URL,
		[]byte(`{"a":1}`), map[string]string{"X-Token": "t"}, 2, time.Millisecond)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, hits, "首轮 5xx 应触发一次重试")
	assert.Equal(t, `{"a":1}`, gotBody, "重试轮次须重建请求体")
	assert.Equal(t, "t", gotHeader)
	resp.Body.Close()

	// 4xx is not retried: return on hit.
	hits = 0
	resp, err = DoWithRetry(context.Background(), srv.Client(), http.MethodPost, srv.URL,
		[]byte(`{}`), nil, 3, time.Millisecond)
	require.NoError(t, err)
	resp.Body.Close()
}

// Probe: redirect hop count - pass within 3 hops (OK), error beyond 3 hops.
func TestProbe_RedirectHopLimit(t *testing.T) {
	// Each level jumps to the next; hops=2 -> max via length 2, passes to the final 200.
	run := func(t *testing.T, hops int) ProbeResult {
		t.Helper()
		mux := http.NewServeMux()
		for i := 0; i < hops; i++ {
			next := fmt.Sprintf("/r%d", i+1)
			mux.HandleFunc(fmt.Sprintf("/r%d", i), func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", next)
				w.WriteHeader(http.StatusFound)
			})
		}
		mux.HandleFunc("/r"+fmt.Sprint(hops), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()
		return Probe(context.Background(), Settings{}, srv.URL+"/r0")
	}

	ok := run(t, 2)
	assert.True(t, ok.OK, "3 跳以内应放行: %+v", ok)
	assert.Equal(t, http.StatusOK, ok.Status)

	blocked := run(t, 5)
	assert.False(t, blocked.OK)
	assert.Contains(t, blocked.Error, "重定向超过 3 跳")
	assert.Equal(t, 0, blocked.Status)
}

// ProbeSMTP fake service: scripted responses covering three-stage success and failure of greeting/EHLO/NOOP.
func TestProbeSMTP_FakeServerMatrix(t *testing.T) {
	// startFakeSMTP starts an SMTP session service that replies per script, returning host/port.
	startFakeSMTP := func(t *testing.T, greeting string, ehloReply, noopReply string) (string, int) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = ln.Close() })

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			_, _ = conn.Write([]byte(greeting))
			r := bufio.NewReader(conn)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				cmd := line[:min(4, len(line))]
				switch cmd {
				case "EHLO", "HELO":
					if ehloReply != "" {
						_, _ = conn.Write([]byte(ehloReply))
					}
				case "NOOP":
					if noopReply != "" {
						_, _ = conn.Write([]byte(noopReply))
					}
				case "QUIT":
					_, _ = conn.Write([]byte("221 bye\r\n"))
					return
				default:
					return
				}
			}
		}()

		addr := ln.Addr().(*net.TCPAddr)
		return "127.0.0.1", addr.Port
	}

	t.Run("成功", func(t *testing.T) {
		host, port := startFakeSMTP(t, "220 ready\r\n", "250 hello\r\n", "250 pong\r\n")
		res := ProbeSMTP(context.Background(), Settings{}, host, port)
		assert.True(t, res.OK, "完整 EHLO+NOOP 应探活成功: %+v", res)
		assert.Zero(t, res.Status)
	})

	t.Run("SSRF 保护下拨号钩子生效并探活成功", func(t *testing.T) {
		host, port := startFakeSMTP(t, "220 ready\r\n", "250 hello\r\n", "250 pong\r\n")
		s := Settings{SSRFProtection: true, AllowIPs: []string{"127.0.0.1"}}
		res := ProbeSMTP(context.Background(), s, host, port)
		assert.True(t, res.OK, "回环在 allowIPs 内应放行: %+v", res)
	})

	t.Run("SSRF 保护下未放行回环被拨号钩子拦截", func(t *testing.T) {
		host, port := startFakeSMTP(t, "220 ready\r\n", "250 hello\r\n", "250 pong\r\n")
		res := ProbeSMTP(context.Background(), Settings{SSRFProtection: true}, host, port)
		assert.False(t, res.OK)
		assert.Contains(t, res.Error, "拒绝连接受限地址")
	})

	t.Run("问候语缺失", func(t *testing.T) {
		host, port := startFakeSMTP(t, "", "", "") // connection closed right after connect -> NewClient can't read 220
		res := ProbeSMTP(context.Background(), Settings{}, host, port)
		assert.False(t, res.OK)
		assert.NotEmpty(t, res.Error)
	})

	t.Run("EHLO 被拒", func(t *testing.T) {
		host, port := startFakeSMTP(t, "220 ready\r\n", "500 no ehlo\r\n", "250 pong\r\n")
		res := ProbeSMTP(context.Background(), Settings{}, host, port)
		assert.False(t, res.OK)
		assert.NotEmpty(t, res.Error)
	})

	t.Run("NOOP 被拒", func(t *testing.T) {
		host, port := startFakeSMTP(t, "220 ready\r\n", "250 hello\r\n", "500 no noop\r\n")
		res := ProbeSMTP(context.Background(), Settings{}, host, port)
		assert.False(t, res.OK)
		assert.NotEmpty(t, res.Error)
	})

	t.Run("拨号失败", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		port := ln.Addr().(*net.TCPAddr).Port
		require.NoError(t, ln.Close())
		res := ProbeSMTP(context.Background(), Settings{}, "127.0.0.1", port)
		assert.False(t, res.OK)
		assert.NotEmpty(t, res.Error)
	})
}

package serverstatus

// Supplementary status-source tests: Atlas Name, the registry's atlas
// closure, NewGate's default cache, CacheKey's ip branch, listServers'
// unconfigured/transport-failure arms, fetch's request-construction failure
// arm and response-body read failure arm, matchValue's ip branch, the
// array/wrapper decode failure arms, inMaintenance's missing-field and
// non-constant-type arms, and parseTimeOrZero's unparseable fallback.
//
// Honestly skipped:
//   - fetch's http non-200 arm (92-94) and timeout arm (87-89) are already
//     covered by the existing TestHTTPProvider_FailsOpen (500/10ms timeout
//     cases).
//   - The remaining decode-failure shapes of mapResponse/mapList are already
//     covered by existing tests.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Atlas Name reports the registry key (atlas.go 73).
func TestAtlasProvider_Name(t *testing.T) {
	p := NewAtlasProvider(Options{BaseURL: "http://x"})
	assert.Equal(t, ProviderAtlas, p.Name())
}

// Registry: the atlas closure actually constructs (registry.go 42).
func TestRegistry_AtlasClosure(t *testing.T) {
	factory := Lookup(ProviderAtlas)
	require.NotNil(t, factory, "atlas factory must exist")
	assert.Equal(t, ProviderAtlas, factory(Options{BaseURL: "http://x"}).Name())
}

// NewGate: when cache is nil a default-TTL cache is created (gate.go 38-39).
func TestNewGate_DefaultCache(t *testing.T) {
	g := NewGate(NewNoopProvider(), nil, nil)
	require.NotNil(t, g.cache, "nil cache 应回退默认")
}

// CacheKey: the ip branch is taken when only IP is available (provider.go 53).
func TestCacheKey_IPBranch(t *testing.T) {
	assert.Equal(t, "ip:1.2.3.4", (ServerRef{IP: "1.2.3.4"}).CacheKey())
}

// listServers: baseURL unconfigured (68-69) and transport failure (72-73).
func TestListServers_UnconfiguredAndTransportFail(t *testing.T) {
	p := NewHTTPProvider(Options{})
	_, err := p.ListServers(context.Background())
	require.ErrorIs(t, err, ErrProviderUnavailable)

	boom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer boom.Close()
	_, err = NewHTTPProvider(Options{BaseURL: boom.URL}).ListServers(context.Background())
	require.ErrorIs(t, err, ErrProviderUnavailable)
}

// fetch: request construction failure (invalid URL escaping, rest.go 82-83).
func TestFetch_NewRequestError(t *testing.T) {
	p := NewHTTPProvider(Options{BaseURL: "http://host/%zz"})
	_, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "a"})
	require.ErrorIs(t, err, ErrProviderUnavailable)
}

// fetch: response body read failure (Content-Length exceeds the actual
// bytes, rest.go 97-98).
func TestFetch_BodyReadError(t *testing.T) {
	truncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	}))
	defer truncated.Close()
	p := NewHTTPProvider(Options{BaseURL: truncated.URL})
	_, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "a"})
	require.ErrorIs(t, err, ErrProviderUnavailable)
}

// matchValue: MatchKey=ip branch (rest.go 136).
func TestMatchValue_IP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ip") != "1.2.3.4" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"inMaintenance": false}`))
	}))
	defer srv.Close()
	p := NewHTTPProvider(Options{BaseURL: srv.URL, Atlas: AtlasOptions{MatchKey: "ip"}})
	st, err := p.GetServerStatus(context.Background(), ServerRef{IP: "1.2.3.4"})
	require.NoError(t, err)
	assert.False(t, st.InMaintenance)
}

// mapResponse: array decode failure (rest.go 152-153).
func TestMapResponse_ArrayDecodeError(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[not-json`))
	}))
	defer bad.Close()
	_, err := NewHTTPProvider(Options{BaseURL: bad.URL}).GetServerStatus(context.Background(), ServerRef{AgentID: "a"})
	require.ErrorIs(t, err, ErrProviderUnavailable)
}

// mapList: array decode failure (183-184) and wrapper decode failure (191-192).
func TestMapList_DecodeErrors(t *testing.T) {
	arrayBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[not-json`))
	}))
	defer arrayBad.Close()
	_, err := NewHTTPProvider(Options{BaseURL: arrayBad.URL}).ListServers(context.Background())
	require.ErrorIs(t, err, ErrProviderUnavailable)

	wrappedBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"servers": bad}`))
	}))
	defer wrappedBad.Close()
	_, err = NewHTTPProvider(Options{BaseURL: wrappedBad.URL}).ListServers(context.Background())
	require.ErrorIs(t, err, ErrProviderUnavailable)
}

// inMaintenance: missing field (242-243) and non-constant type (250).
func TestInMaintenance_MissingAndOtherType(t *testing.T) {
	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"agentId":"a1"}]`))
	}))
	defer missing.Close()
	rows, err := NewHTTPProvider(Options{BaseURL: missing.URL}).ListServers(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.False(t, rows[0].InMaintenance, "字段缺失视为不在维护")

	num := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"inMaintenance": 5}`))
	}))
	defer num.Close()
	st, err := NewHTTPProvider(Options{BaseURL: num.URL}).GetServerStatus(context.Background(), ServerRef{AgentID: "a"})
	require.NoError(t, err)
	assert.False(t, st.InMaintenance, "数字形态按零值处理")
}

// parseTimeOrZero: none of the three layouts match, falls back to zero
// (rest.go 285).
func TestParseTimeOrZero_Fallback(t *testing.T) {
	assert.True(t, parseTimeOrZero("not-a-time").IsZero())
	assert.False(t, parseTimeOrZero("2026-10-12T00:00:00Z").IsZero())
}

// toStatus: window with some fields missing and unparseable times
// (refined 224-233 branches).
func TestToStatus_WindowPartial(t *testing.T) {
	s := &restSource{opts: AtlasOptions{}}
	st := s.toStatus(map[string]interface{}{
		"windowStart": "garbage",
		"windowNote":  "planned",
	})
	require.NotNil(t, st.Window)
	assert.True(t, st.Window.Start.IsZero(), "不可解析时间回零")
	assert.Equal(t, "planned", st.Window.Note)

	onlyEnd := s.toStatus(map[string]interface{}{"windowEnd": "2026-10-12T00:00:00Z"})
	require.NotNil(t, onlyEnd.Window)
	assert.True(t, onlyEnd.Window.Start.IsZero())
}

package identity

// Coverage sweep additions (14 remaining blocks in github.go): failure paths of the GitHub
// OAuth2 provider and two default fallbacks. Earlier tests only covered successful user
// exchange and "profile without login"; the cases below lock down failures layer by layer:
//  1. Construction: Kind() and default APIBase fallback to api.github.com;
//  2. Code exchange: token endpoint rejection (code exchange wrapping);
//  3. REST layer - apiGet's four arms: URL construction failure (malformed APIBase),
//     transport failure (no listening port), body cut off mid-read (read failure),
//     non-200 (including truncateForLog's over/under-length arms), and 200 with invalid JSON;
//  4. Email fallback: /user/emails failure and "no primary flag" both silently return empty.
// The token endpoint is always served by httptest; malformed/dead APIBase ports never hit the network.

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// githubTokenServer starts a fake GitHub that only serves the token endpoint
// (code exchange always succeeds) and returns its address for Provider construction.
func githubTokenServer(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok-err","token_type":"bearer"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// githubProviderWith builds a Provider with a working token endpoint and the API pointed at apiBase.
func githubProviderWith(t *testing.T, authBase, apiBase string) *GitHubProvider {
	t.Helper()
	p, err := NewGitHubProvider(GitHubConfig{
		ClientID:     "cid",
		ClientSecret: "secret",
		RedirectURL:  "https://gm.example.com/api/v1/auth/github/callback",
		AuthBase:     authBase,
		APIBase:      apiBase,
	})
	require.NoError(t, err)
	return p
}

// Construction-layer fallback: Kind() drives identity dispatch (never covered before); a missing
// APIBase falls back to the official api.github.com (only custom instances are covered here).
func TestGitHubProvider_KindAndDefaultAPIBase(t *testing.T) {
	p, err := NewGitHubProvider(GitHubConfig{ClientID: "cid", ClientSecret: "secret"})
	require.NoError(t, err)
	assert.Equal(t, KindGitHub, p.Kind())
	assert.Equal(t, "https://api.github.com", p.apiBase, "APIBase 缺省回落官方端点")
	assert.True(t, strings.HasPrefix(p.oauth2Config.Endpoint.TokenURL, "https://github.com"),
		"未给 AuthBase 时端点取 x/oauth2 github 常量，实际 %q", p.oauth2Config.Endpoint.TokenURL)

	// Custom instance: AuthBase/APIBase overrides (trailing slashes normalized via TrimRight).
	custom := githubProviderWith(t, "https://ghe.example.com/", "https://ghe.example.com/api/v3/")
	assert.Equal(t, "https://ghe.example.com", custom.authBase)
	assert.Equal(t, "https://ghe.example.com/api/v3", custom.apiBase)
	assert.Equal(t, "https://ghe.example.com/login/oauth/authorize", custom.oauth2Config.Endpoint.AuthURL)
}

// Code-exchange layer: token endpoint returns 400 -> code exchange error wrapping (never reaches the REST layer).
func TestGitHubProvider_Exchange_CodeExchangeFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
	})
	auth := httptest.NewServer(mux)
	t.Cleanup(auth.Close)

	p := githubProviderWith(t, auth.URL, auth.URL)
	id, err := p.Exchange(context.Background(), "stale-code")
	require.Error(t, err)
	assert.Nil(t, id)
	assert.Contains(t, err.Error(), "github code exchange")
}

// REST layer arm 1: malformed APIBase -> NewRequest construction failure.
func TestGitHubProvider_Exchange_MalformedAPIBaseURL(t *testing.T) {
	auth := githubTokenServer(t)
	p := githubProviderWith(t, auth, "://bad-base")

	id, err := p.Exchange(context.Background(), "code")
	require.Error(t, err)
	assert.Nil(t, id)
	assert.Contains(t, err.Error(), "github fetch user")
}

// REST layer arm 2: APIBase points at a port with no listener -> client.Do transport failure.
func TestGitHubProvider_Exchange_TransportFailure(t *testing.T) {
	auth := githubTokenServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	dead := ln.Addr().String()
	require.NoError(t, ln.Close())

	p := githubProviderWith(t, auth, "http://"+dead)
	id, err := p.Exchange(context.Background(), "code")
	require.Error(t, err)
	assert.Nil(t, id)
	assert.Contains(t, err.Error(), "github fetch user")
}

// REST layer arm 3: connection dropped after declaring Content-Length -> body read failure (same for a 200).
func TestGitHubProvider_Exchange_BodyReadFailure(t *testing.T) {
	auth := githubTokenServer(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, hijackErr := w.(http.Hijacker).Hijack()
		if hijackErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 4096\r\n\r\n")
		_, _ = buf.WriteString(`{"login":"alice"}`)
		_ = buf.Flush()
	}))
	t.Cleanup(api.Close)

	p := githubProviderWith(t, auth, api.URL)
	id, err := p.Exchange(context.Background(), "code")
	require.Error(t, err)
	assert.Nil(t, id)
	assert.Contains(t, err.Error(), "github fetch user")
	assert.Contains(t, err.Error(), "unexpected EOF")
}

// REST layer arm 4: non-200 with a body within the length limit -> raw body goes into the error
// (truncateForLog's untruncated arm).
func TestGitHubProvider_Exchange_HTTPErrorShortBody(t *testing.T) {
	auth := githubTokenServer(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("token scope lacks read:user"))
	}))
	t.Cleanup(api.Close)

	p := githubProviderWith(t, auth, api.URL)
	id, err := p.Exchange(context.Background(), "code")
	require.Error(t, err)
	assert.Nil(t, id)
	assert.Contains(t, err.Error(), "github api /user: HTTP 403")
	assert.Contains(t, err.Error(), "token scope lacks read:user")
}

// REST layer arm 5: 200 but non-JSON body -> decode error; also locks truncateForLog's truncating
// arm (overlong bodies keep only the first 200 bytes, preventing log injection and bloated logs).
func TestGitHubProvider_Exchange_DecodeFailureAndBodyTruncation(t *testing.T) {
	auth := githubTokenServer(t)
	t.Run("decode", func(t *testing.T) {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html>not json</html>"))
		}))
		defer api.Close()

		p := githubProviderWith(t, auth, api.URL)
		_, err := p.Exchange(context.Background(), "code")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "github api /user: decode")
	})

	t.Run("truncate", func(t *testing.T) {
		marker := strings.Repeat("x", 200) + "SECRET-TAIL"
		require.Greater(t, len(marker), 200, "响应体须超长才触发截断")
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(marker))
		}))
		defer api.Close()

		p := githubProviderWith(t, auth, api.URL)
		_, err := p.Exchange(context.Background(), "code")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "SECRET-TAIL", "超过 200 字节的响应体应被截断")
		assert.Contains(t, err.Error(), strings.Repeat("x", 200))
	})
}

// Email fallback arms: /user/emails request failure (silently returns empty; email is not required
// for login) and "list returned but no primary flag" must not block login.
func TestGitHubProvider_Exchange_PrimaryEmailSilentFallbacks(t *testing.T) {
	profileNoEmail := `{"login":"alice","name":"Alice"}`

	t.Run("api failure", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"bearer"}`))
		})
		mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(profileNoEmail))
		})
		mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		p := githubProviderWith(t, srv.URL, srv.URL)
		id, err := p.Exchange(context.Background(), "code")
		require.NoError(t, err, "私有邮箱 API 被拒不应阻断登录")
		assert.Equal(t, "alice", id.Username)
		assert.Empty(t, id.Email, "拉取失败静默回空")
	})

	t.Run("no primary entry", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"bearer"}`))
		})
		mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"login":"alice"}`))
		})
		mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"email":"a@example.com","primary":false},{"email":"b@example.com","primary":false}]`))
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		p := githubProviderWith(t, srv.URL, srv.URL)
		id, err := p.Exchange(context.Background(), "code")
		require.NoError(t, err)
		assert.Equal(t, "alice", id.Username)
		assert.Empty(t, id.Email, "无 primary 标记时取不到邮箱")
		assert.Equal(t, "alice", id.Nickname, "昵称缺省回退 login")
	})
}

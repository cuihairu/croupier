package identity

// Coverage sweep round 27 (wt-api): wechat.go / genericoauth.go (landed in 964e40b) remaining
// error wings - both providers' Kind identifiers, WeChat constructor default-base fallback,
// and the full error domain of Exchange / apiGet / fetchUserInfo (token exchange failure,
// userinfo non-200 / bad JSON, invalid-URL NewRequest, transport failure, body-read error
// from a dropped post-Content-Length connection, openid-missing and double-missing fallbacks).
// Style: this package's stdlib testing; fault injection all via httptest / raw listeners, zero egress.

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// startTruncatingServer starts a raw server declaring a Content-Length far larger than what it
// actually sends and then drops the connection: the client's io.ReadAll is guaranteed to get
// unexpected EOF - the only deterministic injection shape for the ReadAll error branch.
func startTruncatingServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 4096)
				_, _ = c.Read(buf) // discard the request headers, reply immediately
				_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2048\r\nContent-Type: application/json\r\n\r\n{\"partial\":"))
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return "http://" + ln.Addr().String()
}

// TestProviderKindIdentifiers both providers' Kind identifiers (previously 0%) + the WeChat
// constructor's default-base fallback (empty AuthBase/APIBase strings -> official domains).
func TestProviderKindIdentifiers(t *testing.T) {
	gen, err := NewGenericOAuthProvider(GenericOAuthConfig{
		ClientID: "cid", ClientSecret: "cs",
		AuthURL:     "https://sso.example.com/authorize",
		TokenURL:    "https://sso.example.com/token",
		UserInfoURL: "https://sso.example.com/user",
	})
	if err != nil {
		t.Fatalf("new generic provider: %v", err)
	}
	if gen.Kind() != KindGenericOAuth {
		t.Fatalf("generic kind = %q", gen.Kind())
	}

	wx, err := NewWeChatProvider(WeChatConfig{AppID: "wx-app", AppSecret: "wx-secret"})
	if err != nil {
		t.Fatalf("new wechat provider: %v", err)
	}
	if wx.Kind() != KindWeChat {
		t.Fatalf("wechat kind = %q", wx.Kind())
	}
	// default-base fallback: the auth page points at the official open-platform domain
	if wx.authBase != "https://open.weixin.qq.com" || wx.apiBase != "https://api.weixin.qq.com" {
		t.Fatalf("default bases = %q / %q", wx.authBase, wx.apiBase)
	}
	if !strings.HasPrefix(wx.AuthCodeURL("s"), "https://open.weixin.qq.com/connect/qrconnect?") {
		t.Fatalf("auth url not on default base: %q", wx.AuthCodeURL("s"))
	}
}

// TestGenericOAuth_ExchangeWings Exchange's two failure layers: token endpoint exchange failure,
// then userinfo fetching failing after the token step succeeded (non-200 passed through).
func TestGenericOAuth_ExchangeWings(t *testing.T) {
	// token endpoint fails outright (closed server -> transport-level error)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	dead.Close()
	p, err := NewGenericOAuthProvider(GenericOAuthConfig{
		ClientID: "cid", ClientSecret: "cs",
		AuthURL:     "https://sso.example.com/authorize",
		TokenURL:    dead.URL,
		UserInfoURL: "https://sso.example.com/user",
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if _, err := p.Exchange(context.Background(), "code"); err == nil || !strings.Contains(err.Error(), "generic-oauth code exchange") {
		t.Fatalf("token exchange failure not surfaced: %v", err)
	}

	// token succeeds, userinfo returns 500 -> fetchUserInfo error passed through Exchange
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","token_type":"bearer"}`))
	}))
	defer tokenSrv.Close()
	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer userSrv.Close()
	p2, err := NewGenericOAuthProvider(GenericOAuthConfig{
		ClientID: "cid", ClientSecret: "cs",
		AuthURL:     "https://sso.example.com/authorize",
		TokenURL:    tokenSrv.URL,
		UserInfoURL: userSrv.URL,
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if _, err := p2.Exchange(context.Background(), "code"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("userinfo failure not surfaced: %v", err)
	}
}

// TestGenericOAuth_FetchUserInfoWings four direct wings of fetchUserInfo: NewRequest failure on
// an invalid URL, transport failure, interrupted body read, and bad-JSON decode failure.
func TestGenericOAuth_FetchUserInfoWings(t *testing.T) {
	p := &GenericOAuthProvider{userInfoURL: "http://exa mple.com/user", client: http.DefaultClient}
	if _, err := p.fetchUserInfo(context.Background(), "at"); err == nil {
		t.Fatal("invalid userinfo url must fail NewRequest")
	}

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	dead.Close()
	p2 := &GenericOAuthProvider{userInfoURL: dead.URL + "/user", client: http.DefaultClient}
	if _, err := p2.fetchUserInfo(context.Background(), "at"); err == nil || !strings.Contains(err.Error(), "generic-oauth userinfo") {
		t.Fatalf("transport failure not surfaced: %v", err)
	}

	trunc := &GenericOAuthProvider{userInfoURL: startTruncatingServer(t), client: http.DefaultClient}
	if _, err := trunc.fetchUserInfo(context.Background(), "at"); err == nil {
		t.Fatal("truncated body must fail ReadAll")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer badJSON.Close()
	p3 := &GenericOAuthProvider{userInfoURL: badJSON.URL, client: http.DefaultClient}
	if _, err := p3.fetchUserInfo(context.Background(), "at"); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("bad json not surfaced: %v", err)
	}
}

// TestWeChat_ExchangeWings deep wings of Exchange: token response missing access_token/openid,
// and the token step succeeding while the userinfo fetch fails.
//
// Registered as unreachable (no fabricated cases, no deleted defensive branches): the openid
// fallback at the tail of Exchange (134) and the double-missing fallback (137) - the guard at 122
// above already rejects empty access_token/openid via TrimSpace, so past it TrimSpace(token.OpenID)
// must be non-empty, making `if openID == ""` at 134 always false and 137 unreachable (self-evident
// double insurance, same construction as the openapi unboundFunctionID "fn-" prefix exemption).
// openid semantically comes from the token endpoint; userinfo's openid is just a redundant field.
func TestWeChat_ExchangeWings(t *testing.T) {
	// errcode=0 but access_token/openid missing
	p, _ := newFakeWeChat(t, `{"errcode":0}`, `{}`, http.StatusOK)
	if _, err := p.Exchange(context.Background(), "c"); err == nil || !strings.Contains(err.Error(), "response missing access_token/openid") {
		t.Fatalf("missing token fields not surfaced: %v", err)
	}

	// token succeeds, userinfo returns 500
	userFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "access_token") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at","openid":"oid"}`))
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer userFail.Close()
	wx, err := NewWeChatProvider(WeChatConfig{
		AppID: "wx-app", AppSecret: "s", APIBase: userFail.URL,
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if _, err := wx.Exchange(context.Background(), "c"); err == nil || !strings.Contains(err.Error(), "wechat userinfo") {
		t.Fatalf("userinfo failure not surfaced: %v", err)
	}
}

// TestWeChat_APIGetWings four direct wings of apiGet: NewRequest failure on an invalid URL,
// transport failure, interrupted body read, and bad-JSON decode failure.
func TestWeChat_APIGetWings(t *testing.T) {
	var out map[string]any

	p := &WeChatProvider{apiBase: "http://exa mple.com", client: http.DefaultClient}
	if err := p.apiGet(context.Background(), "/x", &out); err == nil {
		t.Fatal("invalid apiBase must fail NewRequest")
	}

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	dead.Close()
	p2 := &WeChatProvider{apiBase: dead.URL, client: http.DefaultClient}
	if err := p2.apiGet(context.Background(), "/x", &out); err == nil {
		t.Fatal("transport failure must surface")
	}

	trunc := &WeChatProvider{apiBase: startTruncatingServer(t), client: http.DefaultClient}
	if err := trunc.apiGet(context.Background(), "/x", &out); err == nil {
		t.Fatal("truncated body must fail ReadAll")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer badJSON.Close()
	p3 := &WeChatProvider{apiBase: badJSON.URL, client: http.DefaultClient}
	if err := p3.apiGet(context.Background(), "/x", &out); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("bad json not surfaced: %v", err)
	}
}

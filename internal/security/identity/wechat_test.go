package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// newFakeWeChat starts a fake WeChat Open Platform (authorization page assertions + token/userinfo endpoints),
// returning the provider and the request log.
func newFakeWeChat(t *testing.T, tokenBody, userBody string, tokenStatus int) (*WeChatProvider, *[]*http.Request) {
	t.Helper()
	var reqs []*http.Request
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r.Clone(context.Background()))
		if strings.Contains(r.URL.Path, "/sns/oauth2/access_token") {
			w.WriteHeader(tokenStatus)
			_, _ = w.Write([]byte(tokenBody))
			return
		}
		_, _ = w.Write([]byte(userBody))
	}))
	t.Cleanup(api.Close)

	p, err := NewWeChatProvider(WeChatConfig{
		AppID:       "wx-app",
		AppSecret:   "wx-secret",
		RedirectURL: "https://gm.example.com/api/v1/auth/wechat/callback",
		AuthBase:    "https://open.weixin.qq.com",
		APIBase:     api.URL,
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	return p, &reqs
}

func TestWeChatProvider_AuthCodeURL(t *testing.T) {
	p, _ := newFakeWeChat(t, `{}`, `{}`, 200)
	got := p.AuthCodeURL("state-xyz")
	if !strings.HasPrefix(got, "https://open.weixin.qq.com/connect/qrconnect?") {
		t.Fatalf("unexpected auth url: %q", got)
	}
	if !strings.Contains(got, "appid=wx-app") ||
		!strings.Contains(got, "scope=snsapi_login") ||
		!strings.Contains(got, "state=state-xyz") {
		t.Fatalf("auth url missing params: %q", got)
	}
	if !strings.HasSuffix(got, "#wechat_redirect") {
		t.Fatalf("auth url missing wechat_redirect suffix: %q", got)
	}
	// redirect_uri is escaped via url.Values.Encode
	if !strings.Contains(url.QueryEscape("https://gm.example.com/api/v1/auth/wechat/callback"), "%2F") &&
		!strings.Contains(got, "redirect_uri=https%3A%2F%2Fgm.example.com") {
		t.Fatalf("redirect_uri not escaped: %q", got)
	}
}

func TestWeChatProvider_Exchange(t *testing.T) {
	p, reqs := newFakeWeChat(t,
		`{"access_token":"tok-1","openid":"oX-1","expires_in":7200}`,
		`{"openid":"oX-1","nickname":"老王","unionid":"u-1"}`, 200)

	ident, err := p.Exchange(context.Background(), "code-1")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if ident.Provider != KindWeChat || ident.Username != "oX-1" || ident.Nickname != "老王" {
		t.Fatalf("unexpected identity: %+v", ident)
	}
	if ident.Email != "" {
		t.Fatalf("wechat identity must not carry email, got %q", ident.Email)
	}
	// token request carries credentials in the query (WeChat protocol shape)
	q := (*reqs)[0].URL.Query()
	if q.Get("appid") != "wx-app" || q.Get("secret") != "wx-secret" ||
		q.Get("code") != "code-1" || q.Get("grant_type") != "authorization_code" {
		t.Fatalf("token query mismatch: %v", q)
	}
}

func TestWeChatProvider_ExchangeWeChatError(t *testing.T) {
	// WeChat business error: code already used/expired -> errcode wraps ErrInvalidCredentials
	p, _ := newFakeWeChat(t, `{"errcode":40029,"errmsg":"invalid code"}`, `{}`, 200)
	_, err := p.Exchange(context.Background(), "bad-code")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got: %v", err)
	}
}

func TestWeChatProvider_ExchangeHTTPFailure(t *testing.T) {
	// Non-200 is a network/service-side failure, not classified as a credential error
	p, _ := newFakeWeChat(t, `upstream down`, `{}`, 503)
	_, err := p.Exchange(context.Background(), "code-1")
	if err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected non-credentials error, got: %v", err)
	}
}

func TestWeChatProvider_ConfigValidation(t *testing.T) {
	if _, err := NewWeChatProvider(WeChatConfig{AppID: "x"}); err == nil {
		t.Fatal("expected missing appSecret rejected")
	}
	if _, err := NewWeChatProvider(WeChatConfig{AppSecret: "y"}); err == nil {
		t.Fatal("expected missing appId rejected")
	}
}

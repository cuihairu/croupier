package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// KindWeChat is the kind identifier of the WeChat Open Platform QR login provider (auth.wechat.*).
const KindWeChat = "wechat"

// WeChatConfig holds parameters for WeChat Open Platform "QR login for web apps".
//
// Semantic boundary: WeChat provides no email; username is the openid (unique per app). unionid
// under the same open platform account is not the identity primary key -- openid stays unchanged
// across standalone/open-platform migrations, so the key favors stability (unionid mapping later).
type WeChatConfig struct {
	// AppID / AppSecret are the WeChat Open Platform web app credentials.
	AppID     string
	AppSecret string
	// RedirectURL is the callback URL (must match the open platform's
	// "authorized callback domain"), e.g. "https://croupier.example.com/api/v1/auth/wechat/callback".
	RedirectURL string
	// AuthBase overrides the authorization page base URL (default https://open.weixin.qq.com; injectable in tests).
	AuthBase string
	// APIBase overrides the sns API base URL (default https://api.weixin.qq.com; injectable in tests).
	APIBase string
}

// WeChatProvider authenticates via WeChat Open Platform QR login (qrconnect).
// The flow resembles the OAuth2 authorization code flow, but the token travels
// in plaintext GET query (appid/secret as client credentials) and the identity is
// exchanged via /sns/userinfo with access_token+openid; hence a standalone OAuthProvider.
type WeChatProvider struct {
	appID       string
	appSecret   string
	redirectURL string
	authBase    string
	apiBase     string
	client      *http.Client
}

// NewWeChatProvider creates a WeChat provider (no network dependency: requests are only made during authentication).
func NewWeChatProvider(cfg WeChatConfig) (*WeChatProvider, error) {
	if strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.AppSecret) == "" {
		return nil, errors.New("wechat: appId/appSecret is required")
	}
	authBase := strings.TrimRight(cfg.AuthBase, "/")
	if authBase == "" {
		authBase = "https://open.weixin.qq.com"
	}
	apiBase := strings.TrimRight(cfg.APIBase, "/")
	if apiBase == "" {
		apiBase = "https://api.weixin.qq.com"
	}
	return &WeChatProvider{
		appID:       strings.TrimSpace(cfg.AppID),
		appSecret:   strings.TrimSpace(cfg.AppSecret),
		redirectURL: cfg.RedirectURL,
		authBase:    authBase,
		apiBase:     apiBase,
		client:      &http.Client{},
	}, nil
}

// Kind implements OAuthProvider.
func (p *WeChatProvider) Kind() string { return KindWeChat }

// AuthCodeURL implements OAuthProvider: builds the QR login page URL (qrconnect).
// scope is fixed to snsapi_login; the #wechat_redirect suffix is required by WeChat's protocol.
func (p *WeChatProvider) AuthCodeURL(state string) string {
	q := url.Values{}
	q.Set("appid", p.appID)
	q.Set("redirect_uri", p.RedirectURLOf())
	q.Set("response_type", "code")
	q.Set("scope", "snsapi_login")
	q.Set("state", state)
	return p.authBase + "/connect/qrconnect?" + q.Encode() + "#wechat_redirect"
}

// RedirectURLOf returns the callback URL (used by test assertions).
func (p *WeChatProvider) RedirectURLOf() string { return p.redirectURL }

// snsToken is the /sns/oauth2/access_token response (only access_token/openid are used;
// WeChat success responses carry no refresh_token, which does not apply here -- use and discard).
type snsToken struct {
	AccessToken string `json:"access_token"`
	OpenID      string `json:"openid"`
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
}

// snsUser is the /sns/userinfo response (email does not exist in the WeChat protocol).
type snsUser struct {
	OpenID   string `json:"openid"`
	Nickname string `json:"nickname"`
	UnionID  string `json:"unionid"`
}

// Exchange implements OAuthProvider: exchanges the code for an access_token, then fetches the user identity.
// WeChat-side business errors (errcode != 0, e.g. code already used/expired) return an error wrapping
// ErrInvalidCredentials so callers can tell them apart from network failures.
func (p *WeChatProvider) Exchange(ctx context.Context, code string) (*Identity, error) {
	q := url.Values{}
	q.Set("appid", p.appID)
	q.Set("secret", p.appSecret)
	q.Set("code", code)
	q.Set("grant_type", "authorization_code")
	var token snsToken
	if err := p.apiGet(ctx, "/sns/oauth2/access_token?"+q.Encode(), &token); err != nil {
		return nil, fmt.Errorf("wechat token: %w", err)
	}
	if token.ErrCode != 0 {
		return nil, fmt.Errorf("wechat token: errcode=%d %s: %w", token.ErrCode, token.ErrMsg, ErrInvalidCredentials)
	}
	if strings.TrimSpace(token.AccessToken) == "" || strings.TrimSpace(token.OpenID) == "" {
		return nil, errors.New("wechat token: response missing access_token/openid")
	}

	uq := url.Values{}
	uq.Set("access_token", token.AccessToken)
	uq.Set("openid", token.OpenID)
	var user snsUser
	if err := p.apiGet(ctx, "/sns/userinfo?"+uq.Encode(), &user); err != nil {
		return nil, fmt.Errorf("wechat userinfo: %w", err)
	}
	openID := strings.TrimSpace(token.OpenID)
	if openID == "" {
		openID = strings.TrimSpace(user.OpenID)
	}
	if openID == "" {
		return nil, errors.New("wechat: identity has no openid")
	}
	return &Identity{
		Provider: KindWeChat,
		Username: openID,
		Nickname: firstNonEmpty(strings.TrimSpace(user.Nickname), openID),
	}, nil
}

func (p *WeChatProvider) apiGet(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.apiBase+path, nil)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("wechat api: HTTP %d: %s", resp.StatusCode, truncateForLog(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("wechat api: decode: %w", err)
	}
	return nil
}

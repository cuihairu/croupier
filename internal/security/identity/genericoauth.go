package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"golang.org/x/oauth2"
)

// KindGenericOAuth is the kind identifier for the custom OAuth2 provider (auth.genericoauth.*).
const KindGenericOAuth = "generic-oauth"

// GenericOAuthConfig holds the parameters for custom OAuth2 (authorization code flow) login. It adapts any
// identity source that follows the standard authorization code flow (Keycloak/Authentik/Auth0/
// Gitea/enterprise intranet SSO, etc.), with identity fields mapped via the UserInfo endpoint's JSON attributes.
type GenericOAuthConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// AuthURL / TokenURL are the authorization and token endpoints of the identity source (required).
	AuthURL  string
	TokenURL string
	// UserInfoURL is the endpoint to exchange for identity (required), requested with a Bearer access token,
	// and the response must be a JSON object.
	UserInfoURL string
	// Scopes are the authorization scopes (may be empty).
	Scopes []string
	// UsernameField / NicknameField / EmailField are the attribute names in the UserInfo JSON
	// (default username / name / email; only top-level fields are supported, nested attributes
	// are the IdP-side mapping responsibility, and this implementation does no JSON Path evaluation).
	UsernameField string
	NicknameField string
	EmailField    string
	// HTTPClient overrides the outbound client (tests inject httptest; leave empty in production).
	HTTPClient *http.Client
}

// GenericOAuthProvider implements a custom identity source for the standard OAuth2 authorization code flow.
type GenericOAuthProvider struct {
	oauth2Config oauth2.Config
	userInfoURL  string
	fieldMap     genericFieldMap
	client       *http.Client
}

type genericFieldMap struct {
	username string
	nickname string
	email    string
}

// NewGenericOAuthProvider creates a custom OAuth2 provider (no network dependency: construction only does
// parameter validation, requests are made only at authentication time - same lazy timing as GitHub).
func NewGenericOAuthProvider(cfg GenericOAuthConfig) (*GenericOAuthProvider, error) {
	if strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" {
		return nil, errors.New("generic-oauth: clientId/clientSecret is required")
	}
	if strings.TrimSpace(cfg.AuthURL) == "" || strings.TrimSpace(cfg.TokenURL) == "" {
		return nil, errors.New("generic-oauth: authUrl/tokenUrl is required")
	}
	if strings.TrimSpace(cfg.UserInfoURL) == "" {
		return nil, errors.New("generic-oauth: userInfoUrl is required")
	}
	return &GenericOAuthProvider{
		oauth2Config: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint: oauth2.Endpoint{
				AuthURL:  cfg.AuthURL,
				TokenURL: cfg.TokenURL,
			},
			RedirectURL: cfg.RedirectURL,
			Scopes:      cfg.Scopes,
		},
		userInfoURL: strings.TrimSpace(cfg.UserInfoURL),
		fieldMap: genericFieldMap{
			username: firstNonEmpty(cfg.UsernameField, "username"),
			nickname: firstNonEmpty(cfg.NicknameField, "name"),
			email:    firstNonEmpty(cfg.EmailField, "email"),
		},
		client: cfg.HTTPClient,
	}, nil
}

// Kind implements OAuthProvider.
func (p *GenericOAuthProvider) Kind() string { return KindGenericOAuth }

// AuthCodeURL implements OAuthProvider.
func (p *GenericOAuthProvider) AuthCodeURL(state string) string {
	return p.oauth2Config.AuthCodeURL(state)
}

// Exchange implements OAuthProvider: after exchanging the authorization code for a token it requests the UserInfo endpoint,
// and extracts identity per the attribute mapping. A missing or empty Username attribute is treated as failure (required for login);
// Nickname falls back to Username; a missing Email is empty (not required).
func (p *GenericOAuthProvider) Exchange(ctx context.Context, code string) (*Identity, error) {
	token, err := p.oauth2Config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("generic-oauth code exchange: %w", err)
	}

	attrs, err := p.fetchUserInfo(ctx, token.AccessToken)
	if err != nil {
		return nil, err
	}

	username := strings.TrimSpace(stringField(attrs, p.fieldMap.username))
	if username == "" {
		return nil, fmt.Errorf("generic-oauth: userinfo has no %q field", p.fieldMap.username)
	}
	nickname := strings.TrimSpace(stringField(attrs, p.fieldMap.nickname))
	return &Identity{
		Provider: KindGenericOAuth,
		Username: username,
		Nickname: firstNonEmpty(nickname, username),
		Email:    strings.TrimSpace(stringField(attrs, p.fieldMap.email)),
	}, nil
}

func (p *GenericOAuthProvider) fetchUserInfo(ctx context.Context, accessToken string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.userInfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	client := p.client
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("generic-oauth userinfo: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("generic-oauth userinfo: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("generic-oauth userinfo: HTTP %d: %s", resp.StatusCode, truncateForLog(string(body)))
	}
	var attrs map[string]any
	if err := json.Unmarshal(body, &attrs); err != nil {
		return nil, fmt.Errorf("generic-oauth userinfo: decode: %w", err)
	}
	return attrs, nil
}

// stringField fetches a top-level string attribute from a JSON object (numbers/booleans don't apply).
func stringField(attrs map[string]any, key string) string {
	v, _ := attrs[key].(string)
	return v
}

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
	"golang.org/x/oauth2/github"
)

// GitHubConfig holds parameters for GitHub OAuth App login.
type GitHubConfig struct {
	// ClientID / ClientSecret are the GitHub OAuth App credentials.
	ClientID     string
	ClientSecret string
	// RedirectURL is the callback URL, which must match the GitHub App registration,
	// e.g. "https://croupier.example.com/api/v1/auth/github/callback".
	RedirectURL string
	// APIBase overrides the GitHub API base URL (for self-hosted enterprise instances; httptest injection in tests).
	APIBase string
	// AuthBase overrides the GitHub authorization/token endpoint base URL (same as above, default github.com).
	AuthBase string
}

// GitHubProvider authenticates via the standard OAuth2 authorization code flow
// (not OIDC: GitHub issues no id_token; identity is fetched via REST API /user and /user/emails).
type GitHubProvider struct {
	oauth2Config oauth2.Config
	apiBase      string
	authBase     string
	client       *http.Client
}

// NewGitHubProvider creates a GitHub provider (no network dependency: endpoints are
// static and requests are only made during authentication, like LDAP's failure timing).
func NewGitHubProvider(cfg GitHubConfig) (*GitHubProvider, error) {
	if strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" {
		return nil, errors.New("github: clientId/clientSecret is required")
	}
	authBase := strings.TrimRight(cfg.AuthBase, "/")
	apiBase := strings.TrimRight(cfg.APIBase, "/")
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	// Default endpoints come from the x/oauth2 github constants; self-hosted instances override via AuthBase.
	endpoint := github.Endpoint
	if authBase != "" {
		endpoint = oauth2.Endpoint{
			AuthURL:  authBase + "/login/oauth/authorize",
			TokenURL: authBase + "/login/oauth/access_token",
		}
	}
	return &GitHubProvider{
		oauth2Config: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     endpoint,
			RedirectURL:  cfg.RedirectURL,
			Scopes:       []string{"read:user", "user:email"},
		},
		apiBase:  apiBase,
		authBase: authBase,
		client:   &http.Client{},
	}, nil
}

// Kind implements OAuthProvider.
func (p *GitHubProvider) Kind() string { return KindGitHub }

// AuthCodeURL implements OAuthProvider: builds the authorization URL redirecting to GitHub.
func (p *GitHubProvider) AuthCodeURL(state string) string {
	return p.oauth2Config.AuthCodeURL(state)
}

// Exchange implements OAuthProvider: exchanges the code for a token, then fetches the identity via REST API.
// Username is the GitHub login (always present and unique); email prefers the profile primary
// address, falling back to the /user/emails primary when the email is private.
func (p *GitHubProvider) Exchange(ctx context.Context, code string) (*Identity, error) {
	token, err := p.oauth2Config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("github code exchange: %w", err)
	}

	var profile struct {
		Login string `json:"login"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := p.apiGet(ctx, token.AccessToken, "/user", &profile); err != nil {
		return nil, fmt.Errorf("github fetch user: %w", err)
	}
	if strings.TrimSpace(profile.Login) == "" {
		return nil, errors.New("github: profile has no login")
	}

	email := strings.TrimSpace(profile.Email)
	if email == "" {
		email = p.primaryEmail(ctx, token.AccessToken)
	}

	return &Identity{
		Provider: KindGitHub,
		Username: profile.Login,
		Nickname: firstNonEmpty(strings.TrimSpace(profile.Name), profile.Login),
		Email:    email,
	}, nil
}

// primaryEmail fetches /user/emails for the primary email; failures silently return ""
// (email is not required for login, so a private-email API rejection must not block login).
func (p *GitHubProvider) primaryEmail(ctx context.Context, accessToken string) string {
	var emails []struct {
		Email   string `json:"email"`
		Primary bool   `json:"primary"`
	}
	if err := p.apiGet(ctx, accessToken, "/user/emails", &emails); err != nil {
		return ""
	}
	for _, e := range emails {
		if e.Primary {
			return strings.TrimSpace(e.Email)
		}
	}
	return ""
}

func (p *GitHubProvider) apiGet(ctx context.Context, accessToken, path string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.apiBase+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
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
		return fmt.Errorf("github api %s: HTTP %d: %s", path, resp.StatusCode, truncateForLog(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("github api %s: decode: %w", path, err)
	}
	return nil
}

func truncateForLog(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

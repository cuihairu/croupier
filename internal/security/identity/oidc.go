package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	oidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// OIDCConfig holds the parameters for an OIDC provider.
type OIDCConfig struct {
	// Issuer is the identity source issuer address, e.g. "https://keycloak.example.com/realms/main".
	// The provider automatically discovers /.well-known/openid-configuration.
	Issuer string
	// ClientID / ClientSecret are the OAuth2 client credentials registered on this platform.
	ClientID     string
	ClientSecret string
	// RedirectURL is the callback address, which must match the identity source registration,
	// e.g. "https://croupier.example.com/api/auth/oidc/callback".
	RedirectURL string
	// Scopes default to ["openid","profile","email"].
	Scopes []string
	// UsernameClaim is the claim from which the login name is extracted from id_token, default "preferred_username".
	UsernameClaim string
}

// OIDCProvider authenticates based on the standard OIDC authorization code flow.
type OIDCProvider struct {
	provider      *oidc.Provider
	oauth2Config  oauth2.Config
	verifier      *oidc.IDTokenVerifier
	usernameClaim string
}

// NewOIDCProvider creates an OIDC provider; construction visits the Issuer's discovery endpoint.
func NewOIDCProvider(ctx context.Context, cfg OIDCConfig) (*OIDCProvider, error) {
	if strings.TrimSpace(cfg.Issuer) == "" {
		return nil, errors.New("oidc: issuer is required")
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	scopes := cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	usernameClaim := cfg.UsernameClaim
	if usernameClaim == "" {
		usernameClaim = "preferred_username"
	}
	return &OIDCProvider{
		provider: provider,
		oauth2Config: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     provider.Endpoint(),
			RedirectURL:  cfg.RedirectURL,
			Scopes:       scopes,
		},
		verifier:      provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		usernameClaim: usernameClaim,
	}, nil
}

// Kind implements OAuthProvider.
func (p *OIDCProvider) Kind() string { return KindOIDC }

// AuthCodeURL implements OAuthProvider: generates the authorization URL that redirects to the identity source.
func (p *OIDCProvider) AuthCodeURL(state string) string {
	return p.oauth2Config.AuthCodeURL(state)
}

// Exchange implements OAuthProvider: exchanges the authorization code for a token, verifies the id_token signature and issuer,
// and extracts identity from claims. When the username claim is missing, falls back to sub then email.
func (p *OIDCProvider) Exchange(ctx context.Context, code string) (*Identity, error) {
	token, err := p.oauth2Config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("oidc code exchange: %w", err)
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, errors.New("oidc: no id_token in token response")
	}
	idToken, err := p.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("oidc verify id_token: %w", err)
	}

	var claims map[string]interface{}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("oidc parse claims: %w", err)
	}

	username := claimString(claims, p.usernameClaim)
	if username == "" {
		username = claimString(claims, "sub")
	}
	if username == "" {
		username = claimString(claims, "email")
	}
	if username == "" {
		return nil, fmt.Errorf("oidc: id_token has no usable username claim (tried %q, sub, email)", p.usernameClaim)
	}

	ident := &Identity{
		Provider: KindOIDC,
		Username: strings.TrimSpace(username),
		Nickname: firstNonEmpty(claimString(claims, "name"), claimString(claims, "given_name"), username),
		Email:    claimString(claims, "email"),
	}
	return ident, nil
}

func claimString(claims map[string]interface{}, key string) string {
	v, ok := claims[key]
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

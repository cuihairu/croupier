package config

import (
	"time"

	"gopkg.in/yaml.v3"
)

type AuthConfig struct {
	JWTSecret   string `json:"jwtSecret,omitempty" yaml:"jwtSecret,omitempty"`
	RBACConfig  string `json:"rbacConfig,omitempty" yaml:"rbacConfig,omitempty"`
	UsersConfig string `json:"usersConfig,omitempty" yaml:"usersConfig,omitempty"`
	GamesConfig string `json:"gamesConfig,omitempty" yaml:"gamesConfig,omitempty"`
	// AllowDefaultCredentials allows the factory default plaintext password
	// (admin123) in the bootstrap config to be stored as-is; test configs only.
	// Default false: first-boot seeding replaces the factory default with a
	// random password and logs it once at startup (CR-FIX-27).
	AllowDefaultCredentials bool `json:"allowDefaultCredentials,omitempty" yaml:"allowDefaultCredentials,omitempty"`
	// GamesSeedReconcile enables manifest reconciliation on existing databases:
	// missing games.json entries are seeded idempotently (existing games are
	// untouched, deleted ones recreated); false keeps first-install semantics.
	GamesSeedReconcile bool `json:"gamesSeedReconcile,omitempty" yaml:"gamesSeedReconcile,omitempty"`
	// LoginLockout configures temporary lockout after repeated password
	// failures for local accounts only (LDAP/OIDC failure counts are external).
	LoginLockout LoginLockoutConfig `json:"loginLockout,omitempty" yaml:"loginLockout,omitempty"`
	// Providers configures external identity sources; all off by default.
	Providers AuthProvidersConfig `json:"providers,omitempty" yaml:"providers,omitempty"`
}

// LoginLockoutConfig describes the login-failure lockout policy for local
// accounts; zero value uses defaults: 5 failures threshold, 15 minute lock.
type LoginLockoutConfig struct {
	// Threshold is the consecutive-failure lockout threshold; <=0 uses the default 5.
	Threshold int `json:"threshold,omitempty" yaml:"threshold,omitempty"`
	// LockMinutes is the lockout duration in minutes; <=0 uses the default 15.
	LockMinutes int `json:"lockMinutes,omitempty" yaml:"lockMinutes,omitempty"`
}

// LoginLockoutDefaults returns the lockout config after applying defaults.
func (c LoginLockoutConfig) LoginLockoutDefaults() (threshold int, lock time.Duration) {
	threshold = c.Threshold
	if threshold <= 0 {
		threshold = 5
	}
	lock = time.Duration(c.LockMinutes) * time.Minute
	if lock <= 0 {
		lock = 15 * time.Minute
	}
	return threshold, lock
}

// AuthProvidersConfig summarizes the external identity provider configs.
type AuthProvidersConfig struct {
	Local        LocalProviderConfig        `json:"local,omitempty" yaml:"local,omitempty"`
	LDAP         LDAPProviderConfig         `json:"ldap,omitempty" yaml:"ldap,omitempty"`
	OIDC         OIDCProviderConfig         `json:"oidc,omitempty" yaml:"oidc,omitempty"`
	GitHub       GitHubProviderConfig       `json:"github,omitempty" yaml:"github,omitempty"`
	WeChat       WeChatProviderConfig       `json:"wechat,omitempty" yaml:"wechat,omitempty"`
	GenericOAuth GenericOAuthProviderConfig `json:"genericoauth,omitempty" yaml:"genericoauth,omitempty"`
	Register     RegisterConfig             `json:"register,omitempty" yaml:"register,omitempty"`
}

// RegisterConfig describes self-service registration (OPEN-ISSUES #51b);
// anonymous POST /api/v1/auth/register creates local accounts with DefaultRoles (default viewer).
type RegisterConfig struct {
	Enabled      bool     `json:"enabled" yaml:"enabled"`
	DefaultRoles []string `json:"defaultRoles,omitempty" yaml:"defaultRoles,omitempty"`
}

// LDAPProviderConfig describes how to connect to and validate an LDAP directory.
type LDAPProviderConfig struct {
	Enabled            bool   `json:"enabled" yaml:"enabled"`
	Addr               string `json:"addr" yaml:"addr"`
	BaseDN             string `json:"baseDn" yaml:"baseDn"`
	BindDN             string `json:"bindDn,omitempty" yaml:"bindDn,omitempty"`
	BindPassword       string `json:"bindPassword,omitempty" yaml:"bindPassword,omitempty"`
	UserFilter         string `json:"userFilter,omitempty" yaml:"userFilter,omitempty"`
	UserDNTemplate     string `json:"userDnTemplate,omitempty" yaml:"userDnTemplate,omitempty"`
	StartTLS           bool   `json:"startTls,omitempty" yaml:"startTls,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty" yaml:"insecureSkipVerify,omitempty"`
	// DefaultRoles lists local roles granted when JIT-creating an account.
	DefaultRoles []string `json:"defaultRoles,omitempty" yaml:"defaultRoles,omitempty"`
}

// OIDCProviderConfig describes the OIDC client and user mapping.
type OIDCProviderConfig struct {
	Enabled       bool     `json:"enabled" yaml:"enabled"`
	Issuer        string   `json:"issuer" yaml:"issuer"`
	ClientID      string   `json:"clientId" yaml:"clientId"`
	ClientSecret  string   `json:"clientSecret" yaml:"clientSecret"`
	RedirectURL   string   `json:"redirectUrl" yaml:"redirectUrl"`
	Scopes        []string `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	UsernameClaim string   `json:"usernameClaim,omitempty" yaml:"usernameClaim,omitempty"`
	// DefaultRoles lists local roles granted when JIT-creating an account.
	DefaultRoles []string `json:"defaultRoles,omitempty" yaml:"defaultRoles,omitempty"`
	// LoginSuccessURL is the frontend address to redirect to after a successful
	// callback with the token; empty means the callback returns JSON directly.
	LoginSuccessURL string `json:"loginSuccessUrl,omitempty" yaml:"loginSuccessUrl,omitempty"`
}

// LocalProviderConfig describes the built-in password login switch (admins table).
// Enabled defaults to true (nil means true); only explicit false disables local
// login, forcing external identity sources; disabling all login methods is
// rejected on save to prevent lockout.
type LocalProviderConfig struct {
	Enabled *bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// LocalEnabled normalizes nil -> true (enabled by default).
func (l LocalProviderConfig) LocalEnabled() bool {
	return l.Enabled == nil || *l.Enabled
}

// GitHubProviderConfig describes GitHub OAuth2 App login (standard code flow,
// identity via /user + /user/emails; JIT accounts follow OIDC semantics).
type GitHubProviderConfig struct {
	Enabled      bool   `json:"enabled" yaml:"enabled"`
	ClientID     string `json:"clientId,omitempty" yaml:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty" yaml:"clientSecret,omitempty"`
	RedirectURL  string `json:"redirectUrl,omitempty" yaml:"redirectUrl,omitempty"`
	// DefaultRoles lists local roles granted when JIT-creating an account.
	DefaultRoles []string `json:"defaultRoles,omitempty" yaml:"defaultRoles,omitempty"`
	// LoginSuccessURL has the same semantics as OIDC.
	LoginSuccessURL string `json:"loginSuccessUrl,omitempty" yaml:"loginSuccessUrl,omitempty"`
}

// WeChatProviderConfig describes WeChat Open Platform website QR login
// (qrconnect code flow, openid as the shadow account key; WeChat has no email).
type WeChatProviderConfig struct {
	Enabled   bool   `json:"enabled" yaml:"enabled"`
	AppID     string `json:"appId,omitempty" yaml:"appId,omitempty"`
	AppSecret string `json:"appSecret,omitempty" yaml:"appSecret,omitempty"`
	// RedirectURL must match the WeChat Open Platform authorized callback domain.
	RedirectURL string `json:"redirectUrl,omitempty" yaml:"redirectUrl,omitempty"`
	// DefaultRoles lists local roles granted when JIT-creating an account.
	DefaultRoles []string `json:"defaultRoles,omitempty" yaml:"defaultRoles,omitempty"`
	// LoginSuccessURL has the same semantics as OIDC.
	LoginSuccessURL string `json:"loginSuccessUrl,omitempty" yaml:"loginSuccessUrl,omitempty"`
}

// GenericOAuthProviderConfig describes custom OAuth2 identity sources (code
// flow, Keycloak/Authentik/enterprise SSO; identity fields mapped from UserInfo).
type GenericOAuthProviderConfig struct {
	Enabled      bool   `json:"enabled" yaml:"enabled"`
	ClientID     string `json:"clientId,omitempty" yaml:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty" yaml:"clientSecret,omitempty"`
	RedirectURL  string `json:"redirectUrl,omitempty" yaml:"redirectUrl,omitempty"`
	// AuthURL / TokenURL / UserInfoURL are the required identity-source endpoints.
	AuthURL     string `json:"authUrl,omitempty" yaml:"authUrl,omitempty"`
	TokenURL    string `json:"tokenUrl,omitempty" yaml:"tokenUrl,omitempty"`
	UserInfoURL string `json:"userInfoUrl,omitempty" yaml:"userInfoUrl,omitempty"`
	// Scopes is the authorization scope (comma-separated, split at build time).
	Scopes string `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	// UsernameField/NicknameField/EmailField are UserInfo JSON top-level keys
	// (default username/name/email; nested mapping is the IdP's responsibility).
	UsernameField string `json:"usernameField,omitempty" yaml:"usernameField,omitempty"`
	NicknameField string `json:"nicknameField,omitempty" yaml:"nicknameField,omitempty"`
	EmailField    string `json:"emailField,omitempty" yaml:"emailField,omitempty"`
	// DefaultRoles / LoginSuccessURL have the same semantics as OIDC.
	DefaultRoles    []string `json:"defaultRoles,omitempty" yaml:"defaultRoles,omitempty"`
	LoginSuccessURL string   `json:"loginSuccessUrl,omitempty" yaml:"loginSuccessUrl,omitempty"`
}

func (c *AuthConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain AuthConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		JWTSecret   string `yaml:"JWTSecret,omitempty"`
		RBACConfig  string `yaml:"RBACConfig,omitempty"`
		UsersConfig string `yaml:"UsersConfig,omitempty"`
		GamesConfig string `yaml:"GamesConfig,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.JWTSecret == "" {
		decoded.JWTSecret = compat.JWTSecret
	}
	if decoded.RBACConfig == "" {
		decoded.RBACConfig = compat.RBACConfig
	}
	if decoded.UsersConfig == "" {
		decoded.UsersConfig = compat.UsersConfig
	}
	if decoded.GamesConfig == "" {
		decoded.GamesConfig = compat.GamesConfig
	}
	*c = AuthConfig(decoded)
	return nil
}

package settings

import (
	"context"
	"strings"

	"github.com/cuihairu/croupier/internal/config"
)

// AuthSnapshot is a read view of the sign-in methods (external identity providers), with secrets masked.
type AuthSnapshot struct {
	Local        LocalAuthSnapshot    `json:"local"`
	GitHub       AuthProviderSnapshot `json:"github"`
	WeChat       AuthProviderSnapshot `json:"wechat"`
	GenericOAuth AuthProviderSnapshot `json:"genericoauth"`
	LDAP         AuthProviderSnapshot `json:"ldap"`
	OIDC         AuthProviderSnapshot `json:"oidc"`
	Register     AuthProviderSnapshot `json:"register"` // self-service registration (#51b): enabled + defaultRoles
	Email        EmailPolicySnapshot  `json:"email"`    // registration email policy (#51c)
}

// EmailPolicySnapshot is a read view of the registration email policy
// (OPEN-ISSUES #51c): an empty domain whitelist means unrestricted; alias
// restriction is off by default. The semantics are enforced by the auth
// service.Register registration chain.
type EmailPolicySnapshot struct {
	DomainWhitelist  string `json:"domainWhitelist"`
	AliasRestriction bool   `json:"aliasRestriction"`
	// VerificationRequired: email verification is required after registration
	// before sign-in is allowed (see the token chain in auth service #51c, second batch).
	VerificationRequired bool              `json:"verificationRequired"`
	Sources              map[string]string `json:"sources"`
}

// EmailPolicy resolves the register email policy.
func (l *Layered) EmailPolicy() EmailPolicySnapshot {
	snap := EmailPolicySnapshot{Sources: map[string]string{}}
	v, src, ok := l.GetString(context.Background(), KeyAuthEmailDomainWhitelist)
	if ok {
		snap.DomainWhitelist = v
		snap.Sources[KeyAuthEmailDomainWhitelist] = src
	} else {
		snap.Sources[KeyAuthEmailDomainWhitelist] = "default"
	}
	snap.AliasRestriction, snap.Sources[KeyAuthEmailAliasRestriction], _ = l.getBoolWithSource(KeyAuthEmailAliasRestriction, false)
	snap.VerificationRequired, snap.Sources[KeyAuthEmailVerificationRequired], _ = l.getBoolWithSource(KeyAuthEmailVerificationRequired, false)
	return snap
}

// LocalAuthSnapshot is a read view of the username/password sign-in switch
// (enabled by default; only an explicit false override disables it; see the
// auth.RefreshIdentityProviders anti-lockout guard for the preconditions).
type LocalAuthSnapshot struct {
	Enabled    bool   `json:"enabled"`
	Overridden bool   `json:"overridden"`
	Source     string `json:"source,omitempty"` // database/config
}

// AuthProviderSnapshot is the effective configuration of a single identity
// provider (secrets are only reported as set + last 4 chars).
type AuthProviderSnapshot struct {
	Enabled      bool              `json:"enabled"`
	Fields       map[string]string `json:"fields"`       // effective values of non-credential fields
	SecretSet    bool              `json:"secretSet"`    // whether the credential is set
	SecretMasked string            `json:"secretMasked"` // **** + last 4 chars
	Sources      map[string]string `json:"sources"`      // per-key source (database/yaml/default)
}

// AuthSnapshot resolves the identity provider settings (masked).
func (l *Layered) AuthSnapshot() AuthSnapshot {
	local := LocalAuthSnapshot{Enabled: true} // L1 default is enabled
	if v, src, ok := l.getBoolWithSource(KeyAuthLocalEnabled, true); ok {
		local.Overridden = true
		local.Source = src
		local.Enabled = v
	}
	return AuthSnapshot{
		Local:        local,
		GitHub:       l.authProviderSnapshot("github"),
		WeChat:       l.authProviderSnapshot("wechat"),
		GenericOAuth: l.authProviderSnapshot("genericoauth"),
		LDAP:         l.authProviderSnapshot("ldap"),
		OIDC:         l.authProviderSnapshot("oidc"),
		Register:     l.authProviderSnapshot("register"),
		Email:        l.EmailPolicy(),
	}
}

// SecurityPolicySnapshot is a read view of the account security policy
// (shared by the sign-in/password-change/account-creation validation chain and
// the settings page; all-zero = off, preserving the built-in baseline; the
// sole exception is ApprovalStepUpOTP, which defaults to true — approval
// step-up is a mandatory gate shipped in #75, so the default security posture
// is not relaxed; the #61 switch is only for one-click fallback if something
// goes wrong).
type SecurityPolicySnapshot struct {
	MFARequired              bool `json:"mfaRequired"`
	PasswordMinLength        int  `json:"passwordMinLength"`
	PasswordRequireUppercase bool `json:"passwordRequireUppercase"`
	PasswordRequireSpecial   bool `json:"passwordRequireSpecial"`
	PasswordMaxAgeDays       int  `json:"passwordMaxAgeDays"`
	ApprovalStepUpOTP        bool `json:"approvalStepUpOtp"`
}

// SecurityPolicy resolves the account security policy (defaults off;
// ApprovalStepUpOTP defaults on).
func (l *Layered) SecurityPolicy() SecurityPolicySnapshot {
	return SecurityPolicySnapshot{
		MFARequired:              l.GetBool(KeySecurityMFARequired, false),
		PasswordMinLength:        l.GetInt(KeySecurityPasswordMinLength, 0),
		PasswordRequireUppercase: l.GetBool(KeySecurityPasswordRequireUpper, false),
		PasswordRequireSpecial:   l.GetBool(KeySecurityPasswordRequireSpecial, false),
		PasswordMaxAgeDays:       l.GetInt(KeySecurityPasswordMaxAgeDays, 0),
		ApprovalStepUpOTP:        l.GetBool(KeySecurityApprovalStepUpOTP, true),
	}
}

func (l *Layered) authProviderSnapshot(kind string) AuthProviderSnapshot {
	ctx := context.Background()
	prefix := "auth." + kind + "."
	snap := AuthProviderSnapshot{Fields: map[string]string{}, Sources: map[string]string{}}
	snap.Enabled = l.GetBool(settingsKey(prefix+"enabled"), false)
	for _, f := range []string{"addr", "baseDn", "bindDn", "userFilter", "issuer", "clientId", "redirectUrl", "defaultRoles", "startTls", "successUrl", "appId", "authUrl", "tokenUrl", "userInfoUrl", "scopes", "usernameField", "nicknameField", "emailField"} {
		if v, src, ok := l.GetString(ctx, settingsKey(prefix+f)); ok && v != "" {
			snap.Fields[f] = v
			snap.Sources[f] = src
		}
	}
	// startTls is a bool; store its string view in Fields.
	if l.GetBool(settingsKey(prefix+"startTls"), false) {
		snap.Fields["startTls"] = "true"
	}
	var secretKey string
	switch kind {
	case "ldap":
		secretKey = KeyAuthLdapBindPassword
	case "github":
		secretKey = KeyAuthGitHubClientSecret
	case "wechat":
		secretKey = KeyAuthWeChatAppSecret
	case "genericoauth":
		secretKey = KeyAuthGenericOAuthClientSecret
	default:
		secretKey = KeyAuthOidcClientSecret
	}
	if v, src, ok := l.GetString(ctx, secretKey); ok && v != "" {
		snap.SecretSet = true
		snap.Sources["secret"] = src
		if len(v) > 4 {
			snap.SecretMasked = "****" + v[len(v)-4:]
		} else {
			snap.SecretMasked = "****"
		}
	}
	return snap
}

// AuthProviderConfig resolves the currently effective external identity
// provider configuration from layered settings (L3 DB overrides yaml; used
// for sign-in method hot refresh and Test Connection).
func (l *Layered) AuthProviderConfig() config.AuthProvidersConfig {
	ctx := context.Background()
	str := func(key string) string {
		v, _, ok := l.GetString(ctx, key)
		if !ok {
			return ""
		}
		return v
	}
	// secret uses the same source as str, but vault:// references in the value
	// are expanded through the secret box (todo 4251).
	secret := func(key string) string { return l.secretStr(ctx, key) }
	roles := func(key string) []string {
		raw := str(key)
		if raw == "" {
			return nil
		}
		parts := strings.Split(raw, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return config.AuthProvidersConfig{
		Local: config.LocalProviderConfig{
			// Enabled by default (true unless L3 overrides it); only an explicit
			// false disables username/password sign-in.
			Enabled: boolPtr(l.GetBool(KeyAuthLocalEnabled, true)),
		},
		LDAP: config.LDAPProviderConfig{
			Enabled:        l.GetBool(KeyAuthLdapEnabled, false),
			Addr:           str(KeyAuthLdapAddr),
			BaseDN:         str(KeyAuthLdapBaseDn),
			BindDN:         str(KeyAuthLdapBindDn),
			BindPassword:   secret(KeyAuthLdapBindPassword),
			UserFilter:     str(KeyAuthLdapUserFilter),
			StartTLS:       l.GetBool(KeyAuthLdapStartTLS, false),
			UserDNTemplate: str(KeyAuthLdapUserFilter), // compatibility: when filter is unset, the build side handles template fallback semantics
			DefaultRoles:   roles(KeyAuthLdapDefaultRoles),
		},
		OIDC: config.OIDCProviderConfig{
			Enabled:      l.GetBool(KeyAuthOidcEnabled, false),
			Issuer:       str(KeyAuthOidcIssuer),
			ClientID:     str(KeyAuthOidcClientId),
			ClientSecret: secret(KeyAuthOidcClientSecret),
			RedirectURL:  str(KeyAuthOidcRedirectUrl),
			DefaultRoles: roles(KeyAuthOidcDefaultRoles),
		},
		GitHub: config.GitHubProviderConfig{
			Enabled:         l.GetBool(KeyAuthGitHubEnabled, false),
			ClientID:        str(KeyAuthGitHubClientId),
			ClientSecret:    secret(KeyAuthGitHubClientSecret),
			RedirectURL:     str(KeyAuthGitHubRedirectUrl),
			DefaultRoles:    roles(KeyAuthGitHubDefaultRoles),
			LoginSuccessURL: str(KeyAuthGitHubSuccessURL),
		},
		WeChat: config.WeChatProviderConfig{
			Enabled:         l.GetBool(KeyAuthWeChatEnabled, false),
			AppID:           str(KeyAuthWeChatAppId),
			AppSecret:       secret(KeyAuthWeChatAppSecret),
			RedirectURL:     str(KeyAuthWeChatRedirectUrl),
			DefaultRoles:    roles(KeyAuthWeChatDefaultRoles),
			LoginSuccessURL: str(KeyAuthWeChatSuccessURL),
		},
		GenericOAuth: config.GenericOAuthProviderConfig{
			Enabled:       l.GetBool(KeyAuthGenericOAuthEnabled, false),
			ClientID:      str(KeyAuthGenericOAuthClientId),
			ClientSecret:  secret(KeyAuthGenericOAuthClientSecret),
			RedirectURL:   str(KeyAuthGenericOAuthRedirectUrl),
			AuthURL:       str(KeyAuthGenericOAuthAuthUrl),
			TokenURL:      str(KeyAuthGenericOAuthTokenUrl),
			UserInfoURL:   str(KeyAuthGenericOAuthUserInfoUrl),
			Scopes:        str(KeyAuthGenericOAuthScopes),
			UsernameField: str(KeyAuthGenericOAuthUsernameField),
			NicknameField: str(KeyAuthGenericOAuthNicknameField),
			EmailField:    str(KeyAuthGenericOAuthEmailField),
			DefaultRoles:  roles(KeyAuthGenericOAuthDefaultRoles),
		},
		Register: config.RegisterConfig{
			Enabled:      l.GetBool(KeyAuthRegisterEnabled, false),
			DefaultRoles: roles(KeyAuthRegisterDefaultRoles),
		},
	}
}

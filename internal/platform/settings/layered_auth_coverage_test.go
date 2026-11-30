// Coverage targets: resolveL2's obs URL fallback branches, GetBool/GetInt's L2 hit branches, and the full
// read paths for login-method (auth.*) related AuthSnapshot / authProviderSnapshot / settingsKey /
// AuthProviderConfig (including credential masking and role parsing).
package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveL2_ObsURLFallbacks(t *testing.T) {
	resetForTest()
	l := InitLayered(context.Background(), &ConfigInput{
		ObsGrafanaExploreURL: "http://grafana:3000/explore",
		ObsJaegerURL:         "http://jaeger:16686",
	}, newStore(t))

	v, src, ok := l.GetString(context.Background(), KeyObsGrafanaExploreURL)
	require.True(t, ok)
	assert.Equal(t, "http://grafana:3000/explore", v)
	assert.Equal(t, "config", src)

	v, src, ok = l.GetString(context.Background(), KeyObsJaegerURL)
	require.True(t, ok)
	assert.Equal(t, "http://jaeger:16686", v)
	assert.Equal(t, "config", src)
}

func TestGetBool_L2ValueBranch(t *testing.T) {
	resetForTest()
	// Explicit L2 true: after FeatureEnabled composes values, GetBool hits the L2 branch.
	l := InitLayered(context.Background(), &ConfigInput{
		FeatureFlags: map[string]bool{"ops": true},
	}, newStore(t))
	assert.True(t, l.FeatureEnabled("ops"))

	// L2 holds non-bool JSON: parsing fails and the default is used.
	l.l2Values[KeyFeatureDev] = json.RawMessage(`"yes"`)
	assert.True(t, l.GetBool(KeyFeatureDev, true))
	assert.False(t, l.GetBool(KeyFeatureDev, false))
}

func TestGetInt_L2ValueBranch(t *testing.T) {
	resetForTest()
	l := InitLayered(context.Background(), &ConfigInput{}, newStore(t))

	l.l2Values[KeyNotifySMTPPort] = json.RawMessage(`587`)
	assert.Equal(t, 587, l.GetInt(KeyNotifySMTPPort, 25))

	// When L3 misses, its branch is skipped and L2 is used directly.
	l.l3Loaded = false
	assert.Equal(t, 587, l.GetInt(KeyNotifySMTPPort, 25))
}

func TestAuthSnapshot_LayeredFieldsAndMasking(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "admin"))
	}
	// Full LDAP configuration (a secret longer than 4 characters is echoed with its last 4).
	set(KeyAuthLdapEnabled, `true`)
	set(KeyAuthLdapAddr, `"ldap://dir:389"`)
	set(KeyAuthLdapBaseDn, `"dc=example,dc=com"`)
	set(KeyAuthLdapBindDn, `"uid=svc,ou=system,dc=example,dc=com"`)
	set(KeyAuthLdapUserFilter, `"(uid=%s)"`)
	set(KeyAuthLdapStartTLS, `true`)
	set(KeyAuthLdapDefaultRoles, `"viewer"`)
	set(KeyAuthLdapBindPassword, `"ldap-secret-99"`)
	// OIDC portion (secrets of <=4 characters are fully masked; addr-like fields are left empty to verify
	// they are excluded from Fields).
	set(KeyAuthOidcEnabled, `true`)
	set(KeyAuthOidcIssuer, `"https://idp.example.com"`)
	set(KeyAuthOidcClientId, `"croupier-web"`)
	set(KeyAuthOidcRedirectUrl, `"http://localhost:18780/api/auth/oidc/callback"`)
	set(KeyAuthOidcClientSecret, `"ab1"`)
	l.Reload(context.Background(), store)

	snap := l.AuthSnapshot()

	ldap := snap.LDAP
	assert.True(t, ldap.Enabled)
	assert.Equal(t, "ldap://dir:389", ldap.Fields["addr"])
	assert.Equal(t, "dc=example,dc=com", ldap.Fields["baseDn"])
	assert.Equal(t, "uid=svc,ou=system,dc=example,dc=com", ldap.Fields["bindDn"])
	assert.Equal(t, "(uid=%s)", ldap.Fields["userFilter"])
	assert.Equal(t, "true", ldap.Fields["startTls"])
	assert.Equal(t, "viewer", ldap.Fields["defaultRoles"])
	assert.True(t, ldap.SecretSet)
	assert.Equal(t, "****t-99", ldap.SecretMasked) // "****" + last 4 ("ldap-secret-99")
	assert.Equal(t, "database", ldap.Sources["addr"])
	assert.Equal(t, "database", ldap.Sources["secret"])

	oidc := snap.OIDC
	assert.True(t, oidc.Enabled)
	assert.Equal(t, "https://idp.example.com", oidc.Fields["issuer"])
	assert.Equal(t, "croupier-web", oidc.Fields["clientId"])
	assert.Equal(t, "http://localhost:18780/api/auth/oidc/callback", oidc.Fields["redirectUrl"])
	// OIDC has no startTls field semantics, so it stays out of Fields.
	assert.NotContains(t, oidc.Fields, "startTls")
	assert.NotContains(t, oidc.Fields, "baseDn")
	assert.True(t, oidc.SecretSet)
	assert.Equal(t, "****", oidc.SecretMasked) // <=4 fully masked

	// Clearing the secret turns SecretSet back to false.
	require.NoError(t, store.Clear(context.Background(), KeyAuthOidcClientSecret))
	set(KeyAuthOidcClientSecret, `""`)
	l.Reload(context.Background(), store)
	assert.False(t, l.AuthSnapshot().OIDC.SecretSet)
	assert.Empty(t, l.AuthSnapshot().OIDC.SecretMasked)
}

func TestAuthSnapshot_NilReceiverIsSafe(t *testing.T) {
	var l *Layered
	snap := l.AuthSnapshot()
	assert.False(t, snap.LDAP.Enabled)
	assert.False(t, snap.OIDC.Enabled)
	assert.Empty(t, snap.LDAP.Fields)
	assert.Empty(t, snap.LDAP.Sources)
	assert.False(t, snap.LDAP.SecretSet)
}

func TestAuthProviderConfig_ResolvesLayers(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "admin"))
	}
	set(KeyAuthLdapEnabled, `true`)
	set(KeyAuthLdapAddr, `"ldap://dir:389"`)
	set(KeyAuthLdapBaseDn, `"dc=example,dc=com"`)
	set(KeyAuthLdapBindDn, `"uid=svc"`)
	set(KeyAuthLdapBindPassword, `"bind-pw"`)
	set(KeyAuthLdapUserFilter, `"(uid=%s)"`)
	set(KeyAuthLdapStartTLS, `true`)
	set(KeyAuthLdapDefaultRoles, `" viewer , editor ,,ops "`)
	set(KeyAuthOidcEnabled, `true`)
	set(KeyAuthOidcIssuer, `"https://idp.example.com"`)
	set(KeyAuthOidcClientId, `"croupier-web"`)
	set(KeyAuthOidcClientSecret, `"cs"`)
	set(KeyAuthOidcRedirectUrl, `"http://localhost/cb"`)
	set(KeyAuthOidcDefaultRoles, `"ops"`)
	l.Reload(context.Background(), store)

	cfg := l.AuthProviderConfig()
	assert.True(t, cfg.LDAP.Enabled)
	assert.Equal(t, "ldap://dir:389", cfg.LDAP.Addr)
	assert.Equal(t, "dc=example,dc=com", cfg.LDAP.BaseDN)
	assert.Equal(t, "uid=svc", cfg.LDAP.BindDN)
	assert.Equal(t, "bind-pw", cfg.LDAP.BindPassword)
	assert.Equal(t, "(uid=%s)", cfg.LDAP.UserFilter)
	assert.True(t, cfg.LDAP.StartTLS)
	// Compatibility semantics: UserDNTemplate falls back to the userFilter value.
	assert.Equal(t, "(uid=%s)", cfg.LDAP.UserDNTemplate)
	// Role parsing: trim + drop empty segments.
	assert.Equal(t, []string{"viewer", "editor", "ops"}, cfg.LDAP.DefaultRoles)

	assert.True(t, cfg.OIDC.Enabled)
	assert.Equal(t, "https://idp.example.com", cfg.OIDC.Issuer)
	assert.Equal(t, "croupier-web", cfg.OIDC.ClientID)
	assert.Equal(t, "cs", cfg.OIDC.ClientSecret)
	assert.Equal(t, "http://localhost/cb", cfg.OIDC.RedirectURL)
	assert.Equal(t, []string{"ops"}, cfg.OIDC.DefaultRoles)

	// With no overrides configured: all defaults, roles is nil.
	resetForTest()
	empty := InitLayered(context.Background(), &ConfigInput{}, newStore(t)).AuthProviderConfig()
	assert.False(t, empty.LDAP.Enabled)
	assert.False(t, empty.OIDC.Enabled)
	assert.Nil(t, empty.LDAP.DefaultRoles)
	assert.Nil(t, empty.OIDC.DefaultRoles)
}

package settings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/vault"
)

// Expansion semantics for references embedded in credential values (vault://) at the layered read
// boundary (todo 4251): references are expanded by the injected Resolver; inline values pass through
// (zero behavior change for existing data); resolution failure yields an empty string plus
// fail-closed; with no Resolver injected, values pass through unchanged (CLI/test surface).

// fakeSecretResolver expands vault://<p> → "expanded[<p>]"; inline values are returned unchanged.
func fakeSecretResolver(_ context.Context, value string) (string, error) {
	if !vault.IsVaultRef(value) {
		return value, nil
	}
	return "expanded[" + strings.TrimPrefix(value, vault.VaultRefPrefix) + "]", nil
}

func setL3(t *testing.T, l *Layered, store *model.PlatformSettingModel, key, raw string) {
	t.Helper()
	require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	l.Reload(context.Background(), store)
}

func TestSecretStrRefExpandedNotifySMTP(t *testing.T) {
	resetForTest()
	defer resetForTest()
	SetSecretResolver(fakeSecretResolver)
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyNotifySMTPPassword, `"vault://smtp/password"`)
	assert.Equal(t, "expanded[smtp/password]", l.NotifySMTP().Password)
}

func TestSecretStrRefExpandedNotifyChannels(t *testing.T) {
	resetForTest()
	defer resetForTest()
	SetSecretResolver(fakeSecretResolver)
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyNotifyDingtalkSecret, `"vault://channels/dingtalk"`)
	setL3(t, l, store, KeyNotifyWebhookSecret, `"vault://channels/webhook"`)
	setL3(t, l, store, KeyNotifyFeishuSecret, `"vault://channels/feishu"`)
	ch := l.NotifyChannels()
	assert.Equal(t, "expanded[channels/dingtalk]", ch.DingtalkSecret)
	assert.Equal(t, "expanded[channels/webhook]", ch.WebhookSecret)
	assert.Equal(t, "expanded[channels/feishu]", ch.FeishuSecret)
}

func TestSecretStrRefExpandedAuthProviderConfig(t *testing.T) {
	resetForTest()
	defer resetForTest()
	SetSecretResolver(fakeSecretResolver)
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyAuthLdapBindPassword, `"vault://auth/ldap-bind"`)
	setL3(t, l, store, KeyAuthOidcClientSecret, `"vault://auth/oidc"`)
	cfg := l.AuthProviderConfig()
	assert.Equal(t, "expanded[auth/ldap-bind]", cfg.LDAP.BindPassword)
	assert.Equal(t, "expanded[auth/oidc]", cfg.OIDC.ClientSecret)
}

// Inline values pass through: with a Resolver injected, existing plaintext/env-var shapes are unaffected.
func TestSecretStrInlinePassthrough(t *testing.T) {
	resetForTest()
	defer resetForTest()
	SetSecretResolver(fakeSecretResolver)
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyNotifySMTPPassword, `"inline-secret"`)
	assert.Equal(t, "inline-secret", l.NotifySMTP().Password)
}

// No Resolver injected (CLI/test surface): references pass through unchanged, not silently swallowed.
func TestSecretStrNoResolverPassthrough(t *testing.T) {
	resetForTest()
	defer resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyNotifySMTPPassword, `"vault://smtp/password"`)
	assert.Equal(t, "vault://smtp/password", l.NotifySMTP().Password)
}

// Resolution failure → empty string (fail-closed: consumers degrade as "not configured" and never
// send the reference string out as a real credential).
func TestSecretStrResolveFailureYieldsEmpty(t *testing.T) {
	resetForTest()
	defer resetForTest()
	SetSecretResolver(func(context.Context, string) (string, error) {
		return "", vault.ErrLocked
	})
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyNotifySMTPPassword, `"vault://smtp/password"`)
	assert.Equal(t, "", l.NotifySMTP().Password)
}

// Expansion happens only in consumer-facing getters; snapshot/masked read paths keep the raw value —
// otherwise masking the last 4 characters would leak the last 4 characters of the plaintext (secret
// vault red line). The raw "vault://smtp/password" masked 4-character tail is "word"; using the
// expanded value instead (tail "]") would break this assertion.
func TestSecretSnapshotStaysRaw(t *testing.T) {
	resetForTest()
	defer resetForTest()
	SetSecretResolver(fakeSecretResolver)
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	setL3(t, l, store, KeyNotifySMTPPassword, `"vault://smtp/password"`)
	snap := l.NotificationSnapshot()
	assert.True(t, snap.SMTPPasswordSet)
	assert.Equal(t, "****word", snap.SMTPPasswordMasked)
}

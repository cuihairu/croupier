package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// brokenStore returns a store whose List always fails (the table is dropped),
// used to cover the L3 load/Reload failure branches.
func brokenStore(t *testing.T) *model.PlatformSettingModel {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/broken.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, model.AutoMigrate(db))
	require.NoError(t, db.Migrator().DropTable("platform_settings"))
	return model.NewPlatformSettingModel(db)
}

func TestKeyClassificationHelpers(t *testing.T) {
	assert.True(t, IsSecretKey(KeyNotifySMTPPassword))
	assert.True(t, IsSecretKey(KeyNotifyDingtalkSecret))
	assert.True(t, IsSecretKey(KeyNotifyWebhookSecret))
	// BUG-017: the Feishu signature secret was once missing from secretKeys — snapshot
	// masking worked, but PutKey's "masked write-back protection" did not, and writing
	// back "****+last4" would overwrite the real value with the mask.
	assert.True(t, IsSecretKey(KeyNotifyFeishuSecret))
	assert.False(t, IsSecretKey(KeyNotifySMTPHost))
	assert.True(t, IsIntKey(KeyNotifySMTPPort))
	assert.False(t, IsIntKey(KeySiteName))
}

func TestCurrent_BeforeAndAfterInit(t *testing.T) {
	resetForTest()
	assert.Nil(t, Current())
	l := InitLayered(context.Background(), &ConfigInput{}, newStore(t))
	assert.Equal(t, l, Current())
	ResetForTest()
	assert.Nil(t, Current())
}

func TestInitLayered_NilConfigAndStoreLoadFailure(t *testing.T) {
	resetForTest()
	l := InitLayered(context.Background(), nil, nil)
	assert.NotNil(t, l)
	_, src, ok := l.GetString(context.Background(), KeySiteName)
	assert.False(t, ok)
	assert.Equal(t, "default", src)

	// L3 load failure: stays at L2, l3Loaded not marked.
	resetForTest()
	l = InitLayered(context.Background(), &ConfigInput{SiteName: "l2-name"}, brokenStore(t))
	v, src, ok := l.GetString(context.Background(), KeySiteName)
	require.True(t, ok)
	assert.Equal(t, "l2-name", v)
	assert.Equal(t, "config", src)

	// Reload failure likewise stays at L2 and does not panic.
	l.Reload(context.Background(), brokenStore(t))
	v, src, _ = l.GetString(context.Background(), KeySiteName)
	assert.Equal(t, "l2-name", v)
	assert.Equal(t, "config", src)

	// Reload with a nil store / nil receiver is a no-op.
	l.Reload(context.Background(), nil)
	var nilLayered *Layered
	nilLayered.Reload(context.Background(), newStore(t))
}

func TestGetString_FallbackBranches(t *testing.T) {
	resetForTest()
	l := InitLayered(context.Background(), &ConfigInput{SiteName: "l2-name"}, newStore(t))

	// Invalid key → source marked invalid.
	_, src, ok := l.GetString(context.Background(), "database.dsn")
	assert.False(t, ok)
	assert.Equal(t, "invalid", src)

	// L3 holds non-string JSON (a number): parse failure falls back to L2.
	l.l3 = map[string]json.RawMessage{KeySiteName: json.RawMessage(`123`)}
	l.l3Loaded = true
	v, src, ok := l.GetString(context.Background(), KeySiteName)
	require.True(t, ok)
	assert.Equal(t, "l2-name", v)
	assert.Equal(t, "config", src)
}

func TestGetBool_FallbackBranches(t *testing.T) {
	resetForTest()
	l := InitLayered(context.Background(), &ConfigInput{}, newStore(t))

	// L3 holds non-bool JSON (a string): falls back to the default.
	l.l3 = map[string]json.RawMessage{KeyFeatureDev: json.RawMessage(`"yes"`)}
	l.l3Loaded = true
	assert.False(t, l.GetBool(KeyFeatureDev, false))
}

func TestLayered_NilReceiver(t *testing.T) {
	var l *Layered
	ctx := context.Background()

	v, src, ok := l.GetString(ctx, KeySiteName)
	assert.Empty(t, v)
	assert.Equal(t, "default", src)
	assert.False(t, ok)
	assert.True(t, l.GetBool(KeyFeatureDev, true))
	assert.False(t, l.GetBool(KeyFeatureDev, false))
	assert.Equal(t, 25, l.GetInt(KeyNotifySMTPPort, 25))
	assert.True(t, l.FeatureEnabled("dev"))
	assert.False(t, l.hasL3(KeySiteName))

	snap := l.SiteSnapshot()
	assert.Equal(t, "Croupier", snap.SiteName)
	assert.Equal(t, "default", snap.Sources[KeySiteName])

	obs := l.ObsSnapshot()
	assert.Equal(t, "default", obs.Sources[KeyObsJaegerURL])

	notify := l.NotificationSnapshot()
	assert.False(t, notify.EmailEnabled)
	assert.True(t, notify.InAppEnabled)
	assert.False(t, notify.SMTPPasswordSet)

	feat := l.FeatureSnapshot()
	assert.Len(t, feat.Domains, len(featureFlagNames))
	for name, st := range feat.Domains {
		assert.True(t, st.Enabled, name)
		assert.False(t, st.TrimmedByConfig, name)
		assert.False(t, st.Overridden, name)
	}
}

func TestLayered_GetInt(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	assert.Equal(t, 25, l.GetInt(KeyNotifySMTPPort, 25))

	require.NoError(t, store.Set(context.Background(), KeyNotifySMTPPort, json.RawMessage(`587`), "admin"))
	l.Reload(context.Background(), store)
	assert.Equal(t, 587, l.GetInt(KeyNotifySMTPPort, 25))

	// Tolerance: a number stored as a string.
	require.NoError(t, store.Set(context.Background(), KeyNotifySMTPPort, json.RawMessage(`"465"`), "admin"))
	l.Reload(context.Background(), store)
	assert.Equal(t, 465, l.GetInt(KeyNotifySMTPPort, 25))

	// A non-numeric string and an invalid key both fall back to the default.
	require.NoError(t, store.Set(context.Background(), KeyNotifySMTPPort, json.RawMessage(`"smtp"`), "admin"))
	l.Reload(context.Background(), store)
	assert.Equal(t, 25, l.GetInt(KeyNotifySMTPPort, 25))
	assert.Equal(t, 7, l.GetInt("server.port", 7))
}

func TestLayered_NotificationSnapshot(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "admin"))
	}
	set(KeyNotifyEmailEnabled, `true`)
	set(KeyNotifySMTPHost, `"smtp.example.com"`)
	set(KeyNotifySMTPPort, `587`)
	set(KeyNotifySMTPUser, `"croupier"`)
	set(KeyNotifySMTPFrom, `"croupier@example.com"`)
	set(KeyNotifySMTPPassword, `"super-secret-9999"`) // longer than 4: last 4 shown
	set(KeyNotifyDingtalkURL, `"https://oapi.dingtalk.me"`)
	set(KeyNotifyDingtalkSecret, `"abc"`) // 4 or fewer: fully masked
	set(KeyNotifyWebhookURL, `"https://hook.example.me"`)
	l.Reload(context.Background(), store)

	snap := l.NotificationSnapshot()
	assert.True(t, snap.EmailEnabled)
	assert.Equal(t, "smtp.example.com", snap.SMTPHost)
	assert.Equal(t, 587, snap.SMTPPort)
	assert.Equal(t, "croupier", snap.SMTPUser)
	assert.Equal(t, "croupier@example.com", snap.SMTPFrom)
	assert.True(t, snap.SMTPPasswordSet)
	assert.Equal(t, "****9999", snap.SMTPPasswordMasked)
	assert.True(t, snap.DingtalkSecretSet)
	assert.Equal(t, "****", snap.DingtalkSecretMasked)
	assert.False(t, snap.WebhookSecretSet)
	assert.Empty(t, snap.WebhookSecretMasked)
	assert.True(t, snap.InAppEnabled) // on by default when unset
	// Note: Sources currently only records provenance for the three secret keys; ordinary fields are not recorded.
	assert.NotContains(t, snap.Sources, KeyNotifySMTPHost)
	assert.Equal(t, "database", snap.Sources[KeyNotifySMTPPassword])

	// After clearing the overrides, back to defaults (email off, InApp on).
	require.NoError(t, store.Clear(context.Background(), KeyNotifyEmailEnabled))
	require.NoError(t, store.Clear(context.Background(), KeyNotifySMTPPassword))
	l.Reload(context.Background(), store)
	snap = l.NotificationSnapshot()
	assert.False(t, snap.EmailEnabled)
	assert.False(t, snap.SMTPPasswordSet)
}

func TestLayered_NotifySMTP_Unmasked(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)
	require.NoError(t, store.Set(context.Background(), KeyNotifySMTPPassword, json.RawMessage(`"raw-pass"`), "admin"))
	require.NoError(t, store.Set(context.Background(), KeyNotifySMTPHost, json.RawMessage(`"smtp.example.com"`), "admin"))
	l.Reload(context.Background(), store)

	smtp := l.NotifySMTP()
	assert.True(t, smtp.Enabled == false) // EmailEnabled unset defaults to off
	assert.Equal(t, "smtp.example.com", smtp.Host)
	assert.Equal(t, "raw-pass", smtp.Password) // internal reads are not masked
}

func TestLayered_NotifyChannels(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)
	require.NoError(t, store.Set(context.Background(), KeyNotifyDingtalkURL, json.RawMessage(`"https://ding"`), "admin"))
	require.NoError(t, store.Set(context.Background(), KeyNotifyWebhookSecret, json.RawMessage(`"wh-secret"`), "admin"))
	l.Reload(context.Background(), store)

	ch := l.NotifyChannels()
	assert.Equal(t, "https://ding", ch.DingtalkURL)
	assert.Equal(t, "wh-secret", ch.WebhookSecret) // unmasked
	assert.True(t, ch.InAppEnabled)
	assert.False(t, ch.EmailEnabled)
}

func TestLayered_FeatureSnapshot(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{
		FeatureFlags: map[string]bool{"analytics": false},
	}, store)

	// L3 soft-disables dev; L2 physically trims analytics.
	require.NoError(t, store.Set(context.Background(), KeyFeatureDev, json.RawMessage(`false`), "admin"))
	l.Reload(context.Background(), store)

	snap := l.FeatureSnapshot()
	require.Len(t, snap.Domains, 5)

	dev := snap.Domains["dev"]
	assert.False(t, dev.Enabled)
	assert.False(t, dev.TrimmedByConfig)
	assert.True(t, dev.Overridden)

	analytics := snap.Domains["analytics"]
	assert.False(t, analytics.Enabled)
	assert.True(t, analytics.TrimmedByConfig)
	assert.False(t, analytics.Overridden)

	// L2 trim + L3 trying to enable: still off, but marked Overridden.
	require.NoError(t, store.Set(context.Background(), KeyFeatureAnalytics, json.RawMessage(`true`), "admin"))
	l.Reload(context.Background(), store)
	analytics = l.FeatureSnapshot().Domains["analytics"]
	assert.False(t, analytics.Enabled)
	assert.True(t, analytics.TrimmedByConfig)
	assert.True(t, analytics.Overridden)

	// Untouched domains fail open.
	ops := snap.Domains["ops"]
	assert.True(t, ops.Enabled)
	assert.False(t, ops.Overridden)
}

func TestSiteSnapshot_AllFieldsAndFooterLinks(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{DefaultLocale: "zh-CN"}, store)

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "admin"))
	}
	set(KeySiteName, `"db-name"`)
	set(KeySiteLogoURL, `"https://cdn/logo.png"`)
	set(KeySiteFaviconURL, `"https://cdn/favicon.ico"`)
	set(KeySiteDescription, `"GM platform"`)
	set(KeySiteServerURL, `"https://gm.example.com"`)
	set(KeySiteTaskPublicURL, `"https://tasks.example.com"`)
	set(KeySiteDocsURL, `"https://docs.example.com"`)
	set(KeySiteHomeContent, `"欢迎接入 Croupier"`)
	set(KeySiteUserAgreement, `"使用本平台即表示同意以下条款…"`)
	set(KeySitePrivacyPolicy, `"我们仅收集运维必需的数据…"`)
	set(KeyFooterCopyright, `"© 2026"`)
	// GetString only deserializes strings, so footer.links must be double-encoded as a
	// JSON string to reach SiteSnapshot's parsing branch (see the bug pinning test below).
	set(KeyFooterLinks, `"[{\"key\":\"gh\",\"title\":\"GitHub\",\"url\":\"https://github.com\"}]"`)
	l.Reload(context.Background(), store)

	snap := l.SiteSnapshot()
	assert.Equal(t, "db-name", snap.SiteName)
	assert.Equal(t, "database", snap.Sources[KeySiteName])
	assert.Equal(t, "https://cdn/logo.png", snap.LogoURL)
	assert.Equal(t, "https://cdn/favicon.ico", snap.FaviconURL)
	assert.Equal(t, "GM platform", snap.Description)
	assert.Equal(t, "https://gm.example.com", snap.ServerURL)
	assert.Equal(t, "https://tasks.example.com", snap.TaskPublicURL)
	assert.Equal(t, "https://docs.example.com", snap.DocsURL)
	assert.Equal(t, "欢迎接入 Croupier", snap.HomeContent)
	assert.Equal(t, "使用本平台即表示同意以下条款…", snap.UserAgreement)
	assert.Equal(t, "我们仅收集运维必需的数据…", snap.PrivacyPolicy)
	assert.Equal(t, "database", snap.Sources[KeySiteServerURL])
	assert.Equal(t, "database", snap.Sources[KeySitePrivacyPolicy])
	assert.Equal(t, "© 2026", snap.FooterCopy)
	assert.Equal(t, "zh-CN", snap.DefaultLocale)
	assert.Equal(t, "config", snap.Sources[KeyDefaultLocale])
	require.Len(t, snap.FooterLinks, 1)
	assert.Equal(t, "gh", snap.FooterLinks[0].Key)
	assert.Equal(t, "database", snap.Sources[KeyFooterLinks])

	// footer.links as an empty array → keep the built-in default links.
	set(KeyFooterLinks, `"[]"`)
	l.Reload(context.Background(), store)
	snap = l.SiteSnapshot()
	assert.NotEmpty(t, snap.FooterLinks, "empty array should keep built-in default")

	// footer.links holding invalid JSON → likewise keep the default.
	set(KeyFooterLinks, `"[not-an-array"`)
	l.Reload(context.Background(), store)
	snap = l.SiteSnapshot()
	assert.NotEmpty(t, snap.FooterLinks)
	assert.NotContains(t, snap.Sources, KeyFooterLinks)

	// Unset keys produce no provenance entry.
	assert.NotContains(t, snap.Sources, KeyFooterICP)
}

// TestSiteSnapshot_FooterLinks_ArrayFormDoesNotRoundTrip pins the current behavior:
// the write side (sitesettings validateValue) accepts a singly encoded JSON array,
// but the read side GetString only decodes strings, so a documented-shape footer.links
// L3 override never takes effect (write/read asymmetry, suspected product bug, see
// the task report).
func TestSiteSnapshot_FooterLinks_ArrayFormDoesNotRoundTrip(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)
	require.NoError(t, store.Set(context.Background(), KeyFooterLinks,
		json.RawMessage(`[{"key":"gh","title":"GitHub","url":"https://github.com"}]`), "admin"))
	l.Reload(context.Background(), store)

	snap := l.SiteSnapshot()
	assert.Equal(t, "croupier", snap.FooterLinks[0].Key, "array-form override is silently ignored")
	assert.NotContains(t, snap.Sources, KeyFooterLinks)
}

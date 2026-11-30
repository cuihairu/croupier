// Package settings implements the layered platform configuration read model
// (docs/architecture/config-layering.md):
//
//	L1 code default ← L2 config file/env ← L3 database override (highest)
//
// All platform configuration reads must go through Layered — direct reads of
// config.Config or the settings table bypass the layering contract.
package settings

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/cuihairu/croupier/internal/model"
)

// L3 keys (whitelist). Anything not listed here must not be stored in the
// database; bootstrap-class configuration (DSN/ports/JWT secret) is
// L2-only by design and must never appear in this list
// (docs/architecture/config-layering.md §4).
const (
	KeySiteName        = "site.name"
	KeySiteLogoURL     = "site.logoUrl"
	KeySiteFaviconURL  = "site.faviconUrl"
	KeySiteDescription = "site.description"
	KeyFooterCopyright = "footer.copyright"
	KeyFooterICP       = "footer.icp"
	KeyFooterLinks     = "footer.links" // JSON array [{key,title,url}]
	KeyDefaultLocale   = "site.defaultLocale"

	// System-info extension keys (OPEN-ISSUES #49): public-facing address,
	// docs link, and full agreement texts. serverUrl/taskPublicUrl are
	// reserved for display and external-link building (consumers: #52/#53);
	// agreement/home content is plain text served to anonymous visitors via
	// the public site snapshot.
	KeySiteServerURL     = "site.serverUrl"     // public access address (domain)
	KeySiteTaskPublicURL = "site.taskPublicUrl" // public async-task address
	KeySiteDocsURL       = "site.docsUrl"       // docs link (about page)
	KeySiteHomeContent   = "site.homeContent"   // home content (login welcome area)
	KeySiteUserAgreement = "site.userAgreement" // full user agreement text
	KeySitePrivacyPolicy = "site.privacyPolicy" // full privacy policy text

	// features.* are L3 runtime overrides for the five-domain feature flags
	// (P2): they may only disable domains enabled at L2, not re-enable domains
	// trimmed at L2 (combined semantics L2 ∧ L3, see FeatureEnabled).
	KeyFeatureDev        = "features.dev"
	KeyFeatureSupport    = "features.support"
	KeyFeatureAnalytics  = "features.analytics"
	KeyFeatureOps        = "features.ops"
	KeyFeatureExtensions = "features.extensions"

	// obs.* are observability integration URLs (moved from the OpsStateStore
	// in-memory state so they survive restarts).
	KeyObsAlertmanagerURL   = "obs.alertmanagerUrl"
	KeyObsGrafanaExploreURL = "obs.grafanaExploreUrl"
	KeyObsJaegerURL         = "obs.jaegerUrl"

	// notification.* is the approval/alert notification channel configuration
	// (settings center notification tab). When SMTP is unconfigured the email
	// channel is skipped silently (same semantics as the EmailSender no-op).
	// SMTP transport details (#55): empty encryption = auto (implicit TLS on
	// 465, otherwise STARTTLS-if-advertised); authType defaults to plain;
	// insecureSkipVerify defaults to false.
	KeyNotifyEmailEnabled           = "notification.emailEnabled"           // bool
	KeyNotifySMTPHost               = "notification.smtpHost"               // string
	KeyNotifySMTPPort               = "notification.smtpPort"               // int
	KeyNotifySMTPUser               = "notification.smtpUser"               // string
	KeyNotifySMTPPassword           = "notification.smtpPassword"           // string (masked on read after write)
	KeyNotifySMTPFrom               = "notification.smtpFrom"               // string
	KeyNotifySMTPEncryption         = "notification.smtpEncryption"         // string: ""|none|ssl|starttls
	KeyNotifySMTPAuthType           = "notification.smtpAuthType"           // string: plain|login
	KeyNotifySMTPInsecureSkipVerify = "notification.smtpInsecureSkipVerify" // bool
	KeyNotifyDingtalkURL            = "notification.dingtalkUrl"            // string
	KeyNotifyDingtalkSecret         = "notification.dingtalkSecret"         // string
	KeyNotifyWebhookURL             = "notification.webhookUrl"             // string
	KeyNotifyWebhookSecret          = "notification.webhookSecret"          // string
	KeyNotifyWecomURL               = "notification.wecomUrl"               // string
	KeyNotifyFeishuURL              = "notification.feishuUrl"              // string
	KeyNotifyFeishuSecret           = "notification.feishuSecret"           // string
	KeyNotifyInAppEnabled           = "notification.inAppEnabled"           // bool

	// Performance parameters (L3 runtime config; defaults 0/false mean "keep
	// the built-in baseline" or "unlimited").
	KeyPerfMaxCpuPct      = "perf.maxCpuPct"      // CPU threshold % (0 = no filtering)
	KeyPerfMaxMemoryPct   = "perf.maxMemoryPct"   // memory threshold % (0 = no filtering)
	KeyPerfMaxDiskPct     = "perf.maxDiskPct"     // disk threshold % (0 = no filtering)
	KeyPerfMaxConcurrent  = "perf.maxConcurrent"  // concurrent request cap (0 = unlimited)
	KeyPerfMaxThreadCount = "perf.maxThreadCount" // thread count cap (0 = unlimited)
	KeyPerfCacheSize      = "perf.cacheSize"      // in-memory cache size (bytes, 0 = default)

	// Log maintenance (L3 runtime config; defaults 0 mean "keep the built-in
	// baseline"). retentionDays is wired in this batch (overrides the periodic
	// cleanup retention, 0 = follow the config file); cleanupCron/copierDir/
	// copierKeep are unwired placeholders (honest boundary: OPEN-ISSUES #54).
	KeyLogRetentionDays = "log.retentionDays" // retention days (0 = follow config file)
	KeyLogCleanupCron   = "log.cleanupCron"   // scheduled cleanup expression (placeholder, unwired)
	KeyLogCopierDir     = "log.copierDir"     // copier log directory (placeholder, unwired)
	KeyLogCopierKeep    = "log.copierKeep"    // copier log retention count (placeholder, unwired)

	// Login methods (external identity sources, L3 runtime config — Harbor
	// mode: yaml is only the bootstrap initial value, UI configuration takes
	// effect hot; credential keys are masked on read)
	KeyAuthLocalEnabled       = "auth.local.enabled"       // bool: username/password login switch (default true)
	KeyAuthLdapEnabled        = "auth.ldap.enabled"        // bool
	KeyAuthLdapAddr           = "auth.ldap.addr"           // string
	KeyAuthLdapBaseDn         = "auth.ldap.baseDn"         // string
	KeyAuthLdapBindDn         = "auth.ldap.bindDn"         // string
	KeyAuthLdapBindPassword   = "auth.ldap.bindPassword"   // string (secret)
	KeyAuthLdapUserFilter     = "auth.ldap.userFilter"     // string
	KeyAuthLdapStartTLS       = "auth.ldap.startTls"       // bool
	KeyAuthLdapDefaultRoles   = "auth.ldap.defaultRoles"   // string (comma separated)
	KeyAuthOidcEnabled        = "auth.oidc.enabled"        // bool
	KeyAuthOidcIssuer         = "auth.oidc.issuer"         // string
	KeyAuthOidcClientId       = "auth.oidc.clientId"       // string
	KeyAuthOidcClientSecret   = "auth.oidc.clientSecret"   // string (secret)
	KeyAuthOidcRedirectUrl    = "auth.oidc.redirectUrl"    // string
	KeyAuthOidcDefaultRoles   = "auth.oidc.defaultRoles"   // string (comma separated)
	KeyAuthGitHubEnabled      = "auth.github.enabled"      // bool
	KeyAuthGitHubClientId     = "auth.github.clientId"     // string
	KeyAuthGitHubClientSecret = "auth.github.clientSecret" // string (secret)
	KeyAuthGitHubRedirectUrl  = "auth.github.redirectUrl"  // string
	KeyAuthGitHubDefaultRoles = "auth.github.defaultRoles" // string (comma separated)
	KeyAuthGitHubSuccessURL   = "auth.github.successUrl"   // string

	// WeChat Open Platform QR-code login (OPEN-ISSUES #51 batch 3): openid is
	// the shadow-account primary key.
	KeyAuthWeChatEnabled      = "auth.wechat.enabled"      // bool
	KeyAuthWeChatAppId        = "auth.wechat.appId"        // string
	KeyAuthWeChatAppSecret    = "auth.wechat.appSecret"    // string (secret)
	KeyAuthWeChatRedirectUrl  = "auth.wechat.redirectUrl"  // string
	KeyAuthWeChatDefaultRoles = "auth.wechat.defaultRoles" // string (comma separated)
	KeyAuthWeChatSuccessURL   = "auth.wechat.successUrl"   // string

	// Custom OAuth2 identity source (OPEN-ISSUES #51 batch 3): three endpoints
	// plus UserInfo attribute mapping.
	KeyAuthGenericOAuthEnabled       = "auth.genericoauth.enabled"       // bool
	KeyAuthGenericOAuthClientId      = "auth.genericoauth.clientId"      // string
	KeyAuthGenericOAuthClientSecret  = "auth.genericoauth.clientSecret"  // string (secret)
	KeyAuthGenericOAuthRedirectUrl   = "auth.genericoauth.redirectUrl"   // string
	KeyAuthGenericOAuthAuthUrl       = "auth.genericoauth.authUrl"       // string
	KeyAuthGenericOAuthTokenUrl      = "auth.genericoauth.tokenUrl"      // string
	KeyAuthGenericOAuthUserInfoUrl   = "auth.genericoauth.userInfoUrl"   // string
	KeyAuthGenericOAuthScopes        = "auth.genericoauth.scopes"        // string (comma separated)
	KeyAuthGenericOAuthUsernameField = "auth.genericoauth.usernameField" // string
	KeyAuthGenericOAuthNicknameField = "auth.genericoauth.nicknameField" // string
	KeyAuthGenericOAuthEmailField    = "auth.genericoauth.emailField"    // string
	KeyAuthGenericOAuthDefaultRoles  = "auth.genericoauth.defaultRoles"  // string (comma separated)
	KeyAuthGenericOAuthSuccessURL    = "auth.genericoauth.successUrl"    // string

	// Self-service registration (OPEN-ISSUES #51b): disabled by default; an
	// empty DefaultRoles assigns no roles.
	KeyAuthRegisterEnabled      = "auth.register.enabled"      // bool
	KeyAuthRegisterDefaultRoles = "auth.register.defaultRoles" // string (comma separated)

	// Registration email policy (OPEN-ISSUES #51c)
	KeyAuthEmailDomainWhitelist      = "auth.email.domainWhitelist"      // string: allowed registration email domain suffixes (empty = unrestricted)
	KeyAuthEmailAliasRestriction     = "auth.email.aliasRestriction"     // bool: reject +aliases, dedupe on dot-stripped local part
	KeyAuthEmailVerificationRequired = "auth.email.verificationRequired" // bool: email verification required before login after registration (#51c batch 2)

	// Account security policy (L3 runtime config, all off by default — off
	// keeps the built-in baseline: password 8-128 chars + weak-password list
	// + at least 2 of 4 character classes; no expiry; self-service TOTP not
	// enforced)
	KeySecurityMFARequired            = "security.mfaRequired"              // bool: force TOTP on local accounts
	KeySecurityPasswordMinLength      = "security.passwordMinLength"        // int: 0 = keep built-in 8
	KeySecurityPasswordRequireUpper   = "security.passwordRequireUppercase" // bool: must contain an uppercase letter
	KeySecurityPasswordRequireSpecial = "security.passwordRequireSpecial"   // bool: must contain a special character
	KeySecurityPasswordMaxAgeDays     = "security.passwordMaxAgeDays"       // int: 0 = never expires

	// Approval step-up TOTP master switch (OPEN-ISSUES #61): whether high/
	// danger approvals require second-factor verification. Default true
	// (fail-safe, matching the #75 semantics); when off, high-risk approvals
	// downgrade to medium/low semantics (otp optional, verified when
	// provided) and the audit records the disabled bypass tier. The mobile
	// client is a convenience surface; the enforcement gate must be
	// server-side downgradeable.
	KeySecurityApprovalStepUpOTP = "security.approvalStepUpOtp" // bool

	// System maintenance (OPEN-ISSUES #52): update-check source URL. Returns
	// a JSON version manifest (any of version/tagName/tag_name/latestVersion
	// is recognized, compatible with GitHub releases/latest tag_name); empty
	// = unconfigured, the update check returns only the version annotation.
	KeySystemUpdateCheckURL = "system.updateCheckUrl" // string

	// Security and limits (OPEN-ISSUES #56, semantics in internal/security/secguard)
	KeySecAllowPorts     = "sec.allowPorts"     // string: allowed ports
	KeySecAllowIPs       = "sec.allowIPs"       // string: allowed IPs
	KeySecDomainFilter   = "sec.domainFilter"   // string: domain filter
	KeySecSSRFProtection = "sec.ssrfProtection" // bool: SSRF protection

	// Outbound request policy (OPEN-ISSUES #57, third-party service health
	// probes and session/retry)
	KeyNetRequestTimeoutMs = "net.requestTimeoutMs" // int: per-request outbound timeout ms (0 = caller default)
	KeyNetMaxRetries       = "net.maxRetries"       // int: retry count on 5xx/network errors (0 = no retry)
	KeyNetRetryBackoffMs   = "net.retryBackoffMs"   // int: base ms for exponential retry backoff (0 = 500ms default)
)

// ValidKeys is the L3 whitelist.
var ValidKeys = map[string]struct{}{
	KeySiteName: {}, KeySiteLogoURL: {}, KeySiteFaviconURL: {},
	KeySiteDescription: {}, KeyFooterCopyright: {}, KeyFooterICP: {},
	KeyFooterLinks: {}, KeyDefaultLocale: {},
	KeySiteServerURL: {}, KeySiteTaskPublicURL: {}, KeySiteDocsURL: {},
	KeySiteHomeContent: {}, KeySiteUserAgreement: {}, KeySitePrivacyPolicy: {},

	KeyFeatureDev: {}, KeyFeatureSupport: {}, KeyFeatureAnalytics: {},
	KeyFeatureOps: {}, KeyFeatureExtensions: {},

	KeyObsAlertmanagerURL: {}, KeyObsGrafanaExploreURL: {}, KeyObsJaegerURL: {},

	KeyNotifyEmailEnabled: {}, KeyNotifySMTPHost: {}, KeyNotifySMTPPort: {},
	KeyNotifySMTPUser: {}, KeyNotifySMTPPassword: {}, KeyNotifySMTPFrom: {},
	KeyNotifySMTPEncryption: {}, KeyNotifySMTPAuthType: {},
	KeyNotifySMTPInsecureSkipVerify: {},
	KeyNotifyDingtalkURL:            {}, KeyNotifyDingtalkSecret: {},
	KeyNotifyWebhookURL: {}, KeyNotifyWebhookSecret: {}, KeyNotifyInAppEnabled: {},
	KeyNotifyWecomURL: {}, KeyNotifyFeishuURL: {}, KeyNotifyFeishuSecret: {},

	KeyAuthLocalEnabled: {},
	KeyAuthLdapEnabled:  {}, KeyAuthLdapAddr: {}, KeyAuthLdapBaseDn: {},
	KeyAuthLdapBindDn: {}, KeyAuthLdapBindPassword: {}, KeyAuthLdapUserFilter: {},
	KeyAuthLdapStartTLS: {}, KeyAuthLdapDefaultRoles: {},
	KeyAuthOidcEnabled: {}, KeyAuthOidcIssuer: {}, KeyAuthOidcClientId: {},
	KeyAuthOidcClientSecret: {}, KeyAuthOidcRedirectUrl: {}, KeyAuthOidcDefaultRoles: {},
	KeyAuthGitHubEnabled: {}, KeyAuthGitHubClientId: {}, KeyAuthGitHubClientSecret: {},
	KeyAuthGitHubRedirectUrl: {}, KeyAuthGitHubDefaultRoles: {}, KeyAuthGitHubSuccessURL: {},
	KeyAuthWeChatEnabled: {}, KeyAuthWeChatAppId: {}, KeyAuthWeChatAppSecret: {},
	KeyAuthWeChatRedirectUrl: {}, KeyAuthWeChatDefaultRoles: {}, KeyAuthWeChatSuccessURL: {},
	KeyAuthGenericOAuthEnabled: {}, KeyAuthGenericOAuthClientId: {}, KeyAuthGenericOAuthClientSecret: {},
	KeyAuthGenericOAuthRedirectUrl: {}, KeyAuthGenericOAuthAuthUrl: {}, KeyAuthGenericOAuthTokenUrl: {},
	KeyAuthGenericOAuthUserInfoUrl: {}, KeyAuthGenericOAuthScopes: {}, KeyAuthGenericOAuthUsernameField: {},
	KeyAuthGenericOAuthNicknameField: {}, KeyAuthGenericOAuthEmailField: {}, KeyAuthGenericOAuthDefaultRoles: {},
	KeyAuthGenericOAuthSuccessURL: {},
	KeyAuthRegisterEnabled:        {}, KeyAuthRegisterDefaultRoles: {},
	KeyAuthEmailDomainWhitelist: {}, KeyAuthEmailAliasRestriction: {},
	KeyAuthEmailVerificationRequired: {},
	KeyPerfMaxCpuPct:                 {},
	KeyPerfMaxMemoryPct:              {},
	KeyPerfMaxDiskPct:                {},
	KeyPerfMaxConcurrent:             {},
	KeyPerfMaxThreadCount:            {},
	KeyPerfCacheSize:                 {},
	KeyLogRetentionDays:              {},
	KeyLogCleanupCron:                {},
	KeyLogCopierDir:                  {},
	KeyLogCopierKeep:                 {},
	KeySecAllowPorts:                 {},
	KeySecAllowIPs:                   {},
	KeySecDomainFilter:               {},
	KeySecSSRFProtection:             {},
	KeyNetRequestTimeoutMs:           {},
	KeyNetMaxRetries:                 {},
	KeyNetRetryBackoffMs:             {},

	KeySecurityMFARequired: {}, KeySecurityPasswordMinLength: {},
	KeySecurityPasswordRequireUpper: {}, KeySecurityPasswordRequireSpecial: {},
	KeySecurityPasswordMaxAgeDays: {}, KeySecurityApprovalStepUpOTP: {},

	KeySystemUpdateCheckURL: {},
}

// secretKeys are the keys that must be masked on read (read APIs echo only
// the last 4 characters).
var secretKeys = map[string]struct{}{
	KeyNotifySMTPPassword:   {},
	KeyNotifyDingtalkSecret: {},
	KeyNotifyWebhookSecret:  {},
	// The Feishu group-bot signing secret is also a credential. It was
	// registered in ValidKeys but missing from secretKeys: the GET
	// /api/v1/site/notification snapshot has a dedicated feishuSecretMasked
	// field (always masked), but PutKey's "masked round-trip protection"
	// branch only consults IsSecretKey — when the admin console saved the
	// snapshot back verbatim, "****+last4" was stored as the real value and
	// notification delivery silently broke from then on (docs/BUGS.md
	// BUG-017).
	KeyNotifyFeishuSecret:           {},
	KeyAuthLdapBindPassword:         {},
	KeyAuthOidcClientSecret:         {},
	KeyAuthGitHubClientSecret:       {},
	KeyAuthWeChatAppSecret:          {},
	KeyAuthGenericOAuthClientSecret: {},
}

// IsSecretKey reports whether the key holds a credential that must be masked
// on read.
func IsSecretKey(key string) bool {
	_, ok := secretKeys[key]
	return ok
}

// intKeys are keys with integer semantics.
var intKeys = map[string]struct{}{
	KeyNotifySMTPPort:             {},
	KeySecurityPasswordMinLength:  {},
	KeySecurityPasswordMaxAgeDays: {},
	KeyPerfMaxCpuPct:              {},
	KeyPerfMaxMemoryPct:           {},
	KeyPerfMaxDiskPct:             {},
	KeyPerfMaxConcurrent:          {},
	KeyPerfMaxThreadCount:         {},
	KeyPerfCacheSize:              {},
	KeyLogRetentionDays:           {},
	KeyNetRequestTimeoutMs:        {},
	KeyNetMaxRetries:              {},
	KeyNetRetryBackoffMs:          {},
}

// IsIntKey reports whether the key carries a JSON number value.
func IsIntKey(key string) bool {
	_, ok := intKeys[key]
	return ok
}

// boolKeys are keys with boolean semantics (validated by PutKey, read by GetBool).
var boolKeys = map[string]struct{}{
	KeyFeatureDev: {}, KeyFeatureSupport: {}, KeyFeatureAnalytics: {},
	KeyFeatureOps: {}, KeyFeatureExtensions: {},
	KeyNotifyEmailEnabled: {}, KeyNotifyInAppEnabled: {}, KeyNotifySMTPInsecureSkipVerify: {},
	KeyAuthLocalEnabled: {},
	KeyAuthLdapEnabled:  {}, KeyAuthLdapStartTLS: {}, KeyAuthOidcEnabled: {},
	KeyAuthGitHubEnabled:       {},
	KeyAuthWeChatEnabled:       {},
	KeyAuthGenericOAuthEnabled: {},
	KeyAuthRegisterEnabled:     {},
	KeySecurityMFARequired:     {}, KeySecurityPasswordRequireUpper: {},
	KeySecurityPasswordRequireSpecial: {}, KeySecurityApprovalStepUpOTP: {},
	KeySecSSRFProtection:             {},
	KeyAuthEmailAliasRestriction:     {},
	KeyAuthEmailVerificationRequired: {},
}

// IsBoolKey reports whether the key carries a JSON boolean value.
func IsBoolKey(key string) bool {
	_, ok := boolKeys[key]
	return ok
}

// IsValidKey reports whether key may be overridden at L3.
func IsValidKey(key string) bool {
	_, ok := ValidKeys[key]
	return ok
}

// Layered resolves configuration values across the three layers.
// The DB store loads asynchronously; until it loads, reads fail open to L2
// (same philosophy as feature flags).
type Layered struct {
	mu       sync.RWMutex
	l2Values map[string]json.RawMessage // resolved from config.Config at boot
	l3Loaded bool
	l3       map[string]json.RawMessage
}

var (
	layeredOnce sync.Once
	layered     *Layered
)

// InitLayered wires the singleton with L2 values from the parsed config and
// starts async L3 loading. Call once at server bootstrap.
func InitLayered(ctx context.Context, cfg *ConfigInput, store *model.PlatformSettingModel) *Layered {
	layeredOnce.Do(func() {
		layered = &Layered{l2Values: resolveL2(cfg)}
		if store != nil {
			// Synchronous first load: the table is tiny and this removes the
			// race between boot-time load and early consumers.
			if overrides, err := store.List(ctx); err != nil {
				slog.Warn("settings: load L3 overrides failed; staying on L2 until reload", "err", err)
			} else {
				layered.l3 = overrides
				layered.l3Loaded = true
				slog.Info("settings: L3 overrides loaded", "count", len(overrides))
			}
		}
	})
	return layered
}

// Current returns the initialized layered instance (nil before Init).
func Current() *Layered { return layered }

// ConfigInput carries the L2 values the platform recognizes. Built once from
// config.Config at bootstrap so the settings package does not depend on it.
type ConfigInput struct {
	SiteName      string
	DefaultLocale string

	// FeatureFlags are the L2 five-domain flags (config.FeatureFlagsConfig).
	FeatureFlags map[string]bool
	// ObsURLs are the L2 fallback values for observability integrations
	// (resolved from env vars); may be empty.
	ObsAlertmanagerURL   string
	ObsGrafanaExploreURL string
	ObsJaegerURL         string
}

func resolveL2(cfg *ConfigInput) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if cfg == nil {
		return out
	}
	if cfg.SiteName != "" {
		out[KeySiteName], _ = marshalString(cfg.SiteName)
	}
	if cfg.DefaultLocale != "" {
		out[KeyDefaultLocale], _ = marshalString(cfg.DefaultLocale)
	}
	// Five-domain flags: an explicit L2 false is stored as false; unset
	// (enabled by default) is not stored, and FeatureEnabled fail-opens to
	// true on missing values.
	for _, name := range featureFlagNames {
		if v, ok := cfg.FeatureFlags[name]; ok {
			out[featureKey(name)], _ = json.Marshal(v)
		}
	}
	if cfg.ObsAlertmanagerURL != "" {
		out[KeyObsAlertmanagerURL], _ = marshalString(cfg.ObsAlertmanagerURL)
	}
	if cfg.ObsGrafanaExploreURL != "" {
		out[KeyObsGrafanaExploreURL], _ = marshalString(cfg.ObsGrafanaExploreURL)
	}
	if cfg.ObsJaegerURL != "" {
		out[KeyObsJaegerURL], _ = marshalString(cfg.ObsJaegerURL)
	}
	return out
}

// featureFlagNames stays in sync with config.Flag* and web access.ts.
var featureFlagNames = []string{"dev", "support", "analytics", "ops", "extensions"}

func featureKey(name string) string { return "features." + name }

func marshalString(s string) ([]byte, bool) {
	b, err := json.Marshal(s)
	return b, err == nil
}

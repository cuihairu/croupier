import { request } from '@umijs/max';

// Source: internal/platform/settings/layered.go SiteSnapshot
export type SiteConfig = {
  siteName: string;
  logoUrl?: string;
  faviconUrl?: string;
  description?: string;
  footerCopyright?: string;
  footerIcp?: string;
  footerLinks?: Array<{ key: string; title: string; url: string }>;
  defaultLocale?: string;
  serverUrl?: string;
  taskPublicUrl?: string;
  docsUrl?: string;
  homeContent?: string;
  userAgreement?: string;
  privacyPolicy?: string;
};

// Public snapshot (login page and pre-auth also need it).
export async function fetchSiteConfig(): Promise<SiteConfig> {
  return request<SiteConfig>('/api/v1/public/site', { skipErrorHandler: true });
}

export type SettingSource = 'default' | 'config' | 'database';

export type PlatformSettings = SiteConfig & {
  sources?: Record<string, SettingSource>;
};

// Admin: read the raw snapshot with per-key provenance.
export async function fetchPlatformSettings(): Promise<PlatformSettings> {
  return request<PlatformSettings>('/api/v1/public/site', { skipErrorHandler: true });
}

// Admin: write one L3 override. Value is the JSON value for the key:
// string for site.*/obs.*, boolean for features.*, array for footer.links.
export async function setSiteSetting(key: string, value: unknown): Promise<void> {
  await request(`/api/v1/site/${encodeURIComponent(key)}`, {
    method: 'PUT',
    data: { value },
  });
}

// Admin: clear the L3 override = follow the config file again.
export async function clearSiteSetting(key: string): Promise<void> {
  await request(`/api/v1/site/${encodeURIComponent(key)}`, {
    method: 'DELETE',
  });
}

// ---- Send test email (#55 debt repayment / #51c) ----

// Admin: send a test email via current SMTP config (real send).
export async function sendTestEmail(to: string): Promise<void> {
  await request('/api/v1/site/notification/test-email', {
    method: 'POST',
    data: { to },
    skipErrorHandler: true,
  });
}

// ---- Feature toggles (features.*, L3 runtime soft switches) ----

export type FeatureDomain = 'dev' | 'support' | 'analytics' | 'ops' | 'extensions';

export type FeatureDomainState = {
  /** Composed value (L2 ∧ L3) */
  enabled: boolean;
  /** Physically trimmed by deploy config (L2): the route is not registered, so L3 cannot enable it */
  trimmedByConfig: boolean;
  /** An L3 database override exists */
  overridden: boolean;
};

export type FeatureSnapshot = {
  domains: Record<FeatureDomain, FeatureDomainState>;
};

// Admin: per-domain feature state (composed L2∧L3, trim info, override presence).
export async function fetchFeatureSettings(): Promise<FeatureSnapshot> {
  return request<FeatureSnapshot>('/api/v1/site/features', { skipErrorHandler: true });
}

// ---- Observability integrations (obs.*) ----

export type ObservabilitySettings = {
  alertmanagerUrl: string;
  grafanaExploreUrl: string;
  jaegerUrl: string;
  sources: Record<string, SettingSource>;
};

// Admin: observability integration URLs with provenance.
export async function fetchObservabilitySettings(): Promise<ObservabilitySettings> {
  return request<ObservabilitySettings>('/api/v1/site/observability', {
    skipErrorHandler: true,
  });
}

// ---- Notification channels (notification.*, dispatch of approval/alert events) ----

export type NotificationSettings = {
  emailEnabled: boolean;
  smtpHost: string;
  smtpPort: number;
  smtpUser: string;
  smtpFrom: string;
  smtpPasswordSet: boolean;
  smtpPasswordMasked?: string;
  /** #55: ""|none|ssl|starttls (empty string = auto) */
  smtpEncryption: string;
  /** #55: plain|login (empty string = plain) */
  smtpAuthType: string;
  /** #55: skip TLS certificate verification (self-signed certificate scenarios) */
  smtpInsecureSkipVerify: boolean;
  dingtalkUrl: string;
  dingtalkSecretSet: boolean;
  dingtalkSecretMasked?: string;
  webhookUrl: string;
  webhookSecretSet: boolean;
  webhookSecretMasked?: string;
  wecomUrl: string;
  feishuUrl: string;
  feishuSecretSet: boolean;
  feishuSecretMasked?: string;
  inAppEnabled: boolean;
};

// Admin: notification channel config (secrets masked to "set + last-4").
export async function fetchNotificationSettings(): Promise<NotificationSettings> {
  return request<NotificationSettings>('/api/v1/site/notification', {
    skipErrorHandler: true,
  });
}

// ---- Account security policy (security.*, all off by default; the only exception is approvalStepUpOtp, on by default) ----

// Source: internal/platform/settings/layered.go SecurityPolicySnapshot
export type SecuritySettings = {
  mfaRequired: boolean;
  passwordMinLength: number;
  passwordRequireUppercase: boolean;
  passwordRequireSpecial: boolean;
  passwordMaxAgeDays: number;
  approvalStepUpOtp: boolean;
};

// Admin: effective account security policy.
export async function fetchSecuritySettings(): Promise<SecuritySettings> {
  return request<SecuritySettings>('/api/v1/site/security', {
    skipErrorHandler: true,
  });
}

// ---- Outbound security and restrictions (sec.*, all off by default = unrestricted / not blocked) ----

// Source: internal/platform/settings/layered.go OutboundSnapshot
export type OutboundSettings = {
  allowPorts: string;
  allowIPs: string;
  domainFilter: string;
  ssrfProtection: boolean;
  sources: Record<string, string>;
};

// Admin: effective outbound guard settings.
export async function fetchOutboundSettings(): Promise<OutboundSettings> {
  return request<OutboundSettings>('/api/v1/site/outbound', {
    skipErrorHandler: true,
  });
}

// ---- Login methods (auth.*, external identity sources LDAP/OIDC; hot-configured in Harbor mode) ----

// Source: internal/platform/settings/layered.go AuthSnapshot
export type AuthProviderSnapshot = {
  enabled: boolean;
  fields: Record<string, string>;
  secretSet: boolean;
  secretMasked: string;
  sources: Record<string, string>;
};

export type LocalAuthSnapshot = {
  enabled: boolean;
  overridden: boolean;
  source?: string;
};

export type AuthSnapshot = {
  local: LocalAuthSnapshot;
  github: AuthProviderSnapshot;
  /** #51 batch 3: WeChat QR-code login + custom OAuth2 */
  wechat: AuthProviderSnapshot;
  genericoauth: AuthProviderSnapshot;
  ldap: AuthProviderSnapshot;
  oidc: AuthProviderSnapshot;
  register: AuthProviderSnapshot;
  /** #51c registration email policy */
  email: EmailPolicySnapshot;
};

// Source: internal/platform/settings/layered.go EmailPolicySnapshot
export type EmailPolicySnapshot = {
  /** Registration email domain-suffix whitelist (comma-separated; empty = unrestricted) */
  domainWhitelist: string;
  /** Reject + aliases; the local part is de-dotted and normalized for dedup checks */
  aliasRestriction: boolean;
  /** #51c batch 2: email verification is required before login after registration */
  verificationRequired: boolean;
  sources: Record<string, string>;
};

// Admin: effective login-method configuration (credentials masked in responses).
export async function fetchAuthSnapshot(): Promise<AuthSnapshot> {
  return request<AuthSnapshot>('/api/v1/site/auth', { skipErrorHandler: true });
}

export type AuthConnectionTest = { ok: boolean; message: string };

// Admin: LDAP/OIDC connectivity test (requires saving enabled=true first).
export async function testAuthConnection(kind: 'ldap' | 'oidc'): Promise<AuthConnectionTest> {
  return request<AuthConnectionTest>('/api/v1/site/auth/test', {
    method: 'POST',
    data: { kind },
  });
}

// ---- Login page: enabled login methods ----

// Source: internal/api/auth/handler.go Providers
export type LoginProviders = {
  local: boolean;
  ldap: boolean;
  oidc: boolean;
  github: boolean;
  wechat: boolean;
  genericoauth: boolean;
  register: boolean;
};

// ---- External services inventory (read-only from the L2 config file; herald / alertInbound / serverStatus)----

// One external service entry. configured = the config file has this section; active = enabled and all
// required items present; missing = names of missing items (contract keys or env var names, actionable hint);
// secretEnv/secretSet only report "which env var to use + whether it is set"; the backend never echoes the value.
export type ExternalServiceEntry = {
  name: string;
  kind: 'outbound' | 'inbound';
  configured: boolean;
  active: boolean;
  missing?: string[];
  secretEnv?: string;
  secretSet?: boolean;
  detail?: string;
};

export type ExternalServicesSnapshot = {
  services: ExternalServiceEntry[];
  /** Source of truth: always "file" (L2 config file; L3 database overrides do not apply) */
  source: string;
};

// Admin: read-only inventory of external-service enablement (page-side config editing is a separate config-cleanup item, pending approval).
export async function fetchExternalServices(): Promise<ExternalServicesSnapshot> {
  return request<ExternalServicesSnapshot>('/api/v1/site/external-services', {
    skipErrorHandler: true,
  });
}

// Public: the login page renders SSO entries / LDAP hints from this. A malformed response (e.g. the
// static fallback returning the index.html HTML string when the route is missing) is treated as a fetch
// failure and throws — the login page catches it and fail-opens the credential form, avoiding misreading
// the string as providers and thereby "disabling credential login".
export async function fetchLoginProviders(): Promise<LoginProviders> {
  const data = await request<LoginProviders>('/api/v1/auth/providers', {
    skipErrorHandler: true,
  });
  if (typeof data !== 'object' || data === null || typeof data.local !== 'boolean') {
    throw new Error('invalid login providers payload');
  }
  return data;
}

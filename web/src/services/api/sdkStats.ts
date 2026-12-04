import { request } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';

/** F: SDK version distribution -- a per-language aggregate */
export type SdkVersionCount = {
  version: string;
  count: number;
};

export type SdkLanguageStats = {
  language: string;
  count: number;
  versions: SdkVersionCount[];
};

export type SdkInstanceItem = {
  providerId: string;
  agentId: string;
  gameId: string;
  env: string;
  serviceAddr?: string;
  sdkName?: string;
  sdkLanguage: string;
  sdkVersion: string;
  /** User-instance metadata self-reported by the provider (multiple KVs like serverId; reserved keys are stripped agent-side) */
  metadata?: Record<string, string>;
  /** Registration time (process-window semantics: normalized server-side; a zero value falls back to lastSeenUnix) */
  firstSeenUnix: number;
  lastSeenUnix: number;
};

export type SdkStatsResponse = {
  totalInstances: number;
  languages: SdkLanguageStats[];
  instances: SdkInstanceItem[];
};

/**
 * GET /api/v1/providers/sdk-stats: the SDK language/version distribution of online providers.
 * metaKey/metaValue apply a server-side substring filter over instance metadata (case-insensitive; a
 * value condition also matches key names, handy for paste-a-value search).
 */
export async function fetchSdkStats(params?: {
  metaKey?: string;
  metaValue?: string;
}): Promise<SdkStatsResponse> {
  return request<SdkStatsResponse>('/api/v1/providers/sdk-stats', { params });
}

/** Single-value aggregation per metadata key (the number of instances), a product of the #11 EAV table aggregation */
export type ProviderMetaValueOption = {
  value: string;
  count: number;
};

/** A metadata-key aggregate: the key name + the set of values seen under it (count descending is guaranteed server-side) */
export type ProviderMetaKeyOption = {
  key: string;
  values: ProviderMetaValueOption[];
};

/**
 * GET /api/v1/providers/meta-options: instance metadata key -> value aggregation (the option source
 * for the #2 filter dropdowns; 30s TTL cache, scoped).
 */
export async function fetchProviderMetaOptions(): Promise<ProviderMetaKeyOption[]> {
  const res = await request<{ items?: ProviderMetaKeyOption[] }>('/api/v1/providers/meta-options');
  return Array.isArray(res?.items) ? res.items : [];
}

export type { JSONValue };

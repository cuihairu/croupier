import { request } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';

const BASE = '/api/v1/extensions';

// Source: croupier/internal/api/extension/dto.go ExtensionCatalogItem.
export type ExtensionCatalogItem = {
  id: string;
  name: string;
  displayName: string;
  vendor: string;
  kind: string;
  summary: string;
  iconUrl: string;
  status: string;
  latestVersion: string;
  installed: boolean;
  defaultInstall: boolean;
  tags: string[];
};

// Source: croupier/internal/api/extension/dto.go ExtensionReleaseItem.
export type ExtensionReleaseItem = {
  version: string;
  releaseChannel: string;
  minCoreVersion: string;
  publishedAt: number;
  changelog: string;
};

// Source: croupier/internal/api/extension/dto.go ExtensionInstallationItem.
export type ExtensionInstallationItem = {
  id: number;
  installationKey: string;
  extensionId: string;
  displayName: string;
  releaseVersion: string;
  scopeType: string;
  scopeId: string;
  targetType: string;
  targetId: string;
  status: string;
  desiredState: string;
  enabled: boolean;
  healthStatus: string;
  lastError: string;
  updatedAt: number;
};

// Source: croupier/internal/api/extension/dto.go ExtensionBindingItem.
export type ExtensionBindingItem = {
  bindingType: string;
  bindingKey: string;
  targetRef: string;
  status: string;
  lastError: string;
};

// Source: croupier/internal/api/extension/dto.go ExtensionEventItem.
export type ExtensionEventItem = {
  eventType: string;
  level: string;
  message: string;
  payload: string;
  createdBy: string;
  createdAt: number;
};

// Source: croupier/internal/api/extension/dto.go ExtensionCatalogCreateRequest (batch 3 of #46).
export type ExtensionCatalogCreateRequest = {
  extensionId: string;
  name?: string;
  displayName?: string;
  vendor?: string;
  kind?: string;
  summary?: string;
  iconUrl?: string;
  homepageUrl?: string;
  status?: string;
  latestVersion?: string;
};

// Source: croupier/internal/api/extension/dto.go ExtensionCatalogUpdateRequest (non-empty fields overwrite).
export type ExtensionCatalogUpdateRequest = {
  name?: string;
  displayName?: string;
  vendor?: string;
  kind?: string;
  summary?: string;
  iconUrl?: string;
  homepageUrl?: string;
  status?: string;
};

// Source: croupier/internal/api/extension/dto.go ExtensionReleasePublishRequest。
export type ExtensionReleasePublishRequest = {
  version: string;
  releaseChannel?: string;
  minCoreVersion?: string;
  packageRef?: string;
  checksum?: string;
  changelog?: string;
  manifest?: Record<string, JSONValue>;
};

// Source: croupier/internal/api/extension/dto.go request DTOs.
export type ExtensionCatalogListParams = {
  keyword?: string;
  kind?: string;
  status?: string;
  page?: number;
  pageSize?: number;
};

export type ExtensionInstallationListParams = {
  extensionId?: string;
  scopeType?: string;
  scopeId?: string;
  targetType?: string;
  targetId?: string;
  status?: string;
  enabled?: boolean;
  page?: number;
  pageSize?: number;
};

export type ExtensionInstallRequest = {
  extensionId: string;
  releaseVersion: string;
  scopeType: string;
  scopeId: string;
  targetType: string;
  targetId?: string;
  config?: Record<string, JSONValue>;
  secretRefs?: Record<string, string>;
};

type RawExtensionCatalogItem = {
  id: string;
  name: string;
  displayName: string;
  vendor: string;
  kind: string;
  summary: string;
  iconUrl: string;
  status: string;
  latestVersion: string;
  installed: boolean;
  defaultInstall: boolean;
  tags: string[];
};

type RawExtensionReleaseItem = {
  version: string;
  releaseChannel: string;
  minCoreVersion: string;
  publishedAt: number;
  changelog: string;
};

type RawExtensionInstallationItem = {
  id: number;
  installationKey: string;
  extensionId: string;
  displayName: string;
  releaseVersion: string;
  scopeType: string;
  scopeId: string;
  targetType: string;
  targetId: string;
  status: string;
  desiredState: string;
  enabled: boolean;
  healthStatus: string;
  lastError: string;
  updatedAt: number;
};

type RawExtensionBindingItem = {
  bindingType: string;
  bindingKey: string;
  targetRef: string;
  status: string;
  lastError: string;
};

type RawExtensionEventItem = {
  eventType: string;
  level: string;
  message: string;
  payload: string;
  createdBy: string;
  createdAt: number;
};

function normalizeCatalogItem(raw: RawExtensionCatalogItem): ExtensionCatalogItem {
  return {
    id: raw.id,
    name: raw.name,
    displayName: raw.displayName,
    vendor: raw.vendor,
    kind: raw.kind,
    summary: raw.summary,
    iconUrl: raw.iconUrl,
    status: raw.status,
    latestVersion: raw.latestVersion,
    installed: !!raw.installed,
    defaultInstall: !!raw.defaultInstall,
    tags: Array.isArray(raw.tags) ? raw.tags : [],
  };
}

function normalizeReleaseItem(raw: RawExtensionReleaseItem): ExtensionReleaseItem {
  return {
    version: raw.version,
    releaseChannel: raw.releaseChannel,
    minCoreVersion: raw.minCoreVersion,
    publishedAt: raw.publishedAt,
    changelog: raw.changelog,
  };
}

function normalizeInstallationItem(raw: RawExtensionInstallationItem): ExtensionInstallationItem {
  return {
    id: raw.id,
    installationKey: raw.installationKey,
    extensionId: raw.extensionId,
    displayName: raw.displayName,
    releaseVersion: raw.releaseVersion,
    scopeType: raw.scopeType,
    scopeId: raw.scopeId,
    targetType: raw.targetType,
    targetId: raw.targetId,
    status: raw.status,
    desiredState: raw.desiredState,
    enabled: !!raw.enabled,
    healthStatus: raw.healthStatus,
    lastError: raw.lastError,
    updatedAt: raw.updatedAt,
  };
}

function normalizeBindingItem(raw: RawExtensionBindingItem): ExtensionBindingItem {
  return {
    bindingType: raw.bindingType,
    bindingKey: raw.bindingKey,
    targetRef: raw.targetRef,
    status: raw.status,
    lastError: raw.lastError,
  };
}

function normalizeEventItem(raw: RawExtensionEventItem): ExtensionEventItem {
  return {
    eventType: raw.eventType,
    level: raw.level,
    message: raw.message,
    payload: raw.payload,
    createdBy: raw.createdBy,
    createdAt: raw.createdAt,
  };
}

export async function listExtensionCatalog(params?: ExtensionCatalogListParams) {
  const response = await request<{ total: number; items: RawExtensionCatalogItem[] }>(
    `${BASE}/catalog`,
    {
      params: {
        keyword: params?.keyword,
        kind: params?.kind,
        status: params?.status,
        page: params?.page,
        pageSize: params?.pageSize,
      },
    },
  );
  return {
    total: Number(response?.total || 0),
    items: (response?.items || []).map(normalizeCatalogItem),
  };
}

export async function getExtensionCatalogDetail(id: string) {
  const response = await request<{
    item?: RawExtensionCatalogItem;
    releases?: RawExtensionReleaseItem[];
    manifest?: Record<string, JSONValue>;
    capabilities?: string[];
  }>(`${BASE}/catalog/${encodeURIComponent(id)}`);
  return {
    item: response?.item ? normalizeCatalogItem(response.item) : undefined,
    releases: (response?.releases || []).map(normalizeReleaseItem),
    manifest: response?.manifest,
    capabilities: Array.isArray(response?.capabilities) ? response.capabilities : [],
  };
}

export async function listExtensionCatalogReleases(id: string) {
  const response = await request<{ total: number; releases: RawExtensionReleaseItem[] }>(
    `${BASE}/catalog/${encodeURIComponent(id)}/releases`,
  );
  return {
    total: Number(response?.total || 0),
    releases: (response?.releases || []).map(normalizeReleaseItem),
  };
}

export async function listExtensionInstallations(params?: ExtensionInstallationListParams) {
  const response = await request<{ total: number; items: RawExtensionInstallationItem[] }>(
    `${BASE}/installations`,
    {
      params: {
        extensionId: params?.extensionId,
        scopeType: params?.scopeType,
        scopeId: params?.scopeId,
        targetType: params?.targetType,
        targetId: params?.targetId,
        status: params?.status,
        enabled: params?.enabled,
        page: params?.page,
        pageSize: params?.pageSize,
      },
    },
  );
  return {
    total: Number(response?.total || 0),
    items: (response?.items || []).map(normalizeInstallationItem),
  };
}

// Admin: register / list-shelve / delete / publish a version (batch 3 of #46 catalog write paths, extension-store management actions).
export async function createExtensionCatalog(data: ExtensionCatalogCreateRequest) {
  return request<{ item: ExtensionCatalogItem }>(`${BASE}/catalog`, { method: 'POST', data });
}

export async function updateExtensionCatalog(id: string, data: ExtensionCatalogUpdateRequest) {
  return request<{ item: ExtensionCatalogItem }>(`${BASE}/catalog/${encodeURIComponent(id)}`, {
    method: 'PUT',
    data,
  });
}

export async function deleteExtensionCatalog(id: string) {
  return request<{ deleted: boolean }>(`${BASE}/catalog/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

export async function publishExtensionRelease(id: string, data: ExtensionReleasePublishRequest) {
  return request<{ release: ExtensionReleaseItem }>(
    `${BASE}/catalog/${encodeURIComponent(id)}/releases`,
    { method: 'POST', data },
  );
}

// Source: croupier/internal/api/extension/dto.go ExtensionPackImportResponse.
export type ExtensionPackImportResponse = {
  catalog: ExtensionCatalogItem;
  release: ExtensionReleaseItem;
  catalogCreated: boolean;
  packageRef: string;
  checksum: string;
  size: number;
};

// pack (.tgz) import auto-registration (batch 6 of #46): multipart upload; the server unpacks
// manifest.json, then registers the catalog + publishes the release + puts the artifact into object storage.
export async function importExtensionPack(file: File): Promise<ExtensionPackImportResponse> {
  const form = new FormData();
  form.append('file', file);
  return request<ExtensionPackImportResponse>(`${BASE}/packs/import`, {
    method: 'POST',
    data: form,
  });
}

export async function installExtension(data: ExtensionInstallRequest) {
  return request<{ installationId: number; status: string }>(`${BASE}/install`, {
    method: 'POST',
    data: {
      extensionId: data.extensionId,
      releaseVersion: data.releaseVersion,
      scopeType: data.scopeType,
      scopeId: data.scopeId,
      targetType: data.targetType,
      targetId: data.targetId,
      config: data.config,
      secretRefs: data.secretRefs,
    },
  }).then((response: Record<string, JSONValue>) => ({
    installationId: response?.installationId ?? 0,
    status: response?.status ?? '',
  }));
}

export async function getExtensionInstallationDetail(id: number) {
  const response = await request<{
    installation?: RawExtensionInstallationItem;
    configSchema?: Record<string, JSONValue>;
    config?: Record<string, JSONValue>;
    secretRefs?: Record<string, string>;
    bindings?: RawExtensionBindingItem[];
    events?: RawExtensionEventItem[];
  }>(`${BASE}/installations/${id}`);
  return {
    installation: response?.installation
      ? normalizeInstallationItem(response.installation)
      : undefined,
    configSchema: response?.configSchema,
    config: response?.config || {},
    secretRefs: response?.secretRefs || {},
    bindings: (response?.bindings || []).map(normalizeBindingItem),
    events: (response?.events || []).map(normalizeEventItem),
  };
}

export async function updateExtensionConfig(
  id: number,
  data: { config?: Record<string, JSONValue>; secretRefs?: Record<string, string> },
) {
  return request<{ status: string }>(`${BASE}/installations/${id}/config`, {
    method: 'PUT',
    data: {
      config: data.config,
      secretRefs: data.secretRefs,
    },
  });
}

export async function getExtensionConfigSchema(id: number) {
  return request<{ schema: Record<string, JSONValue> }>(
    `${BASE}/installations/${id}/config-schema`,
  );
}

export async function getExtensionConfig(id: number) {
  const response = await request<{
    config: Record<string, JSONValue>;
    secretRefs: Record<string, string>;
  }>(`${BASE}/installations/${id}/config`);
  return {
    config: response?.config || {},
    secretRefs: response?.secretRefs || {},
  };
}

export async function testExtensionConnection(id: number) {
  return request<{ status: string }>(`${BASE}/installations/${id}/test-connection`, {
    method: 'POST',
  });
}

export async function getExtensionCapabilities(id: number) {
  return request<{ capabilities: string[] }>(`${BASE}/installations/${id}/capabilities`);
}

export async function runExtensionHealthCheck(id: number) {
  return request<{ status: string; checkedAt: number }>(
    `${BASE}/installations/${id}/health-check`,
    { method: 'POST' },
  ).then((response: Record<string, JSONValue>) => ({
    status: response?.status ?? '',
    checkedAt: response?.checkedAt ?? 0,
  }));
}

export async function enableExtension(id: number) {
  return request<{ status: string }>(`${BASE}/installations/${id}/enable`, { method: 'POST' });
}

export async function disableExtension(id: number) {
  return request<{ status: string }>(`${BASE}/installations/${id}/disable`, { method: 'POST' });
}

export async function upgradeExtension(id: number, releaseVersion: string) {
  return request<{ status: string }>(`${BASE}/installations/${id}/upgrade`, {
    method: 'POST',
    data: { releaseVersion: releaseVersion },
  });
}

export async function reconcileExtension(id: number) {
  return request<{ status: string; applied: number; failed: number }>(
    `${BASE}/installations/${id}/reconcile`,
    { method: 'POST' },
  );
}

export async function uninstallExtension(id: number) {
  return request<{ status: string }>(`${BASE}/installations/${id}`, {
    method: 'DELETE',
  });
}

export async function listExtensionEvents(
  id: number,
  params?: { level?: string; keyword?: string; page?: number; pageSize?: number },
) {
  const response = await request<{ total: number; items: RawExtensionEventItem[] }>(
    `${BASE}/installations/${id}/events`,
    {
      params: {
        level: params?.level,
        keyword: params?.keyword,
        page: params?.page,
        pageSize: params?.pageSize,
      },
    },
  );
  return {
    total: Number(response?.total || 0),
    items: (response?.items || []).map(normalizeEventItem),
  };
}

export async function getAgentSyncPayload(agentId: string) {
  return request<{ payload: JSONValue }>(
    `${BASE}/agents/${encodeURIComponent(agentId)}/sync-payload`,
  );
}

// Batch 1 of #46 contract convergence: the canonical endpoint is installations/:id/pages (per installation instance),
// the response is { pages: [...] } (Source: dto.go ExtensionPagesResponse) -- the old
// /extensions/:extensionId/pages compatibility route has been removed.
export type ExtensionPageEntry = {
  key: string;
  title: string;
  route: string;
  icon?: string;
  order: number;
  source: string;
};

export async function listExtensionPages(id: number): Promise<{ items: ExtensionPageEntry[] }> {
  const response = await request<{
    pages?: Array<{
      key?: string;
      title?: string;
      route?: string;
      icon?: string;
      order?: number;
      source?: string;
    }>;
  }>(`${BASE}/installations/${id}/pages`);
  return {
    items: (response?.pages || []).map((page) => ({
      key: page.key ?? '',
      title: page.title ?? '',
      route: page.route ?? '',
      icon: page.icon,
      order: typeof page.order === 'number' ? page.order : 0,
      source: page.source ?? '',
    })),
  };
}

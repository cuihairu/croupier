import { getIntl, request } from '@umijs/max';
import type { JSONValue, LocalizedText } from '@/types/dashboard';
import type { FunctionDescriptor } from './functions';

export type { LocalizedText };

/** Read-side fallback mapping from legacy short keys to BCP47 (read side only;
    every output uses BCP47 keys). */
const LEGACY_LOCALE_KEYS: Record<string, string> = {
  zh: 'zh-CN',
  zh_cn: 'zh-CN',
  en: 'en-US',
  en_us: 'en-US',
};

/**
 * Service-boundary normalization: every localized shape (BCP47 key, legacy
 * short key, bare string) is normalized to the BCP47 contract shape. After
 * the D7 relaxation, input keys pass through unchanged and no double key is
 * forced on output: bare strings normalize to the single system-default
 * `zh-CN` key; legacy short keys fall back to the mapping without overriding
 * existing canonical values; all other BCP47 keys (such as ja-JP) are kept as
 * is and never dropped.
 */
export function normalizeLocalizedText(
  value?: LocalizedText | string | Record<string, string>,
): LocalizedText | undefined {
  if (!value) return undefined;
  if (typeof value === 'string') {
    const text = value.trim();
    return text ? { 'zh-CN': text } : undefined;
  }
  const raw = value as Record<string, string | undefined>;
  const out: Record<string, string> = {};
  for (const [key, val] of Object.entries(raw)) {
    if (LEGACY_LOCALE_KEYS[key]) continue;
    const text = typeof val === 'string' ? val.trim() : '';
    if (text) out[key] = text;
  }
  for (const [key, val] of Object.entries(raw)) {
    const canonical = LEGACY_LOCALE_KEYS[key];
    if (!canonical || out[canonical]) continue;
    const text = typeof val === 'string' ? val.trim() : '';
    if (text) out[canonical] = text;
  }
  return Object.keys(out).length > 0 ? (out as LocalizedText) : undefined;
}

// Enhanced types for better type safety.
// Source: croupier/internal/api/function/dto.go and descriptor index endpoints.
export interface FunctionSummary {
  id: string;
  version?: string;
  enabled?: boolean;
  displayName?: LocalizedText;
  summary?: LocalizedText;
  tags?: string[];
  resource?: string;
  operation?: string;
}

export interface FunctionCallRecord {
  id: string;
  functionId: string;
  user?: string;
  status: 'success' | 'failed' | 'running' | 'cancelled' | 'timeout';
  startedAt: string;
  completedAt?: string;
  duration?: number;
  payload?: JSONValue;
  result?: JSONValue;
  error?: string;
  agentId?: string;
  serviceId?: string;
  gameId?: string;
  env?: string;
  taskId?: string;
  retryCount?: number;
}

// Canonical frontend DTO for function instances.
// Source: croupier/internal/api/function/dto.go
// Covers both GET /api/v1/functions/instances and GET /api/v1/functions/:id/instances
// after normalization from backend camelCase payloads.
export interface FunctionInstance {
  agentId: string;
  agentName?: string;
  serviceId: string;
  providerId?: string;
  addr: string;
  version: string;
  sdkName?: string;
  sdkLang?: string;
  sdkVersion?: string;
  agentVersion?: string;
  functionId: string;
  status?: 'running' | 'stopped' | 'error' | 'unknown';
  lastHeartbeat?: string;
  functionsCount?: number;
  healthy?: boolean;
  lastSeen?: string;
  gameId?: string;
  env?: string;
  // Cluster aggregation annotation: the peer server instance this instance
  // entry belongs to (carried by remote entries when aggregating across
  // instances); empty for agents connected directly to this instance.
  ownerInstance?: string;
  metadata?: Record<string, unknown>;
}

// Raw backend payload observed from function instance endpoints.
// Source: croupier/internal/api/function/dto.go and function/helpers.go
export interface RawFunctionInstance {
  agentId?: string;
  agentName?: string;
  serviceId?: string;
  providerId?: string;
  addr?: string;
  address?: string;
  version?: string;
  functionId?: string;
  status?: string;
  lastHeartbeat?: string;
  functionsCount?: number;
  healthy?: boolean;
  lastSeen?: string;
  updatedAt?: string;
  sdkName?: string;
  sdkLang?: string;
  sdkVersion?: string;
  agentVersion?: string;
  gameId?: string;
  env?: string;
  ownerInstance?: string;
  metadata?: Record<string, unknown>;
}

// Normalize backend instance payloads into the canonical frontend DTO.
// This is the only layer allowed to absorb snake_case / camelCase differences.
export function normalizeFunctionInstance(raw: RawFunctionInstance): FunctionInstance {
  const status =
    raw.status === 'active' ? 'running' : raw.status === 'inactive' ? 'stopped' : raw.status;
  return {
    agentId: raw.agentId || '',
    agentName: raw.agentName || '',
    serviceId: raw.serviceId || raw.providerId || '',
    providerId: raw.providerId || '',
    addr: raw.addr || raw.address || '',
    version: raw.version || '',
    sdkName: raw.sdkName || '',
    sdkLang: raw.sdkLang || '',
    sdkVersion: raw.sdkVersion || '',
    agentVersion: raw.agentVersion || '',
    functionId: raw.functionId || '',
    status:
      status === 'running' || status === 'stopped' || status === 'error' || status === 'unknown'
        ? status
        : 'unknown',
    lastHeartbeat: raw.lastHeartbeat || '',
    functionsCount: raw.functionsCount,
    healthy: raw.healthy,
    lastSeen: raw.lastSeen || raw.updatedAt || '',
    gameId: raw.gameId || '',
    env: raw.env || '',
    ownerInstance: raw.ownerInstance || '',
    metadata: raw.metadata,
  };
}

export interface RegistryService {
  serviceId: string;
  addr: string;
  status: 'healthy' | 'unhealthy' | 'unknown';
  lastSeen: string;
  functionsCount: number;
  gameId?: string;
  env?: string;
  version?: string;
  metadata?: Record<string, unknown>;
}

export interface FunctionMetrics {
  [key: string]: unknown;
}

type RawFunctionSummary = {
  id?: string;
  functionId?: string;
  version?: string;
  status?: number;
  enabled?: boolean;
  displayName?: LocalizedText | string | Record<string, string>;
  summary?: LocalizedText | string | Record<string, string>;
  tags?: string[];
  resource?: string;
  operation?: string;
};

type FunctionSummaryListResponse = {
  functions?: RawFunctionSummary[];
  items?: RawFunctionSummary[];
};

type RawFunctionCallRecord = {
  id?: string;
  functionId?: string;
  user?: string;
  status?: FunctionCallRecord['status'];
  startedAt?: string;
  completedAt?: string;
  duration?: number;
  payload?: JSONValue;
  result?: JSONValue;
  error?: string;
  agentId?: string;
  serviceId?: string;
  gameId?: string;
  env?: string;
  taskId?: string;
  retryCount?: number;
};

type FunctionCallsResponse = {
  calls?: RawFunctionCallRecord[];
  total?: number;
  hasMore?: boolean;
};

type RawRegistryService = {
  serviceId?: string;
  addr?: string;
  status?: RegistryService['status'];
  lastSeen?: string;
  functionsCount?: number;
  gameId?: string;
  env?: string;
  version?: string;
  metadata?: Record<string, unknown>;
};

type RegistryServicesResponse = {
  services?: RawRegistryService[];
  total?: number;
};

export function normalizeFunctionSummary(item: RawFunctionSummary): FunctionSummary {
  return {
    id: item.id || item.functionId || '',
    version: item.version,
    enabled: item.status === 1 || item.enabled === true,
    displayName: normalizeLocalizedText(item.displayName),
    summary: normalizeLocalizedText(item.summary),
    tags: item.tags || [],
    resource: item.resource,
    operation: item.operation,
  };
}

function normalizeFunctionCallRecord(item: RawFunctionCallRecord): FunctionCallRecord {
  return {
    id: item.id || '',
    functionId: item.functionId || '',
    user: item.user,
    status: item.status || 'failed',
    startedAt: item.startedAt || '',
    completedAt: item.completedAt,
    duration: item.duration,
    payload: item.payload,
    result: item.result,
    error: item.error,
    agentId: item.agentId,
    serviceId: item.serviceId,
    gameId: item.gameId,
    env: item.env,
    taskId: item.taskId,
    retryCount: item.retryCount,
  };
}

function normalizeRegistryService(item: RawRegistryService): RegistryService {
  return {
    serviceId: item.serviceId || '',
    addr: item.addr || '',
    status: item.status || 'unknown',
    lastSeen: item.lastSeen || '',
    functionsCount: item.functionsCount || 0,
    gameId: item.gameId,
    env: item.env,
    version: item.version,
    metadata: item.metadata,
  };
}

/**
 * Get the function summary list
 */
export async function getFunctionSummary(params?: {
  gameId?: string;
  env?: string;
  resource?: string;
  tags?: string[];
  enabled?: boolean;
}): Promise<FunctionSummary[]> {
  const res = await request<FunctionSummaryListResponse | RawFunctionSummary[]>(
    '/api/v1/functions',
    {
      params: {
        gameId: params?.gameId,
        env: params?.env,
        resource: params?.resource,
        tags: params?.tags,
        enabled: params?.enabled,
      },
    },
  );
  if (Array.isArray(res)) return res.map(normalizeFunctionSummary);
  if (Array.isArray(res?.functions)) return res.functions.map(normalizeFunctionSummary);
  if (Array.isArray(res?.items)) return res.items.map(normalizeFunctionSummary);
  throw new Error(
    getIntl().formatMessage({
      id: 'services.functions.summaryUnrecognizedFormat',
      defaultMessage: '函数摘要接口返回了无法识别的数据格式',
    }),
  );
}

/**
 * Get function details
 */
export async function getFunctionDetail(
  functionId: string,
  _params?: {
    gameId?: string;
    env?: string;
  },
): Promise<FunctionDescriptor & { instances?: FunctionInstance[]; metrics?: FunctionMetrics }> {
  const res = await request<
    FunctionDescriptor & { instances?: FunctionInstance[]; metrics?: FunctionMetrics }
  >(`/api/v1/functions/${functionId}`, { method: 'GET' });
  return res;
}

/**
 * Get function invocation history
 */
export async function getFunctionCalls(params?: {
  functionId?: string;
  userId?: string;
  gameId?: string;
  env?: string;
  status?: string;
  startTime?: string;
  endTime?: string;
  limit?: number;
  offset?: number;
}): Promise<{ calls: FunctionCallRecord[]; total: number; hasMore: boolean }> {
  const res = await request<FunctionCallsResponse>('/api/v1/function-calls', {
    params: {
      functionId: params?.functionId,
      userId: params?.userId,
      gameId: params?.gameId,
      env: params?.env,
      status: params?.status,
      startTime: params?.startTime,
      endTime: params?.endTime,
      limit: params?.limit,
      offset: params?.offset,
    },
  });
  return {
    calls: (res.calls || []).map(normalizeFunctionCallRecord),
    total: res.total || 0,
    hasMore: res.hasMore || false,
  };
}

/**
 * Get details for a single invocation
 */
export async function getFunctionCall(callId: string): Promise<FunctionCallRecord> {
  const item = await request<RawFunctionCallRecord>(`/api/v1/function-calls/${callId}`, {
    method: 'GET',
  });
  return normalizeFunctionCallRecord(item);
}

/**
 * Cancel a running invocation
 */
export async function cancelFunctionCall(callId: string): Promise<void> {
  return request(`/api/v1/function-calls/${callId}/cancel`, { method: 'POST' });
}

/**
 * Get the function instance list
 */
export async function getFunctionInstances(params?: {
  functionId?: string;
  gameId?: string;
  env?: string;
  status?: string;
}): Promise<{ instances: FunctionInstance[]; total: number }> {
  // Backend API: GET /api/v1/functions/instances (all) or /api/v1/functions/:id/instances
  const { functionId, ...queryParams } = params || {};
  const url = functionId
    ? `/api/v1/functions/${encodeURIComponent(functionId)}/instances`
    : '/api/v1/functions/instances';
  const res = await request<{
    items?: RawFunctionInstance[];
    instances?: RawFunctionInstance[];
    total?: number;
  }>(url, {
    params: {
      ...queryParams,
      gameId: params?.gameId,
    },
  });
  const rawItems = (res.items || res.instances || []) as RawFunctionInstance[];
  const instances = rawItems.map(normalizeFunctionInstance);
  return {
    instances,
    total: res.total ?? instances.length,
  };
}

/**
 * Get the registry service list
 */
export async function getRegistryServices(params?: {
  gameId?: string;
  env?: string;
  status?: string;
}): Promise<{ services: RegistryService[]; total: number }> {
  const res = await request<RegistryServicesResponse>('/api/v1/registry/services', {
    params: {
      gameId: params?.gameId,
      env: params?.env,
      status: params?.status,
    },
  });
  return {
    services: (res.services || []).map(normalizeRegistryService),
    total: res.total || 0,
  };
}

/**
 * Batch operate on functions
 */
export async function batchUpdateFunctions(params: {
  functionIds: string[];
  operation: 'enable' | 'disable' | 'delete';
  gameId?: string;
  env?: string;
}): Promise<{ success: number; failed: number; errors: string[] }> {
  if (params.operation === 'delete') {
    const results = await Promise.allSettled(
      params.functionIds.map((id) =>
        request(`/api/v1/functions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
      ),
    );
    const failed = results.filter((r) => r.status === 'rejected').length;
    return { success: results.length - failed, failed, errors: [] };
  }
  if (params.operation === 'enable' || params.operation === 'disable') {
    const enabled = params.operation === 'enable';
    const res = await request<{ updated?: number; failed?: string[] }>(
      '/api/v1/functions/batch-update',
      {
        method: 'POST',
        data: {
          functionIds: params.functionIds,
          enabled,
          gameId: params.gameId,
          env: params.env,
        },
      },
    );
    const failedItems = res?.failed || [];
    return {
      success: (res?.updated || 0) - failedItems.length,
      failed: failedItems.length,
      errors: failedItems,
    };
  }
  return { success: 0, failed: params.functionIds.length, errors: ['unsupported operation'] };
}

/**
 * Search functions
 */
export async function searchFunctions(params: {
  query: string;
  gameId?: string;
  env?: string;
  resource?: string;
  tags?: string[];
  limit?: number;
}): Promise<{ functions: FunctionSummary[]; total: number }> {
  const functions = await getFunctionSummary({
    gameId: params.gameId,
    env: params.env,
    resource: params.resource,
    tags: params.tags,
  });
  const q = params.query.trim().toLowerCase();
  const filtered = q
    ? functions.filter((item) =>
        [
          item.id,
          item.displayName?.['zh-CN'],
          item.displayName?.['en-US'],
          item.summary?.['zh-CN'],
          item.summary?.['en-US'],
        ]
          .filter(Boolean)
          .some((value) => String(value).toLowerCase().includes(q)),
      )
    : functions;
  const limited = params.limit ? filtered.slice(0, params.limit) : filtered;
  return { functions: limited, total: filtered.length };
}

/**
 * Get function resources
 */
export async function getFunctionResources(params?: {
  gameId?: string;
  env?: string;
}): Promise<{ resources: string[]; counts: Record<string, number> }> {
  const functions = await getFunctionSummary(params);
  const counts: Record<string, number> = {};
  for (const item of functions) {
    const key = item.resource || 'unassigned';
    counts[key] = (counts[key] || 0) + 1;
  }
  return { resources: Object.keys(counts), counts };
}

/**
 * Get function labels
 */
export async function getFunctionTags(params?: {
  gameId?: string;
  env?: string;
  limit?: number;
}): Promise<{ tags: string[]; counts: Record<string, number> }> {
  const functions = await getFunctionSummary(params);
  const counts: Record<string, number> = {};
  for (const item of functions) {
    for (const tag of item.tags || []) {
      counts[tag] = (counts[tag] || 0) + 1;
    }
  }
  const tags = Object.keys(counts);
  return { tags: params?.limit ? tags.slice(0, params.limit) : tags, counts };
}

/**
 * ============================================================================
 * OpenAPI 3.0.3 enhancements
 * ============================================================================
 */

/**
 * Get the full OpenAPI 3.0.3 specification for a function (enhanced version)
 * @param functionId function ID
 * @returns complete OpenAPI 3.0.3 Operation Object, including extension fields
 */
export async function getFunctionOpenAPIDetail(functionId: string): Promise<{
  operationId: string;
  summary?: string;
  description?: string;
  tags?: string[];
  // OpenAPI extension fields
  extensions?: {
    'x-resource'?: string;
    'x-risk'?: 'safe' | 'warning' | 'high' | 'danger';
    'x-operation'?: string; // business action key
    'x-enabled'?: boolean;
    'x-permission'?: string;
  };
  // Request/response schema
  requestBody?: JSONValue;
  responses?: JSONValue;
  parameters?: JSONValue[];
}> {
  return request(`/api/v1/functions/${functionId}/openapi`);
}

/**
 * Batch-fetch the OpenAPI specifications for multiple functions
 * @param functionIds list of function IDs
 * @returns mapping of OpenAPI Operation Objects
 */
export async function batchGetFunctionOpenAPI(
  functionIds: string[],
): Promise<Record<string, JSONValue>> {
  return request('/api/v1/functions/_openapi-batch', {
    method: 'POST',
    data: { functionIds: functionIds },
  });
}

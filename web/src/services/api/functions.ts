import { request } from '@umijs/max';
import {
  normalizeFunctionInstance,
  type FunctionInstance,
  type LocalizedText,
  type RawFunctionInstance,
  normalizeLocalizedText as normalizeLocalizedTextUnified,
} from './functions-enhanced';
import { normalizeFunctionOpenAPIResponse, type OpenAPIOperation } from './openapi';
import type { JSONValue } from '@/types/dashboard';

// Source: backend function descriptor endpoints and registry-derived descriptors.
// Primary backend references: croupier/internal/api/function/dto.go and internal/logic/function/descriptors logic.
export type FunctionDescriptor = {
  id: string;
  type?: 'function';
  version?: string;
  name?: string;
  description?: LocalizedText;
  resource?: string;
  displayName?: LocalizedText;
  summary?: LocalizedText;
  operation?: string;
  tags?: string[];
  risk?: string;
  params?: JSONValue;
  auth?: Record<string, JSONValue>;
  outputs?: JSONValue;
  schema?: JSONValue;
  operations?: JSONValue;
  inputSchema?: JSONValue; // JSON Schema for request body (from proto)
  outputSchema?: JSONValue; // JSON Schema for response body (from proto)
  /** F13: contract diagnostics (including schema_breaking_change warnings), from FunctionContract */
  diagnostics?: FunctionContractDiagnostic[];
  /** Contract execution state (D2/T3): bound = registered and executable at runtime; unbound = uploaded artifact
   * not yet bound to a runtime (usable in design; a Provider must be bound / the function registered before execution) */
  executionState?: 'bound' | 'unbound';
};

/** Contract diagnostic entry (aligned with the spec.Diagnostic wire contract) */
export type FunctionContractDiagnostic = {
  code: string;
  severity?: string;
  message?: string;
  functionId?: string;
  field?: string;
};

type RawLocalizedText = Record<string, string | undefined>;

type RawFunctionDescriptor = Omit<FunctionDescriptor, 'displayName' | 'summary' | 'description'> & {
  displayName?: RawLocalizedText | string;
  summary?: RawLocalizedText | string;
  description?: RawLocalizedText | string;
  input?: JSONValue;
  output?: JSONValue;
  descriptor?: {
    input?: JSONValue;
    output?: JSONValue;
    schema?: JSONValue;
  };
};

// Source: croupier/internal/api/function/dto.go FunctionPermission
// (the backend DTO has no gameId/env - rule-level scope is broken there, see
// docs/architecture/game-environment-scope.md §12.7; the frontend must not invent these two fields until the API catches up)
export type FunctionPermission = {
  resource: string;
  actions: string[];
  roles: string[];
};

// Frontend warning DTO for /api/v1/functions/warnings.
// Source should be kept aligned with croupier/internal/api/function/dto.go FunctionWarningItem / response types.
export type FunctionRegistrationWarning = {
  key: string;
  gameId: string;
  env: string;
  agentId: string;
  functionId: string;
  version?: string;
  code: string;
  message: string;
  count: number;
  firstSeen: string;
  lastSeen: string;
  read?: boolean; // F: read state
};

// Frontend call options mapped onto backend FunctionInvokeRequest.
// Source: croupier/internal/api/function/dto.go FunctionInvokeRequest
export type InvokeFunctionOptions = {
  route?: 'lb' | 'broadcast' | 'targeted' | 'hash';
  targetServiceId?: string;
  hashKey?: string;
  mode?: 'async';
};

// JSON request body sent to POST /api/v1/functions/:id/invoke.
// Source: croupier/internal/api/function/dto.go FunctionInvokeRequest
type FunctionInvokeRequestDTO = {
  payload: JSONValue;
  route?: 'lb' | 'broadcast' | 'targeted' | 'hash';
  targetServiceId?: string;
  hashKey?: string;
  mode?: 'async';
};

type RawFunctionRegistrationWarning = {
  key: string;
  gameId?: string;
  env?: string;
  agentId?: string;
  functionId?: string;
  version?: string;
  code: string;
  message: string;
  count: number;
  firstSeen?: string;
  lastSeen?: string;
};

function normalizeFunctionRegistrationWarning(
  raw: RawFunctionRegistrationWarning,
): FunctionRegistrationWarning {
  return {
    key: raw.key,
    gameId: raw.gameId ?? '',
    env: raw.env ?? '',
    agentId: raw.agentId ?? '',
    functionId: raw.functionId ?? '',
    version: raw.version,
    code: raw.code,
    message: raw.message,
    count: raw.count,
    firstSeen: raw.firstSeen ?? '',
    lastSeen: raw.lastSeen ?? '',
  };
}

// Unified localization normalization (BCP47 contract), shares one implementation with functions-enhanced
const normalizeLocalizedText = normalizeLocalizedTextUnified;

// Exported for testing
export function normalizeFunctionDescriptor(raw: RawFunctionDescriptor): FunctionDescriptor {
  const nested = raw.descriptor;
  const inputSchema = raw.inputSchema ?? raw.input ?? nested?.input;
  const outputSchema = raw.outputSchema ?? raw.output ?? nested?.output;
  return {
    ...raw,
    displayName: normalizeLocalizedText(raw.displayName),
    summary: normalizeLocalizedText(raw.summary),
    description: normalizeLocalizedText(raw.description),
    inputSchema,
    outputSchema,
    schema: raw.schema ?? nested?.schema,
  };
}

/**
 * Projects the detail endpoint's base function info plus the nested descriptor into the descriptor
 * shape pages use uniformly. The detail endpoint returns { name, description, descriptor: { input, output, schema } },
 * while the list/register endpoints usually return input/output directly; both must be normalized at the API layer.
 */
export function normalizeFunctionDetail(raw: RawFunctionDescriptor): FunctionDescriptor {
  const normalized = normalizeFunctionDescriptor(raw);
  return {
    ...normalized,
    displayName: normalized.displayName || normalizeLocalizedText(raw.name),
    summary: normalized.summary || normalizeLocalizedText(raw.description),
  };
}

// Canonical frontend projection of invoke response.
// Backend references:
// - croupier/internal/api/function/dto.go FunctionInvokeResponse
// - croupier/internal/api/function/helpers.go functionInvoke(...)
export type FunctionInvokeResponse = {
  result?: JSONValue;
  error?: string;
  duration?: number;
  timestamp?: string;
  taskId?: string;
  /** OTel trace id of this invocation, for Jaeger/Grafana lookup. */
  traceId?: string;
  approvalRequired?: boolean;
  approvalId?: string;
  approvalWorkflow?: string;
};

export async function listDescriptors() {
  // Contract: GET /api/v1/functions/descriptors -> { functions: [...] }
  const response = await request<{ functions?: RawFunctionDescriptor[] } | RawFunctionDescriptor[]>(
    '/api/v1/functions/descriptors',
  );
  const raw = Array.isArray(response) ? response : (response.functions ?? []);
  return raw.map(normalizeFunctionDescriptor);
}

export async function deleteFunctionWarning(key: string) {
  return request(`/api/v1/functions/warnings/${encodeURIComponent(key)}`, { method: 'DELETE' });
}

export async function markFunctionWarningRead(key: string) {
  return request(`/api/v1/functions/warnings/read/${encodeURIComponent(key)}`, { method: 'POST' });
}

export async function markAllFunctionWarningsRead(): Promise<{ marked: number }> {
  return request<{ marked: number }>('/api/v1/functions/warnings/read-all', { method: 'POST' });
}

export async function listFunctionWarnings(params?: {
  functionId?: string;
  agentId?: string;
  code?: string;
  limit?: number;
}) {
  const response = await request<{ items?: RawFunctionRegistrationWarning[] }>(
    '/api/v1/functions/warnings',
    {
      method: 'GET',
      params: {
        functionId: params?.functionId,
        agentId: params?.agentId,
        code: params?.code,
        limit: params?.limit,
      },
    },
  );
  return {
    items: Array.isArray(response?.items)
      ? response.items.map(normalizeFunctionRegistrationWarning)
      : [],
  };
}

export async function invokeFunction(
  functionId: string,
  payload: JSONValue,
  opts?: InvokeFunctionOptions,
): Promise<FunctionInvokeResponse> {
  const data: FunctionInvokeRequestDTO = { payload };
  if (opts?.route) data.route = opts.route;
  if (opts?.targetServiceId) data.targetServiceId = opts.targetServiceId;
  if (opts?.hashKey) data.hashKey = opts.hashKey;
  if (opts?.mode) data.mode = opts.mode;
  return request<FunctionInvokeResponse>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/invoke`,
    {
      method: 'POST',
      data,
    },
  );
}

export async function startTask(
  functionId: string,
  payload: JSONValue,
  opts?: InvokeFunctionOptions,
): Promise<FunctionInvokeResponse> {
  const data: FunctionInvokeRequestDTO = { payload, mode: 'async' };
  if (opts?.route) data.route = opts.route;
  if (opts?.targetServiceId) data.targetServiceId = opts.targetServiceId;
  if (opts?.hashKey) data.hashKey = opts.hashKey;
  return request<FunctionInvokeResponse>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/invoke`,
    {
      method: 'POST',
      data,
    },
  );
}

// Cancel a running task. Backed by the server's task cancel route, NOT a
// legacy /jobs route. See internal/handler/routes.go registerTaskRoutes.
export async function cancelTask(taskId: string) {
  return request<void>(`/api/v1/tasks/${encodeURIComponent(taskId)}/cancel`, { method: 'POST' });
}

// Fetch the final result/state of a task. The server has no /tasks/:id/result
// endpoint; the task detail endpoint GET /api/v1/tasks/:id already carries the
// final `result` and `error`, so we project it into the {state, payload, error}
// shape that callers consume.
export async function fetchTaskResult(taskId: string) {
  const detail = await request<{ status?: string; result?: JSONValue; error?: string }>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}`,
    { method: 'GET' },
  );
  return { state: detail.status, payload: detail.result, error: detail.error };
}

export async function listFunctionInstances(params: {
  functionId: string;
}): Promise<{ instances: FunctionInstance[] }> {
  const res = await request<{ items?: RawFunctionInstance[]; instances?: RawFunctionInstance[] }>(
    `/api/v1/functions/${encodeURIComponent(params.functionId)}/instances`,
    { method: 'GET' },
  );
  const rawItems = res?.items || res?.instances || [];
  return { instances: rawItems.map(normalizeFunctionInstance) };
}

export async function getFunctionPermissions(functionId: string) {
  return request<{ items?: FunctionPermission[] }>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/permissions`,
    {
      method: 'GET',
    },
  );
}

export async function updateFunctionPermissions(
  functionId: string,
  permissions: FunctionPermission[],
) {
  return request<{ items?: FunctionPermission[] }>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/permissions`,
    {
      method: 'PUT',
      data: { permissions },
    },
  );
}

// A single task event emitted by GET /api/v1/tasks/:id/events.
// Source: croupier/internal/api/task/dto.go EventItem.
export type TaskEvent = {
  seq: number;
  type: string;
  progress: number;
  message: string;
  payload: JSONValue;
  createdAt: string;
};

export interface TaskEventHandlers {
  onEvent?: (event: TaskEvent) => void;
  onDone?: () => void;
  onError?: (err: unknown) => void;
}

export interface TaskEventSubscription {
  close(): void;
}

// Subscribe to a task's event stream by polling GET /api/v1/tasks/:id/events.
//
// The legacy frontend opened an SSE EventSource at /api/v1/jobs/:id/stream, but
// the server never exposed that route: it only offers the polled JSON endpoint
// GET /api/v1/tasks/:id/events (returns {items, next_seq, done}). This helper
// adapts the frontend to the real endpoint: it polls, replays new events via
// onEvent, fires onDone when the server marks the stream done, and stops on
// error. Returns a handle whose close() cancels polling.
//
// Server reference: internal/handler/routes.go registerTaskRoutes and
// internal/api/task/service.go Service.Events.
export function subscribeTaskEvents(
  taskId: string,
  handlers: TaskEventHandlers = {},
): TaskEventSubscription {
  let afterSeq = 0;
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | null = null;
  const intervalMs = 1500;
  // E8: a single polling error used to kill the subscription permanently - a few seconds of gateway blip / server rolling
  // restart would silently kill the progress stream of the running task, which is actually still going. It now retries within
  // maxConsecutiveFailures consecutive failures (interval unchanged) and resets the counter on success; each
  // failure still calls onError (consumers render it as a log line, so blips are visible), and only stops on exceeding the limit
  // - terminal failure and "temporarily unreachable" are distinguishable in the upper-layer logs (by count).
  const maxConsecutiveFailures = 5;
  let consecutiveFailures = 0;

  const poll = async () => {
    if (stopped) return;
    try {
      const res = await request<{
        items?: TaskEvent[];
        nextSeq?: number;
        done?: boolean;
      }>(`/api/v1/tasks/${encodeURIComponent(taskId)}/events`, {
        params: { afterSeq },
      });
      if (stopped) return;
      consecutiveFailures = 0;
      const items = res.items || [];
      for (const it of items) handlers.onEvent?.(it);
      afterSeq = res?.nextSeq ?? afterSeq;
      if (res.done) {
        handlers.onDone?.();
        return;
      }
    } catch (err) {
      if (stopped) return;
      consecutiveFailures += 1;
      handlers.onError?.(err);
      if (consecutiveFailures >= maxConsecutiveFailures) return;
    }
    if (stopped) return;
    timer = setTimeout(poll, intervalMs);
  };

  void poll();

  return {
    close() {
      stopped = true;
      if (timer) clearTimeout(timer);
    },
  };
}

// Batch operations
export async function updateFunctionStatus(functionId: string, data: { enabled: boolean }) {
  return request<void>(`/api/v1/functions/${encodeURIComponent(functionId)}/status`, {
    method: 'PUT',
    data,
  });
}

export async function enableFunction(functionId: string) {
  return request<void>(`/api/v1/functions/${encodeURIComponent(functionId)}/enable`, {
    method: 'POST',
  });
}

export async function disableFunction(functionId: string) {
  return request<void>(`/api/v1/functions/${encodeURIComponent(functionId)}/disable`, {
    method: 'POST',
  });
}

export async function batchUpdateFunctions(data: { functionIds: string[]; enabled: boolean }) {
  return request<{ updated: number; failed: string[] }>('/api/v1/functions/batch-update', {
    method: 'POST',
    data: {
      functionIds: data.functionIds,
      enabled: data.enabled,
    },
  });
}

export async function copyFunction(functionId: string) {
  const response = await request<{ functionId: string; newId: string }>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/copy`,
    {
      method: 'POST',
    },
  );
  return {
    functionId: response.functionId,
    newId: response.newId,
  };
}

export async function deleteFunction(functionId: string) {
  return request<void>(`/api/v1/functions/${encodeURIComponent(functionId)}`, {
    method: 'DELETE',
  });
}

export async function getFunctionDetail(functionId: string) {
  const response = await request<RawFunctionDescriptor>(
    `/api/v1/functions/${encodeURIComponent(functionId)}`,
  );
  return normalizeFunctionDetail(response);
}

// Source: croupier/internal/logic/function/contract_versions_logic.go (B2 contract change history)
export type ContractVersionDiffFinding = {
  severity: string;
  source: string;
  path: string;
  reason: string;
};

export type ContractVersionDiffEntry = {
  field: string;
  from?: string;
  to?: string;
  change?: string;
  findings?: ContractVersionDiffFinding[];
};

export type ContractVersionChangeType = 'created' | 'updated' | 'removed' | (string & {});

export type ContractVersionItem = {
  seq: number;
  version?: string;
  source?: string;
  sourceDigest?: string;
  changeType: ContractVersionChangeType;
  breaking: boolean;
  actor?: string;
  createdAt: string;
  diff?: ContractVersionDiffEntry[];
};

export type ContractVersionsResult = {
  items: ContractVersionItem[];
  total: number;
  page: number;
  size: number;
};

export type ContractVersionDetail = ContractVersionItem & {
  snapshot?: JSONValue;
};

export type ContractVersionDiffResult = {
  fromSeq: number;
  toSeq: number;
  breaking: boolean;
  changes: ContractVersionDiffEntry[];
};

function asContractVersionItem(raw: Record<string, JSONValue | undefined>): ContractVersionItem {
  return {
    seq: Number(raw.seq ?? 0),
    version: typeof raw.version === 'string' ? raw.version : undefined,
    source: typeof raw.source === 'string' ? raw.source : undefined,
    sourceDigest: typeof raw.sourceDigest === 'string' ? raw.sourceDigest : undefined,
    changeType: (typeof raw.changeType === 'string' && raw.changeType) || 'updated',
    breaking: Boolean(raw.breaking),
    actor: typeof raw.actor === 'string' ? raw.actor : undefined,
    createdAt: typeof raw.createdAt === 'string' ? raw.createdAt : '',
    diff: Array.isArray(raw.diff) ? (raw.diff as ContractVersionDiffEntry[]) : undefined,
  };
}

export async function listContractVersions(
  functionId: string,
  params?: { page?: number; pageSize?: number },
): Promise<ContractVersionsResult> {
  const response = await request<{
    items?: Record<string, JSONValue | undefined>[];
    total?: number;
    page?: number;
    size?: number;
  }>(`/api/v1/functions/${encodeURIComponent(functionId)}/versions`, {
    params: { page: params?.page, pageSize: params?.pageSize },
  });
  return {
    items: (response.items ?? []).map(asContractVersionItem),
    total: response.total ?? 0,
    page: response.page ?? params?.page ?? 1,
    size: response.size ?? params?.pageSize ?? 20,
  };
}

export async function getContractVersion(
  functionId: string,
  seq: number,
): Promise<ContractVersionDetail> {
  const raw = await request<Record<string, JSONValue | undefined>>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/versions/${seq}`,
  );
  return { ...asContractVersionItem(raw), snapshot: raw.snapshot };
}

export async function diffContractVersions(
  functionId: string,
  fromSeq: number,
  toSeq: number,
): Promise<ContractVersionDiffResult> {
  const response = await request<ContractVersionDiffResult>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/versions/diff`,
    { params: { from: fromSeq, to: toSeq } },
  );
  return {
    fromSeq: response.fromSeq,
    toSeq: response.toSeq,
    breaking: Boolean(response.breaking),
    changes: Array.isArray(response.changes) ? response.changes : [],
  };
}

// Per-function minimum-version floor (PUT needs functions:manage): when a function registers with a version
// below the configured floor, the old version's declarations are not materialized with the registration (prevents contract rollback).
export type FunctionVersionFloor = {
  functionId: string;
  minVersion: string;
  updatedBy?: string;
};

export async function getFunctionVersionFloor(functionId: string): Promise<FunctionVersionFloor> {
  const response = await request<{ functionId?: string; minVersion?: string; updatedBy?: string }>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/version-floor`,
  );
  return {
    functionId: response.functionId ?? functionId,
    minVersion: response.minVersion ?? '',
    updatedBy: response.updatedBy,
  };
}

export async function putFunctionVersionFloor(
  functionId: string,
  minVersion: string,
): Promise<FunctionVersionFloor> {
  const response = await request<{ functionId?: string; minVersion?: string; updatedBy?: string }>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/version-floor`,
    { method: 'PUT', data: { minVersion } },
  );
  return {
    functionId: response.functionId ?? functionId,
    minVersion: response.minVersion ?? minVersion,
    updatedBy: response.updatedBy,
  };
}

export async function deleteFunctionVersionFloor(functionId: string): Promise<void> {
  await request(`/api/v1/functions/${encodeURIComponent(functionId)}/version-floor`, {
    method: 'DELETE',
  });
}

// Batch surface (writes need functions:manage): data source for the function directory's "minimum SDK version" column
// plus bulk set/clear of directory-page selections. Clear = pass an empty minVersion string (aligned with the single-function DELETE).
export async function listFunctionVersionFloors(): Promise<Record<string, string>> {
  const response = await request<{ floors?: Record<string, string> }>(
    '/api/v1/functions/version-floors',
  );
  return response?.floors ?? {};
}

export type FunctionVersionFloorBatchResult = {
  updated: number;
  failed: string[];
};

export async function batchSetFunctionVersionFloor(
  functionIds: string[],
  minVersion: string,
): Promise<FunctionVersionFloorBatchResult> {
  const response = await request<{
    updated?: number;
    failed?: string[];
  }>('/api/v1/functions/version-floor/batch', {
    method: 'POST',
    data: { functionIds, minVersion },
  });
  return {
    updated: response?.updated ?? 0,
    failed: Array.isArray(response?.failed) ? response.failed : [],
  };
}

// #26: function historical version index (aggregated server-side from the contract version stream, 30s in-memory cache).
// Version floor editing only allows picking versions that appeared historically - returns functionId -> version list
// (semver descending, newest first); functions with no history are absent from the map.
export async function listFunctionVersionHistory(): Promise<Record<string, string[]>> {
  const response = await request<{
    items?: Array<{ functionId?: string; versions?: string[] }>;
  }>('/api/v1/functions/version-history');
  const index: Record<string, string[]> = {};
  (response?.items ?? []).forEach((item) => {
    if (!item?.functionId) return;
    index[item.functionId] = Array.isArray(item.versions) ? item.versions.filter(Boolean) : [];
  });
  return index;
}

// Source: croupier/internal/api/function/dto.go FunctionHistoryItem
export type FunctionHistoryItemDTO = {
  id: string;
  action: string;
  operator?: string;
  timestamp: string;
  details?: JSONValue;
};

export async function getFunctionHistory(
  functionId: string,
  params?: { limit?: number; offset?: number },
): Promise<{ items: Array<FunctionHistoryItemDTO>; total: number }> {
  const response = await request<{
    items?: Array<FunctionHistoryItemDTO>;
    total?: number;
  }>(`/api/v1/functions/${encodeURIComponent(functionId)}/history`, { params });
  const items = Array.isArray(response?.items) ? response.items : [];
  return { items, total: response?.total ?? items.length };
}

export async function getFunctionAnalytics(functionId: string) {
  return request<{
    totalCalls: number;
    failedCalls: number;
    successRate: number;
    avgLatency: number;
    callsToday: number;
    callsThisWeek: number;
    callsThisMonth: number;
  }>(`/api/v1/functions/${encodeURIComponent(functionId)}/analytics`);
}

export async function updateFunction(
  functionId: string,
  data: {
    name?: string;
    description?: string;
    resource?: string;
    tags?: string[];
    enabled?: boolean;
  },
) {
  return request<void>(`/api/v1/functions/${encodeURIComponent(functionId)}`, {
    method: 'PUT',
    data,
  });
}

/**
 * Fetch the function's OpenAPI 3.0.3 spec
 * @param functionId function ID
 * @returns OpenAPI Operation Object
 */
export async function getFunctionOpenAPI(functionId: string) {
  const resp = await request<{ spec: OpenAPIOperation }>(
    `/api/v1/functions/${encodeURIComponent(functionId)}/openapi`,
  );
  return normalizeFunctionOpenAPIResponse(resp);
}

export async function deleteAllFunctionWarnings(): Promise<{ deleted: number }> {
  return request<{ deleted: number }>('/api/v1/functions/warnings', { method: 'DELETE' });
}

/** Registration warning filter dropdown aggregation option row (#34) */
export type FunctionWarningFilterOption = {
  value: string;
  label?: string;
  count?: number;
};

export type FunctionWarningFilterOptions = {
  functions: FunctionWarningFilterOption[];
  agents: FunctionWarningFilterOption[];
};

/** Registration warning filter dropdown aggregation (#34: GET /api/v1/functions/warnings/filter-options).
 *  Fetches distinct options for both the function ID and Agent dimensions in one call, each with its warning count. */
export async function listFunctionWarningFilterOptions(): Promise<FunctionWarningFilterOptions> {
  return request<FunctionWarningFilterOptions>('/api/v1/functions/warnings/filter-options');
}

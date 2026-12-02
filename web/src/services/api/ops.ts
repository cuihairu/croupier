import { request } from '@umijs/max';
import { buildDownloadUrl } from '../core/http';
import type { JSONValue } from '@/types/dashboard';

// Source: croupier/internal/api/ops/dto.go OpsAgentInfo and legacy ops agent listings.
export type OpsAgent = {
  agentId: string;
  gameId: string;
  env: string;
  addr: string;
  ip?: string;
  type?: string;
  version?: string;
  functions: number;
  healthy: boolean;
  expiresInSec: number;
  activeConns?: number;
  totalRequests?: number;
  failedRequests?: number;
  errorRate?: number;
  avgLatencyMs?: number;
  lastSeen?: string;
  qpsLimit?: number;
  qps1m?: number;
  // In cluster mode, the owning instance that holds this agent's connection (annotated when the connection is not on the instance handling the request)
  ownerInstance?: string;
};

export type SyntheticsResult = {
  id: number;
  agentId: string;
  gameId: string;
  env: string;
  kind: string;
  target: string;
  status: string;
  latencyMs: number;
  errorClass: string;
  error: string;
  createdAt: number;
  // Snapshot of the target category at execution time (target classification design §4.4): game | third_party;
  // older agent reports lack this field → empty string (rendered as "uncategorized" on the page, without guessing the category).
  targetCategory?: string;
};

export async function listSyntheticsResults(gameId: string, env: string, limit = 100) {
  return request<{ items: SyntheticsResult[] }>(
    `/api/v1/ops/agents/synthetics/results?gameId=${encodeURIComponent(gameId)}&env=${encodeURIComponent(env)}&limit=${limit}`,
  );
}

// Source: croupier/internal/api/ops/dto.go OpsServiceProcess.
export type AgentProcess = {
  serviceId: string;
  addr?: string;
  version?: string;
  lastSeenUnix?: number;
  functionIds?: string[];
  functions?: number;
};

export type RateLimitRule = {
  scope: 'function' | 'service';
  key: string;
  limitQps: number;
  match?: Record<string, string>;
  percent?: number;
};
export type RateLimitPreviewAgent = {
  agentId: string;
  gameId?: string;
  env?: string;
  region?: string;
  zone?: string;
  addr?: string;
  qps: number;
  qps1m?: number;
};
type RawRateLimitRule = {
  scope: 'function' | 'service';
  key: string;
  limitQps: number;
  match?: Record<string, string>;
  percent?: number;
};
type RawRateLimitPreviewAgent = {
  agentId: string;
  gameId?: string;
  env?: string;
  region?: string;
  zone?: string;
  qps: number;
  qps1M?: number;
};
function normalizeRateLimitRule(raw: RawRateLimitRule): RateLimitRule {
  return {
    scope: raw.scope,
    key: raw.key,
    limitQps: raw.limitQps,
    match: raw.match,
    percent: raw.percent,
  };
}
function normalizeRateLimitPreviewAgent(raw: RawRateLimitPreviewAgent): RateLimitPreviewAgent {
  return {
    agentId: raw.agentId,
    gameId: raw.gameId,
    env: raw.env,
    region: raw.region,
    zone: raw.zone,
    qps: raw.qps,
    qps1m: raw.qps1M,
  };
}
const RATE_LIMIT_BASE = '/api/v1/rate-limits';
export async function listRateLimits() {
  const response = await request<{ rules: RawRateLimitRule[] }>(RATE_LIMIT_BASE);
  return { rules: (response.rules || []).map(normalizeRateLimitRule) };
}
export async function putRateLimits(rules: RateLimitRule[]) {
  return request<void>(RATE_LIMIT_BASE, {
    method: 'PUT',
    data: {
      rules: rules.map((rule) => ({
        scope: rule.scope,
        key: rule.key,
        limitQps: rule.limitQps,
        match: rule.match,
        percent: rule.percent,
      })),
    },
  });
}
export async function deleteRateLimit(scope: string, key: string) {
  return request<void>(
    `${RATE_LIMIT_BASE}?scope=${encodeURIComponent(scope)}&key=${encodeURIComponent(key)}`,
    { method: 'DELETE' },
  );
}
export async function previewRateLimit(params: {
  scope: 'service';
  key?: string;
  limitQps: number;
  percent?: number;
  matchGameId?: string;
  matchEnv?: string;
  matchRegion?: string;
  matchZone?: string;
}) {
  const response = await request<{
    matched: number;
    agents: RawRateLimitPreviewAgent[];
  }>(`${RATE_LIMIT_BASE}/preview`, {
    params: {
      scope: params.scope,
      key: params.key,
      limitQps: params.limitQps,
      percent: params.percent,
      matchGameId: params.matchGameId,
      matchEnv: params.matchEnv,
      matchRegion: params.matchRegion,
      matchZone: params.matchZone,
    },
  });
  return {
    matched: response.matched,
    agents: (response.agents || []).map(normalizeRateLimitPreviewAgent),
  };
}

export async function listOpsFunctions() {
  return request<{ functions: { id: string; category?: string }[] }>('/api/v1/ops/functions');
}

// Source: croupier/internal/api/ops/dto.go OpsConfigResponse
export type OpsConfig = {
  alertmanagerUrl?: string;
  grafanaExploreUrl?: string;
  jaegerUrl?: string;
};

// Source: croupier/internal/api/ops/dto.go Backup / OpsBackupsListResponse
export type OpsBackup = {
  id: string;
  name?: string;
  type?: string;
  status?: string;
  size?: number;
  createdAt?: string;
};

// Source: croupier/internal/api/ops/dto.go OpsNotificationChannel / OpsNotificationRule / OpsNotificationsGetResponse
export type OpsNotificationChannel = {
  id: string;
  type: string;
  url?: string;
  secret?: string;
};

export type OpsNotificationRule = {
  event: string;
  channels: string[];
  thresholdDays?: number;
};

export type OpsNotifications = {
  enabled: boolean;
  channels: OpsNotificationChannel[];
  rules: OpsNotificationRule[];
};

// Source: croupier/internal/api/ops/dto.go Silence / OpsSilencesResponse
export type OpsSilence = {
  id: string;
  alertType?: string;
  matchers?: JSONValue;
  startAt?: string;
  endAt?: string;
  createdBy?: string;
};

// Source: croupier/internal/api/ops/dto.go Node / OpsNodesResponse
export type OpsNode = {
  id: string;
  type?: string;
  hostname?: string;
  addr?: string;
  gameId?: string;
  env?: string;
  status?: string;
  labels?: Record<string, string>;
  lastSeen?: string;
  sdkLanguage?: string;
  sdkVersion?: string;
  sdkName?: string;
  version?: string;
  functions?: number;
  expiresInSec?: number;
  // System metrics
  cpu?: {
    usagePercent: number;
    cores: number;
    perCore?: number[];
    load1m: number;
    load5m: number;
    load15m: number;
  };
  memory?: {
    totalBytes: number;
    usedBytes: number;
    availableBytes: number;
    usagePercent: number;
    swapTotal: number;
    swapUsed: number;
  };
  disks?: Array<{
    mountPoint: string;
    device: string;
    fsType: string;
    totalBytes: number;
    usedBytes: number;
    availableBytes: number;
    usagePercent: number;
    inodeTotal?: number;
    inodeUsed?: number;
  }>;
  // Supervisor supervision aggregate light (same data source as cpu/memory: the managed-process snapshot piggybacked on the metrics report)
  supervisor?: OpsSupervisorSummary;
};
export type OpsAlert = {
  severity?: string;
  instance?: string;
  service?: string;
  summary?: string;
  startsAt?: string;
  endsAt?: string;
  duration?: string;
  silenced?: boolean;
  labels?: Record<string, JSONValue>;
  annotations?: Record<string, JSONValue>;
  handleStatus?: string;
  handledBy?: string;
  handledRemark?: string;
  handledAt?: string;
};
// Workflow status (risk-event extension): independent of annotations.status (inbound lifecycle).
export type AlertHandleAction = 'acknowledge' | 'ignore' | 'escalate';
export type OpsAlertHandleResult = {
  alertId: string;
  handleStatus: string;
  handledBy: string;
  handledAt: string;
};
export type OpsTask = {
  id: string;
  functionId: string;
  agentId?: string;
  actor?: string;
  gameId?: string;
  env?: string;
  state: 'running' | 'succeeded' | 'failed' | 'canceled' | string;
  startedAt?: string;
  endedAt?: string;
  durationMs?: number;
  error?: string;
  addr?: string;
  traceId?: string;
};

// Source: /api/v1/ops/metrics timeseries payload.
export type OpsMetrics = {
  qps: [number, string][];
  errRate: [number, string][];
  p95Ms: [number, string][];
};

type RawOpsConfig = {
  alertmanagerUrl?: string;
  grafanaExploreUrl?: string;
  jaegerUrl?: string;
};

type RawOpsNotificationRule = {
  event: string;
  channels: string[];
  thresholdDays?: number;
};

type RawOpsSilence = {
  id: string;
  alertType?: string;
  matchers?: JSONValue;
  startAt?: string;
  endAt?: string;
  createdBy?: string;
};

type RawOpsNode = {
  id: string;
  hostname?: string;
  addr?: string;
  gameId?: string;
  env?: string;
  status?: string;
  labels?: Record<string, string>;
  lastSeen?: string;
  sdkLanguage?: string;
  sdkVersion?: string;
  sdkName?: string;
  version?: string;
  functions?: number;
  expiresInSec?: number;
  // System metrics
  cpu?: OpsNode['cpu'];
  memory?: OpsNode['memory'];
  disks?: OpsNode['disks'];
};
type RawOpsAlert = {
  severity?: string;
  instance?: string;
  service?: string;
  summary?: string;
  startsAt?: string;
  endsAt?: string;
  duration?: string;
  silenced?: boolean;
  labels?: Record<string, JSONValue>;
  annotations?: Record<string, JSONValue>;
  handleStatus?: string;
  handledBy?: string;
  handledRemark?: string;
  handledAt?: string;
};
type RawOpsTask = {
  id: string;
  functionId?: string;
  actor?: string;
  gameId?: string;
  env?: string;
  // The canonical task endpoint exposes `status` (see internal/api/task/dto.go
  // Item). Legacy/ops payloads used `state`; accept both.
  status?: string;
  state?: 'running' | 'succeeded' | 'failed' | 'canceled' | string;
  startedAt?: string;
  finishedAt?: string;
  endedAt?: string;
  durationMs?: number;
  error?: string;
  agentId?: string;
  addr?: string;
  traceId?: string;
};

function normalizeOpsConfig(raw?: RawOpsConfig): OpsConfig {
  return {
    alertmanagerUrl: raw?.alertmanagerUrl,
    grafanaExploreUrl: raw?.grafanaExploreUrl,
    jaegerUrl: raw?.jaegerUrl,
  };
}

function normalizeOpsBackup(raw: Record<string, JSONValue>): OpsBackup {
  return {
    id: String(raw.id ?? ''),
    name: raw.name ? String(raw.name) : undefined,
    type: raw.type ? String(raw.type) : undefined,
    status: raw.status ? String(raw.status) : undefined,
    size: typeof raw.size === 'number' ? raw.size : undefined,
    createdAt: String(raw.createdAt ?? raw.createdAt ?? ''),
  };
}

function normalizeOpsNotificationRule(raw: RawOpsNotificationRule): OpsNotificationRule {
  return {
    event: raw?.event ?? '',
    channels: Array.isArray(raw?.channels) ? raw.channels : [],
    thresholdDays: raw?.thresholdDays ?? raw?.thresholdDays,
  };
}

function normalizeOpsNotifications(raw: Record<string, JSONValue>): OpsNotifications {
  return {
    enabled: !!raw?.enabled,
    channels: Array.isArray(raw?.channels) ? (raw.channels as OpsNotificationChannel[]) : [],
    rules: Array.isArray(raw?.rules)
      ? (raw.rules as RawOpsNotificationRule[]).map(normalizeOpsNotificationRule)
      : [],
  };
}

function normalizeOpsSilence(raw: RawOpsSilence): OpsSilence {
  return {
    id: raw?.id ?? '',
    alertType: raw?.alertType,
    matchers: raw?.matchers,
    startAt: raw?.startAt,
    endAt: raw?.endAt,
    createdBy: raw?.createdBy,
  };
}

function normalizeOpsNode(raw: RawOpsNode): OpsNode {
  return {
    id: raw?.id ?? '',
    hostname: raw?.hostname,
    addr: raw?.addr,
    gameId: raw?.gameId,
    env: raw?.env,
    status: raw?.status,
    labels: raw?.labels,
    lastSeen: raw?.lastSeen,
    sdkLanguage: raw?.sdkLanguage,
    sdkVersion: raw?.sdkVersion,
    sdkName: raw?.sdkName,
    version: raw?.version,
    functions: raw?.functions ?? 0,
    expiresInSec: raw?.expiresInSec ?? 0,
    // System metrics
    cpu: raw?.cpu,
    memory: raw?.memory,
    disks: raw?.disks,
  };
}
function normalizeOpsAlert(raw: RawOpsAlert): OpsAlert {
  return {
    severity: raw.severity,
    instance: raw.instance,
    service: raw.service,
    summary: raw.summary,
    startsAt: raw.startsAt,
    endsAt: raw.endsAt,
    duration: raw.duration,
    silenced: raw.silenced,
    labels: raw.labels,
    annotations: raw.annotations,
    handleStatus: raw.handleStatus,
    handledBy: raw.handledBy,
    handledRemark: raw.handledRemark,
    handledAt: raw.handledAt,
  };
}
function normalizeOpsTask(raw: RawOpsTask): OpsTask {
  return {
    id: raw.id,
    functionId: raw.functionId || '',
    actor: raw.actor,
    gameId: raw.gameId,
    env: raw.env,
    state: raw.state ?? raw.status ?? '',
    startedAt: raw.startedAt,
    endedAt: raw.endedAt || raw.finishedAt,
    durationMs: raw?.durationMs,
    error: raw.error,
    addr: raw.addr,
    agentId: raw.agentId,
    traceId: raw.traceId,
  };
}
export async function listOpsTasks(params?: {
  status?: string;
  functionId?: string;
  actor?: string;
  gameId?: string;
  env?: string;
  page?: number;
  size?: number;
}) {
  // Backed by the canonical task list route GET /api/v1/tasks. The server
  // returns {items, total} (internal/api/task/dto.go ListResponse); accept the
  // legacy {jobs, total} shape as well for safety.
  const response = await request<{ items?: RawOpsTask[]; jobs?: RawOpsTask[]; total?: number }>(
    '/api/v1/tasks',
    {
      params: {
        status: params?.status,
        functionId: params?.functionId,
        actor: params?.actor,
        gameId: params?.gameId,
        env: params?.env,
        page: params?.page,
        size: params?.size,
      },
    },
  );
  const rows = response.items || response.jobs || [];
  return { tasks: rows.map(normalizeOpsTask), total: response.total || 0 };
}

export async function fetchOpsMetrics(params: { instance: string; range?: string; step?: string }) {
  const response = await request<{
    qps: [number, string][];
    errRate: [number, string][];
    p95Ms: [number, string][];
  }>('/api/v1/ops/metrics', { params });
  return {
    qps: response.qps || [],
    errRate: response.errRate || [],
    p95Ms: response.p95Ms || [],
  } satisfies OpsMetrics;
}

export async function listSilences() {
  const response = await request<{ silences?: RawOpsSilence[] }>('/api/v1/ops/silences');
  return { silences: (response?.silences || []).map(normalizeOpsSilence) };
}
export async function deleteSilence(id: string) {
  return request<void>(`/api/v1/ops/silences/${encodeURIComponent(id)}`, { method: 'DELETE' });
}
export async function fetchOpsConfig() {
  const response = await request<RawOpsConfig>('/api/v1/ops/config');
  return normalizeOpsConfig(response);
}

export async function updateAgentMeta(agentId: string, data: { region?: string; zone?: string }) {
  return request<void>('/api/v1/ops/agent-meta', {
    method: 'PUT',
    data: {
      agentId,
      ...data,
    },
  });
}

// The Registry API is already provided in services/api/registry.ts; avoid duplicate exports that would cause conflicts

// Source: /api/v1/certificates certificate inventory payload.
export type Certificate = {
  id: number;
  domain: string;
  port: number;
  issuer?: string;
  subject?: string;
  algorithm?: string;
  keyUsage?: string;
  validFrom?: string;
  validTo?: string;
  daysLeft?: number;
  status?: 'valid' | 'expiring' | 'expired' | 'error' | 'pending';
  lastChecked?: string;
  errorMessage?: string;
  alertDays?: number;
};
type RawCertificate = {
  id?: number;
  ID?: number;
  domain?: string;
  Domain?: string;
  port?: number;
  Port?: number;
  issuer?: string;
  Issuer?: string;
  subject?: string;
  Subject?: string;
  algorithm?: string;
  Algorithm?: string;
  keyUsage?: string;
  KeyUsage?: string;
  validFrom?: string;
  ValidFrom?: string;
  validTo?: string;
  ValidTo?: string;
  daysLeft?: number;
  DaysLeft?: number;
  status?: Certificate['status'];
  Status?: Certificate['status'];
  lastChecked?: string;
  lastCheckedAt?: string;
  LastChecked?: string;
  errorMsg?: string;
  ErrorMsg?: string;
  alertDays?: number;
  AlertDays?: number;
};

function normalizeCertificate(raw: RawCertificate): Certificate {
  return {
    id: raw.id ?? raw.ID ?? 0,
    domain: raw.domain ?? raw.Domain ?? '',
    port: raw.port ?? raw.Port ?? 443,
    issuer: raw.issuer ?? raw.Issuer,
    subject: raw.subject ?? raw.Subject,
    algorithm: raw.algorithm ?? raw.Algorithm,
    keyUsage: raw.keyUsage ?? raw.KeyUsage,
    validFrom: raw.validFrom ?? raw.ValidFrom,
    validTo: raw.validTo ?? raw.ValidTo,
    daysLeft: raw.daysLeft ?? raw.DaysLeft,
    status: raw.status ?? raw.Status,
    lastChecked: raw.lastChecked ?? raw.lastCheckedAt ?? raw.LastChecked,
    errorMessage: raw.errorMsg ?? raw.ErrorMsg,
    alertDays: raw.alertDays ?? raw.AlertDays,
  };
}

export async function listCertificates(params?: { page?: number; size?: number; status?: string }) {
  // Contract: GET /api/v1/certificates -> { items, total, page, size }
  const r = await request<{
    items?: RawCertificate[];
    total?: number;
    page?: number;
    size?: number;
  }>('/api/v1/certificates', { params });
  const raw = (r?.items || []) as RawCertificate[];
  return {
    certificates: raw.map(normalizeCertificate),
    total: r?.total || 0,
    page: r?.page || 1,
    size: r?.size || params?.size || 10,
  };
}
export async function addCertificate(data: { domain: string; port?: number; alertDays?: number }) {
  return request('/api/v1/certificates', {
    method: 'POST',
    data: {
      domain: data.domain,
      port: data.port,
      alertDays: data.alertDays,
    },
  });
}
export async function checkCertificate(id: number) {
  return request(`/api/v1/certificates/${id}/check`, { method: 'POST' });
}
export async function checkAllCertificates() {
  return request(`/api/v1/certificates/check-all`, { method: 'POST' });
}
export async function deleteCertificate(id: number) {
  return request(`/api/v1/certificates/${id}`, { method: 'DELETE' });
}

export async function listOpsBackups() {
  const response = await request<{ backups?: Record<string, JSONValue>[] }>('/api/v1/ops/backups');
  return { backups: (response?.backups || []).map(normalizeOpsBackup) };
}
export async function createOpsBackup(data: Record<string, JSONValue>) {
  return request<void>('/api/v1/ops/backups', { method: 'POST', data });
}
export async function deleteOpsBackup(id: string) {
  return request<void>(`/api/v1/ops/backups/${encodeURIComponent(id)}`, { method: 'DELETE' });
}
export function getOpsBackupDownloadUrl(id: string) {
  return buildDownloadUrl(`/api/v1/ops/backups/${encodeURIComponent(id)}/download`);
}

export async function fetchOpsNotifications() {
  const response = await request<Record<string, JSONValue>>('/api/v1/ops/notifications');
  return normalizeOpsNotifications(response);
}
export async function saveOpsNotifications(data: {
  channels: OpsNotificationChannel[];
  rules: OpsNotificationRule[];
}) {
  return request<void>('/api/v1/ops/notifications', { method: 'PUT', data });
}

export async function fetchOpsAlerts() {
  const response = await request<{ alerts?: RawOpsAlert[] }>('/api/v1/ops/alerts');
  return { alerts: (response?.alerts || []).map(normalizeOpsAlert) };
}

// Risk-event workflow transitions (acknowledge/ignore/escalate + remark); the handler is taken from the auth context,
// and handled_at follows the server-side database clock.
export async function handleOpsAlert(id: string, action: AlertHandleAction, remark?: string) {
  return request<OpsAlertHandleResult>(`/api/v1/ops/alerts/${encodeURIComponent(id)}/handle`, {
    method: 'POST',
    data: { action, remark },
  });
}

export async function silenceOpsAlert(data: {
  matchers: Record<string, string>;
  duration: string;
  comment?: string;
}) {
  return request<void>('/api/v1/ops/alerts/silence', {
    method: 'POST',
    data: {
      Matchers: data.matchers,
      Duration: data.duration,
      Comment: data.comment || '',
      Creator: 'ui',
    },
  });
}

export async function listOpsNodes() {
  const response = await request<{ nodes?: RawOpsNode[] }>('/api/v1/ops/nodes');
  return { nodes: (response?.nodes || []).map(normalizeOpsNode) };
}

export async function listOpsAgentsByType(agentType: AgentType) {
  const response = await request<{ nodes?: RawOpsNode[] }>(
    `/api/v1/ops/nodes?status=${encodeURIComponent(agentType)}`,
  );
  return { nodes: (response?.nodes || []).map(normalizeOpsNode) };
}

export async function drainOpsNode(id: string) {
  return request<void>(`/api/v1/ops/nodes/${encodeURIComponent(id)}/drain`, {
    method: 'POST',
    data: { nodeId: id },
  });
}

export async function undrainOpsNode(id: string) {
  return request<void>(`/api/v1/ops/nodes/${encodeURIComponent(id)}/undrain`, {
    method: 'POST',
    data: { nodeId: id },
  });
}

export async function restartOpsNode(id: string) {
  return request<void>(`/api/v1/ops/nodes/${encodeURIComponent(id)}/restart`, {
    method: 'POST',
    data: { nodeId: id },
  });
}

export type CostEstimate = {
  provider: string;
  instanceType: string;
  count: number;
  hours: number;
  ratePerHour: number;
  diskPerHour: number;
  totalUsd: number;
  knownRate: boolean;
};

export type CostNode = {
  agentId: string;
  provider: string;
  instanceType: string;
  region: string;
  uptimeHours: number;
  ratePerHour: number;
  costUsd: number;
  idle: boolean;
  idleHours: number;
};

export type CostSummary = {
  totalNodes: number;
  totalUsd: number;
  perProvider: Record<string, number>;
  idleCount: number;
  nodes: CostNode[];
};

export type CostBudget = {
  gameId: string;
  env: string;
  monthlyUsd: number;
  notifyChannels: string[];
  updatedBy?: string;
};

export type ProvisionRunSummary = {
  id: string;
  state: string;
  createdAt: string;
};

/** Provision-run list (OPS-001 endpoint): the dashboard's "provision actions today" counts by createdAt from this data. */
export async function listOpsProvisionRuns(limit = 100): Promise<ProvisionRunSummary[]> {
  const response = await request<{ runs?: ProvisionRunSummary[] }>(
    `/api/v1/ops/provision?limit=${limit}`,
  );
  return response?.runs || [];
}

export async function estimateCost(input: {
  provider: string;
  instanceType: string;
  count: number;
  hours?: number;
  diskSizeGB?: number;
}): Promise<CostEstimate> {
  return request<CostEstimate>('/api/v1/ops/cost/estimate', { method: 'POST', data: input });
}

export async function getCostSummary(): Promise<CostSummary> {
  return request<CostSummary>('/api/v1/ops/cost/summary');
}

export async function getCostBudget(): Promise<CostBudget | null> {
  return request<CostBudget | null>('/api/v1/ops/cost/budget');
}

export async function saveCostBudget(input: {
  monthlyUsd: number;
  notifyChannels: string[];
}): Promise<CostBudget> {
  return request<CostBudget>('/api/v1/ops/cost/budget', { method: 'PUT', data: input });
}

// Historical metrics
export type MetricsHistoryEntry = {
  timestamp: string;
  cpu?: {
    usagePercent: number;
    cores: number;
    load1m: number;
    load5m: number;
    load15m: number;
  };
  memory?: {
    totalBytes: number;
    usedBytes: number;
    availableBytes: number;
    usagePercent: number;
    swapTotal: number;
    swapUsed: number;
  };
  disks?: Array<{
    mountPoint: string;
    device: string;
    fsType: string;
    totalBytes: number;
    usedBytes: number;
    availableBytes: number;
    usagePercent: number;
  }>;
  // OPS-010 three facets: network send/receive rates, process inventory, and listening-port inventory.
  // In the hourly aggregation view (window=hourly) only networks (rate averages) and the cpu/memory/disks projections are provided.
  networks?: Array<{
    interface: string;
    bytesSent: number;
    bytesRecv: number;
    bytesSentRate: number;
    bytesRecvRate: number;
  }>;
  processes?: Array<{
    pid: number;
    name: string;
    status?: string;
    cpuPercent?: number;
    memoryBytes: number;
    threads?: number;
    startTime?: string;
    listeningPorts?: number[];
  }>;
  ports?: Array<{
    port: number;
    protocol: string;
    pid?: number;
    processName?: string;
    state?: string;
  }>;
};

export async function getAgentMetricsHistory(
  agentId: string,
  options?: { since?: string; limit?: number; window?: 'raw' | 'hourly' },
): Promise<MetricsHistoryEntry[]> {
  const params = new URLSearchParams();
  if (agentId) params.set('agentId', agentId);
  if (options?.since) params.set('since', options.since);
  if (options?.limit) params.set('limit', String(options.limit));
  if (options?.window) params.set('window', options.window);

  const response = await request<{ entries?: MetricsHistoryEntry[] }>(
    `/api/v1/ops/agent/metrics/history?${params.toString()}`,
  );
  return response?.entries || [];
}

export type AgentLogEntry = {
  file: string;
  level: string;
  message: string;
  tsUnixMs: number;
  receivedAt: string;
  seq: number;
};

export async function searchAgentLogs(
  agentId: string,
  options?: {
    file?: string;
    level?: string;
    since?: string;
    until?: string;
    limit?: number;
    offset?: number;
  },
): Promise<AgentLogEntry[]> {
  const params = new URLSearchParams();
  if (agentId) params.set('agentId', agentId);
  if (options?.file) params.set('file', options.file);
  if (options?.level) params.set('level', options.level);
  if (options?.since) params.set('since', options.since);
  if (options?.until) params.set('until', options.until);
  if (options?.limit) params.set('limit', String(options.limit));
  if (options?.offset) params.set('offset', String(options.offset));

  const response = await request<{ items?: AgentLogEntry[] }>(
    `/api/v1/ops/logs/search?${params.toString()}`,
  );
  return response?.items || [];
}

// ---- Alert rules (threshold evaluation, /alerts/rules) ----

export type AlertRuleItem = {
  id: number;
  name: string;
  description?: string;
  metric: string;
  operator: 'gt' | 'gte' | 'lt' | 'lte';
  threshold: number;
  forCount: number;
  cooldownSeconds: number;
  level: 'info' | 'warning' | 'critical';
  enabled: boolean;
  agentFilter?: string;
  hitCount: number;
  lastFiredAt?: string;
  createdBy?: string;
};

export type AlertRuleCreatePayload = {
  name: string;
  metric: string;
  operator: string;
  threshold: number;
  description?: string;
  forCount?: number;
  cooldownSeconds?: number;
  level?: string;
  agentFilter?: string;
  enabled?: boolean;
};

export async function listAlertRules(params?: {
  metric?: string;
  enabled?: string;
}): Promise<{ items: AlertRuleItem[] }> {
  return request('/api/v1/alerts/rules', { params });
}

export async function createAlertRule(
  data: AlertRuleCreatePayload,
): Promise<{ item: AlertRuleItem }> {
  return request('/api/v1/alerts/rules', { method: 'POST', data });
}

export async function updateAlertRule(
  id: number,
  data: Partial<AlertRuleCreatePayload>,
): Promise<{ item: AlertRuleItem }> {
  return request(`/api/v1/alerts/rules/${id}`, { method: 'PUT', data });
}

export async function deleteAlertRule(id: number): Promise<{ ok: boolean }> {
  return request(`/api/v1/alerts/rules/${id}`, { method: 'DELETE' });
}

// ---- Cluster topology (/ops/cluster) ----

export type ClusterInstanceItem = {
  instanceId: string;
  advertiseAddr: string;
  epoch: number;
  startedAt?: string;
  self: boolean;
  alive: boolean;
  agentCount: number;
};

export type ClusterLbStatsInfo = {
  enabled: boolean;
  queryUrl: string;
};

export type ClusterInfo = {
  enabled: boolean;
  self?: string;
  items: ClusterInstanceItem[];
  total: number;
  aliveCount: number;
  lbStats?: ClusterLbStatsInfo;
};

export async function fetchClusterInfo(): Promise<ClusterInfo> {
  return request('/api/v1/ops/cluster');
}

// Node-host cron jobs (the agent reads crontab + /etc/cron.d).
export interface NodeCronJob {
  schedule: string;
  command: string;
  user: string;
  sourceFile: string;
  enabled: boolean;
}

export async function fetchNodeCronJobs(nodeId: string): Promise<NodeCronJob[]> {
  const res = await request<{ items: NodeCronJob[]; total: number }>(
    `/api/v1/nodes/${encodeURIComponent(nodeId)}/cron-jobs`,
    { method: 'GET' },
  );
  return res.items ?? [];
}

// Supervisor supervision view + event stream + manual actions (Source: croupier/internal/api/ops/dto.go
// OpsSupervisorSummary / OpsSupervisedProcess / OpsAgentSupervisorResponse /
// supervisor events; events are server-side ring buffer snapshots, not streamed)

/** Aggregate status light: ok = all RUNNING with no over-limit flags; warn = any non-RUNNING or over-limit; error = any FAILED/BROKEN */
export type OpsSupervisorSummary = {
  status: 'ok' | 'warn' | 'error';
  total: number;
  running: number;
};

/** Supervised-process snapshot (sampled and reported by the agent each metrics cycle) */
export type SupervisedProcess = {
  name: string;
  pid: number;
  state: string;
  uptimeSeconds: number;
  restartCount: number;
  rssBytes: number;
  cpuPercent: number;
  flags: string[];
  /** S3 crash-snapshot profile (none/go/node/python/jvm; empty = unknown) */
  snapshotProfile: string;
  /** Time of the most recent supervisor event (unix seconds; 0 = none) */
  lastEventUnix: number;
  /** Non-zero only in BACKOFF state: the backoff countdown target (unix seconds) */
  nextRestartAtUnix: number;
  /** Managed-object kind (program/probe-adapter, §10.1; empty = not reported by older agents) */
  kind: string;
  /** Adapter identifier when kind=probe-adapter (§10.1; empty otherwise) */
  adapterId: string;
  /** Schedule status (§10.6): next scheduled trigger time (unix seconds) and action; zero values when there is no schedule entry */
  nextScheduleAtUnix: number;
  nextScheduleAction: string;
  /** sha256 of the running instance binary (§10.4; computed once at spawn; empty = not running or not computed) */
  fingerprint: string;
  /** Schedule paused state (§10.2, pause target = schedule): cron is frozen, the running process state is left untouched */
  scheduleSuspended: boolean;
};

type RawOpsAgentSupervisor = {
  agentId?: string;
  timestamp?: string;
  processes?: Array<{
    name?: string;
    pid?: number;
    state?: string;
    uptimeSeconds?: number;
    restartCount?: number;
    rssBytes?: number;
    cpuPercent?: number;
    flags?: string[];
    snapshotProfile?: string;
    lastEventUnix?: number;
    nextRestartAtUnix?: number;
    kind?: string;
    adapterId?: string;
    nextScheduleAtUnix?: number;
    nextScheduleAction?: string;
    fingerprint?: string;
    scheduleSuspended?: boolean;
  }>;
  summary?: { status?: string; total?: number; running?: number };
};

function normalizeSupervisedProcess(
  raw: NonNullable<RawOpsAgentSupervisor['processes']>[number],
): SupervisedProcess {
  return {
    name: raw.name || '',
    pid: raw.pid || 0,
    state: raw.state || 'unknown',
    uptimeSeconds: raw.uptimeSeconds || 0,
    restartCount: raw.restartCount || 0,
    rssBytes: raw.rssBytes || 0,
    cpuPercent: raw.cpuPercent || 0,
    flags: Array.isArray(raw.flags) ? raw.flags : [],
    snapshotProfile: raw.snapshotProfile || '',
    lastEventUnix: raw.lastEventUnix || 0,
    nextRestartAtUnix: raw.nextRestartAtUnix || 0,
    kind: raw.kind || '',
    adapterId: raw.adapterId || '',
    nextScheduleAtUnix: raw.nextScheduleAtUnix || 0,
    nextScheduleAction: raw.nextScheduleAction || '',
    fingerprint: raw.fingerprint || '',
    scheduleSuspended: raw.scheduleSuspended === true,
  };
}

function normalizeSupervisorSummary(raw: RawOpsAgentSupervisor['summary']): OpsSupervisorSummary {
  const status = raw?.status;
  return {
    status: status === 'error' || status === 'warn' ? status : 'ok',
    total: raw?.total || 0,
    running: raw?.running || 0,
  };
}

/** Reads the agent's supervisor snapshot (the latest report in the server-side MetricsStore; no tunnel request). */
export async function fetchAgentSupervisor(agentId: string): Promise<OpsAgentSupervisorResponse> {
  const raw = await request<RawOpsAgentSupervisor>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/supervisor`,
    { method: 'GET' },
  );
  return {
    agentId: raw.agentId || agentId,
    timestamp: raw.timestamp || '',
    processes: (raw.processes || []).map(normalizeSupervisedProcess),
    summary: normalizeSupervisorSummary(raw.summary),
  };
}

export type OpsAgentSupervisorResponse = {
  agentId: string;
  /** Time the server received the latest metrics report; the panel uses this to judge data freshness */
  timestamp: string;
  processes: SupervisedProcess[];
  summary: OpsSupervisorSummary;
};

/** Closed set of supervisor events: detect_down | auto_restart | restart_failed |
 *  breaker_tripped | resource_over_limit | manual_start | manual_stop |
 *  snapshot_hint */
export const SUPERVISOR_EVENT_TYPES = [
  'detect_down',
  'auto_restart',
  'restart_failed',
  'breaker_tripped',
  'resource_over_limit',
  'manual_start',
  'manual_stop',
  'snapshot_hint',
  // §10.6 schedule status: distinguishing scheduled actions from manual operations
  'schedule_fire',
  // §10.2 pause and resume (pause target = schedule)
  'schedule_paused',
  'schedule_resumed',
  // §10.4 update status: message carries the fingerprint
  'update_applied',
  'update_rolled_back',
] as const;

export type SupervisorEventType = (typeof SUPERVISOR_EVENT_TYPES)[number];

/** Supervisor event (server-side ring buffer; zero-value fields may be omitted by omitempty) */
export type SupervisorEvent = {
  seq: number;
  tsUnix: number;
  process: string;
  event: string;
  oldPid: number;
  newPid: number;
  exitCode: number;
  signal: string;
  restartCount: number;
  message: string;
  lastHeartbeatUnix: number;
  lastError: string;
  oomSuspect: boolean;
  lastRssBytes: number;
  /** S3: detect_down carries the crash-snapshot directory and artifact file names (best-effort) */
  snapshotDir: string;
  snapshotFiles: string[];
};

export type OpsAgentSupervisorEventsResponse = {
  agentId: string;
  events: SupervisorEvent[];
};

type RawSupervisorEvent = Record<string, JSONValue>;

function asNumber(v: JSONValue | undefined): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : 0;
}

function asString(v: JSONValue | undefined): string {
  return typeof v === 'string' ? v : '';
}

/** Raw event shape → explicit zero values (fall back to 0/''/false when server omitempty drops a field) */
export function normalizeSupervisorEvent(raw: RawSupervisorEvent): SupervisorEvent {
  return {
    seq: asNumber(raw.seq),
    tsUnix: asNumber(raw.tsUnix),
    process: asString(raw.process),
    event: asString(raw.event),
    oldPid: asNumber(raw.oldPid),
    newPid: asNumber(raw.newPid),
    exitCode: asNumber(raw.exitCode),
    signal: asString(raw.signal),
    restartCount: asNumber(raw.restartCount),
    message: asString(raw.message),
    lastHeartbeatUnix: asNumber(raw.lastHeartbeatUnix),
    lastError: asString(raw.lastError),
    oomSuspect: raw.oomSuspect === true,
    lastRssBytes: asNumber(raw.lastRssBytes),
    snapshotDir: asString(raw.snapshotDir),
    snapshotFiles: Array.isArray(raw.snapshotFiles)
      ? raw.snapshotFiles.filter((f): f is string => typeof f === 'string')
      : [],
  };
}

/** Reads the agent's supervisor event ring (returns in descending seq order; limit is for server-side truncation). */
export async function fetchAgentSupervisorEvents(
  agentId: string,
  sinceSeq = 0,
  limit = 200,
): Promise<OpsAgentSupervisorEventsResponse> {
  const raw = await request<{ agentId?: string; events?: RawSupervisorEvent[] }>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/supervisor/events?sinceSeq=${sinceSeq}&limit=${limit}`,
    { method: 'GET' },
  );
  return {
    agentId: raw.agentId || agentId,
    events: (raw.events || []).map(normalizeSupervisorEvent),
  };
}

/** Manually starts a process (server → agent tunnel sends start), returning the new pid (0 on failure/unknown). */
export async function startAgentProcess(agentId: string, name: string): Promise<number> {
  const raw = await request<{ pid?: number }>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/processes/${encodeURIComponent(name)}/start`,
    { method: 'POST' },
  );
  return typeof raw?.pid === 'number' && Number.isFinite(raw.pid) ? raw.pid : 0;
}

/** Manually stops a process (server → agent tunnel sends stop). */
export async function stopAgentProcess(agentId: string, name: string): Promise<void> {
  await request<void>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/processes/${encodeURIComponent(name)}/stop`,
    { method: 'POST' },
  );
}

/** Manually restarts a process (server → agent tunnel sends restart). */
export async function restartAgentProcess(agentId: string, name: string): Promise<void> {
  await request<void>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/processes/${encodeURIComponent(name)}/restart`,
    { method: 'POST' },
  );
}

/** Pauses process scheduling (§10.2, pause target = schedule): freezes the declared cron triggers, leaving the running process state untouched;
 * it persists across agent restarts, and after resuming the next matching slot fires as usual (crond semantics; no catch-up runs during the pause). */
export async function pauseAgentProcessSchedule(agentId: string, name: string): Promise<void> {
  await request<void>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/processes/${encodeURIComponent(name)}/schedule/pause`,
    { method: 'POST' },
  );
}

/** Resumes process scheduling (§10.2; same handler as pause, with suspend fixed by the route). */
export async function resumeAgentProcessSchedule(agentId: string, name: string): Promise<void> {
  await request<void>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/processes/${encodeURIComponent(name)}/schedule/resume`,
    { method: 'POST' },
  );
}

/** Agent system info (§10.5 fingerprint anchor data plane): a four-level fallback chain on the server side
 * (SystemInfoCache → tunnel live RPC → registry labels → last known DB anchor),
 * so the fingerprint self-reported at last registration can still be read after the agent goes offline and its session expires. */
export type AgentSystemInfo = {
  hostname: string;
  os: string;
  osVersion: string;
  kernelVersion: string;
  arch: string;
  cpuCores: number;
  totalMemory: number;
  bootTime: string;
  agentVersion: string;
  /** sha256 of the running agent binary contents; empty = not reported or the binary is unreadable */
  agentBinarySha256: string;
};

/** Reads agent system info. Returning null means none of the four data-plane levels hit (agent unknown);
 * callers render an empty state instead of throwing — the troubleshooting view for an offline agent should degrade gracefully. */
export async function fetchAgentSystemInfo(agentId: string): Promise<AgentSystemInfo | null> {
  let raw: { systemInfo?: Record<string, unknown> } | null;
  try {
    raw = await request<{ systemInfo?: Record<string, unknown> }>(
      `/api/v1/ops/agents/${encodeURIComponent(agentId)}/system-info`,
      { method: 'GET' },
    );
  } catch {
    return null;
  }
  const info = raw?.systemInfo;
  if (!info || typeof info !== 'object') return null;
  const str = (v: unknown): string => (typeof v === 'string' ? v : '');
  const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
  return {
    hostname: str(info.hostname),
    os: str(info.os),
    osVersion: str(info.osVersion),
    kernelVersion: str(info.kernelVersion),
    arch: str(info.arch),
    cpuCores: num(info.cpuCores),
    totalMemory: num(info.totalMemory),
    bootTime: str(info.bootTime),
    agentVersion: str(info.agentVersion),
    agentBinarySha256: str(info.agentBinarySha256),
  };
}

/** Updates the process binary (§10.4): stagedPath is a file already staged on the agent host,
 * expectedSha256 is the content hash (64-char lowercase hex, fail-closed). The server stops first, swaps the
 * binary, auto-starts, and rolls back to the old version on failure, returning the old → new fingerprint
 * (oldFingerprint is empty when there was no previous version). */
export async function updateAgentProcess(
  agentId: string,
  name: string,
  stagedPath: string,
  expectedSha256: string,
): Promise<{
  success: boolean;
  message?: string;
  oldFingerprint?: string;
  newFingerprint?: string;
  rolledBack: boolean;
}> {
  const raw = await request<{
    success?: boolean;
    message?: string;
    oldFingerprint?: string;
    newFingerprint?: string;
    rolledBack?: boolean;
  }>(
    `/api/v1/ops/agents/${encodeURIComponent(agentId)}/processes/${encodeURIComponent(name)}/update`,
    { method: 'POST', data: { stagedPath, expectedSha256 } },
  );
  return {
    success: raw.success === true,
    message: raw.message,
    oldFingerprint: raw.oldFingerprint,
    newFingerprint: raw.newFingerprint,
    rolledBack: raw.rolledBack === true,
  };
}

/** Direct download link for the supervisor ndjson log (the browser downloads it directly as an attachment, not via blob). */
export function getAgentSupervisorLogUrl(agentId: string) {
  return buildDownloadUrl(`/api/v1/ops/agents/${encodeURIComponent(agentId)}/supervisor/logs`);
}

/** Server-side aggregated option rows (#23/#33/#34 family: operator/function/Agent filter dropdowns) */
export type ServerSelectOptionRow = {
  value: string;
  label?: string;
  count?: number;
};

/** Task operator aggregation options (#23: GET /api/v1/tasks/operator-options).
 *  Consumed by the /ops/jobs operator dropdown; the options are the full set of distinct actors
 *  under the current scope and do not collapse with list filters. */
export async function listOpsTaskOperatorOptions(): Promise<ServerSelectOptionRow[]> {
  const res = await request<{ items?: ServerSelectOptionRow[] }>('/api/v1/tasks/operator-options');
  return res.items ?? [];
}

export type AgentType = 'sidecar' | 'devops' | 'capture' | 'synthetics';

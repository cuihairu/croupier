import { request } from '@umijs/max';

// Source: internal/api/ops/logs.go LogsSettingsView
export type LogsSettingsView = {
  /** log.retentionDays L3 override; 0 = follow the config file */
  retentionDays: number;
  sources: Record<string, string>;
};

// Source: internal/api/ops/logs.go LogsEffectiveView
export type LogsEffectiveView = {
  /** 0 = retain forever */
  executionLogDays: number;
  taskLogDays: number;
};

// Source: internal/api/ops/logs.go ServerLogView (read-only; rotation params go through the config file + restart)
export type ServerLogView = {
  output: string;
  file: string;
  directory: string;
  maxSizeMB: number;
  maxBackups: number;
  maxAgeDays: number;
  compress: boolean;
  fileCount: number;
};

// Source: internal/api/ops/logs.go LogTableView
export type LogTableView = {
  table: string;
  /** -1 on query failure / unreachable database */
  rows: number;
  oldestAt: string;
};

export type LogsSnapshot = {
  settings: LogsSettingsView;
  effective: LogsEffectiveView;
  serverLog: ServerLogView;
  tables: LogTableView[];
};

// GET /api/v1/ops/logs -- the log maintenance snapshot (OPEN-ISSUES #54)
export async function fetchLogsMaintenance(): Promise<LogsSnapshot> {
  return request<LogsSnapshot>('/api/v1/ops/logs', { skipErrorHandler: true });
}

// PUT /api/v1/ops/logs -- writes log.* L3 overrides key by key; returns the updated snapshot
export async function saveLogsSettings(patch: Record<string, number>): Promise<LogsSnapshot> {
  return request<LogsSnapshot>('/api/v1/ops/logs', {
    method: 'PUT',
    data: patch,
    skipErrorHandler: true,
  });
}

export type LogsCleanupScope = 'execution' | 'task' | 'all';

export type LogsCleanupResult = {
  scope: LogsCleanupScope;
  cutoff: string;
  executionLogsDeleted: number;
  taskRunsDeleted: number;
  taskEventsDeleted: number;
};

// POST /api/v1/ops/logs/cleanup -- manually purges trace logs by age (audit is not involved)
export async function cleanupLogs(
  scope: LogsCleanupScope,
  beforeHours: number,
): Promise<LogsCleanupResult> {
  return request<LogsCleanupResult>('/api/v1/ops/logs/cleanup', {
    method: 'POST',
    data: { scope, beforeHours },
    skipErrorHandler: true,
  });
}

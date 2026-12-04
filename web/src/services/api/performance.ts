import { request } from '@umijs/max';

// Source: internal/platform/settings/layered.go PerformanceSettingsSnapshot
export type PerformanceSettingsSnapshot = {
  /** All zeros = the limit is not enforced */
  maxCpuPct: number;
  maxMemoryPct: number;
  maxDiskPct: number;
  maxConcurrent: number;
  maxThreadCount: number;
  /** Bytes; 0 = keep the default */
  cacheSize: number;
  sources: Record<string, string>;
};

// Source: internal/api/ops/performance.go PerformanceRuntime / PerformanceHost / PerformanceOverload
export type PerformanceRuntime = {
  goMaxProcs: number;
  goroutines: number;
  heapAllocBytes: number;
  heapSysBytes: number;
  sysBytes: number;
  numGC: number;
  gcPauseMs: number;
  uptimeSeconds: number;
};

export type PerformanceHost = {
  cpuPercent: number;
  memoryUsedPct: number;
  memoryTotalBytes: number;
  memoryUsedBytes: number;
  diskPath: string;
  diskUsedPct: number;
  diskTotalBytes: number;
  diskUsedBytes: number;
};

export type PerformanceOverload = {
  cpu: boolean;
  memory: boolean;
  disk: boolean;
};

export type PerformanceSnapshot = {
  settings: PerformanceSettingsSnapshot;
  runtime: PerformanceRuntime;
  host: PerformanceHost;
  overload: PerformanceOverload;
};

// GET /api/v1/ops/performance -- the effective performance parameters + a runtime snapshot (OPEN-ISSUES #53)
export async function fetchPerformance(): Promise<PerformanceSnapshot> {
  return request<PerformanceSnapshot>('/api/v1/ops/performance', { skipErrorHandler: true });
}

// PUT /api/v1/ops/performance -- writes perf.* L3 overrides key by key and returns the updated snapshot.
// Thresholds are annotative only and do not block requests (see the endpoint comment for the honest boundary).
export async function savePerformance(patch: Record<string, number>): Promise<PerformanceSnapshot> {
  return request<PerformanceSnapshot>('/api/v1/ops/performance', {
    method: 'PUT',
    data: patch,
    skipErrorHandler: true,
  });
}

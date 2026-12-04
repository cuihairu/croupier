import { request } from '@umijs/max';

/** One execution-log list entry (no payloads; payloads live in the detail) */
export type ExecutionLogItem = {
  id: number;
  gameId: string;
  env: string;
  source: 'invoke' | 'page';
  functionId: string;
  pageKey?: string;
  bindingId?: string;
  actor: string;
  route?: string;
  status: string;
  durationMs: number;
  traceId?: string;
  truncated?: boolean;
  createdAt: string;
};

export type ExecutionLogDetail = ExecutionLogItem & {
  requestPayload?: unknown;
  responseBody?: unknown;
};

export type ExecutionLogListResponse = {
  items: ExecutionLogItem[];
  total: number;
  page: number;
  size: number;
};

/** Queries execution logs (mine=true shows only your own records; no audit permission needed) */
export async function listExecutionLogs(
  params: Record<string, string | number | boolean | undefined>,
): Promise<ExecutionLogListResponse> {
  return request<ExecutionLogListResponse>('/api/v1/execution-logs/', { params });
}

/** The execution-log detail (with masked request/response payloads) */
export async function getExecutionLog(id: number): Promise<ExecutionLogDetail> {
  return request<ExecutionLogDetail>(`/api/v1/execution-logs/${id}`);
}

/** One server-aggregated option row (#33: the operator filter dropdown) */
export type ExecutionLogOperatorOption = {
  value: string;
  label?: string;
  count?: number;
};

/** The execution-log operator aggregation options (#33: GET /api/v1/execution-logs/operator-options).
 *  Requires admin:all / audit:read permission (consistent with the list's non-mine branch). */
export async function listExecutionLogOperators(): Promise<ExecutionLogOperatorOption[]> {
  const res = await request<{ items?: ExecutionLogOperatorOption[] }>(
    '/api/v1/execution-logs/operator-options',
  );
  return res.items ?? [];
}

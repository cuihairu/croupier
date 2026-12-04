import { extractApiErrorCode, isResultUnknownError } from '@/utils/apiError';
import type { PageExecutionResult } from '@/types/dashboard';

/** Failure feedback: a stable error code + user-readable text + field-level details (parameter errors locate the field). */
export interface ExecFailure {
  code: string;
  message: string;
  fieldErrors: Array<{ field: string; message: string }>;
  /** Structured reason for permission-class failures (required/allowedRoles); no field details. */
  reason?: string;
  /** Result class (D4 timeout/network interruption): unknown = the request may already have executed on the server, result unknown,
   * failed = the server answered (an HTTP error) or the local side failed, result known to be unsuccessful. */
  outcome: 'failed' | 'unknown';
}

/** Execution result class: approval pending and task submitted both do not mean the business executed successfully (D4). */
export type ExecOutcome = 'approval' | 'task' | 'success';

type ErrorLike = {
  data?: unknown;
  message?: string;
  response?: { data?: unknown };
};

/** The ResponseError thrown by umi request: the structured body is in .data; some wrappers hang it on .response.data. */
function errorBody(err: unknown): Record<string, unknown> | undefined {
  if (!err || typeof err !== 'object') return undefined;
  const like = err as ErrorLike;
  const data = like.data ?? like.response?.data;
  return data && typeof data === 'object' ? (data as Record<string, unknown>) : undefined;
}

/** Field-level error details: details supports both a {field: text} mapping and a [{field, message}] array. */
function fieldErrorsOf(details: unknown): ExecFailure['fieldErrors'] {
  if (!details || typeof details !== 'object') return [];
  if (Array.isArray(details)) {
    return details
      .filter((item): item is Record<string, unknown> => !!item && typeof item === 'object')
      .map((item) => ({
        field: String(item.field ?? item.key ?? ''),
        message: String(item.message ?? item.error ?? ''),
      }))
      .filter((item) => item.field || item.message);
  }
  return Object.entries(details as Record<string, unknown>)
    .map(([field, value]) => ({
      field,
      message: typeof value === 'string' ? value : JSON.stringify(value),
    }))
    .filter((item) => item.field);
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value
    .map((item) => (typeof item === 'string' ? item.trim() : ''))
    .filter((item) => item.length > 0);
}

function firstString(details: Record<string, unknown>, keys: string[]): string {
  for (const key of keys) {
    const value = details[key];
    if (typeof value === 'string' && value.trim()) return value.trim();
  }
  return '';
}

/** Permission-class failures converge the server's details into a readable reason (the raw key is not exposed). */
export function describePermissionReason(code: string, details: unknown): string | undefined {
  if (
    ![
      'forbidden',
      'permission_denied',
      'scope_not_authorized',
      'invalid_game_scope',
      'scope_required',
    ].includes(code)
  ) {
    return undefined;
  }
  // invalid scope: global error handling already cleared the scope for GameSelector to re-pick; this gives the in-page
  // feedback bar a reason line from the same source (the raw key is not exposed).
  if (['scope_not_authorized', 'invalid_game_scope', 'scope_required'].includes(code)) {
    return '当前选择的游戏环境无效，请重新选择';
  }
  if (!details || typeof details !== 'object' || Array.isArray(details)) return undefined;
  const record = details as Record<string, unknown>;
  const parts: string[] = [];
  const required = stringList(record.required ?? record.requiredPermissions ?? record.permissions);
  if (required.length > 0) parts.push(`缺少权限：${required.join('、')}`);
  const roles = stringList(record.allowedRoles);
  if (roles.length > 0) parts.push(`需要角色：${roles.join('、')}`);
  const functionId = firstString(record, ['functionId']);
  if (functionId && parts.length === 0) parts.push(`函数：${functionId}`);
  return parts.length > 0 ? parts.join('；') : undefined;
}

/** Extracts failure feedback from execution exceptions (400 parameter errors, 403 permission denied, etc.). */
export function describeExecFailure(err: unknown): ExecFailure {
  const body = errorBody(err);
  const code = extractApiErrorCode(err);
  const reason = describePermissionReason(code, body?.details);
  const message =
    typeof body?.message === 'string' && body.message
      ? body.message
      : typeof (err as ErrorLike | undefined)?.message === 'string'
        ? ((err as ErrorLike).message as string)
        : '';
  return {
    code,
    message,
    reason,
    fieldErrors: reason ? [] : fieldErrorsOf(body?.details),
    // transport-layer failure (timeout/network interruption) leaves the result unknown: it may already have executed on the server, so retrying blindly per the
    // "failed" prompt is unsafe (D4: retry only with an idempotency guarantee or confirmation it never executed).
    outcome: isResultUnknownError(err) ? 'unknown' : 'failed',
  };
}

/** Whether the result body itself carries a top-level error marker (the executor returned an error body instead of throwing). */
export function isErrorExecResult(result: unknown): boolean {
  return !!result && typeof result === 'object' && !!(result as { error?: unknown }).error;
}

/** Execution result classification: approval pending / task submitted / business executed successfully.
 * A top-level error marker and an empty result do not count as success (callers distinguish with isErrorExecResult first);
 * an empty result is returned for preview / rejected stale responses, and must not trigger success side effects either. */
export function describeExecOutcome(result: unknown): ExecOutcome {
  const r = result as PageExecutionResult | null | undefined;
  if (!r || typeof r !== 'object') return 'success';
  if (r.kind === 'approval') return 'approval';
  if (r.kind === 'task') return 'task';
  return 'success';
}

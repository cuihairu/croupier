/**
 * Console API service
 *
 * APIs dedicated to the run console; reads data from PublishedPageSpec.
 */

import { request } from '@umijs/max';
import {
  acquireExecuteIdempotencyKey,
  executeIntentScopeKey,
  releaseExecuteIdempotencyKey,
} from '@/services/executeIdempotency';
import type {
  ApprovalStatusResult,
  BindingExecutionContext,
  ConsoleMenuSpec,
  JSONValue,
  PageExecutionResult,
  PublishedPageSpec,
  TaskEvent,
  TaskStatusResult,
} from '@/types/dashboard';

const BASE = '/api/v1/console';

type ConsolePagesResponse = {
  items?: PublishedPageSpec[];
};

type ConsolePageResponse = {
  page?: PublishedPageSpec;
};

type ConsoleExecuteBindingResponse = {
  result?: PageExecutionResult;
  /** Idempotent replay: the result comes from the server's landed record, not a fresh dispatch this time. */
  replayed?: boolean;
};

type TaskDetailResponse = {
  id: string;
  status?: string;
  progress?: number;
  message?: string;
  result?: JSONValue;
  error?: string;
};

type TaskEventsResponse = {
  items?: Array<{
    type?: string;
    progress?: number;
    message?: string;
    payload?: JSONValue;
    createdAt?: string;
  }>;
};

type ApprovalDetailResponse = {
  id: string;
  state?: string;
  functionId?: string;
  actor?: string;
  reason?: string;
  continuation?: boolean;
  resultKind?: 'sync' | 'task';
  taskId?: string;
  result?: JSONValue | string;
  updatedAt?: string;
};

type ApprovalGetResponse =
  | ApprovalDetailResponse
  | {
      approval?: ApprovalDetailResponse;
    };

/** Fetches the run-console menu */
export async function getConsoleMenu(lang?: string): Promise<ConsoleMenuSpec> {
  return request<ConsoleMenuSpec>(`${BASE}/menu`, {
    method: 'GET',
    params: lang ? { lang } : undefined,
  });
}

/** Fetches the published page list */
export async function listPublishedPages(): Promise<PublishedPageSpec[]> {
  const response = await request<ConsolePagesResponse>(`${BASE}/pages`, {
    method: 'GET',
  });
  return Array.isArray(response?.items) ? response.items : [];
}

/** Fetches a single published page */
export async function getPublishedPage(pageKey: string): Promise<PublishedPageSpec> {
  const response = await request<ConsolePageResponse>(
    `${BASE}/pages/${encodeURIComponent(pageKey)}`,
    {
      method: 'GET',
    },
  );
  if (!response?.page) {
    throw new Error(`published page not found: ${pageKey}`);
  }
  return response.page;
}

/**
 * Intent-settled decision: only a synchronous result counts as execution finished, releasing that scope's idempotency
 * key -- the same content submitted after that is a new intent (a new key really executes). With approval pending or a
 * task submitted but its result unsettled, the key is kept: repeated same-content submits within the retention window
 * are replayed by the server as the same approval/ticket number instead of creating a new one (past the window they
 * count as a new intent).
 */
function finishExecuteIntent(scopeKey: string, result: PageExecutionResult): void {
  if (result.kind === 'sync') {
    releaseExecuteIdempotencyKey(scopeKey);
  }
}

/** Controlled execution of a published page binding; the browser sends no functionId/route/scope.
 * The same submit intent (same page/binding/context and the previous one not yet successful) reuses the same
 * Idempotency-Key: the server replays the landed result or judges the result unknown, never dispatching side effects twice. */
export async function executePageBinding(
  pageKey: string,
  bindingId: string,
  context: BindingExecutionContext = {},
): Promise<PageExecutionResult> {
  const scopeKey = executeIntentScopeKey({ pageKey, bindingId, context });
  const response = await request<ConsoleExecuteBindingResponse>(
    `${BASE}/pages/${encodeURIComponent(pageKey)}/bindings/${encodeURIComponent(bindingId)}/execute`,
    {
      method: 'POST',
      data: { context },
      skipErrorHandler: true,
      headers: { 'Idempotency-Key': acquireExecuteIdempotencyKey(scopeKey) },
    },
  );
  if (!response?.result) {
    throw new Error(`page binding execution returned empty result: ${bindingId}`);
  }
  finishExecuteIntent(scopeKey, response.result);
  return response.replayed ? { ...response.result, replayed: true } : response.result;
}

/** Draft preview execution (B1): the request body has the same shape as the composite-page preview endpoint (page key +
 * block requests + template snapshot); the server rebuilds the draft PageSpec through the same generation chain, runs
 * publish-grade selector validation, then passes the same execution gates as a published page (permissions / approvals /
 * contract snapshots) before dispatching execution; nothing is persisted, the browser submits no functionId / route / scope, and idempotency matches published-page execution. */
export async function executeDraftCompositeBinding(
  pageKey: string,
  bindingId: string,
  sections: readonly Record<string, unknown>[],
  context: BindingExecutionContext = {},
  componentTemplates?: readonly unknown[],
): Promise<PageExecutionResult> {
  const scopeKey = executeIntentScopeKey({ pageKey, bindingId, context });
  const response = await request<ConsoleExecuteBindingResponse>(
    '/api/v1/versioning/pages/composite/preview/execute',
    {
      method: 'POST',
      data: {
        pageKey,
        bindingId,
        sections: [...sections],
        ...(componentTemplates && componentTemplates.length > 0 ? { componentTemplates } : {}),
        context,
      },
      skipErrorHandler: true,
      headers: { 'Idempotency-Key': acquireExecuteIdempotencyKey(scopeKey) },
    },
  );
  if (!response?.result) {
    throw new Error(`draft composite execution returned empty result: ${bindingId}`);
  }
  finishExecuteIntent(scopeKey, response.result);
  return response.replayed ? { ...response.result, replayed: true } : response.result;
}

/** Queries async task status, for TaskPageRenderer polling */
export async function queryTaskStatus(taskId: string): Promise<TaskStatusResult> {
  const [detail, events] = await Promise.all([
    request<TaskDetailResponse>(`/api/v1/tasks/${encodeURIComponent(taskId)}`, {
      method: 'GET',
    }),
    request<TaskEventsResponse>(`/api/v1/tasks/${encodeURIComponent(taskId)}/events`, {
      method: 'GET',
    }),
  ]);
  return {
    taskId: detail.id || taskId,
    status: normalizeTaskStatus(detail.status),
    progress: detail.progress,
    message: detail.message,
    result: detail.result,
    error: detail.error,
    events: (events.items || []).map(normalizeTaskEvent),
  };
}

/** Cancels an async task */
export async function cancelTask(taskId: string): Promise<void> {
  await request<void>(`/api/v1/tasks/${encodeURIComponent(taskId)}/cancel`, {
    method: 'POST',
  });
}

/** Queries approval status, for Operation/Task pages to show the waiting state */
export async function queryApprovalStatus(approvalId: string): Promise<ApprovalStatusResult> {
  const response = await request<ApprovalGetResponse>(
    `/api/v1/approvals/${encodeURIComponent(approvalId)}`,
    {
      method: 'GET',
    },
  );
  const detail =
    'approval' in response && response.approval
      ? response.approval
      : (response as ApprovalDetailResponse);
  return {
    approvalId: detail.id || approvalId,
    status: normalizeApprovalStatus(detail.state),
    functionId: detail.functionId,
    actor: detail.actor,
    reason: detail.reason,
    continuation: detail.continuation,
    resultKind: detail.resultKind,
    taskId: detail.taskId,
    result: normalizeApprovalResult(detail.result),
    updatedAt: detail.updatedAt || detail.updatedAt,
  };
}

function normalizeApprovalResult(result?: JSONValue | string): JSONValue | undefined {
  if (result === undefined || result === '') {
    return undefined;
  }
  if (typeof result !== 'string') {
    return result;
  }
  try {
    return JSON.parse(result) as JSONValue;
  } catch {
    return result;
  }
}

function normalizeTaskStatus(status?: string): TaskStatusResult['status'] {
  switch (status) {
    case 'queued':
    case 'dispatching':
      return 'pending';
    case 'running':
      return 'running';
    case 'succeeded':
    case 'completed':
      return 'completed';
    case 'failed':
    case 'timed_out':
      return 'failed';
    case 'cancel_requested':
    case 'cancelled':
      return 'cancelled';
    default:
      return 'pending';
  }
}

function normalizeTaskEvent(event: NonNullable<TaskEventsResponse['items']>[number]): TaskEvent {
  return {
    timestamp: event.createdAt || event.createdAt || '',
    type: normalizeTaskEventType(event.type),
    message: event.message || '',
    data: event.payload,
  };
}

function normalizeTaskEventType(type?: string): TaskEvent['type'] {
  switch (type) {
    case 'failed':
    case 'error':
      return 'error';
    case 'cancel_requested':
    case 'cancelled':
    case 'warning':
      return 'warning';
    case 'progress':
      return 'progress';
    default:
      return 'info';
  }
}

function normalizeApprovalStatus(status?: string): ApprovalStatusResult['status'] {
  switch (status) {
    case 'approved':
      return 'approved';
    case 'rejected':
      return 'rejected';
    case 'expired':
      return 'expired';
    default:
      return 'pending';
  }
}

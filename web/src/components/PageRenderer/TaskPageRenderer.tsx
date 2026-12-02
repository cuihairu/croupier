/**
 * TaskPageRenderer - Task page renderer
 *
 * Renders an async task page, including:
 * - Form input
 * - Task progress display
 * - Event timeline
 * - Result display
 *
 * @module components/PageRenderer/TaskPageRenderer
 */

import React, { useState, useCallback, useEffect, useRef } from 'react';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { App, Card, Button, Space, Typography, Timeline, Progress, Tag, Alert } from 'antd';
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  SyncOutlined,
  ClockCircleOutlined,
  StopOutlined,
  QuestionCircleOutlined,
} from '@ant-design/icons';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import ResultViewRenderer, { renderJSONValueSummary } from './ResultViewRenderer';
import { outputPatchFromResult } from './runtime';
import { describeExecFailure } from './execFeedback';
import type {
  JSONValue,
  TaskPageSpec,
  PageFunctionBinding,
  PageExecuteFn,
  TaskStatusResult,
  TaskEvent,
  ApprovalStatusResult,
  FormValues,
} from '@/types/dashboard';
import { extractErrorMessage } from '@/utils/errors';
import { formatDateTime } from '@/utils/format';
import OperationStageBar from './OperationStageBar';

const { Text } = Typography;

// ---------------------------------------------------------------------------
// Props
// ---------------------------------------------------------------------------

export interface TaskPageRendererProps {
  /** Task page spec */
  spec: TaskPageSpec;
  /** Page bindings */
  bindings: PageFunctionBinding[];
  /** Execute a bound function */
  onExecute: PageExecuteFn;
  /** Preview mode only shows the page structure; real function execution is forbidden */
  preview?: boolean;
  /** Query task status */
  onQueryStatus?: (taskId: string) => Promise<TaskStatusResult>;
  /** Cancel a task */
  onCancelTask?: (taskId: string) => Promise<void>;
  /** Query approval status */
  onQueryApprovalStatus?: (approvalId: string) => Promise<ApprovalStatusResult>;
  /** Page title */
  title?: string;
}

// ---------------------------------------------------------------------------
// Status colors
// ---------------------------------------------------------------------------

/** Task status -> antd Tag color; shared by the task page and the operation
 * page's task result panel. */
export function getStatusColor(status: string): string {
  switch (status) {
    case 'completed':
      return 'success';
    case 'failed':
      return 'error';
    case 'running':
      return 'processing';
    case 'cancelled':
      return 'warning';
    // ARCH-014 D3: outcome not established — a neutral state, neither success
    // nor failure.
    case 'unknown':
      return 'warning';
    default:
      return 'default';
  }
}

/** Task status -> status icon; shared by the task page and the operation
 * page's task result panel. */
export function getStatusIcon(status: string): React.ReactNode {
  switch (status) {
    case 'completed':
      return <CheckCircleOutlined />;
    case 'failed':
      return <CloseCircleOutlined />;
    case 'running':
      return <SyncOutlined spin />;
    case 'cancelled':
      return <StopOutlined />;
    // ARCH-014 D3: an unknown outcome uses a question-mark icon, distinct
    // from the running clock.
    case 'unknown':
      return <QuestionCircleOutlined />;
    default:
      return <ClockCircleOutlined />;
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
    case 'unknown':
      return 'unknown';
    default:
      return 'pending';
  }
}

function isJsonRecord(value: JSONValue | undefined): value is Record<string, JSONValue> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

function readString(value: JSONValue | undefined): string | undefined {
  return typeof value === 'string' ? value : undefined;
}

function readNumber(value: JSONValue | undefined): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function selectByJsonPointer(value: JSONValue | undefined, pointer: string): JSONValue | undefined {
  if (value === undefined || value === null) {
    return undefined;
  }
  if (!pointer) {
    return value;
  }
  if (!pointer.startsWith('/')) {
    return undefined;
  }
  const tokens = pointer
    .slice(1)
    .split('/')
    .map((token) => token.replace(/~1/g, '/').replace(/~0/g, '~'));
  let current: JSONValue = value;
  for (const token of tokens) {
    if (Array.isArray(current)) {
      const index = Number(token);
      if (!Number.isInteger(index) || index < 0 || index >= current.length) {
        return undefined;
      }
      current = current[index];
      continue;
    }
    if (isJsonRecord(current) && Object.prototype.hasOwnProperty.call(current, token)) {
      current = current[token];
      continue;
    }
    return undefined;
  }
  return current;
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

function extractTaskEvents(value: JSONValue | undefined): TaskEvent[] {
  if (value === undefined || value === null) {
    return [];
  }
  const rows = Array.isArray(value)
    ? value
    : isJsonRecord(value) && Array.isArray(value.events)
      ? value.events
      : isJsonRecord(value) && Array.isArray(value.items)
        ? value.items
        : [];
  return rows.flatMap((item) => {
    if (!isJsonRecord(item)) {
      return [];
    }
    const timestamp =
      readString(item.timestamp) || readString(item.createdAt) || readString(item.createdAt);
    const message = readString(item.message) || '';
    if (!timestamp || !message) {
      return [];
    }
    return [
      {
        timestamp,
        type: normalizeTaskEventType(readString(item.type)),
        message,
        data: item.data ?? item.payload,
      },
    ];
  });
}

function extractTaskResult(value: JSONValue | undefined): JSONValue | undefined {
  if (value === undefined || value === null) {
    return undefined;
  }
  if (isJsonRecord(value) && Object.prototype.hasOwnProperty.call(value, 'result')) {
    return value.result;
  }
  return value;
}

function normalizeTaskStatusFromExecution(
  taskId: string,
  executionData: JSONValue | undefined,
  statusStatePath: string,
  previous?: TaskStatusResult | null,
): TaskStatusResult {
  const previousEvents = previous?.events || [];
  if (isJsonRecord(executionData)) {
    const nextEvents = extractTaskEvents(executionData.events);
    const stateValue = selectByJsonPointer(executionData, statusStatePath);
    return {
      taskId,
      status: normalizeTaskStatus(readString(stateValue)),
      progress: readNumber(executionData.progress) ?? previous?.progress,
      message: readString(executionData.message) ?? previous?.message,
      result: extractTaskResult(executionData.result) ?? previous?.result,
      error: readString(executionData.error) ?? previous?.error,
      events: nextEvents.length ? nextEvents : previousEvents,
    };
  }
  if (typeof executionData === 'string') {
    return {
      taskId,
      status: normalizeTaskStatus(executionData),
      progress: previous?.progress,
      message: previous?.message,
      result: previous?.result,
      error: previous?.error,
      events: previousEvents,
    };
  }
  return previous ? { ...previous, taskId } : { taskId, status: 'pending' };
}

function resolveTaskResultFromExecution(
  executionData: JSONValue | undefined,
  previous?: JSONValue,
): JSONValue | undefined {
  const result = extractTaskResult(executionData);
  return result !== undefined ? result : previous;
}

function pageStateForTask(taskId: string, key: string): Record<string, JSONValue> {
  return { [key || 'taskId']: taskId };
}

function patchValue(
  binding: PageFunctionBinding,
  result: Awaited<ReturnType<PageExecuteFn>>,
  stateKey: string,
): JSONValue | undefined {
  const patch = outputPatchFromResult(binding, result);
  return Object.prototype.hasOwnProperty.call(patch, stateKey) ? patch[stateKey] : undefined;
}

// ---------------------------------------------------------------------------
// TaskPageRenderer component
// ---------------------------------------------------------------------------

const TaskPageRenderer: React.FC<TaskPageRendererProps> = ({
  spec,
  bindings,
  onExecute,
  preview = false,
  onQueryStatus,
  onCancelTask,
  onQueryApprovalStatus,
  title,
}) => {
  const { message } = App.useApp();
  const intl = useIntl();
  // Under the test mock, useIntl returns a new reference on every render;
  // putting it directly into useCallback dependencies would rebuild the
  // polling/submit callback chain on every render. Forwarding through a ref
  // keeps callback dependencies stable while still reading the latest
  // instance at execution time.
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [loading, setLoading] = useState(false);
  const [taskStatus, setTaskStatus] = useState<TaskStatusResult | null>(null);
  const [approvalId, setApprovalId] = useState<string>('');
  const [approvalStatus, setApprovalStatus] = useState<ApprovalStatusResult | null>(null);
  const [polling, setPolling] = useState(false);
  const pollingRef = useRef<NodeJS.Timeout | null>(null);
  const taskStatusRef = useRef<TaskStatusResult | null>(null);

  useEffect(() => {
    taskStatusRef.current = taskStatus;
  }, [taskStatus]);

  // Find the main binding
  const mainBinding = bindings.find((b) => b.usage === 'task');
  const statusBinding = spec.taskView.statusBindingId
    ? bindings.find((binding) => binding.id === spec.taskView.statusBindingId)
    : bindings.find((binding) => binding.usage === 'task_status');
  const eventsBinding = spec.taskView.eventsBindingId
    ? bindings.find((binding) => binding.id === spec.taskView.eventsBindingId)
    : bindings.find((binding) => binding.usage === 'task_events');
  const resultBinding = spec.taskView.resultBindingId
    ? bindings.find((binding) => binding.id === spec.taskView.resultBindingId)
    : bindings.find((binding) => binding.usage === 'task_result');
  const cancelBinding = spec.taskView.cancelBindingId
    ? bindings.find((binding) => binding.id === spec.taskView.cancelBindingId)
    : bindings.find((binding) => binding.usage === 'task_cancel');
  const taskIdStateKey = spec.taskView.taskIdStateKey || 'taskId';
  const statusStatePath = spec.taskView.statusStatePath || '';
  const canQueryTaskStatus = Boolean(statusBinding || onQueryStatus);

  // Poll task status
  const pollTaskStatus = useCallback(
    async (taskId: string) => {
      if (statusBinding) {
        try {
          const statusResponse = await onExecute(statusBinding.id, {
            pageState: pageStateForTask(taskId, taskIdStateKey),
          });
          const statusData = patchValue(statusBinding, statusResponse, 'taskStatus');
          let resultData: JSONValue | undefined;
          let eventsData: JSONValue | undefined;
          if (eventsBinding) {
            const eventsResponse = await onExecute(eventsBinding.id, {
              pageState: pageStateForTask(taskId, taskIdStateKey),
            });
            eventsData = patchValue(eventsBinding, eventsResponse, 'taskEvents');
          }
          if (resultBinding) {
            const resultResponse = await onExecute(resultBinding.id, {
              pageState: pageStateForTask(taskId, taskIdStateKey),
            });
            resultData = patchValue(resultBinding, resultResponse, 'taskResult');
          }
          if (statusData === undefined) {
            message.error(
              intlRef.current.formatMessage({
                id: 'component.pageRenderer.taskPage.error.statusBindingUnmapped',
                defaultMessage: '任务状态绑定未映射到 pageState.taskStatus',
              }),
            );
            setPolling(false);
            if (pollingRef.current) {
              clearInterval(pollingRef.current);
              pollingRef.current = null;
            }
            return;
          }
          const nextStatus = normalizeTaskStatusFromExecution(
            taskId,
            statusData,
            statusStatePath,
            taskStatusRef.current,
          );
          const events = extractTaskEvents(eventsData);
          const result = resolveTaskResultFromExecution(resultData, nextStatus.result);
          const next: TaskStatusResult = {
            ...nextStatus,
            events: events.length ? events : nextStatus.events,
            result,
          };
          taskStatusRef.current = next;
          setTaskStatus(next);
          if (
            next.status === 'completed' ||
            next.status === 'failed' ||
            next.status === 'cancelled'
          ) {
            setPolling(false);
            if (pollingRef.current) {
              clearInterval(pollingRef.current);
              pollingRef.current = null;
            }
          }
        } catch (error) {
          console.error('Failed to poll task status via binding:', error);
        }
        return;
      }

      if (!onQueryStatus) {
        return;
      }

      try {
        const status = await onQueryStatus(taskId);
        const next: TaskStatusResult = {
          taskId: status.taskId,
          status: status.status,
          progress: status.progress,
          message: status.message,
          result: status.result,
          error: status.error,
          events: status.events,
        };
        taskStatusRef.current = next;
        setTaskStatus(next);

        // Stop polling once the task completes, fails, or is cancelled
        if (
          status.status === 'completed' ||
          status.status === 'failed' ||
          status.status === 'cancelled'
        ) {
          setPolling(false);
          if (pollingRef.current) {
            clearInterval(pollingRef.current);
            pollingRef.current = null;
          }
        }
      } catch (error) {
        console.error('Failed to poll task status:', error);
      }
    },
    [
      message,
      eventsBinding,
      onExecute,
      onQueryStatus,
      resultBinding,
      statusBinding,
      statusStatePath,
      taskIdStateKey,
    ],
  );

  // Start polling
  const startPolling = useCallback(
    (taskId: string) => {
      if (!canQueryTaskStatus) {
        message.warning(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.warning.noStatusBinding',
            defaultMessage: '任务已提交，但页面未配置状态查询绑定',
          }),
        );
        return;
      }
      setPolling(true);
      // Use recursive setTimeout instead of setInterval to prevent
      // concurrent polls when API responses are slow (>2s)
      const schedulePoll = () => {
        pollingRef.current = setTimeout(async () => {
          // Terminal/stop logic sets pollingRef.current to null; when that
          // hits, no further cycle is scheduled
          if (pollingRef.current === null) return;
          await pollTaskStatus(taskId);
          if (pollingRef.current !== null) schedulePoll();
        }, 2000) as unknown as ReturnType<typeof setInterval>;
      };
      // Schedule the first cycle, then query once immediately; on a terminal
      // state pollTaskStatus clears the pending timer
      schedulePoll();
      void pollTaskStatus(taskId);
    },
    [message, canQueryTaskStatus, pollTaskStatus],
  );

  // Stop polling
  const stopPolling = useCallback(() => {
    setPolling(false);
    if (pollingRef.current) {
      clearTimeout(pollingRef.current as unknown as ReturnType<typeof setTimeout>);
      pollingRef.current = null;
    }
  }, []);

  // Stop polling on component unmount
  useEffect(() => {
    return () => {
      stopPolling();
    };
  }, [stopPolling]);

  // Handle form submission
  const handleSubmit = useCallback(
    async (values: FormValues) => {
      if (!mainBinding) {
        message.error(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.error.missingBinding',
            defaultMessage: '未配置任务绑定',
          }),
        );
        return;
      }
      if (preview) {
        message.info(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.preview.blocked',
            defaultMessage: '预览模式不提交任务',
          }),
        );
        return;
      }

      setLoading(true);
      setTaskStatus(null);
      taskStatusRef.current = null;
      setApprovalId('');
      setApprovalStatus(null);

      try {
        const response = await onExecute(mainBinding.id, { form: values });
        if (response.kind === 'approval') {
          const nextApprovalId = response.approvalId || response.requestId;
          const next: TaskStatusResult = {
            taskId: nextApprovalId,
            status: 'pending',
            message: intlRef.current.formatMessage({
              id: 'component.pageRenderer.taskPage.approval.submitted',
              defaultMessage: '任务已提交审批，审批通过后才会启动任务',
            }),
          };
          setApprovalId(nextApprovalId);
          taskStatusRef.current = next;
          setTaskStatus(next);
          message.info(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.taskPage.approval.submittedToast',
              defaultMessage: '任务已提交审批',
            }),
          );
          return;
        }
        const taskIdFromSelector = patchValue(mainBinding, response, taskIdStateKey);
        const taskId = response.taskId || readString(taskIdFromSelector);

        if (taskId) {
          const next: TaskStatusResult = {
            taskId,
            status: 'pending',
            message: intlRef.current.formatMessage({
              id: 'component.pageRenderer.taskPage.message.submitted',
              defaultMessage: '任务已提交',
            }),
          };
          taskStatusRef.current = next;
          setTaskStatus(next);
          startPolling(taskId);
          message.success(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.taskPage.message.submitted',
              defaultMessage: '任务已提交',
            }),
          );
        } else {
          message.warning(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.taskPage.warning.noTaskId',
              defaultMessage: '未获取到任务 ID',
            }),
          );
        }
      } catch (error) {
        const detail = extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.error.unknown',
            defaultMessage: '未知错误',
          }),
        );
        const reason = describeExecFailure(error).reason;
        // The template is uniformly `{detail}{reason}`: reason is passed in
        // as a suffix that already carries the separator prefix, so the
        // defaultMessage renders consistently with the locale template
        // (avoiding a locale concatenation without parentheses or
        // separators).
        const reasonSuffix = reason ? ` ${reason}` : '';
        message.error(
          intlRef.current.formatMessage(
            {
              id: 'component.pageRenderer.taskPage.error.submitFailedWithReason',
              defaultMessage: `任务提交失败: ${detail}${reasonSuffix}`,
            },
            { detail, reason: reasonSuffix },
          ),
        );
      } finally {
        setLoading(false);
      }
    },
    [message, mainBinding, onExecute, preview, startPolling, taskIdStateKey],
  );

  // Cancel the task
  const handleCancel = useCallback(async () => {
    if (!taskStatus?.taskId) {
      return;
    }

    try {
      if (cancelBinding) {
        await onExecute(cancelBinding.id, {
          pageState: pageStateForTask(taskStatus.taskId, taskIdStateKey),
        });
      } else if (onCancelTask) {
        await onCancelTask(taskStatus.taskId);
      } else {
        message.warning(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.warning.noCancelBinding',
            defaultMessage: '未配置取消任务绑定',
          }),
        );
        return;
      }
      message.success(
        intlRef.current.formatMessage({
          id: 'component.pageRenderer.taskPage.message.cancelled',
          defaultMessage: '任务已取消',
        }),
      );
      stopPolling();
      const next = taskStatusRef.current
        ? { ...taskStatusRef.current, status: 'cancelled' as const }
        : null;
      taskStatusRef.current = next;
      setTaskStatus(next);
    } catch (error) {
      const detail = extractErrorMessage(
        error,
        intlRef.current.formatMessage({
          id: 'component.pageRenderer.taskPage.error.unknown',
          defaultMessage: '未知错误',
        }),
      );
      message.error(
        intlRef.current.formatMessage(
          {
            id: 'component.pageRenderer.taskPage.error.cancelFailed',
            defaultMessage: `取消任务失败: ${detail}`,
          },
          { detail },
        ),
      );
    }
  }, [
    message,
    cancelBinding,
    onCancelTask,
    onExecute,
    stopPolling,
    taskIdStateKey,
    taskStatus?.taskId,
  ]);

  const refreshApproval = useCallback(async () => {
    if (!approvalId || !onQueryApprovalStatus) {
      return;
    }
    try {
      const nextStatus = await onQueryApprovalStatus(approvalId);
      setApprovalStatus(nextStatus);
      if (nextStatus.status !== 'approved') {
        return;
      }
      if (nextStatus.resultKind === 'task' && nextStatus.taskId) {
        const next: TaskStatusResult = {
          taskId: nextStatus.taskId,
          status: 'pending',
          message: intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.approval.taskStarted',
            defaultMessage: '审批已通过，任务已启动',
          }),
        };
        setApprovalId('');
        taskStatusRef.current = next;
        setTaskStatus(next);
        startPolling(nextStatus.taskId);
        return;
      }
      if (nextStatus.resultKind === 'sync') {
        const next: TaskStatusResult = {
          taskId: approvalId,
          status: 'completed',
          message: intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.approval.completed',
            defaultMessage: '审批已通过，执行已完成',
          }),
          result: nextStatus.result,
        };
        setApprovalId('');
        taskStatusRef.current = next;
        setTaskStatus(next);
      }
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.taskPage.approval.queryFailed',
            defaultMessage: '审批状态查询失败',
          }),
        ),
      );
    }
  }, [message, approvalId, onQueryApprovalStatus, startPolling]);

  // Render task progress
  const renderTaskProgress = () => {
    if (!taskStatus) {
      return null;
    }

    return (
      <Card
        title={intl.formatMessage({
          id: 'component.pageRenderer.taskPage.status.title',
          defaultMessage: '任务状态',
        })}
        style={{ marginTop: 16 }}
      >
        <Space orientation="vertical" style={{ width: '100%' }}>
          {/* Status tag */}
          <Space>
            <Text strong>
              <FormattedMessage
                id="component.pageRenderer.taskPage.status.label"
                defaultMessage="状态:"
              />
            </Text>
            <Tag color={getStatusColor(taskStatus.status)} icon={getStatusIcon(taskStatus.status)}>
              {taskStatus.status.toUpperCase()}
            </Tag>
          </Space>

          {/* Progress bar */}
          {spec.taskView.showProgress && taskStatus.progress !== undefined && (
            <Progress
              percent={taskStatus.progress}
              status={
                taskStatus.status === 'failed'
                  ? 'exception'
                  : taskStatus.status === 'completed'
                    ? 'success'
                    : 'active'
              }
            />
          )}

          {/* Message */}
          {taskStatus.message && <Alert title={taskStatus.message} type="info" />}

          {approvalId ? (
            <Alert
              title={
                approvalStatus
                  ? intl.formatMessage(
                      {
                        id: 'component.pageRenderer.taskPage.approval.statusLabel',
                        defaultMessage: `审批状态：${approvalStatus.status}`,
                      },
                      { status: approvalStatus.status },
                    )
                  : intl.formatMessage({
                      id: 'component.pageRenderer.taskPage.approval.pending',
                      defaultMessage: '等待审批',
                    })
              }
              description={approvalStatus?.reason || approvalStatus?.updatedAt}
              type={
                approvalStatus?.status === 'rejected'
                  ? 'error'
                  : approvalStatus?.status === 'approved'
                    ? 'success'
                    : 'info'
              }
              showIcon
            />
          ) : null}

          {/* Error info */}
          {taskStatus.error && <Alert title={taskStatus.error} type="error" />}

          {/* Action buttons */}
          <Space>
            {spec.taskView.cancelable &&
              taskStatus.status === 'running' &&
              (cancelBinding || onCancelTask) && (
                <Button danger icon={<StopOutlined />} onClick={handleCancel}>
                  <FormattedMessage
                    id="component.pageRenderer.taskPage.button.cancel"
                    defaultMessage="取消"
                  />
                </Button>
              )}
            {!approvalId && canQueryTaskStatus ? (
              <Button
                icon={<SyncOutlined />}
                onClick={() => pollTaskStatus(taskStatus.taskId)}
                loading={polling}
              >
                <FormattedMessage
                  id="component.pageRenderer.taskPage.button.refresh"
                  defaultMessage="刷新"
                />
              </Button>
            ) : null}
            {approvalId && onQueryApprovalStatus ? (
              <Button onClick={refreshApproval}>
                <FormattedMessage
                  id="component.pageRenderer.taskPage.button.refreshApproval"
                  defaultMessage="刷新审批状态"
                />
              </Button>
            ) : null}
            {approvalId ? (
              <Button
                onClick={() =>
                  history.push(`/approvals?approvalId=${encodeURIComponent(approvalId)}`)
                }
              >
                <FormattedMessage
                  id="component.pageRenderer.taskPage.button.goToApprovals"
                  defaultMessage="前往审批中心"
                />
              </Button>
            ) : null}
            {!approvalId ? (
              <Button onClick={() => history.push('/ops/jobs')}>
                <FormattedMessage
                  id="component.pageRenderer.taskPage.button.goToTasks"
                  defaultMessage="前往任务中心"
                />
              </Button>
            ) : null}
          </Space>
        </Space>
      </Card>
    );
  };

  // Render the event timeline
  const renderTimeline = () => {
    if (!taskStatus?.events || taskStatus.events.length === 0) {
      return null;
    }

    return (
      <Card
        title={intl.formatMessage({
          id: 'component.pageRenderer.taskPage.events.title',
          defaultMessage: '任务事件',
        })}
        style={{ marginTop: 16 }}
      >
        <Timeline
          items={taskStatus.events.map((event) => ({
            color: event.type === 'error' ? 'red' : event.type === 'warning' ? 'orange' : 'blue',
            children: (
              <div>
                <Text type="secondary">{formatDateTime(event.timestamp)}</Text>
                <br />
                <Text>{event.message}</Text>
                {event.data ? (
                  <div style={{ marginTop: 8 }}>{renderJSONValueSummary(event.data)}</div>
                ) : null}
              </div>
            ),
          }))}
        />
      </Card>
    );
  };

  // Render the result
  const renderResult = () => {
    if (!taskStatus?.result) {
      return null;
    }

    return (
      <Card
        title={intl.formatMessage({
          id: 'component.pageRenderer.taskPage.result.title',
          defaultMessage: '任务结果',
        })}
        style={{ marginTop: 16 }}
      >
        <ResultViewRenderer
          data={taskStatus.result}
          resultView={spec.resultView}
          emptyTitle={intl.formatMessage({
            id: 'component.pageRenderer.taskPage.result.viewMissing',
            defaultMessage: '任务结果视图未配置',
          })}
        />
      </Card>
    );
  };

  return (
    <div>
      {/* Form */}
      <Card
        title={
          title ||
          intl.formatMessage({
            id: 'component.pageRenderer.taskPage.form.title',
            defaultMessage: '提交任务',
          })
        }
      >
        <SchemaFormRenderer
          spec={spec.form}
          onFinish={handleSubmit}
          disabled={loading || preview}
        />
      </Card>

      {/* D1: multi-stage status feedback stage bar. The task page's
       * failure/cancel happens in the execute stage (submit already
       * succeeded), so it uses the executeError terminal state rather than a
       * submit error; completed lands as execution-complete (resultKind
       * sync); running/pending stays in-flight; same source as the task
       * status card. */}
      <OperationStageBar
        input={{
          loading,
          hasError: false,
          resultKind: taskStatus ? (taskStatus.status === 'completed' ? 'sync' : 'task') : null,
          approvalStatus: null,
          continuationKind: null,
          executeError:
            taskStatus?.status === 'failed' || taskStatus?.status === 'cancelled' || undefined,
        }}
      />

      {/* Task progress */}
      {renderTaskProgress()}

      {/* Event timeline */}
      {spec.taskView.showTimeline && spec.taskView.showEvents && renderTimeline()}

      {/* Task result */}
      {taskStatus?.status === 'completed' && renderResult()}
    </div>
  );
};

export default TaskPageRenderer;

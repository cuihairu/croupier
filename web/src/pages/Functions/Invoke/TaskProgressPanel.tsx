/**
 * F11: the embedded async-task progress panel.
 *
 * After an async call gets a taskId it polls the task details (/api/v1/tasks/:id, including the final result),
 * showing the state machine + errors; cancellation stays available before the final state. The result goes back to the
 * workbench for rendering via onCompleted (plugging into F10's structured result view).
 */

import React, { useEffect, useRef, useState } from 'react';
import { Alert, Button, Space, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import { cancelTask, fetchTaskResult } from '@/services/api/functions';
import type { JSONValue } from '@/types/dashboard';

const POLL_INTERVAL_MS = 2000;

const TERMINAL_STATUSES = new Set(['succeeded', 'failed', 'cancelled', 'timed_out', 'unknown']);

/** Two-field mode: the Map's key is the task status enum contract; label copy resolves by locale */
const STATUS_META: Record<string, { id: string; defaultMessage: string; color: string }> = {
  queued: {
    id: 'pages.functionsInvoke.taskPanel.status.queued',
    defaultMessage: '排队中',
    color: 'default',
  },
  dispatching: {
    id: 'pages.functionsInvoke.taskPanel.status.dispatching',
    defaultMessage: '派发中',
    color: 'processing',
  },
  running: {
    id: 'pages.functionsInvoke.taskPanel.status.running',
    defaultMessage: '执行中',
    color: 'processing',
  },
  succeeded: {
    id: 'pages.functionsInvoke.taskPanel.status.succeeded',
    defaultMessage: '已完成',
    color: 'success',
  },
  failed: {
    id: 'pages.functionsInvoke.taskPanel.status.failed',
    defaultMessage: '失败',
    color: 'error',
  },
  cancel_requested: {
    id: 'pages.functionsInvoke.taskPanel.status.cancelRequested',
    defaultMessage: '取消中',
    color: 'warning',
  },
  cancelled: {
    id: 'pages.functionsInvoke.taskPanel.status.cancelled',
    defaultMessage: '已取消',
    color: 'default',
  },
  timed_out: {
    id: 'pages.functionsInvoke.taskPanel.status.timedOut',
    defaultMessage: '已超时',
    color: 'error',
  },
  // ARCH-014 D3: after the agent session is lost the task settles to unknown -- the execution outcome is undetermined.
  unknown: {
    id: 'pages.functionsInvoke.taskPanel.status.unknown',
    defaultMessage: '结果未知',
    color: 'warning',
  },
};

export interface TaskProgressPanelProps {
  taskId: string;
  /** Called when the task reaches succeeded (carrying the final result) so the workbench can render it */
  onCompleted?: (result: JSONValue | undefined) => void;
}

const { Text } = Typography;

export default function TaskProgressPanel({ taskId, onCompleted }: TaskProgressPanelProps) {
  const intl = useIntl();
  const [status, setStatus] = useState<string>('');
  const [error, setError] = useState<string>('');
  const [cancelling, setCancelling] = useState(false);
  const [refreshTick, setRefreshTick] = useState(0);
  const completedRef = useRef(false);
  const onCompletedRef = useRef(onCompleted);
  onCompletedRef.current = onCompleted;

  useEffect(() => {
    completedRef.current = false;
    setStatus('');
    setError('');
    setRefreshTick(0);
  }, [taskId]);

  useEffect(() => {
    if (!taskId) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const poll = async () => {
      try {
        const { state, payload, error: taskError } = await fetchTaskResult(taskId);
        if (cancelled) return;
        const next = typeof state === 'string' ? state : '';
        setStatus(next);
        setError(typeof taskError === 'string' ? taskError : '');
        if (next === 'succeeded' && !completedRef.current) {
          completedRef.current = true;
          onCompletedRef.current?.(payload);
          return;
        }
        if (TERMINAL_STATUSES.has(next)) return;
      } catch {
        // A single poll failure does not interrupt (network jitter/permissions); the next round continues
      }
      if (!cancelled) {
        timer = setTimeout(poll, POLL_INTERVAL_MS);
      }
    };
    poll();

    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
    };
  }, [taskId, refreshTick]);

  const terminal = TERMINAL_STATUSES.has(status);
  const meta = STATUS_META[status];
  // An unknown state passes the raw state string through; an empty state (before the first query) shows "querying"
  const statusLabel = meta
    ? intl.formatMessage(meta)
    : status ||
      intl.formatMessage({
        id: 'pages.functionsInvoke.taskPanel.status.querying',
        defaultMessage: '查询中',
      });

  const handleCancel = async () => {
    setCancelling(true);
    try {
      await cancelTask(taskId);
    } catch {
      // On cancel failure the panel keeps its state; the user can retry or wait for the final state
    } finally {
      setCancelling(false);
    }
  };

  return (
    <div data-testid="task-progress-panel">
      <Space wrap>
        <Text strong>
          <FormattedMessage id="pages.functionsInvoke.taskPanel.label.task" defaultMessage="任务" />
        </Text>
        <Text code copyable={{ text: taskId }}>
          {taskId}
        </Text>
        <Tag color={meta?.color ?? 'default'} data-testid="task-status">
          {statusLabel}
        </Tag>
        {!terminal ? (
          <>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              onClick={() => setRefreshTick((tick) => tick + 1)}
            >
              <FormattedMessage
                id="pages.functionsInvoke.taskPanel.button.refresh"
                defaultMessage="刷新"
              />
            </Button>
            <Button
              size="small"
              danger
              loading={cancelling}
              disabled={status === 'cancel_requested'}
              onClick={handleCancel}
              data-testid="task-cancel"
            >
              <FormattedMessage
                id="pages.functionsInvoke.taskPanel.button.cancel"
                defaultMessage="取消任务"
              />
            </Button>
          </>
        ) : null}
      </Space>
      {status === 'failed' && error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.functionsInvoke.taskPanel.alert.failed',
            defaultMessage: '任务执行失败',
          })}
          description={error}
          style={{ marginTop: 8 }}
        />
      ) : null}
      {status === 'timed_out' ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.functionsInvoke.taskPanel.alert.timedOut',
            defaultMessage: '任务已超时',
          })}
          style={{ marginTop: 8 }}
        />
      ) : null}
    </div>
  );
}

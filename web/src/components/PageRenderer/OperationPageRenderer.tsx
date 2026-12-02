import { localizedText } from '@/utils/localizedText';
/**
 * OperationPageRenderer - Operation page renderer
 *
 * Renders a standalone operation page, including:
 * - Form input
 * - Confirmation dialog
 * - Result display
 *
 * @module components/PageRenderer/OperationPageRenderer
 */

import React, { useState, useCallback, useRef } from 'react';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { App, Card, Button, Modal, Progress, Result, Alert, Space, Tag, Typography } from 'antd';
import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ExclamationCircleOutlined,
  SyncOutlined,
} from '@ant-design/icons';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import ResultViewRenderer from './ResultViewRenderer';
import ExecutorUnboundAlert, { EXECUTOR_UNBOUND_CODE } from './ExecutorUnboundAlert';
import OperationStageBar from './OperationStageBar';
import { describeConfirmEntries } from './confirmContent';
import { renderConfirmEntries } from './compositeRuntime';
import { getStatusColor, getStatusIcon } from './TaskPageRenderer';
import { describeExecFailure } from './execFeedback';
import { extractApiErrorCode, isResultUnknownError } from '@/utils/apiError';
import type {
  OperationPageSpec,
  PageFunctionBinding,
  PageExecuteFn,
  PageExecutionResult,
  ApprovalStatusResult,
  TaskStatusResult,
  FormValues,
} from '@/types/dashboard';

// ---------------------------------------------------------------------------
// Props
// ---------------------------------------------------------------------------

export interface OperationPageRendererProps {
  /** Operation page spec */
  spec: OperationPageSpec;
  /** Page bindings */
  bindings: PageFunctionBinding[];
  /** Execute a bound function */
  onExecute: PageExecuteFn;
  /** Preview mode only shows the page structure; real function execution is forbidden */
  preview?: boolean;
  /** Query approval status */
  onQueryApprovalStatus?: (approvalId: string) => Promise<ApprovalStatusResult>;
  /** Query async task status so the task result panel can query progress directly (no task-center routing; closed loop inside the operation page) */
  onQueryTaskStatus?: (taskId: string) => Promise<TaskStatusResult>;
  /** Page title */
  title?: string;
}

const OperationPageRenderer: React.FC<OperationPageRendererProps> = ({
  spec,
  bindings,
  onExecute,
  preview = false,
  onQueryApprovalStatus,
  onQueryTaskStatus,
  title,
}) => {
  const { message } = App.useApp();
  const intl = useIntl();
  // Under the test mock, useIntl returns a new reference on every render;
  // putting it directly into useCallback dependencies would rebuild the
  // callback chain on every render. Forwarding through a ref keeps callback
  // dependencies stable while still reading the latest instance at execution
  // time.
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<PageExecutionResult | null>(null);
  const [approvalStatus, setApprovalStatus] = useState<ApprovalStatusResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  // T8: stable error codes (executor_unbound etc.) drive structured
  // empty-state branches
  const [errorCode, setErrorCode] = useState<string>('');
  // D4: timeout/network interruption means an unknown outcome (the request
  // may already have executed server-side); do not present it as "failed"
  const [errorUnknown, setErrorUnknown] = useState(false);
  // Structured reasons such as insufficient permissions (collapsed
  // server-side details, no per-field detail)
  const [errorReason, setErrorReason] = useState<string | undefined>(undefined);
  // D4: the task result panel can query execution status directly (no
  // task-center routing; closed loop inside the operation page)
  const [taskStatus, setTaskStatus] = useState<TaskStatusResult | null>(null);
  const [taskStatusLoading, setTaskStatusLoading] = useState(false);
  const [confirmVisible, setConfirmVisible] = useState(false);
  const [pendingValues, setPendingValues] = useState<FormValues | null>(null);

  // Find the main binding
  const mainBinding = bindings.find((b) => b.usage === 'action');
  const requiresConfirm = Boolean(spec.confirm || mainBinding?.execution.requireConfirm);

  // Handle form submission
  const handleSubmit = useCallback(
    async (values: FormValues) => {
      if (!mainBinding) {
        message.error(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.error.missingBinding',
            defaultMessage: '未配置操作绑定',
          }),
        );
        return;
      }
      if (preview) {
        message.info(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.preview.blocked',
            defaultMessage: '预览模式不执行操作',
          }),
        );
        return;
      }

      // If confirmation is required
      if (requiresConfirm) {
        setPendingValues(values);
        setConfirmVisible(true);
        return;
      }

      // Execute directly
      setLoading(true);
      setError(null);
      setErrorCode('');
      setErrorUnknown(false);
      setErrorReason(undefined);
      setResult(null);
      setApprovalStatus(null);
      setTaskStatus(null);

      try {
        const response = await onExecute(mainBinding.id, { form: values });
        setResult(response);

        if (response.kind === 'approval') {
          message.info(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.submittedApproval',
              defaultMessage: '操作已提交审批',
            }),
          );
        } else if (response.kind === 'task') {
          message.success(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.taskSubmitted',
              defaultMessage: '任务已提交',
            }),
          );
        } else if (response.replayed) {
          // D4: idempotent replay — the result comes from the server-side
          // persisted record; explicitly tell the user nothing was
          // re-executed
          message.success(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.replayed',
              defaultMessage: '操作已在先前提交过，本次返回服务端记录的结果（未重复执行）',
            }),
          );
        } else if (spec.resultView?.successMessage) {
          message.success(
            localizedText(
              spec.resultView.successMessage,
              'zh-CN',
              intlRef.current.formatMessage({
                id: 'component.pageRenderer.operationPage.message.success',
                defaultMessage: '操作成功',
              }),
            ),
          );
        } else {
          message.success(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.success',
              defaultMessage: '操作成功',
            }),
          );
        }
      } catch (err) {
        const msg =
          err instanceof Error
            ? err.message
            : intlRef.current.formatMessage({
                id: 'component.pageRenderer.operationPage.message.failed',
                defaultMessage: '操作失败',
              });
        setError(msg);
        setErrorCode(extractApiErrorCode(err));
        setErrorReason(describeExecFailure(err).reason);
        // D4: timeout/network interruption means an unknown outcome; the
        // toast uses warning wording instead of "operation failed"
        const unknown = isResultUnknownError(err);
        setErrorUnknown(unknown);

        if (unknown) {
          message.warning(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.unknownOutcome',
              defaultMessage: '操作结果未知',
            }),
          );
        } else if (spec.resultView?.errorMessage) {
          message.error(
            localizedText(
              spec.resultView.errorMessage,
              'zh-CN',
              intlRef.current.formatMessage({
                id: 'component.pageRenderer.operationPage.message.failed',
                defaultMessage: '操作失败',
              }),
            ),
          );
        } else {
          message.error(
            intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.failed',
              defaultMessage: '操作失败',
            }),
          );
        }
      } finally {
        setLoading(false);
      }
    },
    [message, mainBinding, requiresConfirm, spec.resultView, onExecute, preview],
  );

  // Handle execute-after-confirm
  const handleConfirm = useCallback(async () => {
    if (!mainBinding || !pendingValues) {
      return;
    }
    if (preview) {
      message.info(
        intlRef.current.formatMessage({
          id: 'component.pageRenderer.operationPage.preview.blocked',
          defaultMessage: '预览模式不执行操作',
        }),
      );
      return;
    }

    // Close confirm dialog and clear pending only on success; on failure,
    // keep dialog open and values so user can review and retry.
    setConfirmVisible(false);
    setLoading(true);
    setError(null);
    setErrorCode('');
    setErrorUnknown(false);
    setErrorReason(undefined);
    setResult(null);
    setApprovalStatus(null);
    setTaskStatus(null);

    try {
      const response = await onExecute(mainBinding.id, { form: pendingValues });
      setResult(response);
      setPendingValues(null);
      if (response.kind === 'approval') {
        message.info(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.message.submittedApproval',
            defaultMessage: '操作已提交审批',
          }),
        );
      } else if (response.kind === 'task') {
        message.success(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.message.taskSubmitted',
            defaultMessage: '任务已提交',
          }),
        );
      } else if (response.replayed) {
        // D4: idempotent replay — the confirm path mirrors direct execution
        // and swaps in the replay success copy
        message.success(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.message.replayed',
            defaultMessage: '操作已在先前提交过，本次返回服务端记录的结果（未重复执行）',
          }),
        );
      } else {
        message.success(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.message.success',
            defaultMessage: '操作成功',
          }),
        );
      }
    } catch (err) {
      const msg =
        err instanceof Error
          ? err.message
          : intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.message.failed',
              defaultMessage: '操作失败',
            });
      setError(msg);
      setErrorCode(extractApiErrorCode(err));
      setErrorReason(describeExecFailure(err).reason);
      // D4: timeout/network interruption means an unknown outcome; the
      // toast uses warning wording instead of "operation failed"
      const unknown = isResultUnknownError(err);
      setErrorUnknown(unknown);
      // Re-open confirm dialog on failure so user can retry
      setConfirmVisible(true);
      if (unknown) {
        message.warning(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.message.unknownOutcome',
            defaultMessage: '操作结果未知',
          }),
        );
      } else {
        message.error(
          intlRef.current.formatMessage({
            id: 'component.pageRenderer.operationPage.message.failed',
            defaultMessage: '操作失败',
          }),
        );
      }
    } finally {
      setLoading(false);
    }
  }, [message, mainBinding, pendingValues, onExecute, preview]);

  // Reset
  const handleReset = useCallback(() => {
    setResult(null);
    setApprovalStatus(null);
    setError(null);
    setErrorCode('');
    setErrorUnknown(false);
    setErrorReason(undefined);
    setTaskStatus(null);
  }, []);

  const refreshApproval = useCallback(async () => {
    const approvalId = result?.approvalId;
    if (!approvalId || !onQueryApprovalStatus) {
      return;
    }
    try {
      setApprovalStatus(await onQueryApprovalStatus(approvalId));
    } catch (err) {
      const msg =
        err instanceof Error
          ? err.message
          : intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.approval.queryFailed',
              defaultMessage: '审批状态查询失败',
            });
      message.error(msg);
    }
  }, [message, onQueryApprovalStatus, result?.approvalId]);

  // D4: the task result panel's "query execution status" — no task-center
  // routing; progress is queried in a closed loop inside the operation page
  const refreshTaskStatus = useCallback(async () => {
    const taskId = result?.taskId || result?.requestId;
    if (!taskId || !onQueryTaskStatus) {
      return;
    }
    setTaskStatusLoading(true);
    try {
      setTaskStatus(await onQueryTaskStatus(taskId));
    } catch (err) {
      const msg =
        err instanceof Error
          ? err.message
          : intlRef.current.formatMessage({
              id: 'component.pageRenderer.operationPage.task.queryFailed',
              defaultMessage: '任务状态查询失败',
            });
      message.error(msg);
    } finally {
      setTaskStatusLoading(false);
    }
  }, [message, onQueryTaskStatus, result?.taskId, result?.requestId]);

  const renderApprovedContinuation = () => {
    if (!approvalStatus || approvalStatus.status !== 'approved' || !approvalStatus.continuation) {
      return null;
    }
    if (approvalStatus.resultKind === 'task' && approvalStatus.taskId) {
      return (
        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({
            id: 'component.pageRenderer.operationPage.approval.taskStarted',
            defaultMessage: '审批已通过，任务已启动',
          })}
          description={<Typography.Text code>{approvalStatus.taskId}</Typography.Text>}
        />
      );
    }
    if (approvalStatus.resultKind === 'sync') {
      return (
        <ResultViewRenderer
          data={approvalStatus.result}
          resultView={spec.resultView}
          emptyTitle={intl.formatMessage({
            id: 'component.pageRenderer.operationPage.approval.resultViewMissing',
            defaultMessage: '审批后执行结果视图未配置',
          })}
        />
      );
    }
    return null;
  };

  // Multi-stage feedback (D1 status feedback): derived from the same source
  // as the result card and prepended at its top for quick scanning. Before
  // the approval status is queried it is presented as in-flight; the
  // continuation kind only matters after approval passes.
  const stageInput = {
    loading,
    // D4: an unknown outcome (timeout/network interruption) is not "failed";
    // the stage bar does not fall into submit error
    hasError: !!error && !errorUnknown,
    resultKind: result?.kind ?? null,
    approvalStatus: approvalStatus?.status ?? null,
    continuationKind: approvalStatus?.continuation ? (approvalStatus.resultKind ?? null) : null,
    // D4: once the task path reaches a terminal state the stage bar closes
    // out with the task status (completed -> done; failed/cancelled -> error)
    taskStatus: taskStatus?.status ?? null,
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16, maxWidth: 880 }}>
      {/* Form */}
      <Card
        title={
          title ||
          intl.formatMessage({
            id: 'component.pageRenderer.operationPage.form.title',
            defaultMessage: '执行操作',
          })
        }
      >
        <SchemaFormRenderer
          spec={spec.form}
          onFinish={handleSubmit}
          disabled={loading || preview}
        />
        {(result || error) && (
          <Button style={{ marginTop: 16 }} onClick={handleReset}>
            <FormattedMessage
              id="component.pageRenderer.operationPage.button.resetResult"
              defaultMessage="重置结果"
            />
          </Button>
        )}
      </Card>

      {/* Confirmation dialog */}
      {requiresConfirm && (
        <Modal
          title={localizedText(
            spec.confirm?.title,
            'zh-CN',
            intl.formatMessage({
              id: 'component.pageRenderer.operationPage.confirm.title',
              defaultMessage: '确认操作',
            }),
          )}
          open={confirmVisible}
          onOk={handleConfirm}
          onCancel={() => {
            setConfirmVisible(false);
            setPendingValues(null);
          }}
          okText={localizedText(
            spec.confirm?.confirmText,
            'zh-CN',
            intl.formatMessage({
              id: 'component.pageRenderer.operationPage.confirm.ok',
              defaultMessage: '确定',
            }),
          )}
          cancelText={localizedText(
            spec.confirm?.cancelText,
            'zh-CN',
            intl.formatMessage({
              id: 'component.pageRenderer.operationPage.confirm.cancel',
              defaultMessage: '取消',
            }),
          )}
          confirmLoading={loading}
        >
          {spec.confirm?.description && (
            <p>{localizedText(spec.confirm.description, 'zh-CN', '')}</p>
          )}
          {pendingValues && (
            <div style={{ marginTop: 12 }}>
              {/* D2: confirm content renders field titles/enum copy/units/
                  semantic emphasis, not the raw field keys */}
              {renderConfirmEntries(describeConfirmEntries(spec.form, pendingValues))}
            </div>
          )}
        </Modal>
      )}

      {/* Result display */}
      {(result || error) && (
        <Card
          title={intl.formatMessage({
            id: 'component.pageRenderer.operationPage.result.title',
            defaultMessage: '执行结果',
          })}
        >
          <OperationStageBar input={stageInput} />
          {error ? (
            // T8: an unbound block renders the structured empty state plus an
            // unbind entry (no fake-data fallback)
            errorCode === EXECUTOR_UNBOUND_CODE ? (
              <ExecutorUnboundAlert functionId={mainBinding?.functionId} />
            ) : errorUnknown ? (
              // D4: timeout/network interruption — the request may already
              // have executed server-side and the outcome is unknown; do not
              // prompt blind re-submission as "failed"; only retry safely via
              // the idempotency key.
              <Result
                status="warning"
                title={intl.formatMessage({
                  id: 'component.pageRenderer.operationPage.message.unknownOutcome',
                  defaultMessage: '操作结果未知',
                })}
                subTitle={error}
                icon={<ExclamationCircleOutlined />}
                extra={
                  <Alert
                    type="warning"
                    showIcon
                    title={intl.formatMessage({
                      id: 'component.pageRenderer.operationPage.message.unknownOutcomeHint',
                      defaultMessage:
                        '请求可能已在服务端执行，请勿盲目重复提交；可在服务端幂等保证下安全重试，或稍后查询执行状态。',
                    })}
                  />
                }
              />
            ) : (
              <Result
                status="error"
                title={intl.formatMessage({
                  id: 'component.pageRenderer.operationPage.message.failed',
                  defaultMessage: '操作失败',
                })}
                subTitle={error}
                icon={<CloseCircleOutlined />}
                children={
                  errorReason ? (
                    <Typography.Text type="danger">{errorReason}</Typography.Text>
                  ) : null
                }
              />
            )
          ) : result?.kind === 'approval' ? (
            <Result
              status="info"
              title={intl.formatMessage({
                id: 'component.pageRenderer.operationPage.approval.pendingTitle',
                defaultMessage: '等待审批',
              })}
              subTitle={intl.formatMessage({
                id: 'component.pageRenderer.operationPage.approval.pendingSubtitle',
                defaultMessage: '审批通过后才会继续执行，请在审批中心查看状态。',
              })}
              icon={<ClockCircleOutlined />}
              extra={
                <Space orientation="vertical">
                  <Alert
                    type="info"
                    showIcon
                    title={intl.formatMessage({
                      id: 'component.pageRenderer.operationPage.approval.incompleteTitle',
                      defaultMessage: '操作尚未完成',
                    })}
                    description={intl.formatMessage({
                      id: 'component.pageRenderer.operationPage.approval.incompleteDescription',
                      defaultMessage: '当前返回的是 approvalId，不代表业务执行成功。',
                    })}
                  />
                  <Typography.Text code>{result.approvalId || result.requestId}</Typography.Text>
                  {approvalStatus ? (
                    <>
                      <Alert
                        type={
                          approvalStatus.status === 'rejected'
                            ? 'error'
                            : approvalStatus.status === 'approved'
                              ? 'success'
                              : 'info'
                        }
                        showIcon
                        title={intl.formatMessage(
                          {
                            id: 'component.pageRenderer.operationPage.approval.statusLabel',
                            defaultMessage: `审批状态：${approvalStatus.status}`,
                          },
                          { status: approvalStatus.status },
                        )}
                        description={approvalStatus.reason || approvalStatus.updatedAt || undefined}
                      />
                      {renderApprovedContinuation()}
                    </>
                  ) : null}
                  {result.approvalId && onQueryApprovalStatus ? (
                    <Button onClick={refreshApproval}>
                      <FormattedMessage
                        id="component.pageRenderer.operationPage.button.refreshApproval"
                        defaultMessage="刷新审批状态"
                      />
                    </Button>
                  ) : null}
                  <Button
                    onClick={() =>
                      history.push(
                        result.approvalId
                          ? `/approvals?approvalId=${encodeURIComponent(result.approvalId)}`
                          : '/approvals',
                      )
                    }
                  >
                    <FormattedMessage
                      id="component.pageRenderer.operationPage.button.goToApprovals"
                      defaultMessage="前往审批中心"
                    />
                  </Button>
                </Space>
              }
            />
          ) : result?.kind === 'task' ? (
            <Result
              status="info"
              title={intl.formatMessage({
                id: 'component.pageRenderer.operationPage.message.taskSubmitted',
                defaultMessage: '任务已提交',
              })}
              subTitle={intl.formatMessage({
                id: 'component.pageRenderer.operationPage.task.runningSubtitle',
                defaultMessage: '异步任务仍在执行，请在任务中心或任务页面查看进度。',
              })}
              icon={<SyncOutlined spin />}
              extra={
                <Space orientation="vertical">
                  <Typography.Text code>{result.taskId || result.requestId}</Typography.Text>
                  {/* D4: once the task status is queried, show it inside the
                      panel (no task-center routing; closed loop inside the
                      operation page) */}
                  {taskStatus && (
                    <Space orientation="vertical" size={4}>
                      <Tag
                        color={getStatusColor(taskStatus.status)}
                        icon={getStatusIcon(taskStatus.status)}
                      >
                        {taskStatus.status.toUpperCase()}
                      </Tag>
                      {taskStatus.progress !== undefined && (
                        <Progress
                          percent={taskStatus.progress}
                          status={
                            taskStatus.status === 'failed' || taskStatus.status === 'cancelled'
                              ? 'exception'
                              : taskStatus.status === 'completed'
                                ? 'success'
                                : // D3: the unknown soft-terminal state (outcome unknown) is not
                                  // in-flight; render the progress bar statically
                                  taskStatus.status === 'unknown'
                                  ? 'normal'
                                  : 'active'
                          }
                        />
                      )}
                      {taskStatus.message && (
                        <Alert type="info" showIcon title={taskStatus.message} />
                      )}
                      {taskStatus.error && <Alert type="error" showIcon title={taskStatus.error} />}
                    </Space>
                  )}
                  {onQueryTaskStatus && (
                    <Button onClick={refreshTaskStatus} loading={taskStatusLoading}>
                      <FormattedMessage
                        id="component.pageRenderer.operationPage.button.queryTaskStatus"
                        defaultMessage="查询执行状态"
                      />
                    </Button>
                  )}
                  <Button
                    type="link"
                    style={{ padding: 0 }}
                    onClick={() => history.push('/ops/jobs')}
                  >
                    <FormattedMessage
                      id="component.pageRenderer.operationPage.button.goToTaskCenter"
                      defaultMessage="前往任务中心"
                    />
                  </Button>
                </Space>
              }
            />
          ) : (
            <Result
              status="success"
              title={intl.formatMessage(
                result?.replayed
                  ? {
                      id: 'component.pageRenderer.operationPage.message.replayed',
                      defaultMessage: '操作已在先前提交过，本次返回服务端记录的结果（未重复执行）',
                    }
                  : {
                      id: 'component.pageRenderer.operationPage.message.success',
                      defaultMessage: '操作成功',
                    },
              )}
              icon={<CheckCircleOutlined />}
              extra={
                <ResultViewRenderer
                  data={result?.data}
                  resultView={spec.resultView}
                  emptyTitle={intl.formatMessage({
                    id: 'component.pageRenderer.operationPage.result.viewMissing',
                    defaultMessage: '操作结果视图未配置',
                  })}
                />
              }
            />
          )}
        </Card>
      )}
    </div>
  );
};

export default OperationPageRenderer;

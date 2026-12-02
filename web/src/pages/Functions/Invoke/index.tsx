/** Function invoke workbench: orchestrates state and invocation; display logic is carried by child components. */
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { PageContainer } from '@ant-design/pro-components';
import { Alert, App, Button, Card, Col, Row, Select, Space, Tabs, Tag, Typography } from 'antd';
import { HistoryOutlined, ReloadOutlined, SendOutlined } from '@ant-design/icons';
import { FormattedMessage, getLocale, history, useIntl, useLocation } from '@umijs/max';
import {
  projectSubmitValues,
  type SchemaFormRendererHandle,
} from '@/components/SchemaFormRenderer';
import {
  invokeFunction,
  listDescriptors,
  type FunctionDescriptor,
  type InvokeFunctionOptions,
} from '@/services/api';
import { extractErrorDetails, extractErrorMessage } from '@/utils/errors';
import {
  deriveFormDefaults,
  deriveSchemaDefaults,
  parseInputSchema,
  type JSONSchemaType,
} from '@/utils/json';
import { primarySchemaType } from '@/utils/schemaDialect';
import { derivePresentationSpec } from '@/utils/schemaHints';
import { isScopeReady, subscribeScope } from '@/stores/scope';
import { queryApprovalStatus } from '@/services/console';
import type { ApiErrorDetail } from '@/utils/errors';
import type { FormValues, JSONSchema, JSONValue } from '@/types/dashboard';
import ExecutionOptions from './ExecutionOptions';
import InvocationResponse from './InvocationResponse';
import TaskProgressPanel from './TaskProgressPanel';
import RequestBodyEditor from './RequestBodyEditor';
import RequestHistory from './RequestHistory';
import ServerHistoryPanel from './ServerHistory';
import { startApprovalPolling } from './approvalPolling';
import type { FormSchemaState, RequestHistoryItem } from './types';
import { localizedText } from '@/utils/localizedText';

const { Text } = Typography;
const HISTORY_KEY = 'croupier.function-invoke.history.v1';
const EMPTY_FORM_STATE: FormSchemaState = { status: 'idle' };
const APPROVAL_POLL_INTERVAL_MS = 10000;

/** Approval-in-progress state (A4): when invoke returns approvalRequired, poll until a terminal state is reached.
 *  The terminal state carries the server-side auto-continuation facts (continuation/resultKind/taskId/result). */
type PendingApproval = {
  approvalId: string;
  functionId: string;
  status: 'pending' | 'approved' | 'rejected' | 'expired';
  reason?: string;
  continuation?: boolean;
  resultKind?: 'sync' | 'task';
  taskId?: string;
  result?: JSONValue;
};

function displayName(descriptor: FunctionDescriptor, locale: string) {
  return (
    localizedText(descriptor.displayName, locale, '') ||
    localizedText(descriptor.summary, locale, '') ||
    descriptor.id
  );
}

function resolveOutputSchema(descriptor: FunctionDescriptor): JSONSchema | null {
  const raw = descriptor.outputSchema;
  if (typeof raw === 'string') {
    return parseInputSchema(raw) as JSONSchema | null;
  }
  if (raw && typeof raw === 'object' && !Array.isArray(raw)) return raw as JSONSchema;
  return null;
}

function resolveSchema(descriptor: FunctionDescriptor): JSONSchemaType | null {
  for (const value of [descriptor.inputSchema, descriptor.schema, descriptor.params]) {
    if (typeof value === 'string') {
      const schema = parseInputSchema(value);
      if (schema) return schema;
    } else if (value && typeof value === 'object' && !Array.isArray(value))
      return value as JSONSchemaType;
  }
  return null;
}

function loadHistory(): RequestHistoryItem[] {
  try {
    const historyItems = JSON.parse(localStorage.getItem(HISTORY_KEY) || '[]');
    return Array.isArray(historyItems) ? historyItems.slice(0, 50) : [];
  } catch {
    return [];
  }
}

export default function FunctionInvokePage() {
  const { message } = App.useApp();
  const intl = useIntl();
  // Under test mocks, useIntl returns a new reference on every render; putting it directly into the
  // useCallback deps would rebuild refresh/execute every render, which then retrigger the useEffects
  // that depend on them (list loading, keyboard shortcuts) in an endless loop; forwarding through a ref
  // keeps the callback deps stable, while execution still reads the latest instance
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const locale = getLocale();
  const fid = new URLSearchParams(useLocation().search).get('fid') || '';
  const formRef = useRef<SchemaFormRendererHandle | null>(null);
  // Flag: true while restore() is setting state; useEffect([selected]) skips
  // resetting form values when this is set, avoiding the race where
  // history.push changes URL → selected changes → effect overwrites restore.
  const restoringRef = useRef(false);
  const [loading, setLoading] = useState(false);
  const [executing, setExecuting] = useState(false);
  const [descriptors, setDescriptors] = useState<FunctionDescriptor[]>([]);
  const [formState, setFormState] = useState<FormSchemaState>(EMPTY_FORM_STATE);
  const [formValues, setFormValues] = useState<FormValues>({});
  const [rawJson, setRawJson] = useState('{}');
  const [inputMode, setInputMode] = useState<'form' | 'json'>('json');
  const [route, setRoute] = useState<NonNullable<InvokeFunctionOptions['route']>>('lb');
  const [targetServiceId, setTargetServiceId] = useState('');
  const [hashKey, setHashKey] = useState('');
  const [asyncMode, setAsyncMode] = useState(false);
  const [response, setResponse] = useState<JSONValue>();
  const [traceId, setTraceId] = useState('');
  const [error, setError] = useState('');
  const [errorDetails, setErrorDetails] = useState<ApiErrorDetail[]>([]);
  const [activeTaskId, setActiveTaskId] = useState('');
  const [pendingApproval, setPendingApproval] = useState<PendingApproval | null>(null);
  const [duration, setDuration] = useState(0);
  const [historyItems, setHistoryItems] = useState<RequestHistoryItem[]>(loadHistory);
  const [showHistory, setShowHistory] = useState(false);
  const [scopeKey, setScopeKey] = useState('');
  const selected = useMemo(() => descriptors.find((item) => item.id === fid), [descriptors, fid]);

  // Subscribe to scope changes; reload the function list when the scope changes
  useEffect(() => {
    const off = subscribeScope((scope) => {
      setScopeKey(`${scope.gameId || ''}:${scope.env || ''}`);
    });
    return off;
  }, []);

  const refresh = useCallback(async () => {
    // Wait until the scope is ready before loading
    if (!isScopeReady()) return;
    setLoading(true);
    try {
      setDescriptors(await listDescriptors());
    } catch (err) {
      message.error(
        extractErrorMessage(
          err,
          intlRef.current.formatMessage({
            id: 'pages.functionsInvoke.error.loadFailed',
            defaultMessage: '加载函数列表失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [message]);
  useEffect(() => {
    refresh();
  }, [refresh, scopeKey]);
  useEffect(() => {
    // Skip reset when restore() is setting state (race condition guard)
    if (restoringRef.current) {
      restoringRef.current = false;
      return;
    }
    if (!selected) return setFormState(EMPTY_FORM_STATE);
    const schema = resolveSchema(selected);
    setFormState(
      schema
        ? { status: 'ready', spec: derivePresentationSpec(schema as JSONSchema) }
        : {
            status: 'unavailable',
            error: intlRef.current.formatMessage({
              id: 'pages.functionsInvoke.form.schemaUnavailable',
              defaultMessage: '该函数未声明输入 Schema；请使用原始 JSON 调用。',
            }),
          },
    );
    // SUI-018 default-value layer: form/JSON initial values contain only schema-declared defaults
    // (including nested declared defaults); examples, the first enum item, and type placeholders do not
    // enter the initial values automatically — an unfilled optional field stays absent (omitted at
    // submit time), and the full template is filled explicitly via "Fill examples" (fillExamples).
    // SUI-017: the seed for root arrays/scalars follows the root type ([], false, 0, declared null as-is).
    const defaults = deriveFormDefaults(schema);
    setFormValues(
      defaults && typeof defaults === 'object' && !Array.isArray(defaults)
        ? (defaults as FormValues)
        : {},
    );
    setRawJson(JSON.stringify(defaults, null, 2));
    if (primarySchemaType(schema as { type?: string | string[] }) !== 'object') {
      // When the root is not an object (array/scalar), the structured form cannot represent that value, so
      // switch back to JSON editing; form-mode submission also only accepts an object root (see execute).
      setInputMode('json');
    }
    setResponse(undefined);
    setError('');
    setErrorDetails([]);
    setActiveTaskId('');
    setPendingApproval(null);
  }, [selected]);
  useEffect(() => {
    try {
      localStorage.setItem(HISTORY_KEY, JSON.stringify(historyItems.slice(0, 50)));
    } catch {
      /* storage failure does not block invocation */
    }
  }, [historyItems]);

  const execute = useCallback(async () => {
    if (!selected) return;
    if (route === 'targeted' && !targetServiceId.trim()) {
      setError(
        intlRef.current.formatMessage({
          id: 'pages.functionsInvoke.validation.targetedServiceId',
          defaultMessage: '指定实例路由需要填写 service_id',
        }),
      );
      return;
    }
    if (route === 'hash' && !hashKey.trim()) {
      setError(
        intlRef.current.formatMessage({
          id: 'pages.functionsInvoke.validation.hashKey',
          defaultMessage: '哈希路由需要填写 hash key',
        }),
      );
      return;
    }
    let payload: JSONValue;
    try {
      // SUI-017: the structured form can only express an object root; payloads with root arrays/scalars
      // always come from the raw JSON editor text, keeping the round-trip type of []/false/0/null unchanged
      // through edit → collect → submit.
      const formEditable =
        formState.status === 'ready' &&
        primarySchemaType(formState.spec.jsonSchema as { type?: string | string[] }) === 'object';
      payload =
        inputMode === 'form' && formEditable
          ? (JSON.parse(
              JSON.stringify(
                formRef.current?.getSubmitValues() ||
                  projectSubmitValues(formValues, formState.spec),
              ),
            ) as JSONValue)
          : (JSON.parse(rawJson) as JSONValue);
      if (inputMode === 'form' && formEditable && !formRef.current?.validate())
        throw new Error(
          intlRef.current.formatMessage({
            id: 'pages.functionsInvoke.error.formValidation',
            defaultMessage: '表单校验失败',
          }),
        );
    } catch (err) {
      // AUD-030: do not surface the raw exception message — prefer the unified backend error body's message.
      const detail = extractErrorMessage(
        err,
        intlRef.current.formatMessage({
          id: 'app.request.error.default',
          defaultMessage: '请求失败',
        }),
      );
      setError(
        intlRef.current.formatMessage(
          {
            id: 'pages.functionsInvoke.error.invalidJson',
            defaultMessage: `请求体不是有效 JSON：${detail}`,
          },
          { detail },
        ),
      );
      return;
    }
    const options: InvokeFunctionOptions = {
      route,
      ...(route === 'targeted' && targetServiceId.trim()
        ? { targetServiceId: targetServiceId.trim() }
        : {}),
      ...(route === 'hash' && hashKey.trim() ? { hashKey: hashKey.trim() } : {}),
      ...(asyncMode ? { mode: 'async' } : {}),
    };
    setExecuting(true);
    setError('');
    setResponse(undefined);
    setTraceId('');
    setDuration(0);
    const startedAt = Date.now();
    try {
      const result = await invokeFunction(selected.id, payload, options);
      setTraceId(result?.traceId || '');
      // Approval flow: do not write a success history entry or show the result panel; enter polling while awaiting the approval verdict
      if (result.approvalRequired && result.approvalId) {
        setPendingApproval({
          approvalId: result.approvalId,
          functionId: selected.id,
          status: 'pending',
        });
        message.info(
          intlRef.current.formatMessage({
            id: 'pages.functionsInvoke.approval.submitted',
            defaultMessage: '该操作需要审批，已提交审批流程',
          }),
        );
        return;
      }
      setPendingApproval(null);
      const item: RequestHistoryItem = {
        id: `${startedAt}`,
        functionId: selected.id,
        timestamp: new Date().toISOString(),
        duration: Date.now() - startedAt,
        status: 'success',
        request: payload,
        options,
        response: (result.result ?? result) as JSONValue,
      };
      setDuration(item.duration);
      setResponse(item.response);
      setHistoryItems((items) => [item, ...items].slice(0, 50));
      if (asyncMode && result.taskId) {
        setActiveTaskId(result.taskId);
        message.success(
          intlRef.current.formatMessage(
            {
              id: 'pages.functionsInvoke.message.taskCreated',
              defaultMessage: `任务已创建：${result.taskId}`,
            },
            { taskId: result.taskId },
          ),
        );
      } else {
        message.success(
          intlRef.current.formatMessage({
            id: 'pages.functionsInvoke.message.success',
            defaultMessage: '调用成功',
          }),
        );
      }
    } catch (err) {
      const detail = extractErrorMessage(
        err,
        intlRef.current.formatMessage({
          id: 'pages.functionsInvoke.error.invokeFailed',
          defaultMessage: '调用失败',
        }),
      );
      const elapsed = Date.now() - startedAt;
      const item: RequestHistoryItem = {
        id: `${startedAt}`,
        functionId: selected.id,
        timestamp: new Date().toISOString(),
        duration: elapsed,
        status: 'error',
        request: payload,
        options,
        error: detail,
      };
      setDuration(elapsed);
      setError(detail);
      setErrorDetails(extractErrorDetails(err));
      setHistoryItems((items) => [item, ...items].slice(0, 50));
      message.error(detail);
    } finally {
      setExecuting(false);
    }
  }, [
    asyncMode,
    formState.status,
    formValues,
    hashKey,
    inputMode,
    message,
    rawJson,
    route,
    selected,
    targetServiceId,
  ]);
  useEffect(() => {
    const handler = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key === 'Enter') {
        event.preventDefault();
        execute();
      }
    };
    window.addEventListener('keydown', handler);
    return () => window.removeEventListener('keydown', handler);
  }, [execute]);

  // Approval polling: query once immediately while pending, then poll at the interval, stopping at a terminal state
  useEffect(() => {
    if (!pendingApproval || pendingApproval.status !== 'pending') return;
    return startApprovalPolling(
      pendingApproval.approvalId,
      (update) => {
        setPendingApproval((prev) =>
          prev
            ? {
                ...prev,
                status: update.status,
                reason: update.reason,
                continuation: update.continuation,
                resultKind: update.resultKind,
                taskId: update.taskId,
                result: update.result,
              }
            : prev,
        );
        if (update.status !== 'approved') return;
        // On approve the server already auto-continued with the original payload (continueApprovedFunction):
        // consume the continuation result directly rather than luring the user into "invoking again" —
        // replaying without an idempotency-key channel is a second real side effect (earlier polling that
        // dropped continuation/result created a double-execution risk).
        if (update.resultKind === 'task' && update.taskId) {
          setActiveTaskId(update.taskId);
        } else if (update.continuation && update.result !== undefined) {
          setResponse(update.result);
          setRawJson(JSON.stringify(update.result ?? null, null, 2));
        }
      },
      async (id) => queryApprovalStatus(id),
      APPROVAL_POLL_INTERVAL_MS,
    );
  }, [pendingApproval]);

  // SUI-018: "Fill examples" explicitly applies the template layer (default > example > first enum item > type placeholder)
  // to the form and JSON editor — examples and placeholders enter the request's initial values only when the user clicks the button.
  const fillExamples = () => {
    if (!selected) return;
    const schema = resolveSchema(selected);
    if (!schema) return;
    const template = deriveSchemaDefaults(schema);
    setFormValues(
      template && typeof template === 'object' && !Array.isArray(template)
        ? (template as FormValues)
        : {},
    );
    setRawJson(JSON.stringify(template, null, 2));
  };

  const restore = (item: RequestHistoryItem) => {
    restoringRef.current = true;
    // Reset flag after microtask in case selected doesn't change (same function)
    // so the flag doesn't leak into a future different-function switch.
    setTimeout(() => {
      restoringRef.current = false;
    }, 0);
    history.push(`/functions/invoke?fid=${encodeURIComponent(item.functionId)}`);
    setRawJson(JSON.stringify(item.request, null, 2));
    setInputMode('json');
    setRoute(item.options.route || 'lb');
    setTargetServiceId(item.options.targetServiceId || '');
    setHashKey(item.options.hashKey || '');
    setResponse(item.response);
    setError(item.error || '');
    setErrorDetails([]);
    setActiveTaskId('');
    setPendingApproval(null);
    setDuration(item.duration);
  };
  // Manual replay is allowed only when approved and the server did not auto-continue (no continuation,
  // no task/result); in already-continued scenarios the result panel/task panel is the exit — luring a
  // second side effect is forbidden.
  const approvedWithoutContinuation =
    pendingApproval?.status === 'approved' &&
    !pendingApproval.continuation &&
    pendingApproval.result === undefined &&
    !pendingApproval.taskId;
  const responseRaw = response === undefined ? '' : JSON.stringify(response, null, 2);
  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'pages.functionsInvoke.pageTitle',
        defaultMessage: '函数调用工作台',
      })}
      subTitle={intl.formatMessage({
        id: 'pages.functionsInvoke.pageSubtitle',
        defaultMessage: '构造请求、选择路由并直接查看真实执行结果',
      })}
      extra={[
        <Button key="refresh" icon={<ReloadOutlined />} onClick={refresh} loading={loading}>
          <FormattedMessage id="pages.functionsInvoke.button.refresh" defaultMessage="刷新函数" />
        </Button>,
        <Button
          key="history"
          icon={<HistoryOutlined />}
          onClick={() => setShowHistory((value) => !value)}
        >
          <FormattedMessage id="pages.functionsInvoke.button.history" defaultMessage="历史记录" />
        </Button>,
      ]}
    >
      <Row gutter={16}>
        <Col xs={24} xl={showHistory ? 17 : 24}>
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            <Card size="small" styles={{ body: { padding: 12 } }}>
              <Space.Compact style={{ width: '100%' }}>
                <Button style={{ width: 88 }} disabled>
                  POST
                </Button>
                <Select
                  showSearch
                  loading={loading}
                  // When fid is in the URL but not in the current scope's list (e.g. the list failed to load,
                  // or a cross-scope direct link), still show the original id — do not fall back to a
                  // placeholder and let the function "disappear" from the UI.
                  value={selected?.id || fid || undefined}
                  placeholder={intl.formatMessage({
                    id: 'pages.functionsInvoke.select.placeholder',
                    defaultMessage: '选择已注册函数',
                  })}
                  style={{ width: '100%' }}
                  optionFilterProp="label"
                  onChange={(id) => history.push(`/functions/invoke?fid=${encodeURIComponent(id)}`)}
                  options={
                    fid && !descriptors.some((item) => item.id === fid)
                      ? [
                          { value: fid, label: fid },
                          ...descriptors.map((item) => ({
                            value: item.id,
                            label: `${item.id}  ·  ${displayName(item, locale)}`,
                          })),
                        ]
                      : descriptors.map((item) => ({
                          value: item.id,
                          label: `${item.id}  ·  ${displayName(item, locale)}`,
                        }))
                  }
                />
                <Button
                  type="primary"
                  icon={<SendOutlined />}
                  loading={executing}
                  disabled={
                    !selected ||
                    (route === 'targeted' && !targetServiceId.trim()) ||
                    (route === 'hash' && !hashKey.trim())
                  }
                  onClick={execute}
                >
                  <FormattedMessage id="pages.functionsInvoke.button.send" defaultMessage="发送" />
                </Button>
              </Space.Compact>
              {selected ? (
                <Space wrap style={{ marginTop: 8 }}>
                  <Text strong>{displayName(selected, locale)}</Text>
                  {selected.resource ? <Tag color="blue">{selected.resource}</Tag> : null}
                  <Text type="secondary">{localizedText(selected.description, locale, '')}</Text>
                </Space>
              ) : !loading ? (
                <Alert
                  style={{ marginTop: 12 }}
                  type="info"
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.functionsInvoke.alert.selectFirst',
                    defaultMessage: '请选择一个已注册函数后再发送请求',
                  })}
                />
              ) : null}
            </Card>
            <Card
              size="small"
              title={intl.formatMessage({
                id: 'pages.functionsInvoke.card.executionOptions',
                defaultMessage: '执行选项',
              })}
            >
              <ExecutionOptions
                route={route}
                targetServiceId={targetServiceId}
                hashKey={hashKey}
                asyncMode={asyncMode}
                onRouteChange={setRoute}
                onTargetServiceIdChange={setTargetServiceId}
                onHashKeyChange={setHashKey}
                onAsyncModeChange={setAsyncMode}
              />
            </Card>
            <RequestBodyEditor
              mode={inputMode}
              rawJson={rawJson}
              formState={formState}
              formValues={formValues}
              formRef={formRef as React.RefObject<SchemaFormRendererHandle>}
              onModeChange={setInputMode}
              onFillExamples={fillExamples}
              onRawJsonChange={(json) => {
                setRawJson(json);
                // JSON → form write-back: when the input is a valid object, sync the form's initial values
                // so switching back to form mode shows the same thing; keep the old form values while the JSON is incomplete
                if (formState.status === 'ready') {
                  try {
                    const parsed: unknown = JSON.parse(json);
                    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
                      setFormValues(parsed as FormValues);
                    }
                  } catch {
                    /* ignore incomplete JSON */
                  }
                }
              }}
              onFormValuesChange={(values) => {
                setFormValues(values);
                setRawJson(JSON.stringify(values, null, 2));
              }}
              onFormat={() => {
                try {
                  setRawJson(JSON.stringify(JSON.parse(rawJson), null, 2));
                } catch {
                  message.error(
                    intl.formatMessage({
                      id: 'pages.functionsInvoke.error.invalidJsonShort',
                      defaultMessage: '请求体不是有效 JSON',
                    }),
                  );
                }
              }}
            />
            {pendingApproval ? (
              <Alert
                type={
                  pendingApproval.status === 'rejected'
                    ? 'error'
                    : pendingApproval.status === 'approved'
                      ? 'success'
                      : 'warning'
                }
                showIcon
                title={
                  pendingApproval.status === 'pending'
                    ? intl.formatMessage({
                        id: 'pages.functionsInvoke.approval.statusPending',
                        defaultMessage: '审批中：该操作需要审批通过后才会执行',
                      })
                    : pendingApproval.status === 'approved'
                      ? approvedWithoutContinuation
                        ? intl.formatMessage({
                            id: 'pages.functionsInvoke.approval.statusApproved',
                            defaultMessage: '审批已通过：未自动续跑，可重新发起调用',
                          })
                        : intl.formatMessage({
                            id: 'pages.functionsInvoke.approval.statusApprovedAuto',
                            defaultMessage: '审批已通过：服务端已按原请求自动续跑执行',
                          })
                      : pendingApproval.status === 'rejected'
                        ? pendingApproval.reason
                          ? intl.formatMessage(
                              {
                                id: 'pages.functionsInvoke.approval.statusRejectedReason',
                                defaultMessage: `审批已拒绝：${pendingApproval.reason}`,
                              },
                              { reason: pendingApproval.reason },
                            )
                          : intl.formatMessage({
                              id: 'pages.functionsInvoke.approval.statusRejected',
                              defaultMessage: '审批已拒绝',
                            })
                        : intl.formatMessage({
                            id: 'pages.functionsInvoke.approval.statusExpired',
                            defaultMessage: '审批已过期',
                          })
                }
                description={
                  <Space orientation="vertical" size={4}>
                    <Text type="secondary">
                      <FormattedMessage
                        id="pages.functionsInvoke.approval.ticketLabel"
                        defaultMessage={`审批单号：${pendingApproval.approvalId}（自动刷新中）`}
                        values={{ approvalId: pendingApproval.approvalId }}
                      />
                    </Text>
                    <Space size={8}>
                      <a
                        href={`/approvals?approvalId=${encodeURIComponent(pendingApproval.approvalId)}`}
                        target="_blank"
                        rel="noreferrer"
                      >
                        <FormattedMessage
                          id="pages.functionsInvoke.approval.viewCenter"
                          defaultMessage="前往审批中心查看"
                        />
                      </a>
                      {approvedWithoutContinuation && (
                        <Button size="small" type="primary" onClick={() => void execute()}>
                          <FormattedMessage
                            id="pages.functionsInvoke.button.reinvoke"
                            defaultMessage="重新调用"
                          />
                        </Button>
                      )}
                    </Space>
                  </Space>
                }
              />
            ) : null}
            {activeTaskId ? (
              <TaskProgressPanel
                taskId={activeTaskId}
                onCompleted={(result) => {
                  setResponse(result ?? undefined);
                  setRawJson(JSON.stringify(result ?? null, null, 2));
                }}
              />
            ) : null}
            <InvocationResponse
              responseRaw={responseRaw}
              error={error}
              errorDetails={errorDetails}
              response={response}
              outputSchema={selected ? resolveOutputSchema(selected) : null}
              duration={duration}
              traceId={traceId}
              onCopy={(value) =>
                navigator.clipboard.writeText(value).then(() =>
                  message.success(
                    intl.formatMessage({
                      id: 'pages.functionsInvoke.message.copied',
                      defaultMessage: '已复制',
                    }),
                  ),
                )
              }
            />
          </Space>
        </Col>
        {showHistory ? (
          <Col xs={24} xl={7}>
            <Card
              size="small"
              title={intl.formatMessage({
                id: 'pages.functionsInvoke.history.title',
                defaultMessage: '历史记录',
              })}
            >
              <Tabs
                items={[
                  {
                    key: 'local',
                    label: intl.formatMessage({
                      id: 'pages.functionsInvoke.history.localTab',
                      defaultMessage: '本地草稿',
                    }),
                    children: (
                      <RequestHistory
                        items={historyItems}
                        onClear={() => setHistoryItems([])}
                        onSelect={restore}
                      />
                    ),
                  },
                  {
                    key: 'server',
                    label: intl.formatMessage({
                      id: 'pages.functionsInvoke.history.serverTab',
                      defaultMessage: '服务端记录',
                    }),
                    children: <ServerHistoryPanel functionId={selected?.id} />,
                  },
                ]}
              />
            </Card>
          </Col>
        ) : null}
      </Row>
    </PageContainer>
  );
}

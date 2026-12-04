import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  App,
  Alert,
  Button,
  Card,
  Input,
  Popconfirm,
  Segmented,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { PageContainer } from '@ant-design/pro-components';
import { ReloadOutlined, SnippetsOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  getCaptureGates,
  publishCaptureGates,
  validateCaptureGates,
  type CaptureGatesState,
  type CaptureGatesValidateResult,
} from '@/services/api/opsCapture';
import { listOpsNodes, type OpsNode } from '@/services/api/ops';
import { summarizeGatesApply } from '@/utils/captureGatesApply';
import { extractErrorMessage } from '@/utils/errors';
import { GatesFormEditor } from './GatesFormEditor';
import {
  emptyGatesForm,
  parseGatesForm,
  serializeGatesForm,
  type GatesFormState,
} from './gatesForm';

const { TextArea } = Input;
const { Text, Paragraph } = Typography;

// Empty skeleton: the three gate sections' rule arrays left empty = capture everything with no
// restrictions (same semantics as the config file), so ops can copy it and fill rules per the
// game topology instead of guessing the shape against a blank JSON.
const GATES_TEMPLATE = `{
  "reconcile": {
    "rules": [
      {
        "name": "item-ledger",
        "itemTable": "game.items",
        "ledgerTable": "game.ledger",
        "itemKey": "1",
        "ledgerKey": "0",
        "windowSec": 300
      }
    ]
  },
  "cep": {
    "offHours": [],
    "burst": [],
    "probing": []
  },
  "lineage": {
    "rules": [
      {
        "name": "item-writes",
        "table": "game.items",
        "allowAccounts": ["game-app"]
      }
    ]
  }
}`;

export default function OpsCapturePage() {
  const { message } = App.useApp();
  const intl = useIntl();
  const intlRef = useRef(intl);
  intlRef.current = intl;

  const [state, setState] = useState<CaptureGatesState | null>(null);
  const [content, setContent] = useState('');
  const [loading, setLoading] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [validating, setValidating] = useState(false);
  const [validation, setValidation] = useState<CaptureGatesValidateResult | null>(null);
  const [validationError, setValidationError] = useState<string | null>(null);
  const [nodes, setNodes] = useState<OpsNode[]>([]);
  // Editor dual mode (todo 4297): form=structured form (GatesFormEditor), json=raw JSON.
  // The content string remains the single source of truth - the form is only a JSON producer:
  // entering form mode parses from content (bad JSON is blocked at the mode switch and stays on
  // the json side), and every edit inside the form is serialized back into content immediately;
  // the publish/validate chain only reads content, unchanged.
  const [mode, setMode] = useState<'form' | 'json'>('json');
  const [formState, setFormState] = useState<GatesFormState>(emptyGatesForm);

  // Any content change invalidates the previous validation verdict (a verdict only covers the JSON as it was).
  const updateContent = useCallback((next: string) => {
    setContent(next);
    setValidation(null);
    setValidationError(null);
  }, []);

  const enterForm = useCallback(() => {
    try {
      setFormState(parseGatesForm(content || '{}'));
      setMode('form');
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.opsCapture.form.parseFailed',
          defaultMessage: 'JSON 解析失败，请先修正内容再切换表单模式',
        }),
      );
    }
  }, [content, message]);

  const updateForm = useCallback(
    (next: GatesFormState) => {
      setFormState(next);
      updateContent(serializeGatesForm(next));
    },
    [updateContent],
  );

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const s = await getCaptureGates();
      setState(s);
      updateContent(s.content || '');
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.opsCapture.error.loadFailed',
            defaultMessage: '加载闸规则失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [message, updateContent]);

  // Applied-reconciliation data source: node labels reported by the agent on register/re-register
  // (captureGatesRevision = last applied version; role=capture marks a capture-agent).
  // A failed reconciliation does not interrupt the editor (no node list does not mean the rules are unusable).
  const loadNodes = useCallback(async () => {
    try {
      const resp = await listOpsNodes();
      setNodes(resp.nodes);
    } catch {
      setNodes([]);
    }
  }, []);

  useEffect(() => {
    load();
    loadNodes();
  }, [load, loadNodes]);

  const publish = useCallback(async () => {
    setPublishing(true);
    try {
      // Optimistic-lock baseline = the version seen when the editor loaded: a preempted publish
      // returns 409 (server message passed through), preventing two people from overwriting each
      // other from the same stale content; never-published (version=0) carries no lock.
      const resp = await publishCaptureGates({
        content,
        baseVersion: state?.version || undefined,
      });
      message.success(
        intlRef.current.formatMessage(
          {
            id: 'pages.opsCapture.publish.success',
            defaultMessage: '已发布版本 {version}，capture-agent 将在轮询周期内热生效',
          },
          { version: resp.version },
        ),
      );
      await Promise.all([load(), loadNodes()]);
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.opsCapture.error.publishFailed',
            defaultMessage: '发布失败',
          }),
        ),
      );
    } finally {
      setPublishing(false);
    }
  }, [content, load, loadNodes, message, state?.version]);

  // dry-run precheck: server-side lint + config.ValidateGates (the same validation implementation
  // the agent applies). Failure reasons are shown in place (the error text is the exact message
  // agent apply would report) without a global toast - validation is form-level feedback, and
  // staying on the editor is more useful than a toast that flashes by.
  const validate = useCallback(async () => {
    setValidating(true);
    try {
      const resp = await validateCaptureGates(content);
      setValidation(resp);
      setValidationError(null);
    } catch (error) {
      setValidation(null);
      setValidationError(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.opsCapture.validate.failed',
            defaultMessage: '校验失败',
          }),
        ),
      );
    } finally {
      setValidating(false);
    }
  }, [content]);

  const unpublished = !state || state.version === 0;

  // desired vs applied (appliedRevision reporting chain): the applied version self-reported by
  // capture agents is reconciled against the current desired version. The summarization lives in
  // utils/captureGatesApply (reused by the /risk/strategies page); self-report lag is normal
  // (30s polling + re-registration).
  const applySummary = useMemo(
    () => summarizeGatesApply(nodes, state?.version ?? 0),
    [nodes, state?.version],
  );

  return (
    <PageContainer>
      <Card
        title={<FormattedMessage id="pages.opsCapture.gates.title" defaultMessage="闸规则下发" />}
        extra={
          <Space>
            <Button
              icon={<ReloadOutlined />}
              onClick={() => {
                load();
                loadNodes();
              }}
              loading={loading}
            >
              <FormattedMessage id="pages.opsCapture.reload" defaultMessage="重载" />
            </Button>
            <Button
              icon={<SnippetsOutlined />}
              onClick={() => {
                updateContent(GATES_TEMPLATE);
                if (mode === 'form') {
                  setFormState(parseGatesForm(GATES_TEMPLATE));
                }
              }}
              disabled={publishing}
            >
              <FormattedMessage id="pages.opsCapture.template" defaultMessage="插入模板" />
            </Button>
            <Button onClick={validate} loading={validating} disabled={loading || !content.trim()}>
              <FormattedMessage id="pages.opsCapture.validate" defaultMessage="校验" />
            </Button>
            <Popconfirm
              title={intlRef.current.formatMessage({
                id: 'pages.opsCapture.publish.confirm',
                defaultMessage: '发布为整份新版本并热下发到该 scope 的 capture-agent？',
              })}
              onConfirm={publish}
            >
              <Button type="primary" loading={publishing} disabled={loading || !content.trim()}>
                <FormattedMessage id="pages.opsCapture.publish" defaultMessage="发布" />
              </Button>
            </Popconfirm>
          </Space>
        }
      >
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          <Space wrap size={8}>
            <Text type="secondary">
              <FormattedMessage id="pages.opsCapture.gates.keyLabel" defaultMessage="配置键" />
            </Text>
            <Tag color="geekblue">capture.gates</Tag>
            {unpublished ? (
              <Tag>
                <FormattedMessage
                  id="pages.opsCapture.gates.unpublished"
                  defaultMessage="未发布（agent 用文件规则）"
                />
              </Tag>
            ) : (
              <>
                <Tag color="green">
                  <FormattedMessage
                    id="pages.opsCapture.gates.version"
                    defaultMessage="版本 {version}"
                    values={{ version: state?.version ?? 0 }}
                  />
                </Tag>
                {state?.updatedAt && (
                  <Text type="secondary">
                    {state.updatedAt}
                    {state.createdBy ? ` · ${state.createdBy}` : ''}
                  </Text>
                )}
              </>
            )}
          </Space>
          {applySummary && (
            <div>
              <Text type="secondary">
                <FormattedMessage
                  id="pages.opsCapture.apply.summary"
                  defaultMessage="生效对账（agent 自报）："
                />
              </Text>{' '}
              {applySummary.total === 0 ? (
                <Tag>
                  <FormattedMessage
                    id="pages.opsCapture.apply.noAgents"
                    defaultMessage="scope 内无在线 capture-agent"
                  />
                </Tag>
              ) : applySummary.stale.length === 0 ? (
                <Tag color="green">
                  <FormattedMessage
                    id="pages.opsCapture.apply.allApplied"
                    defaultMessage="{count}/{total} 台已生效"
                    values={{ count: applySummary.applied.length, total: applySummary.total }}
                  />
                </Tag>
              ) : (
                <Tooltip
                  title={applySummary.stale
                    .map(
                      (n) =>
                        `${n.id}: ${n.labels?.captureGatesRevision || intlRef.current.formatMessage({ id: 'pages.opsCapture.apply.unknown', defaultMessage: '未上报' })}`,
                    )
                    .join('; ')}
                >
                  <Tag color="gold">
                    <FormattedMessage
                      id="pages.opsCapture.apply.partial"
                      defaultMessage="{count}/{total} 台已生效（其余未上报或滞后）"
                      values={{ count: applySummary.applied.length, total: applySummary.total }}
                    />
                  </Tag>
                </Tooltip>
              )}
            </div>
          )}
          <Alert
            type="info"
            showIcon
            title={intlRef.current.formatMessage({
              id: 'pages.opsCapture.gates.boundary',
              defaultMessage:
                '「校验」按钮与发布路径使用同一套服务端校验（结构 lint + 语义 config.ValidateGates + 依赖/能力感知 lint：对账与突变表须在采集范围内、需 afterImage 能力）。发布成功 ≠ 已生效，上方「生效对账」为 agent 自报（轮询 30s + 重注册滞后），日志 capture gates version applied 仍是逐次生效的原始真值。',
            })}
          />
          {validationError ? (
            <Alert
              type="error"
              showIcon
              title={
                <>
                  <FormattedMessage
                    id="pages.opsCapture.validate.failed"
                    defaultMessage="校验失败"
                  />
                  ：{validationError}
                </>
              }
            />
          ) : validation ? (
            <Alert
              type="success"
              showIcon
              title={
                <FormattedMessage
                  id="pages.opsCapture.validate.pass"
                  defaultMessage="校验通过（与 capture-agent 生效同一实现）：对账 {reconcile} · 时段 {cepOffHours} · 突变 {cepBurst} · 试探 {cepProbing} · 血缘 {lineage} · 事件过滤 {eventOps}"
                  values={{
                    reconcile: validation.reconcile,
                    cepOffHours: validation.cepOffHours,
                    cepBurst: validation.cepBurst,
                    cepProbing: validation.cepProbing,
                    lineage: validation.lineage,
                    eventOps: validation.eventOps,
                  }}
                />
              }
            />
          ) : null}
          <Space wrap size={8}>
            <Segmented
              aria-label="pages.opsCapture.mode"
              value={mode}
              options={[
                {
                  label: intlRef.current.formatMessage({
                    id: 'pages.opsCapture.mode.form',
                    defaultMessage: '表单',
                  }),
                  value: 'form',
                },
                {
                  label: intlRef.current.formatMessage({
                    id: 'pages.opsCapture.mode.json',
                    defaultMessage: 'JSON',
                  }),
                  value: 'json',
                },
              ]}
              onChange={(v) => {
                if (v === 'form') {
                  enterForm();
                } else {
                  setMode('json');
                }
              }}
              disabled={publishing}
            />
          </Space>
          {mode === 'form' ? (
            <GatesFormEditor value={formState} onChange={updateForm} disabled={publishing} />
          ) : (
            <TextArea
              value={content}
              onChange={(e) => updateContent(e.target.value)}
              rows={18}
              style={{ fontFamily: 'monospace' }}
              placeholder={intlRef.current.formatMessage({
                id: 'pages.opsCapture.gates.placeholder',
                defaultMessage: 'capture.gates JSON（reconcile / cep / lineage 三段）',
              })}
            />
          )}
          <Paragraph type="secondary" style={{ marginBottom: 0 }}>
            <FormattedMessage
              id="pages.opsCapture.gates.help"
              defaultMessage="发布按顶栏 game/env scope 存 game 库（config_versions），capture-agent 经上行通道 30s 版本轮询拉取并整体热替换；断连或校验失败时按旧规则继续运行。"
            />
          </Paragraph>
        </Space>
      </Card>
    </PageContainer>
  );
}

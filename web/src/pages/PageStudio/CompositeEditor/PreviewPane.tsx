/** Editor preview bar (B1): preview consumes the PageSpec produced by the same generation chain as "save → publish".
 *
 * Rendered through the official PageRenderer/CompositeRenderer, replacing only the execution adapter — the mock executor
 * synthesizes sample data per the binding contract's outputSchema, so page structure, block shapes, linkage/action chains, and
 * pagination all come from the same source as the real page; PreviewRuntime no longer runs a separate rendering pass.
 *
 * Preview requests are not persisted (no proposal/draft/audit), so pages:publish permission is not required.
 * When a canvas cannot be losslessly compiled to a PageSpec (text nodes, non-card containers, etc.) or the preview request
 * fails, fall back to rendering the tree structure via the legacy PreviewRuntime so the preview is always available.
 */
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Spin, Switch, Tag, Typography } from 'antd';
import { FormattedMessage, request, useIntl } from '@umijs/max';
import PageRenderer from '@/components/PageRenderer';
import ErrorDetailList from '@/components/ErrorDetailList';
import { executeDraftCompositeBinding } from '@/services/console';
import { extractErrorMessage, hasErrorDetails } from '@/utils/errors';
import type {
  BindingExecutionContext,
  ComponentTemplateUsage,
  Diagnostic,
  JSONValue,
  PageExecutionResult,
  PageSpec,
} from '@/types/dashboard';
import type { FunctionDescriptor } from '@/services/api/functions';
import { compileTree, type CompiledSection } from './compiler';
import { generateMockResponse } from './mockData';
import PreviewRuntime from './PreviewRuntime';
import type { PageNode } from './model';

const { Paragraph, Text } = Typography;

/** Preview endpoint response: pageSpec is the full generated artifact (GeneratedPageSpec),
 * carrying quality and diagnostics generation metadata (the render-facing PageSpec is a subset of it). */
type PreviewCompositeResponse = {
  pageKey: string;
  pageSpec: PageSpec & { quality?: string; diagnostics?: Diagnostic[] };
};

/** Generation-quality label: quality is a server-side machine code; the display must be localized rather than showing the raw English code value. */
const QUALITY_LABEL: Record<string, { id: string; defaultMessage: string }> = {
  ready: {
    id: 'pages.pageStudio.preview.quality.ready',
    defaultMessage: '可直接发布',
  },
  basic: {
    id: 'pages.pageStudio.preview.quality.basic',
    defaultMessage: '基础可用',
  },
  needs_review: {
    id: 'pages.pageStudio.preview.quality.needsReview',
    defaultMessage: '需复核',
  },
};

interface PreviewPaneProps {
  tree: PageNode[];
  fnById: Map<string, FunctionDescriptor>;
  pageKey: string;
  componentTemplates?: ComponentTemplateUsage[];
}

export default function PreviewPane({
  tree,
  fnById,
  pageKey,
  componentTemplates,
}: PreviewPaneProps) {
  const intl = useIntl();
  const fmt = useCallback(
    (id: string, defaultMessage: string) => intl.formatMessage({ id, defaultMessage }),
    [intl],
  );
  // fmt is rebuilt with intl (Provider re-render / locale switch). Putting it directly into effect deps creates a
  // setState → re-render → new fmt → effect re-run → setState loop, so a ref holds the latest value.
  const fmtRef = useRef(fmt);
  fmtRef.current = fmt;

  const [phase, setPhase] = useState<'loading' | 'ready' | 'blocked'>('loading');
  const [spec, setSpec] = useState<PreviewCompositeResponse | null>(null);
  // error: the raw error object when the preview request is rejected by the server; details for 400 + validation_failed
  // are rendered inline item-by-item by ErrorDetailList (the same component shared with the save/publish dialogs),
  // instead of one generic message that leaves the frontend unable to locate the cause.
  const [failure, setFailure] = useState<{
    message: string;
    blockers: string[];
    error?: unknown;
  } | null>(null);
  // Data source (B1): mock = sample data synthesized from the contract outputSchema (safe, no side effects);
  // real = the server-validated draft execution entry (same execution gates as the published page: permissions/approvals/contract snapshot).
  const [dataSource, setDataSource] = useState<'mock' | 'real'>('mock');
  const dataSourceRef = useRef(dataSource);
  dataSourceRef.current = dataSource;
  // Generation input of the current preview spec: the draft execution request must submit block requests of the same shape as the preview endpoint.
  const requestedRef = useRef<{
    pageKey: string;
    sections: Record<string, unknown>[];
    componentTemplates?: ComponentTemplateUsage[];
  }>({ pageKey: '', sections: [] });

  const compiled = useMemo(() => compileTree(tree), [tree]);

  // sections/blockers get a fresh array reference on each compileTree, so effect deps must compare the serialized form.
  const requestKey = JSON.stringify({
    pageKey,
    sections: compiled.sections,
    blockers: compiled.blockers,
    componentTemplates,
  });

  useEffect(() => {
    const body = JSON.parse(requestKey) as {
      pageKey: string;
      sections: CompiledSection[];
      blockers: string[];
      componentTemplates?: ComponentTemplateUsage[];
    };
    const key = body.pageKey.trim();
    // Draft execution submits the same generation input shape as preview (block requests + template snapshot)
    requestedRef.current = {
      pageKey: key,
      sections: body.sections.map((s) => ({ ...s })),
      componentTemplates: body.componentTemplates,
    };

    if (body.blockers.length > 0) {
      setPhase('blocked');
      setFailure({ message: '', blockers: body.blockers });
      setSpec(null);
      return;
    }
    if (!key) {
      setPhase('blocked');
      setFailure({
        message: fmtRef.current('pages.pageStudio.editor.save.keyRequired', '请填写页面 Key'),
        blockers: [],
      });
      setSpec(null);
      return;
    }

    const controller = new AbortController();
    setPhase('loading');
    setSpec(null);
    setFailure(null);

    request<PreviewCompositeResponse>('/api/v1/versioning/pages/composite/preview', {
      method: 'POST',
      data: {
        pageKey: key,
        sections: body.sections,
        ...(body.componentTemplates && body.componentTemplates.length > 0
          ? { componentTemplates: body.componentTemplates }
          : {}),
      },
      signal: controller.signal,
    })
      .then((resp) => {
        if (!resp || !resp.pageSpec) {
          setFailure({
            message: fmtRef.current(
              'pages.pageStudio.preview.badResponse',
              '预览响应缺少 pageSpec',
            ),
            blockers: [],
          });
          setPhase('blocked');
          return;
        }
        setSpec(resp);
        setPhase('ready');
      })
      .catch((error: unknown) => {
        // A newer preview run or exiting preview cancelled this request: do not surface an error
        if (controller.signal.aborted) return;
        setFailure({
          message: extractErrorMessage(
            error,
            fmtRef.current('pages.pageStudio.preview.fetchFailed', '预览生成失败'),
          ),
          blockers: [],
          error,
        });
        setPhase('blocked');
      });

    return () => controller.abort();
  }, [requestKey]);

  /** Mock executor: synthesizes sample data from the binding contract's outputSchema.
   * Returns real kind semantics (sync) so linkage / action chains / pagination / success callbacks flow through the official path. */
  const mockExecute = useCallback(
    async (bindingId: string, _context: BindingExecutionContext): Promise<PageExecutionResult> => {
      const binding = spec?.pageSpec.bindings.find((b) => b.id === bindingId);
      const fn = binding ? fnById.get(binding.functionId) : undefined;
      const mock = binding ? generateMockResponse(fn, binding.functionId) : undefined;
      const data: JSONValue = mock?.data ?? {};
      return { kind: 'sync', requestId: `preview-${bindingId}`, data };
    },
    [spec, fnById],
  );

  /** Real preview executor (B1): goes through the server-validated draft execution entry — the same generation chain rebuilds
   * the draft spec, runs publish-grade validation, then executes under the contract gates (permissions / approvals / contract snapshot);
   * nothing is persisted, and the browser submits no functionId / route / scope. */
  const draftExecute = useCallback(
    async (bindingId: string, context: BindingExecutionContext): Promise<PageExecutionResult> => {
      const req = requestedRef.current;
      return executeDraftCompositeBinding(
        req.pageKey,
        bindingId,
        req.sections,
        context,
        req.componentTemplates,
      );
    },
    [],
  );

  // Executor reference must stay stable: PageRenderer's executeWithPageState depends on its identity,
  // frequent rebuilds would interrupt in-flight executions; a data-source switch takes effect immediately (latest value read in the same frame)
  const onExecuteRef =
    useRef<(bindingId: string, context: BindingExecutionContext) => Promise<PageExecutionResult>>(
      mockExecute,
    );
  onExecuteRef.current = dataSourceRef.current === 'real' ? draftExecute : mockExecute;
  const onExecute = useCallback(
    (bindingId: string, context: BindingExecutionContext): Promise<PageExecutionResult> =>
      onExecuteRef.current(bindingId, context),
    [],
  );

  // Preview mode does not wire up export (template export runs through the publish page)
  const onExport = useCallback(async () => undefined, []);

  if (phase === 'loading') {
    return (
      <div
        style={{
          display: 'flex',
          justifyContent: 'center',
          alignItems: 'center',
          minHeight: 240,
        }}
      >
        <Spin>
          <FormattedMessage
            id="pages.pageStudio.preview.generating"
            defaultMessage="正在生成预览"
          />
        </Spin>
      </div>
    );
  }

  const fallback = <PreviewRuntime tree={tree} fnById={fnById} />;

  if (phase === 'blocked') {
    const blockers = failure?.blockers ?? [];
    // Field-level reasons from a server-side structured rejection (400 + validation_failed)
    const hasDetails = failure ? hasErrorDetails(failure.error) : false;
    return (
      <div>
        {failure && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 12 }}
            title={
              blockers.length > 0
                ? fmt(
                    'pages.pageStudio.preview.fallback.blocked',
                    '存在无法无损编译为页面规格的内容，已回退到画布结构预览',
                  )
                : failure.message
            }
            description={
              blockers.length > 0 || hasDetails ? (
                <div>
                  {blockers.length > 0 && (
                    <ul style={{ margin: 0, paddingLeft: 16 }}>
                      {blockers.map((b, i) => (
                        <li key={`b-${i}`}>{b}</li>
                      ))}
                    </ul>
                  )}
                  {hasDetails && <ErrorDetailList error={failure.error} />}
                  {blockers.length > 0 && (
                    <Paragraph type="secondary" style={{ fontSize: 12, marginBottom: 0 }}>
                      {fmt(
                        'pages.pageStudio.preview.fallbackHint',
                        '修复上述内容后重新进入预览，即可获得与发布页一致的渲染。',
                      )}
                    </Paragraph>
                  )}
                </div>
              ) : undefined
            }
          />
        )}
        {fallback}
      </div>
    );
  }

  const previewSpec = spec?.pageSpec;
  if (!previewSpec) return null;

  const diagnostics = previewSpec.diagnostics ?? [];
  const severity = diagnostics.some((d) => d.severity === 'error') ? 'error' : 'warning';
  const qualityKey = previewSpec.quality ?? '';

  return (
    <div>
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          marginBottom: 12,
          flexWrap: 'wrap',
        }}
      >
        <Text strong>{fmt('pages.pageStudio.preview.spec', '页面规格预览')}</Text>
        {qualityKey && (
          <Tag color="blue">
            {fmt(
              QUALITY_LABEL[qualityKey]?.id ?? 'pages.pageStudio.preview.quality.other',
              QUALITY_LABEL[qualityKey]?.defaultMessage ?? qualityKey,
            )}
          </Tag>
        )}
        <Text type="secondary" style={{ fontSize: 12 }}>
          {fmt('pages.pageStudio.preview.dataSource', '数据来源')}
        </Text>
        <Switch
          size="small"
          checked={dataSource === 'real'}
          onChange={(v) => setDataSource(v ? 'real' : 'mock')}
        />
        <Tag color={dataSource === 'real' ? 'blue' : 'orange'} style={{ marginRight: 0 }}>
          {dataSource === 'real'
            ? fmt('pages.pageStudio.preview.realDataSource', '真实执行（草稿校验）')
            : fmt('pages.pageStudio.preview.mockDataSource', '模拟数据')}
        </Tag>
        <Text type="secondary" style={{ fontSize: 12 }}>
          {dataSource === 'real'
            ? fmt(
                'pages.pageStudio.preview.realHint',
                '真实预览：经服务端校验的草稿执行入口，权限/审批/操作确认与发布页同源；不发布页面，但产生真实函数调用',
              )
            : fmt(
                'pages.pageStudio.preview.mockHint',
                '模拟预览：按契约 schema 合成样例数据，不触发真实调用',
              )}
        </Text>
      </div>
      {diagnostics.length > 0 && (
        <Alert
          type={severity}
          showIcon
          style={{ marginBottom: 12 }}
          title={fmt('pages.pageStudio.preview.diagnostics', '生成诊断')}
          description={
            <ul style={{ margin: 0, paddingLeft: 16 }}>
              {diagnostics.map((d, i) => (
                <li key={`${d.code}-${i}`}>{d.message}</li>
              ))}
            </ul>
          }
        />
      )}
      <div
        style={{
          border: '1px solid #f0f0f0',
          borderRadius: 8,
          padding: 12,
          background: '#fafafa',
        }}
      >
        <PageRenderer
          // Remount on data-source switch: the old source's results / pagination / selection must not leak into the other mode
          key={dataSource}
          pageSpec={previewSpec}
          onExecute={onExecute}
          preview={false}
          onExport={onExport}
        />
      </div>
      <Paragraph type="secondary" style={{ fontSize: 12, marginBottom: 0 }}>
        {dataSource === 'real'
          ? fmt(
              'pages.pageStudio.preview.realNotice',
              '真实预览：草稿经服务端校验后按契约执行，权限与审批闸门与发布页同源；发布后按已发布快照执行。',
            )
          : fmt(
              'pages.pageStudio.preview.mockNotice',
              '模拟模式：点击执行返回按契约 schema 合成的样例数据，不产生真实调用；发布后按快照执行。',
            )}
      </Paragraph>
    </div>
  );
}

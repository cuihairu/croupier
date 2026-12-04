/*
 * SourceDetailDrawer detail-drawer targeted test
 *
 * A pure display component (data injected via props, no service deps): the
 * summary card (revision/format/diagnostic count colors/contentHash), the
 * diagnostics list (empty state + the three severities really rendering
 * DiagnosticsList), the Operations table's full column matrix (the
 * operationLabel three arms, the six contract Tags' present/absent states,
 * binding state, the write/read-only operation columns), the Bindings table
 * (the delete Popconfirm's confirm callback, read-only), the raw JSON, the
 * extra update button and its read-only omission, and the detailLoading card
 * loading state.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import SourceDetailDrawer from '../SourceDetailDrawer';
import type {
  OpenAPISourceBinding,
  OpenAPISourceDetail,
  OpenAPISourceOperation,
} from '@/services/api/openapi';
import type { Diagnostic } from '@/types/dashboard';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { id: string; defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
}));

const BASE_SOURCE = {
  sourceId: 'src-1',
  name: 'players.yaml',
  revision: 7,
  format: 'json',
  openapiVersion: '3.1.0',
  operationCount: 2,
  diagnosticCount: 0,
  contentHash: 'sha256:abc',
  createdAt: '2026-09-30T08:00:00Z',
  updatedAt: '2026-09-30T09:00:00Z',
};

// the all-fields operation: the three-arm label (summary hit) + all six contract Tags present + green binding state.
const FULL_OP: OpenAPISourceOperation = {
  operationId: 'op-full',
  method: 'GET',
  path: '/players',
  summary: '玩家列表',
  resource: 'player',
  operation: 'list',
  capability: 'collection_query',
  execution: 'sync',
  approval: { required: true, policyKey: 'gm_review' } as OpenAPISourceOperation['approval'],
  risk: 'low',
  permission: 'player:list',
  bound: true,
  bindingId: 'bd-1',
  functionId: 'fn.list',
};

// the defaulted-fields operation: the label falls back to operationId, all contract Tags placeholders, unbound.
const BARE_OP: OpenAPISourceOperation = {
  operationId: 'op-bare',
  method: 'POST',
  path: '/players',
  approval: { required: false } as OpenAPISourceOperation['approval'],
  bound: false,
};

const BINDING: OpenAPISourceBinding = {
  bindingId: 'bd-1',
  operationId: 'op-full',
  kind: 'provider',
  functionId: 'fn.list',
  createdAt: '2026-09-30T08:00:00Z',
  updatedAt: '2026-09-30T08:00:00Z',
};

const DIAGNOSTICS: Diagnostic[] = [
  { code: 'E_EMPTY', severity: 'error', message: 'operation 为空', field: 'paths' },
  { code: 'W_LEGACY', severity: 'warning', message: '旧字段' },
  { code: 'I_NOTE', severity: 'info', message: '提示' },
];

const makeDetail = (over: Partial<OpenAPISourceDetail> = {}): OpenAPISourceDetail => ({
  ...BASE_SOURCE,
  operations: [FULL_OP, BARE_OP],
  bindings: [BINDING],
  spec: { openapi: '3.1.0', info: { title: 'players', version: '1' } },
  ...over,
});

type Handlers = {
  onClose?: jest.Mock;
  onUpdateSource?: jest.Mock;
  onBindOperation?: jest.Mock;
  onRemoveBinding?: jest.Mock;
};

const renderDrawer = (
  detail: OpenAPISourceDetail | null = makeDetail(),
  canWrite = true,
  detailLoading = false,
  handlers: Handlers = {},
) =>
  render(
    <SourceDetailDrawer
      detail={detail}
      detailLoading={detailLoading}
      canWrite={canWrite}
      onClose={handlers.onClose ?? jest.fn()}
      onUpdateSource={handlers.onUpdateSource ?? jest.fn()}
      onBindOperation={handlers.onBindOperation ?? jest.fn()}
      onRemoveBinding={handlers.onRemoveBinding ?? jest.fn()}
    />,
  );

const clickPopconfirmOk = async () => {
  let ok: HTMLElement | null = null;
  await waitFor(() => {
    ok = document.querySelector('.ant-popconfirm .ant-btn-primary');
    expect(ok).not.toBeNull();
  });
  fireEvent.click(ok as HTMLElement);
};

describe('概要与头部', () => {
  it('detail=null：抽屉关闭，内容不渲染', () => {
    const { container } = renderDrawer(null);
    expect(container.querySelector('.ant-drawer-open')).toBeNull();
    expect(screen.queryByText('Operations')).not.toBeInTheDocument();
  });

  it('概要卡：rev/format/openapiVersion/诊断色/contentHash + extra 更新回调', async () => {
    const onUpdateSource = jest.fn();
    renderDrawer(makeDetail({ diagnosticCount: 3 }), true, false, { onUpdateSource });

    expect(await screen.findByText('rev 7')).toBeInTheDocument();
    expect(screen.getByText('json')).toBeInTheDocument();
    expect(screen.getByText('3.1.0')).toBeInTheDocument();
    expect(screen.getByText('diagnostics 3')).toHaveClass('ant-tag-orange');
    expect(screen.getByText('sha256:abc')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /更新 Source/ }));
    expect(onUpdateSource).toHaveBeenCalledWith(expect.objectContaining({ sourceId: 'src-1' }));
  });

  it('诊断 0 计数绿色 Tag', async () => {
    renderDrawer(makeDetail({ diagnosticCount: 0 }));
    expect(await screen.findByText('diagnostics 0')).toHaveClass('ant-tag-green');
  });

  it('detailLoading：卡片 loading 态渲染', async () => {
    renderDrawer(makeDetail(), true, true);
    await waitFor(() => {
      expect(document.querySelector('.ant-card-loading')).not.toBeNull();
    });
  });
});

describe('诊断列表（DiagnosticsList 真渲染）', () => {
  it('空诊断 → 「无诊断」占位（[] 与 undefined 双臂）', async () => {
    // the antd Drawer mounts to document.body via a portal: the two arms must unmount one after the other,
    // otherwise the no-diagnostics text exists in two places and findByText reports multiple.
    const first = renderDrawer(makeDetail({ diagnostics: [] }));
    expect(await screen.findByText('无诊断')).toBeInTheDocument();
    first.unmount();

    renderDrawer(makeDetail({ diagnostics: undefined }));
    expect(await screen.findByText('无诊断')).toBeInTheDocument();
  });

  it('三 severity：Alert 类型 + Tag 色 + field 有无', async () => {
    renderDrawer(makeDetail({ diagnostics: DIAGNOSTICS }));

    expect(await screen.findByText('operation 为空')).toBeInTheDocument();
    expect(screen.getByText('E_EMPTY')).toBeInTheDocument();
    expect(screen.getByText('paths')).toBeInTheDocument();
    // error -> a red Tag, warning -> orange, info -> blue.
    expect(screen.getByText('error')).toHaveClass('ant-tag-red');
    expect(screen.getByText('warning')).toHaveClass('ant-tag-orange');
    expect(screen.getByText('info')).toHaveClass('ant-tag-blue');
    expect(screen.getByText('旧字段')).toBeInTheDocument();
    expect(screen.getByText('提示')).toBeInTheDocument();
    // the warning item with field missing: no field text node (the code still renders).
    expect(screen.getByText('W_LEGACY')).toBeInTheDocument();
  });
});

describe('Operations 表', () => {
  it('label 三臂：summary 命中 / 回退 operationId + method/path', async () => {
    renderDrawer();
    expect(await screen.findByText('玩家列表')).toBeInTheDocument();
    // op-full appears in both the Operation column and the Bindings table's operationId column.
    expect(screen.getAllByText('op-full').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('GET /players')).toBeInTheDocument();
    // the label fallback arm and the code row share the same text in two places.
    expect(screen.getAllByText('op-bare').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('POST /players')).toBeInTheDocument();
  });

  it('契约六 Tag：全字段 vs 全占位', async () => {
    renderDrawer();
    expect(await screen.findByText('player')).toBeInTheDocument();
    expect(screen.getByText('list')).toBeInTheDocument();
    expect(screen.getByText('collection_query')).toBeInTheDocument();
    expect(screen.getByText('sync')).toBeInTheDocument();
    expect(screen.getByText('approval:gm_review')).toBeInTheDocument();
    expect(screen.getByText('low')).toBeInTheDocument();
    expect(screen.getByText('player:list')).toBeInTheDocument();

    // the placeholder Tags (no resource/operation/capability/execution/risk/permission).
    expect(screen.getAllByText('无 resource').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('无 operation').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('无 capability').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('无 execution').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('无 approval').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('无 risk').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('无 permission').length).toBeGreaterThanOrEqual(1);
  });

  it('approval：required 无 policyKey → approval:required 兜底', async () => {
    renderDrawer(
      makeDetail({
        operations: [
          {
            ...BARE_OP,
            operationId: 'op-req',
            approval: { required: true } as OpenAPISourceOperation['approval'],
          },
        ],
        bindings: [],
      }),
    );
    expect(await screen.findByText('approval:required')).toBeInTheDocument();
  });

  it('绑定态：bound 绿 + bindingId/functionId；unbound 橙无 id', async () => {
    renderDrawer();
    expect(await screen.findByText('bound')).toHaveClass('ant-tag-green');
    expect(screen.getByText('unbound')).toHaveClass('ant-tag-orange');
    // bd-1 appears in both the Operations binding column and the Bindings table's first column.
    expect(screen.getAllByText('bd-1').length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText('fn.list').length).toBeGreaterThanOrEqual(2);
  });

  it('SUI-026 请求兼容性列：层级 Tag 配色 + manual 具体原因按 functionId 关联；缺层级显示占位', async () => {
    renderDrawer(
      makeDetail({
        operations: [
          { ...FULL_OP, requestCompatibility: 'degraded' },
          {
            ...BARE_OP,
            operationId: 'op-manual',
            functionId: 'op-manual',
            requestCompatibility: 'manual',
          },
        ],
        diagnostics: [
          ...DIAGNOSTICS,
          {
            code: 'openapi_schema_compatibility_unmapped',
            severity: 'warning',
            message: '缺少请求映射：multipart/form-data',
            functionId: 'op-manual',
          },
          {
            code: 'input_schema_missing',
            severity: 'warning',
            message: '无关函数的映射诊断',
            functionId: 'fn.other',
          },
        ],
      }),
    );
    // degraded: the orange downgraded-JSON-edit copy
    expect(await screen.findByText('降级（JSON 编辑）')).toHaveClass('ant-tag-orange');
    // manual: the red manual-cannot-auto-map copy + the concrete reason associated by functionId
    //(the diagnostics card also renders all diagnostics, so the column's serial filter is asserted by occurrence count: those matching
    // functionId + the openapi_schema_compatibility* prefix appear 2 times
    // -- diagnostics card + compatibility column; non-matching ones appear 1 time -- diagnostics card only)
    expect(screen.getByText('手动（无法自动映射）')).toHaveClass('ant-tag-red');
    expect(screen.getAllByText('缺少请求映射：multipart/form-data')).toHaveLength(2);
    expect(screen.getAllByText('无关函数的映射诊断')).toHaveLength(1);
  });

  it('SUI-026 请求兼容性列：无层级字段显示 - 占位', async () => {
    renderDrawer();
    expect(await screen.findByText('bound')).toBeInTheDocument();
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(2);
  });

  it('canWrite：绑定按钮回调透传 operation', async () => {
    const onBindOperation = jest.fn();
    renderDrawer(makeDetail(), true, false, { onBindOperation });
    const binds = await screen.findAllByRole('button', { name: /绑定/ });
    fireEvent.click(binds[0]);
    expect(onBindOperation).toHaveBeenCalledWith(
      expect.objectContaining({ operationId: 'op-full' }),
    );
  });
});

describe('Bindings 表', () => {
  it('行渲染：bindingId/operationId/functionId/kind Tag', async () => {
    renderDrawer();
    expect(await screen.findByText('Provider Bindings')).toBeInTheDocument();
    expect(screen.getAllByText('bd-1').length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText('op-full').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('provider')).toBeInTheDocument();
  });

  it('删除 Popconfirm 确认 → onRemoveBinding 透传', async () => {
    const onRemoveBinding = jest.fn();
    renderDrawer(makeDetail(), true, false, { onRemoveBinding });
    fireEvent.click(await screen.findByRole('button', { name: /删除/ }));
    expect(await screen.findByText('删除此 binding？')).toBeInTheDocument();
    await clickPopconfirmOk();
    expect(onRemoveBinding).toHaveBeenCalledWith(expect.objectContaining({ bindingId: 'bd-1' }));
  });

  it('bindings 缺省：空表不渲染行', async () => {
    renderDrawer(makeDetail({ bindings: undefined }));
    expect(await screen.findByText('Provider Bindings')).toBeInTheDocument();
    expect(screen.queryByText('provider')).not.toBeInTheDocument();
  });
});

describe('只读与原始 JSON', () => {
  it('canWrite=false：无更新/绑定/删除按钮，两表显只读文本', async () => {
    renderDrawer(makeDetail(), false);
    expect(await screen.findByText('Operations')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /更新 Source/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /绑定/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /删除/ })).not.toBeInTheDocument();
    expect(screen.getAllByText('只读')).toHaveLength(3);
  });

  it('原始 JSON 卡：spec 序列化可复制；spec 缺省回退 {}', async () => {
    const { unmount } = renderDrawer(makeDetail());
    expect(
      await screen.findByText((content) => content.includes('"openapi": "3.1.0"')),
    ).toBeInTheDocument();
    unmount();

    renderDrawer(makeDetail({ spec: undefined }));
    expect(await screen.findByText('{}')).toBeInTheDocument();
  });
});

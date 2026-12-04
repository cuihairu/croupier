/** B1 preview pane: the preview consumes the PageSpec produced by the
 * same generation chain as saving, rendered through the official
 * PageRenderer with only the executor adapter swapped (mock data).
 *
 * Covers: the preview request hits the preview endpoint with a body
 * shaped like saving's (sections come straight from the compiled
 * artifact); the spec renders through the real renderer (autoRun blocks
 * get contract sample data back from the mock executor); generation
 * quality and diagnostics render in place; both a request failure and a
 * compile block fall back to the old PreviewRuntime and the preview is
 * not blank.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import PreviewPane from '../PreviewPane';
import { compileTree } from '../compiler';
import type { PageNode } from '../model';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { Diagnostic, PageSpec } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => {
    throw new Error('real invocation must not happen in preview mock mode');
  }),
  listDescriptors: jest.fn(async () => []),
}));

type RequestOpts = { method?: string; data?: unknown; signal?: AbortSignal };

jest.mock('@umijs/max', () => {
  const R = require('react') as typeof React;
  const formatMessage = (
    descriptor: { defaultMessage?: string },
    values?: Record<string, unknown>,
  ): string =>
    Object.entries(values ?? {}).reduce(
      (msg, [key, val]) => msg.split(`{${key}}`).join(String(val)),
      descriptor.defaultMessage ?? '',
    );
  const req = jest.fn(async () => ({}));
  const FormattedMessage = ({ defaultMessage }: { defaultMessage?: React.ReactNode }) =>
    defaultMessage ? R.createElement('span', null, defaultMessage) : null;
  return {
    __esModule: true,
    history: { push: jest.fn() },
    request: req,
    // actions.ts calls getIntl() at module top level; useIntl is for inside components
    getIntl: () => ({ formatMessage }),
    useIntl: () => ({ formatMessage }),
    FormattedMessage,
    useSearchParams: () => [new URLSearchParams(), jest.fn()],
  };
});

import { request as mockRequestImpl } from '@umijs/max';

const mockedRequest = mockRequestImpl as unknown as jest.Mock<
  (url: string, opts?: RequestOpts) => Promise<unknown>
>;

jest.setTimeout(20000);

const orderListDescriptor: FunctionDescriptor = {
  id: 'order.list',
  outputSchema: {
    type: 'object',
    properties: {
      items: {
        type: 'array',
        items: {
          type: 'object',
          properties: {
            orderId: { type: 'string' },
            amount: { type: 'integer' },
          },
        },
      },
      total: { type: 'integer' },
    },
  },
} as unknown as FunctionDescriptor;

function tree(): PageNode[] {
  return [
    {
      id: 't1',
      type: 'fnFields',
      props: { functionId: 'order.list', title: '订单详情', span: 24, autoRun: true },
    },
  ];
}

function responseOf(
  nodes: PageNode[],
  extra: { quality?: string; diagnostics?: Diagnostic[] } = {},
  view: 'fields' | 'form' = 'fields',
) {
  const sections = compileTree(nodes).sections;
  const spec = {
    pageKey: 'composite--preview',
    type: 'composite',
    title: { 'zh-CN': '预览页' },
    category: { key: 'order' },
    composite: {
      sections: sections.map((s) => ({
        key: s.key,
        bindingId: `b-${s.key}`,
        title: { 'zh-CN': String(s.title ?? '') },
        view,
        autoRun: true,
      })),
    },
    bindings: sections.map((s) => ({
      id: `b-${s.key}`,
      functionId: s.functionId,
      usage: 'detail' as const,
      execution: { mode: 'sync' as const },
    })),
    ...extra,
  } as unknown as PageSpec & { quality?: string; diagnostics?: Diagnostic[] };
  return { pageKey: 'composite--preview', pageSpec: spec };
}

function renderPane(opts?: {
  templates?: Array<{ key: string; digest: string }>;
  pageKey?: string;
}) {
  return render(
    <App>
      <PreviewPane
        tree={tree()}
        fnById={new Map([['order.list', orderListDescriptor]])}
        pageKey={opts?.pageKey ?? 'composite--preview'}
        componentTemplates={opts?.templates}
      />
    </App>,
  );
}

describe('PreviewPane（B1 预览共用运行时）', () => {
  beforeEach(() => {
    mockedRequest.mockReset();
    mockedRequest.mockResolvedValue(undefined);
  });

  it('请求命中 preview 端点，请求体与保存同形且透传模板快照', async () => {
    mockedRequest.mockResolvedValue(responseOf(tree()));
    renderPane({ templates: [{ key: 'tpl--card', digest: 'd1' }] });

    await waitFor(() => expect(screen.getByText('页面规格预览')).toBeInTheDocument());

    const call = mockedRequest.mock.calls[0] as [string, { method?: string; data?: unknown }];
    expect(call[0]).toBe('/api/v1/versioning/pages/composite/preview');
    expect(call[1].method).toBe('POST');
    const data = call[1].data as {
      pageKey: string;
      sections: unknown[];
      componentTemplates?: unknown[];
    };
    expect(data.pageKey).toBe('composite--preview');
    expect(data.sections).toHaveLength(1);
    expect(data.componentTemplates).toEqual([{ key: 'tpl--card', digest: 'd1' }]);

    // the preview consumes a server-produced spec: sections come straight from the compiled artifact, with no client-side re-assembly
    expect((data.sections[0] as { functionId: string }).functionId).toBe('order.list');
  });

  it('spec 经正式渲染器出图：autoRun 区块由模拟执行器返回契约样例数据', async () => {
    mockedRequest.mockResolvedValue(responseOf(tree()));
    renderPane();

    // the fields block renders the result object's keys as Descriptions labels --
    // items/total come from data the mock executor synthesized by outputSchema, proving execution goes through the real render chain
    await waitFor(() => expect(screen.getAllByText('items').length).toBeGreaterThan(0));
    expect(screen.getAllByText('total').length).toBeGreaterThan(0);
    expect(screen.getByText('页面规格预览')).toBeInTheDocument();
  });

  it('生成质量与诊断就地展示（质量码本地化，不直接展示英文机器码）', async () => {
    mockedRequest.mockResolvedValue(
      responseOf(tree(), {
        quality: 'needs_review',
        diagnostics: [
          { code: 'selector_warning', severity: 'warning', message: '参数映射未覆盖必填项' },
        ],
      }),
    );
    renderPane();

    expect(await screen.findByText('生成诊断')).toBeInTheDocument();
    expect(screen.getByText('参数映射未覆盖必填项')).toBeInTheDocument();
    expect(screen.getByText('需复核')).toBeInTheDocument();
    expect(screen.queryByText('needs_review')).not.toBeInTheDocument();
  });

  it('预览请求失败：回退旧 PreviewRuntime，并给出可读错误', async () => {
    mockedRequest.mockRejectedValue({ data: { message: 'contract not found: order.list' } });
    renderPane();

    expect(await screen.findByText(/contract not found/)).toBeInTheDocument();
    // the blocked branch does not show the generation-spec title
    expect(screen.queryByText('页面规格预览')).not.toBeInTheDocument();
  });

  it('服务端结构化拒绝：details 的字段级原因内联列出（可定位到区块）', async () => {
    mockedRequest.mockRejectedValue({
      data: {
        error: 'validation_failed',
        message: 'function no.such.fn contract not found',
        details: { 'sections[1].functionId': 'function no.such.fn contract not found' },
      },
    });
    renderPane();

    expect(await screen.findByText('sections[1].functionId')).toBeInTheDocument();
    expect(screen.getAllByText(/contract not found/).length).toBeGreaterThan(0);
    // the blocked branch does not show the generation-spec title
    expect(screen.queryByText('页面规格预览')).not.toBeInTheDocument();
  });

  it('编译阻断：回退画布结构预览并列出阻断项', async () => {
    mockedRequest.mockResolvedValue(responseOf(tree()));
    render(
      <App>
        <PreviewPane
          tree={[{ id: 'tx', type: 'text', props: { content: '说明文本' } }]}
          fnById={new Map([['order.list', orderListDescriptor]])}
          pageKey="composite--preview"
        />
      </App>,
    );

    expect(await screen.findByText(/回退到画布结构预览/)).toBeInTheDocument();
    expect(screen.getAllByText(/说明文本/).length).toBeGreaterThan(0);
    // while blocked no preview request may be sent
    expect(mockedRequest).not.toHaveBeenCalled();
  });

  it('页面 Key 为空：回退并提示填写 Key', async () => {
    mockedRequest.mockResolvedValue(responseOf(tree()));
    renderPane({ pageKey: '   ' });

    expect(await screen.findByText('请填写页面 Key')).toBeInTheDocument();
    expect(mockedRequest).not.toHaveBeenCalled();
  });

  it('真实预览：经服务端校验的草稿执行入口执行，请求体与预览端点同形', async () => {
    const executeUrl = '/api/v1/versioning/pages/composite/preview/execute';
    mockedRequest.mockImplementation(async (url: string) => {
      if (String(url).endsWith('/composite/preview')) return responseOf(tree());
      if (String(url) === executeUrl) {
        return { result: { kind: 'sync', requestId: 'req-1', data: { orderId: 'A-1' } } };
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPane();

    await waitFor(() => expect(screen.getByText('页面规格预览')).toBeInTheDocument());
    // the default mock mode: only the preview request is sent, no execution request
    expect(mockedRequest.mock.calls.filter((c) => String(c[0]) === executeUrl)).toHaveLength(0);

    fireEvent.click(screen.getByRole('switch'));

    // the real result renders; the mock data's items/total are replaced (same renderer, only the executor adapter swapped)
    expect(await screen.findByText('orderId')).toBeInTheDocument();
    expect(screen.queryByText('items')).not.toBeInTheDocument();

    const call = mockedRequest.mock.calls.find((c) => String(c[0]) === executeUrl) as [
      string,
      {
        method?: string;
        data?: {
          pageKey: string;
          bindingId: string;
          sections: Array<{ functionId: string }>;
          context: unknown;
        };
      },
    ];
    expect(call).toBeTruthy();
    expect(call[1].method).toBe('POST');
    expect(call[1].data?.pageKey).toBe('composite--preview');
    expect(call[1].data?.bindingId).toBe('b-order.list');
    expect(call[1].data?.sections).toHaveLength(1);
    expect(call[1].data?.sections[0].functionId).toBe('order.list');
    // the browser does not submit functionId / route / scope; the context is projected by the contract selector
    expect(call[1].data?.context).toEqual({});
    expect(Object.keys(call[1].data as Record<string, unknown>)).not.toEqual(
      expect.arrayContaining(['functionId', 'route', 'scope']),
    );
  });

  it('真实预览失败：区块内渲染失败反馈（草稿发布级校验的可读诊断）', async () => {
    // the form view (no form spec -> the execute-button form) renders the execution feedback strip
    mockedRequest.mockImplementation(async (url: string) => {
      if (String(url).endsWith('/composite/preview')) return responseOf(tree(), {}, 'form');
      throw { data: { message: 'draft page fails publish validation' } };
    });
    renderPane();

    await waitFor(() => expect(screen.getByText('页面规格预览')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('switch'));

    // the first autoRun was already rejected by the server (the card still loads; the button awaits redraw); the submit outlet carries
    // the in-block failure feedback (field-level locating + readable message)
    const execButton = await screen.findByRole('button', { name: /订单详情/ });
    fireEvent.click(execButton);

    expect(await screen.findByText(/执行失败/)).toBeInTheDocument();
    expect(screen.getByText(/draft page fails publish validation/)).toBeInTheDocument();
  });
});

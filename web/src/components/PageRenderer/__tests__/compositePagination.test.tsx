/** D3 composite page table server-side pagination coverage.
 *
 * Data-adapter semantics: requests carry page/pageSize and the renderer derives
 * offset=(page-1)*pageSize -- never passing the offset as a page number nor the
 * page number as an offset; if the result carries total it is used verbatim,
 * and without total the upper bound is estimated as "a full page might have a
 * next page" (a non-full page closes the range), so a missing total is not
 * misread as only-the-current-page. Paging/page-size changes touch pagination
 * params only; upstream filter/query changes reset to the first page; the
 * post-action refresh (onSuccessRefresh) keeps the current page and filters.
 * With pagination disabled the original client-side paging stays (requests
 * carry no pagination params; paging slices on the frontend).
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer, estimateTotal, paginationRequestParams } from '../CompositeRenderer';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));
// SchemaFormRenderer stand-in: its submit button fires onFinish directly (the onSuccessRefresh path)
jest.mock('@/components/SchemaFormRenderer', () => ({
  __esModule: true,
  default: ({ onFinish }: { onFinish?: (values: Record<string, unknown>) => void }) => (
    <button type="button" data-testid="form-submit" onClick={() => onFinish?.({ name: '测试' })}>
      form-submit
    </button>
  ),
}));

// The heavy DOM suite hits the default 5s per-test budget under coverage instrumentation load
jest.setTimeout(20000);

type ExecForm = { form?: Record<string, unknown> };
type ExecResult = { data?: Record<string, unknown> };

const ROWS25 = Array.from({ length: 25 }, (_, i) => ({
  name: `r${String(i + 1).padStart(2, '0')}`,
}));

const col = { key: 'name', title: { 'zh-CN': '昵称' }, dataType: 'string' as const };

/** Executor stand-in: really slices per page/offset/pageSize (never ignoring
 * pagination params) and records each request's args for assertions;
 * withTotal=false returns no total (no total boundary). */
const pagedExecutor = (
  all: Record<string, unknown>[],
  calls: Array<Record<string, unknown>>,
  withTotal = true,
) => {
  return async (_bindingId: string, context: ExecForm): Promise<ExecResult> => {
    const form = context.form ?? {};
    calls.push({ ...form });
    const page = Number(form.page) || 1;
    const size = Number(form.pageSize) || 20;
    const offset = Number(form.offset ?? (page - 1) * size);
    return {
      data: {
        items: all.slice(offset, offset + size),
        ...(withTotal ? { total: all.length } : {}),
      },
    };
  };
};

const renderComposite = (sections: CompositeSection[], onExecute: unknown): void => {
  render(
    <App>
      <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
    </App>,
  );
};

describe('D3 分页数据适配层', () => {
  it('offset 由 (page-1)*pageSize 派生，不把页码当偏移量', () => {
    expect(paginationRequestParams(1, 20)).toEqual({ page: 1, pageSize: 20, offset: 0 });
    expect(paginationRequestParams(2, 20)).toEqual({ page: 2, pageSize: 20, offset: 20 });
    expect(paginationRequestParams(3, 10)).toEqual({ page: 3, pageSize: 10, offset: 20 });
    expect(paginationRequestParams(0, 20)).toEqual({ page: 1, pageSize: 20, offset: 0 });
  });

  it('缺 total 时按「本页满则可能有下一页」估算，不满页即收口', () => {
    expect(estimateTotal(1, 20, 20, undefined)).toBe(21); // full page -> a next page might exist
    expect(estimateTotal(2, 20, 20, undefined)).toBe(41);
    expect(estimateTotal(2, 20, 5, undefined)).toBe(25); // non-full page -> range closes
    expect(estimateTotal(1, 20, 0, undefined)).toBe(0);
    expect(estimateTotal(2, 20, 3, 30)).toBe(30); // total present -> used verbatim
    expect(estimateTotal(2, 20, 3, '30')).toBe(23); // non-numeric -> falls back to estimation
  });
});

describe('D3 组合页表格服务端分页', () => {
  it('页 2 每页 20 的请求 offset=20，且只渲染当前页', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite(
      [
        {
          key: 'list',
          bindingId: 'b-list',
          view: 'table',
          title: { 'zh-CN': '玩家' },
          autoRun: true,
          table: {
            columns: [col],
            pagination: { enabled: true, defaultSize: 20, pageSizes: [10, 20, 50] },
          },
        },
      ],
      pagedExecutor(ROWS25, calls),
    );

    await waitFor(() => expect(calls.length).toBe(1));
    expect(calls[0]).toMatchObject({ page: 1, pageSize: 20, offset: 0 });
    expect(screen.getByText('r20')).toBeInTheDocument();
    expect(screen.queryByText('r21')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('2'));
    await waitFor(() => expect(calls.length).toBe(2));
    expect(calls[1]).toMatchObject({ page: 2, pageSize: 20, offset: 20 });
    expect(screen.getByText('r21')).toBeInTheDocument();
    expect(screen.getByText('r25')).toBeInTheDocument();
    expect(screen.queryByText('r20')).not.toBeInTheDocument();
  });

  it('筛选变化回首页：上游条件变化时页码重置为 1', async () => {
    const tableCalls: Array<Record<string, unknown>> = [];
    const upstreamResults = [{ q: '昵称甲' }, { q: '昵称乙' }];
    let upstreamIndex = 0;
    const onExecute = async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
      const form = context.form ?? {};
      if (bindingId === 'b-up') {
        return { data: upstreamResults[upstreamIndex++] };
      }
      tableCalls.push({ ...form });
      const page = Number(form.page) || 1;
      const size = Number(form.pageSize) || 20;
      const offset = Number(form.offset ?? (page - 1) * size);
      return { data: { items: ROWS25.slice(offset, offset + size), total: ROWS25.length } };
    };
    renderComposite(
      [
        { key: 'upstream', bindingId: 'b-up', view: 'fields', title: { 'zh-CN': '查询条件' } },
        {
          key: 'list',
          bindingId: 'b-list',
          view: 'table',
          title: { 'zh-CN': '结果' },
          refreshOn: ['upstream'],
          table: {
            columns: [col],
            pagination: { enabled: true, defaultSize: 20, pageSizes: [10, 20, 50] },
          },
        },
      ],
      onExecute,
    );

    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]); // first upstream hit -> the table reruns with the new conditions (first page)
    await waitFor(() => expect(tableCalls.length).toBe(1));
    expect(tableCalls[0]).toMatchObject({ q: '昵称甲', page: 1, pageSize: 20, offset: 0 });

    fireEvent.click(screen.getByText('2')); // go to page 2
    await waitFor(() => expect(tableCalls.length).toBe(2));
    expect(tableCalls[1]).toMatchObject({ q: '昵称甲', page: 2, pageSize: 20, offset: 20 });

    fireEvent.click(buttons[0]); // upstream conditions change -> must return to the first page
    await waitFor(() => expect(tableCalls.length).toBe(3));
    expect(tableCalls[2]).toMatchObject({ q: '昵称乙', page: 1, pageSize: 20, offset: 0 });
  });

  it('操作成功后刷新：保持当前页码与筛选，不重置为首页', async () => {
    const calls: Array<Record<string, unknown>> = [];
    const onExecute = async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
      if (bindingId !== 'b-list') return { data: { ok: true } };
      const form = context.form ?? {};
      calls.push({ ...form });
      const page = Number(form.page) || 1;
      const size = Number(form.pageSize) || 20;
      const offset = Number(form.offset ?? (page - 1) * size);
      return { data: { items: ROWS25.slice(offset, offset + size), total: ROWS25.length } };
    };
    renderComposite(
      [
        {
          key: 'list',
          bindingId: 'b-list',
          view: 'table',
          title: { 'zh-CN': '玩家' },
          autoRun: true,
          table: { columns: [col], pagination: { enabled: true, defaultSize: 20 } },
        },
        {
          key: 'act',
          bindingId: 'b-act',
          view: 'form',
          title: { 'zh-CN': '操作' },
          form: { jsonSchema: { type: 'object', properties: { name: { type: 'string' } } } },
          onSuccessRefresh: ['list'],
        },
      ],
      onExecute,
    );

    await waitFor(() => expect(calls.length).toBe(1));
    expect(calls[0]).toMatchObject({ page: 1, pageSize: 20, offset: 0 });
    fireEvent.click(screen.getByText('2'));
    await waitFor(() => expect(calls.length).toBe(2));
    expect(calls[1]).toMatchObject({ page: 2, pageSize: 20, offset: 20 });

    fireEvent.click(screen.getByTestId('form-submit')); // action success -> refresh the list
    await waitFor(() => expect(calls.length).toBe(3));
    expect(calls[2]).toMatchObject({ page: 2, pageSize: 20, offset: 20 });
  });

  it('无总数边界：缺 total 时按满页推进、不满页收口，不多报页数', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite(
      [
        {
          key: 'list',
          bindingId: 'b-list',
          view: 'table',
          title: { 'zh-CN': '玩家' },
          autoRun: true,
          table: { columns: [col], pagination: { enabled: true, defaultSize: 20 } },
        },
      ],
      pagedExecutor(ROWS25, calls, false),
    );

    await waitFor(() => expect(calls.length).toBe(1));
    expect(screen.getByText('2')).toBeInTheDocument(); // full page -> a next page exists
    expect(screen.queryByText('3')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('2'));
    await waitFor(() => expect(calls.length).toBe(2));
    expect(screen.getByText('共 25 条')).toBeInTheDocument();
    expect(screen.queryByText('3')).not.toBeInTheDocument(); // non-full page -> range closes
  });

  it('未启用分页：请求不带分页参数，翻页为前端切片不重跑', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite(
      [
        {
          key: 'list',
          bindingId: 'b-list',
          view: 'table',
          title: { 'zh-CN': '玩家' },
          autoRun: true,
          table: { columns: [col] },
        },
      ],
      pagedExecutor(ROWS25, calls),
    );

    await waitFor(() => expect(calls.length).toBe(1));
    expect(calls[0]).toEqual({}); // non-paginated request: full fetch
    expect(screen.getByText('r10')).toBeInTheDocument(); // client-side pageSize 10
    expect(screen.queryByText('r11')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('2'));
    await screen.findByText('r11');
    expect(calls.length).toBe(1); // paging does not refetch
  });

  it('操作成功刷新相关行与详情：多目标刷新且列表保持页码（D3 验收点）', async () => {
    const listCalls: Array<Record<string, unknown>> = [];
    const detailCalls: Array<Record<string, unknown>> = [];
    const onExecute = async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
      if (bindingId === 'b-list') {
        const form = context.form ?? {};
        listCalls.push({ ...form });
        const page = Number(form.page) || 1;
        const size = Number(form.pageSize) || 20;
        const offset = Number(form.offset ?? (page - 1) * size);
        return { data: { items: ROWS25.slice(offset, offset + size), total: ROWS25.length } };
      }
      if (bindingId === 'b-detail') {
        detailCalls.push({ ...(context.form ?? {}) });
        return { data: { name: `d${detailCalls.length}` } };
      }
      return { data: { ok: true } }; // action: on success refresh both list and detail
    };
    renderComposite(
      [
        {
          key: 'list',
          bindingId: 'b-list',
          view: 'table',
          title: { 'zh-CN': '玩家' },
          autoRun: true,
          table: { columns: [col], pagination: { enabled: true, defaultSize: 20 } },
        },
        {
          key: 'detail',
          bindingId: 'b-detail',
          view: 'fields',
          title: { 'zh-CN': '详情' },
        },
        {
          key: 'act',
          bindingId: 'b-act',
          view: 'form',
          title: { 'zh-CN': '操作' },
          form: { jsonSchema: { type: 'object', properties: { name: { type: 'string' } } } },
          onSuccessRefresh: ['list', 'detail'],
        },
      ],
      onExecute,
    );

    await waitFor(() => expect(listCalls.length).toBe(1));
    // The detail has no autoRun/refreshOn: it does not run before the action and refreshes only after success
    expect(detailCalls.length).toBe(0);

    fireEvent.click(screen.getByText('2'));
    await waitFor(() => expect(listCalls.length).toBe(2));
    expect(listCalls[1]).toMatchObject({ page: 2, pageSize: 20, offset: 20 });

    fireEvent.click(screen.getByTestId('form-submit')); // action success -> refresh list + detail
    await waitFor(() => expect(listCalls.length).toBe(3));
    expect(listCalls[2]).toMatchObject({ page: 2, pageSize: 20, offset: 20 }); // list keeps its page
    expect(detailCalls.length).toBe(1); // detail refreshed alongside
  });
});

/** D3 composite-page table column sorting coverage.
 *
 * Rendered surface (a real antd Table): sortable columns (the generator
 * mechanically marks sortable by the number/datetime data types) get
 * header sort UI. Without pagination antd sorts locally (the compare
 * function: numbers numerically, the rest by string code points, missing
 * values last); with server-side pagination enabled the column uses
 * sorter=true (header UI only) and the sort state is pushed down into the
 * request through the controlled sortOrder (sortBy/sortOrder) and re-runs
 * from the first page -- sorting changes only the result order, not the
 * membership, so it is not part of the filter fingerprint (not written
 * into sectionInputs), and selected rows are not judged stale by sorting;
 * non-sortable columns get no sort UI.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../CompositeRenderer';
import { sortRequestParams } from '../compositeRuntime';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

// the heavy DOM suite hits the default 5s case budget under coverage instrumentation load
jest.setTimeout(20000);

type ExecForm = { form?: Record<string, unknown> };
type ExecResult = { data?: Record<string, unknown> };

const ROWS = [
  { uid: 'u01', name: 'r01', level: 30 },
  { uid: 'u02', name: 'r02', level: 10 },
  { uid: 'u03', name: 'r03', level: 20 },
];

const ROWS25 = Array.from({ length: 25 }, (_, i) => ({
  uid: `u${String(i + 1).padStart(2, '0')}`,
  name: `r${String(i + 1).padStart(2, '0')}`,
  level: 25 - i,
}));

const levelCol = {
  key: 'level',
  title: { 'zh-CN': '等级' },
  dataType: 'number' as const,
  sortable: true,
};
const uidCol = { key: 'uid', title: { 'zh-CN': 'UID' }, dataType: 'string' as const };
const nameCol = { key: 'name', title: { 'zh-CN': '昵称' }, dataType: 'string' as const };

const tableSection = (
  overrides: Partial<CompositeSection> = {},
  tableOverrides: Record<string, unknown> = {},
): CompositeSection => ({
  key: 'list',
  bindingId: 'b-table',
  view: 'table',
  title: { 'zh-CN': '玩家' },
  autoRun: true,
  table: {
    columns: [levelCol, uidCol, nameCol],
    selection: { multiple: true, identityKey: 'uid' },
    pagination: { enabled: false },
    ...tableOverrides,
  } as CompositeSection['table'],
  ...overrides,
});

/** Executor stand-in: the table slices for real by page/offset and records every request's params. */
const makeExecutor =
  (calls: Array<Record<string, unknown>>, rows: Array<Record<string, unknown>> = ROWS25) =>
  async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
    if (bindingId !== 'b-table') return { data: { ok: true } };
    const form = context.form ?? {};
    calls.push({ ...form });
    const page = Number(form.page) || 1;
    const size = Number(form.pageSize) || 20;
    const offset = Number(form.offset ?? (page - 1) * size);
    return { data: { items: rows.slice(offset, offset + size), total: rows.length } };
  };

const renderComposite = (sections: CompositeSection[], onExecute: unknown): void => {
  render(
    <App>
      <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
    </App>,
  );
};

/** Row order: antd Table rows carry data-row-key; take each row's in-row name in DOM order. */
const rowOrder = (names: string[]): string[] => {
  const rows = Array.from(document.querySelectorAll('tbody tr[data-row-key]'));
  return rows
    .map((tr) => names.find((n) => (tr.textContent ?? '').includes(n)) ?? '')
    .filter(Boolean);
};

/** Click the header to trigger sorting (antd's sort clicks land on the column header's .ant-table-column-sorters). */
const clickSort = (title: string): void => {
  fireEvent.click(
    screen.getByText(title).closest('th')!.querySelector('.ant-table-column-sorters')!,
  );
};

describe('D3 排序请求参数', () => {
  it('无排序状态不下发排序键；asc/desc 归一', () => {
    expect(sortRequestParams(undefined)).toEqual({});
    expect(sortRequestParams({ field: 'level', order: 'asc' })).toEqual({
      sortBy: 'level',
      sortOrder: 'asc',
    });
    expect(sortRequestParams({ field: 'level', order: 'desc' })).toEqual({
      sortBy: 'level',
      sortOrder: 'desc',
    });
    expect(sortRequestParams({ field: '', order: 'asc' })).toEqual({});
  });
});

describe('D3 组合页表格客户端排序', () => {
  it('可排序列表头可排序并本地重排；不可排序列无排序 UI', async () => {
    renderComposite(
      [tableSection({}, { pagination: { enabled: false } })],
      makeExecutor([] as Array<Record<string, unknown>>, ROWS),
    );
    await screen.findByText('r01');
    expect(rowOrder(['r01', 'r02', 'r03'])).toEqual(['r01', 'r02', 'r03']);

    const levelTh = screen.getByText('等级').closest('th');
    expect(levelTh).toHaveClass('ant-table-column-has-sorters');
    // the UID column is not sortable: no sort UI
    expect(screen.getByText('UID').closest('th')).not.toHaveClass('ant-table-column-has-sorters');

    // one click = ascending (numeric 10/20/30)
    clickSort('等级');
    await waitFor(() => expect(rowOrder(['r01', 'r02', 'r03'])).toEqual(['r02', 'r03', 'r01']));
    // clicking again = descending
    clickSort('等级');
    await waitFor(() => expect(rowOrder(['r01', 'r02', 'r03'])).toEqual(['r01', 'r03', 'r02']));
  });
});

describe('D3 组合页表格服务端排序', () => {
  it('分页启用时点击排序下推 sortBy/sortOrder 并回首页', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite(
      [
        tableSection(
          {},
          { pagination: { enabled: true, defaultSize: 20, pageSizes: [10, 20, 50] } },
        ),
      ],
      makeExecutor(calls),
    );

    await waitFor(() => expect(calls.length).toBe(1));
    expect(calls[0]).toMatchObject({ page: 1, pageSize: 20 });
    expect(calls[0]).not.toHaveProperty('sortBy');

    // turn to page 2
    fireEvent.click(screen.getByText('2'));
    await waitFor(() => expect(calls.length).toBe(2));
    expect(calls[1]).toMatchObject({ page: 2 });

    // sorting: back to the first page + the sort params pushed down
    clickSort('等级');
    await waitFor(() => expect(calls.length).toBe(3));
    expect(calls[2]).toMatchObject({ page: 1, sortBy: 'level', sortOrder: 'asc' });
    await waitFor(() =>
      expect(screen.getByText('等级').closest('th')).toHaveClass('ant-table-column-sort'),
    );

    // clicking again: the same column toggles to descending
    clickSort('等级');
    await waitFor(() => expect(calls.length).toBe(4));
    expect(calls[3]).toMatchObject({ page: 1, sortBy: 'level', sortOrder: 'desc' });
  });

  it('排序不属于筛选指纹：已选行不因排序被判过期', async () => {
    const upstreamResults = [{ q: '甲' }, { q: '乙' }];
    let upstreamIndex = 0;
    const calls: Array<Record<string, unknown>> = [];
    const onExecute = async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
      const form = context.form ?? {};
      if (bindingId === 'b-up') return { data: upstreamResults[upstreamIndex++] };
      return makeExecutor(calls)(bindingId, context);
    };
    renderComposite(
      [
        { key: 'upstream', bindingId: 'b-up', view: 'fields', title: { 'zh-CN': '查询条件' } },
        tableSection(
          { refreshOn: ['upstream'], autoRun: false },
          {
            pagination: { enabled: true, defaultSize: 20, pageSizes: [10, 20, 50] },
          },
        ),
      ],
      onExecute,
    );

    // the upstream executes -> the table re-runs with the conditions
    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]);
    await waitFor(() => expect(calls.length).toBe(1));
    await screen.findByText('r01');

    fireEvent.click(
      screen.getByText('r01').closest('tr')!.querySelector('input[type="checkbox"]')!,
    );
    await waitFor(() =>
      expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 1 项'),
    );
    expect(screen.queryByTestId('selection-stale')).not.toBeInTheDocument();

    // a sort re-run: no selection reconciliation notice (sort params do not enter sectionInputs/the fingerprint)
    clickSort('等级');
    await waitFor(() => expect(calls.length).toBe(2));
    expect(calls[1]).toMatchObject({ sortBy: 'level', sortOrder: 'asc' });
    expect(screen.queryByTestId('selection-stale')).not.toBeInTheDocument();

    // control group: only a real upstream condition change prompts reconciliation
    fireEvent.click(buttons[0]);
    await waitFor(() => expect(calls.length).toBe(3));
    await waitFor(() => expect(screen.getByTestId('selection-stale')).toBeInTheDocument());
  });
});

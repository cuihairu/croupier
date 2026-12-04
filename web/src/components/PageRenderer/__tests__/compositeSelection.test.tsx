/** D2 composite-page table row selection (batch target reconciliation)
 * coverage.
 *
 * Rendered surface (a real antd Table): with multiple=true, checkbox
 * multi-select + the selection bar (selected count / visible on this page /
 * target list / clear / filter-change reconciliation); when selections are
 * kept across pages the count and visible numbers update in the same terms,
 * and the rowSelected event still fires from the first row (the same runtime
 * write path as single select). Unenabled (the default) keeps the existing
 * single-select radio with no selection bar -- the rowSelected semantics
 * are unchanged.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../CompositeRenderer';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

// the heavy DOM suite hits the default 5s case budget under coverage instrumentation load
jest.setTimeout(20000);

type ExecForm = { form?: Record<string, unknown> };
type ExecResult = { data?: Record<string, unknown> };

const ROWS25 = Array.from({ length: 25 }, (_, i) => ({
  uid: `u${String(i + 1).padStart(2, '0')}`,
  name: `r${String(i + 1).padStart(2, '0')}`,
}));

const col = { key: 'uid', title: { 'zh-CN': 'UID' }, dataType: 'string' as const };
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
    columns: [col, nameCol],
    selection: { multiple: true, identityKey: 'uid' },
    pagination: { enabled: true, defaultSize: 20, pageSizes: [10, 20, 50] },
    ...tableOverrides,
  } as CompositeSection['table'],
  ...overrides,
});

/** Executor stand-in: the table slices for real by page/offset; the downstream event form returns an empty success. */
const makeExecutor =
  (calls: Array<Record<string, unknown>>) =>
  async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
    if (bindingId !== 'b-table') return { data: { ok: true } };
    const form = context.form ?? {};
    calls.push({ ...form });
    const page = Number(form.page) || 1;
    const size = Number(form.pageSize) || 20;
    const offset = Number(form.offset ?? (page - 1) * size);
    return { data: { items: ROWS25.slice(offset, offset + size), total: ROWS25.length } };
  };

const renderComposite = (sections: CompositeSection[], onExecute: unknown): void => {
  render(
    <App>
      <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
    </App>,
  );
};

/** Row checkbox: located by the in-row cell text (the antd native checkbox input). */
const rowCheckbox = (name: string): HTMLInputElement => {
  const cell = screen.getByText(name).closest('tr');
  return cell!.querySelector('input[type="checkbox"]') as HTMLInputElement;
};

describe('D2 组合页表格多选与选择栏', () => {
  it('勾选行后显示已选计数；跨页保留选择时显示本页可见数', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite([tableSection()], makeExecutor(calls));
    await waitFor(() => expect(calls.length).toBe(1));
    await screen.findByText('r01');

    fireEvent.click(rowCheckbox('r01'));
    await waitFor(() =>
      expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 1 项'),
    );
    // same-page selection: no visible-on-this-page number (nothing spans pages, so no notice)
    expect(screen.queryByTestId('selection-visible')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('2'));
    await screen.findByText('r21');
    // page 2: u01 is not in this page's result set -> the total holds, visible on this page 0
    expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 1 项');
    expect(screen.getByTestId('selection-visible')).toHaveTextContent('本页可见 0 项');

    fireEvent.click(rowCheckbox('r21'));
    await waitFor(() =>
      expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 2 项'),
    );
    expect(screen.getByTestId('selection-visible')).toHaveTextContent('本页可见 1 项');
  });

  it('rowSelected 事件以首行触发（与单选同一运行时写入路径）', async () => {
    const calls: Array<Record<string, unknown>> = [];
    const onExecute = jest.fn().mockImplementation(makeExecutor(calls));
    const mailForm: CompositeSection = {
      key: 'mailForm',
      bindingId: 'b-form',
      view: 'form',
      title: { 'zh-CN': '发邮件' },
      form: { jsonSchema: { type: 'object', properties: { uid: { type: 'string' } } } },
    };
    renderComposite(
      [
        tableSection({
          events: [
            {
              event: 'rowSelected',
              action: {
                kind: 'runBinding',
                target: 'mailForm',
                params: { uid: '{{list.selectedRow.uid}}' },
              },
            },
          ],
        }),
        mailForm,
      ],
      onExecute,
    );
    await screen.findByText('r01');

    fireEvent.click(rowCheckbox('r01'));
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-form', { form: { uid: 'u01' } }));
  });

  it('目标清单：列出全部已选对象，身份列置前', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite([tableSection()], makeExecutor(calls));
    await screen.findByText('r01');

    fireEvent.click(rowCheckbox('r01'));
    fireEvent.click(rowCheckbox('r02'));
    await waitFor(() =>
      expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 2 项'),
    );

    fireEvent.click(screen.getByRole('button', { name: '查看目标清单' }));
    await screen.findByText('已选目标清单（2 项）');
    const modal = within(document.querySelector('.ant-modal') as HTMLElement);
    expect(modal.getByText('u01')).toBeInTheDocument();
    expect(modal.getByText('u02')).toBeInTheDocument();
    // identity columns come first (UID before nickname)
    expect(modal.getAllByRole('columnheader')[0]).toHaveTextContent('UID');
  });

  it('取消选择：清空计数并隐藏选择栏', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite([tableSection()], makeExecutor(calls));
    await screen.findByText('r01');

    fireEvent.click(rowCheckbox('r01'));
    await waitFor(() =>
      expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 1 项'),
    );

    fireEvent.click(screen.getByRole('button', { name: '取消选择' }));
    await waitFor(() => expect(screen.queryByTestId('selection-count')).not.toBeInTheDocument());
    expect(screen.queryByTestId('selection-visible')).not.toBeInTheDocument();
    // the row checkbox returns to unchecked
    await waitFor(() => expect(rowCheckbox('r01').checked).toBe(false));
  });
});

describe('D2 筛选变更后的旧选择处理', () => {
  it('筛选变化后提示核对，清除选择后提示消失；翻页不计筛选变更', async () => {
    const upstreamResults = [{ q: '甲' }, { q: '乙' }];
    let upstreamIndex = 0;
    const calls: Array<Record<string, unknown>> = [];
    const onExecute = async (bindingId: string, context: ExecForm): Promise<ExecResult> => {
      const form = context.form ?? {};
      if (bindingId === 'b-up') return { data: upstreamResults[upstreamIndex++] };
      calls.push({ ...form });
      const page = Number(form.page) || 1;
      const size = Number(form.pageSize) || 20;
      const offset = Number(form.offset ?? (page - 1) * size);
      return { data: { items: ROWS25.slice(offset, offset + size), total: ROWS25.length } };
    };
    renderComposite(
      [
        { key: 'upstream', bindingId: 'b-up', view: 'fields', title: { 'zh-CN': '查询条件' } },
        tableSection({ refreshOn: ['upstream'], autoRun: false }),
      ],
      onExecute,
    );

    // the upstream's first execution -> the table re-runs with the conditions
    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]);
    await waitFor(() => expect(calls.length).toBe(1));
    await screen.findByText('r01');

    fireEvent.click(rowCheckbox('r01'));
    await waitFor(() =>
      expect(screen.getByTestId('selection-count')).toHaveTextContent('已选择 1 项'),
    );
    expect(screen.queryByTestId('selection-stale')).not.toBeInTheDocument();

    // paging is not a filter change: keeping across pages does not trigger the reconciliation notice
    fireEvent.click(screen.getByText('2'));
    await screen.findByText('r21');
    expect(screen.queryByTestId('selection-stale')).not.toBeInTheDocument();

    // an upstream condition change -> the table re-runs -> the stale selection asks for reconciliation
    fireEvent.click(buttons[0]);
    await waitFor(() => expect(calls.length).toBe(3));
    await waitFor(() => expect(screen.getByTestId('selection-stale')).toBeInTheDocument());
    expect(screen.getByTestId('selection-stale')).toHaveTextContent('筛选条件已变更');

    // after clearing the selection the notice disappears
    fireEvent.click(screen.getByRole('button', { name: '取消选择' }));
    await waitFor(() => expect(screen.queryByTestId('selection-stale')).not.toBeInTheDocument());
  });
});

describe('D2 缺省单选保持', () => {
  it('未配置选择：保持 radio、无选择栏', async () => {
    const calls: Array<Record<string, unknown>> = [];
    renderComposite(
      [tableSection({}, { selection: undefined, pagination: { enabled: false } })],
      makeExecutor(calls),
    );
    await screen.findByText('r01');

    const radios = document.querySelectorAll('input[type="radio"]');
    expect(radios.length).toBeGreaterThan(0);
    expect(document.querySelectorAll('input[type="checkbox"]').length).toBe(0);
    fireEvent.click(radios[0]);
    // the default single-select does not render the selection bar (target reconciliation is a multi-select-only capability),
    // and the rowSelected event semantics are covered by compositeSelectedRow
    expect(screen.queryByTestId('selection-count')).not.toBeInTheDocument();
  });
});

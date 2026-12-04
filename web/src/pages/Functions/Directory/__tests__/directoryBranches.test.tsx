/**
 * The useDirectoryPage residual branches (a hook-level Harness,
 * avoiding the whole-page heavy components):
 * 1. buildInvokePath concatenation and the row action "invoke
 *    function"'s history.push wiring;
 * 2. reload's non-Error rejection -> the localized load-failure copy;
 * 3. reloadFloors fetch failure -> silent degradation (the column
 *    keeps the old value, no throw);
 * 4. headerActions' "refresh" wiring -> triggers reload;
 * 5. drawerActions' "invoke function" -> jumps to the invoke page
 *    and closes the drawer.
 *
 * Known unreachable: handleViewDetail's outer catch (lines 201-208)
 * -- `{...record}` and the statements after it do not throw;
 * listFunctionInstances' exceptions are already swallowed by the
 * inner try/catch, so the outer catch has no entry path under the
 * current implementation.
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import useDirectoryPage from '../useDirectoryPage';
import { history } from '@umijs/max';
import { getFunctionSummary } from '@/services/api/functions-enhanced';
import { batchSetFunctionVersionFloor, listFunctionVersionFloors } from '@/services/api/functions';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

jest.mock('@umijs/max', () => {
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  // a stable reference: the reload effect depends on intl; a fresh object per render would rebuild without end
  const intl = { formatMessage };
  return {
    __esModule: true,
    useIntl: () => intl,
    getIntl: () => intl,
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api', () => ({
  listDescriptors: jest.fn().mockResolvedValue({ functions: [] }),
  listFunctionInstances: jest.fn().mockResolvedValue({ instances: [] }),
  fetchAssignments: jest.fn().mockResolvedValue({ assignments: {} }),
}));

jest.mock('@/services/api/functions-enhanced', () => ({
  getFunctionSummary: jest.fn(),
}));

// listFunctionVersionHistory is consumed via .then() inside reload and must resolve (otherwise it throws synchronously)
jest.mock('@/services/api/functions', () => ({
  batchSetFunctionVersionFloor: jest.fn(),
  listFunctionVersionFloors: jest.fn(),
  listFunctionVersionHistory: jest.fn().mockResolvedValue({}),
  putFunctionVersionFloor: jest.fn(),
  deleteFunctionVersionFloor: jest.fn(),
}));

// PageSchemaRenderer's dependency graph is too heavy: the target is the onAction routing branch, not the renderer itself
jest.mock('@/components/page-schema/PageSchemaRenderer', () => ({
  renderSchemaActions: (
    props: { onAction: (key: string) => void; flags: Record<string, boolean> },
    actions: Array<{ key: string; label: string; disabledWhen?: string[] }>,
  ) =>
    actions.map((action) => (
      <button
        key={action.key}
        type="button"
        disabled={action.disabledWhen?.some((flag) => props.flags[flag])}
        onClick={() => props.onAction(action.key)}
      >
        {action.label}
      </button>
    )),
}));

jest.mock('@/components/page-schema/icons', () => ({
  resolveSchemaIcon: () => null,
}));

const mockSummary = jest.mocked(getFunctionSummary);
const mockFloors = jest.mocked(listFunctionVersionFloors);
const mockBatch = jest.mocked(batchSetFunctionVersionFloor);
const mockPush = jest.mocked(history.push);

const summaryRow = {
  id: 'player.list',
  version: '1.0.0',
  enabled: true,
  displayName: '玩家列表',
  summary: '查询玩家',
  tags: [],
};

function Harness() {
  const page = useDirectoryPage();
  const actionsColumn = page.columns[page.columns.length - 1];
  const row = page.processedData[0];
  return (
    <div>
      <button
        type="button"
        data-testid="build-path"
        onClick={() => history.push(page.buildInvokePath('player list'))}
      >
        build
      </button>
      {page.processedData.map((item, rowIndex) => (
        <div key={rowIndex} data-testid={`row-${rowIndex}`}>
          {page.columns.map((column, index) =>
            column.render ? (
              <span key={index} data-testid="cell">
                {column.render(null, item, 0)}
              </span>
            ) : null,
          )}
        </div>
      ))}
      <div data-testid="row-actions">
        {row && actionsColumn.render ? actionsColumn.render(null, row, 0) : null}
      </div>
      <div data-testid="header-actions">{page.headerActions}</div>
      <div data-testid="drawer-actions">{page.drawerActions}</div>
      <div data-testid="detail-open">{page.detailVisible ? 'open' : 'closed'}</div>
      <button
        type="button"
        data-testid="open-detail"
        onClick={() => row && page.handleViewDetail(row)}
      >
        open
      </button>
      <button
        type="button"
        data-testid="select-row"
        onClick={() => page.setSelectedRowKeys(['player.list'])}
      >
        select
      </button>
      <button
        type="button"
        data-testid="apply-batch"
        onClick={() => void page.applyBatchFloor('1.0.0')}
      >
        batch
      </button>
    </div>
  );
}

const renderHarness = () =>
  render(
    <AntdApp>
      <Harness />
    </AntdApp>,
  );

beforeEach(() => {
  jest.clearAllMocks();
  mockSummary.mockResolvedValue([summaryRow] as never);
  mockFloors.mockResolvedValue({ 'player.list': '1.0.0' });
  mockBatch.mockResolvedValue({ updated: 1, failed: [] } as never);
});

describe('useDirectoryPage 残余分支', () => {
  it('buildInvokePath 对函数 id 做 URL 编码', async () => {
    renderHarness();
    fireEvent.click(screen.getByTestId('build-path'));
    expect(mockPush).toHaveBeenCalledWith('/functions/invoke?fid=player%20list');
  });

  it('行操作「调用函数」→ push 到调用页（buildInvokePath 接线）', async () => {
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());

    const buttons = within(screen.getByTestId('row-actions')).getAllByRole('button');
    fireEvent.click(buttons[2]);
    expect(mockPush).toHaveBeenCalledWith('/functions/invoke?fid=player.list');
  });

  it('drawer「调用函数」→ push 调用页并关闭抽屉', async () => {
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());

    fireEvent.click(screen.getByTestId('open-detail'));
    await waitFor(() => expect(screen.getByTestId('detail-open').textContent).toBe('open'));

    const drawerButton = within(screen.getByTestId('drawer-actions')).getByRole('button', {
      name: /调用函数/,
    });
    fireEvent.click(drawerButton);
    expect(mockPush).toHaveBeenCalledWith('/functions/invoke?fid=player.list');
    expect(screen.getByTestId('detail-open').textContent).toBe('closed');
  });

  it('header「刷新」→ 重新拉取汇总', async () => {
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalledTimes(1));

    fireEvent.click(
      within(screen.getByTestId('header-actions')).getByRole('button', { name: /刷新/ }),
    );
    await waitFor(() => expect(mockSummary).toHaveBeenCalledTimes(2));
  });

  it('行操作「查看详情」「契约 Schema」→ onOpenDetail/onOpenSchema 接线', async () => {
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());

    const buttons = within(screen.getByTestId('row-actions')).getAllByRole('button');
    fireEvent.click(buttons[0]);
    await waitFor(() => expect(screen.getByTestId('detail-open').textContent).toBe('open'));

    fireEvent.click(buttons[1]);
    expect(mockPush).toHaveBeenCalledWith('/functions/player.list?tab=config&subTab=schema');
  });

  it('未选中行时点抽屉动作 → 早退不跳转', async () => {
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());

    fireEvent.click(
      within(screen.getByTestId('drawer-actions')).getByRole('button', { name: /详情页/ }),
    );
    expect(mockPush).not.toHaveBeenCalled();
  });

  it('未勾选任何行时批量设置 → 早退不发请求', async () => {
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());

    fireEvent.click(screen.getByTestId('apply-batch'));
    await new Promise((resolve) => setTimeout(resolve, 40));
    expect(mockBatch).not.toHaveBeenCalled();
  });

  it('批量请求以非 Error 失败 → 回落通用兜底文案（AUD-030）', async () => {
    // AUD-030: a non-Error rejection value no longer goes straight to String(err) -- extractErrorMessage falls back to the generic copy.
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());
    fireEvent.click(screen.getByTestId('select-row'));
    (mockBatch as unknown as { mockRejectedValueOnce: (v: unknown) => void }).mockRejectedValueOnce(
      'plain-batch-error',
    );

    fireEvent.click(screen.getByTestId('apply-batch'));
    expect(await screen.findByText('请求失败')).toBeInTheDocument();
    expect(screen.getByTestId('detail-open').textContent).toBe('closed');
  });

  it('汇总接口非 Error 拒绝 → 提示国际化「加载失败」', async () => {
    mockSummary.mockRejectedValue('plain-string');
    renderHarness();
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
  });

  it('门槛 map 缺该行 id → minVersion 回退 undefined；批量后拉取失败静默降级', async () => {
    mockSummary.mockResolvedValue([summaryRow, { ...summaryRow, id: 'player.kick' }] as never);
    renderHarness();
    await waitFor(() => expect(mockSummary).toHaveBeenCalled());

    // the second row is not in the floors map -> floors[r.id] || undefined takes the right arm
    // (since #26 the floor column is a dropdown: an empty value shows the unset placeholder and no "at-or-above" badge appears)
    expect(within(screen.getByTestId('row-1')).queryByText(/≥/)).toBeNull();
    expect(within(screen.getByTestId('row-1')).getByText('未设置')).toBeInTheDocument();

    // then the floors fetch fails -> reloadFloors' catch branch: the column keeps the old value, no throw
    mockFloors.mockRejectedValue(new Error('floors down'));
    fireEvent.click(screen.getByTestId('select-row'));
    fireEvent.click(screen.getByTestId('apply-batch'));

    await waitFor(() => expect(mockBatch).toHaveBeenCalledWith(['player.list'], '1.0.0'));
    await waitFor(() => expect(mockFloors).toHaveBeenCalledTimes(2));
    expect(within(screen.getByTestId('row-0')).getByTitle('≥ v1.0.0')).toBeInTheDocument();
    expect(screen.getByTestId('detail-open').textContent).toBe('closed');
  });
});

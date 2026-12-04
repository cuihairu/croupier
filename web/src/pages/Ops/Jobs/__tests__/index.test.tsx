/** Regression tests for the Ops/Jobs task monitoring page
 * Key regressions (this round's fix points):
 * a. The overview's "tasks N" must use the full total (the pagination view), not the current page's rows.length; running/succeeded/failed/function counts are the current-page view and carry a "(current page)" label.
 * b. Cancelling a task must go through modal.confirm twice: both entries, the table row's "cancel" and the detail drawer's - cancelTask is only called after confirming (cancel task), and "back" does not call it.
 * Also covered: filter linkage (status/function/operator/clear), pagination, refresh, the detail drawer, the event-stream subscription (auto-subscribe / manual connect / disconnect / onEvent / onError / onDone), and the refresh-result paths. */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import OpsTasksPage from '../index';
import type { OpsTask } from '@/services/api/ops';
import type { TaskEventHandlers } from '@/services/api/functions';
import type { ReactNode } from 'react';

// antd Table/Drawer/Modal are heavy under jsdom; relax the async waits and the per-test timeout
jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  listOpsTasks: jest.fn(),
  listOpsFunctions: jest.fn(),
  listOpsTaskOperatorOptions: jest.fn(),
}));

jest.mock('@/services/api/functions', () => ({
  cancelTask: jest.fn(),
  fetchTaskResult: jest.fn(),
  subscribeTaskEvents: jest.fn(),
}));

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: (props: { children?: ReactNode }) => <div>{props.children}</div>,
}));

jest.mock('@/components', () => ({
  SummaryOverview: (props: {
    title?: ReactNode;
    items?: { text?: ReactNode; color?: string }[];
    hint?: ReactNode;
  }) => (
    <div data-testid="summary-overview">
      <h2>{props.title}</h2>
      {(props.items || []).map((item, idx) => (
        <span key={idx} className="summary-item">
          {item.text}
        </span>
      ))}
      {props.hint ? <span className="summary-hint">{props.hint}</span> : null}
    </div>
  ),
  StandardListSection: (props: { title?: ReactNode; extra?: ReactNode; children?: ReactNode }) => (
    <section data-testid="list-section">
      <h3>{props.title}</h3>
      {props.extra}
      {props.children}
    </section>
  ),
  StandardFilterBar: (props: { resultText?: ReactNode; controls?: ReactNode }) => (
    <div data-testid="filter-bar">
      <span className="filter-result">{props.resultText}</span>
      {props.controls}
    </div>
  ),
}));

const { listOpsTasks, listOpsFunctions, listOpsTaskOperatorOptions } = jest.requireMock(
  '@/services/api/ops',
) as {
  listOpsTasks: jest.Mock;
  listOpsFunctions: jest.Mock;
  listOpsTaskOperatorOptions: jest.Mock;
};
const { cancelTask, fetchTaskResult, subscribeTaskEvents } = jest.requireMock(
  '@/services/api/functions',
) as {
  cancelTask: jest.Mock;
  fetchTaskResult: jest.Mock;
  subscribeTaskEvents: jest.Mock;
};

const TASKS: OpsTask[] = [
  {
    id: 'task-run-1',
    functionId: 'fn-alpha',
    actor: 'alice',
    gameId: 'game-x',
    env: 'prod',
    state: 'running',
    startedAt: '2026-09-01T10:00:00Z',
    durationMs: 1500,
    addr: '10.0.0.1:9000',
    traceId: 'trace-1',
  },
  {
    id: 'task-ok-2',
    functionId: 'fn-beta',
    actor: 'bob',
    gameId: 'game-x',
    env: 'prod',
    state: 'succeeded',
    startedAt: '2026-09-01T11:00:00Z',
    endedAt: '2026-09-01T11:00:05Z',
    durationMs: 2500,
    addr: '10.0.0.2:9000',
  },
  {
    id: 'task-fail-3',
    functionId: 'fn-alpha',
    actor: 'carol',
    state: 'failed',
    error: 'boom failure',
    durationMs: 0,
  },
  { id: 'task-cancel-4', functionId: 'fn-beta', actor: 'dave', state: 'canceled' },
  { id: 'task-queued-5', functionId: 'fn-gamma', actor: 'erin', state: 'queued' },
  { id: 'task-blank-6', functionId: '', state: '' },
];

const renderPage = () =>
  render(
    <App>
      <ConfigProvider button={{ autoInsertSpace: false }}>
        <OpsTasksPage />
      </ConfigProvider>
    </App>,
  );

const awaitInitialLoad = async () => {
  await waitFor(() => expect(screen.getByText('共 57 条')).toBeInTheDocument());
};

/** Find the table row containing the given text */
const findRow = (text: string) => {
  const row = Array.from(document.querySelectorAll('.ant-table-row')).find((r) =>
    r.textContent?.includes(text),
  );
  if (!row) throw new Error(`table row containing ${text} not found`);
  return row as HTMLElement;
};

/** The detail drawer content container (antd6 uses .ant-drawer-section) */
const drawerPanel = async () => {
  const panel = await waitFor(() => {
    const node = document.querySelector('.ant-drawer-section');
    expect(node).toBeTruthy();
    return node as HTMLElement;
  });
  return panel;
};

/** The handlers of the most recent subscribeTaskEvents call (the page calls it as (taskId, handlers)) */
const lastSubscriptionHandlers = (): TaskEventHandlers => {
  const calls = subscribeTaskEvents.mock.calls as unknown as [string, TaskEventHandlers][];
  const last = calls[calls.length - 1];
  if (!last) throw new Error('subscribeTaskEvents not called yet');
  return last[1];
};

beforeEach(() => {
  listOpsTasks.mockReset();
  listOpsFunctions.mockReset();
  cancelTask.mockReset();
  fetchTaskResult.mockReset();
  subscribeTaskEvents.mockReset();
  // After #23's server-side filter pushdown, the mock must simulate the server filtering by the parameters (the response is the filtered result)
  listOpsTasks.mockImplementation(
    async (params?: { status?: string; functionId?: string; actor?: string }) => {
      let items = TASKS.map((t) => ({ ...t }));
      if (params?.status) items = items.filter((t) => t.state === params.status);
      if (params?.functionId) items = items.filter((t) => t.functionId === params.functionId);
      if (params?.actor) items = items.filter((t) => (t.actor || '') === params.actor);
      return { tasks: items, total: 57 };
    },
  );
  listOpsFunctions.mockResolvedValue({
    functions: [{ id: 'fn-alpha' }, { id: 'fn-beta' }],
  });
  // #23: the aggregated operator options (the server's distinct full set)
  listOpsTaskOperatorOptions.mockResolvedValue([
    { value: 'alice', count: 2 },
    { value: 'bob', count: 1 },
  ]);
  cancelTask.mockResolvedValue(undefined);
  fetchTaskResult.mockResolvedValue({ state: 'succeeded', payload: { ok: true } });
  subscribeTaskEvents.mockImplementation(() => ({ close: jest.fn() }));
});

describe('Ops/Jobs 任务监控页', () => {
  it('初始加载：概览「任务 N」用全量 total，四项指标为当前页口径', async () => {
    renderPage();
    await awaitInitialLoad();

    // The full 57, not the current page's 6 rows
    expect(screen.getByText('任务 57')).toBeInTheDocument();
    expect(screen.queryByText('任务 6')).toBeNull();
    // Current-page view + the label
    expect(screen.getByText('运行中 1（当前页）')).toBeInTheDocument();
    expect(screen.getByText('成功 1（当前页）')).toBeInTheDocument();
    expect(screen.getByText('失败 1（当前页）')).toBeInTheDocument();
    expect(screen.getByText('函数 3（当前页）')).toBeInTheDocument();

    // First-screen request parameters: page/size only
    await waitFor(() => expect(listOpsTasks).toHaveBeenCalledWith({ page: 1, size: 10 }));
    expect(listOpsFunctions).toHaveBeenCalledTimes(1);

    // Table row render: status Tag (including an unknown status and an empty one), duration formatting, game/environment
    expect(screen.getByText('共 57 条')).toBeInTheDocument();
    expect(within(findRow('task-run-1')).getByText('运行中')).toBeInTheDocument();
    expect(within(findRow('task-ok-2')).getByText('已成功')).toBeInTheDocument();
    expect(within(findRow('task-fail-3')).getByText('已失败')).toBeInTheDocument();
    expect(within(findRow('task-cancel-4')).getByText('已取消')).toBeInTheDocument();
    expect(within(findRow('task-queued-5')).getByText('queued')).toBeInTheDocument();
    expect(
      within(findRow('task-blank-6')).getByText('-', { selector: '.ant-tag' }),
    ).toBeInTheDocument();
    expect(within(findRow('task-run-1')).getByText('game-x/prod')).toBeInTheDocument();
    expect(within(findRow('task-run-1')).getByText('1.50s')).toBeInTheDocument();
    expect(within(findRow('task-ok-2')).getByText('2.50s')).toBeInTheDocument();
    expect(within(findRow('task-ok-2')).getByText('10.0.0.2:9000')).toBeInTheDocument();
    // A non-running row renders no cancel button
    expect(within(findRow('task-ok-2')).queryByRole('button', { name: '取消' })).toBeNull();
    expect(within(findRow('task-run-1')).getByRole('button', { name: '取消' })).toBeTruthy();
  });

  it('total 缺失时回退为当前页行数', async () => {
    listOpsTasks.mockResolvedValue({ tasks: [TASKS[0]] });
    renderPage();
    await waitFor(() => expect(screen.getByText('任务 1')).toBeInTheDocument());
    expect(screen.getByText('当前结果 1 个任务')).toBeInTheDocument();
  });

  it('任务列表加载失败：提示错误信息', async () => {
    listOpsTasks.mockRejectedValue(new Error('服务不可用'));
    renderPage();
    expect(await screen.findByText('服务不可用')).toBeInTheDocument();
  });

  it('函数列表加载失败：静默不阻塞页面', async () => {
    listOpsFunctions.mockRejectedValue(new Error('fn error'));
    renderPage();
    await awaitInitialLoad();
    expect(screen.getByText('任务 57')).toBeInTheDocument();
  });

  it('无数据：展示空态文案', async () => {
    listOpsTasks.mockResolvedValue({ tasks: [], total: 0 });
    renderPage();
    expect(
      await screen.findByText('暂时没有任务数据，先触发任务后再回来查看。'),
    ).toBeInTheDocument();
    expect(screen.getByText('任务 0')).toBeInTheDocument();
  });

  it('取消任务（表格入口）：先弹确认，点「返回」不调 cancelTask', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '取消' }));

    // The confirm dialog pops and cancelTask is not called
    expect(
      await screen.findByText('确定取消任务 task-run-1 吗？运行中的执行将被中止。'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '取消任务' })).toBeInTheDocument();
    expect(cancelTask).not.toHaveBeenCalled();

    // The modal.confirm button is unaffected by ConfigProvider autoInsertSpace, which actually renders "back" with a space
    fireEvent.click(screen.getByRole('button', { name: /返\s*回/ }));
    await waitFor(() =>
      expect(screen.queryByText('确定取消任务 task-run-1 吗？运行中的执行将被中止。')).toBeNull(),
    );
    expect(cancelTask).not.toHaveBeenCalled();
  });

  it('取消任务（表格入口）：点「取消任务」确认后调用 cancelTask 并刷新', async () => {
    renderPage();
    await awaitInitialLoad();
    const callsBefore = listOpsTasks.mock.calls.length;
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '取消' }));
    fireEvent.click(await screen.findByRole('button', { name: '取消任务' }));

    await waitFor(() => expect(cancelTask).toHaveBeenCalledWith('task-run-1'));
    // The success message (the table already has one "cancelled" Tag, so the message adds another)
    await waitFor(() => expect(screen.getAllByText('已取消').length).toBeGreaterThanOrEqual(2));
    // Re-load the list after confirming
    await waitFor(() => expect(listOpsTasks.mock.calls.length).toBeGreaterThan(callsBefore));
  });

  it('取消任务失败：提示错误信息', async () => {
    renderPage();
    await awaitInitialLoad();
    cancelTask.mockRejectedValue(new Error('网络中断'));
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '取消' }));
    fireEvent.click(await screen.findByRole('button', { name: '取消任务' }));
    expect(await screen.findByText('网络中断')).toBeInTheDocument();
  });

  it('状态筛选：Select 选中已取消后生效并可清空', async () => {
    renderPage();
    await awaitInitialLoad();

    // Open the status dropdown and select "cancelled"
    const statusSelect = Array.from(document.querySelectorAll('.ant-select')).find((s) =>
      s.textContent?.includes('状态'),
    );
    if (!statusSelect) throw new Error('status select not found');
    fireEvent.mouseDown(statusSelect);
    const option = await waitFor(() => {
      const dropdown = document.querySelector(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
      );
      expect(dropdown).toBeTruthy();
      const hit = Array.from(dropdown?.querySelectorAll('.ant-select-item-option') || []).find(
        (o) => o.textContent === '已取消',
      );
      expect(hit).toBeTruthy();
      return hit as HTMLElement;
    });
    fireEvent.click(option);

    // The request carries status, the Alert shows the effective condition, and the result count is the filtered current-page view
    await waitFor(() =>
      expect(listOpsTasks).toHaveBeenLastCalledWith(
        expect.objectContaining({ status: 'canceled', page: 1 }),
      ),
    );
    expect(await screen.findByText('当前结果 1 个任务')).toBeInTheDocument();
    expect(screen.getByText('当前正在查看筛选后的任务范围')).toBeInTheDocument();
    expect(screen.getByText('已生效条件：状态 已取消')).toBeInTheDocument();

    // Clear the filters
    fireEvent.click(screen.getByRole('button', { name: '清空筛选' }));
    await waitFor(() => expect(listOpsTasks).toHaveBeenLastCalledWith({ page: 1, size: 10 }));
    expect(await screen.findByText('当前结果 6 个任务')).toBeInTheDocument();
    expect(screen.queryByText('当前正在查看筛选后的任务范围')).toBeNull();
  });

  it('函数筛选：选中函数后按 functionId 请求并过滤当前页', async () => {
    renderPage();
    await awaitInitialLoad();

    // Both the function dropdown (showSearch) and the status dropdown render a .ant-select-placeholder text node;
    // exclude the pagination size changer (its placeholder is the page size)
    const fnSelect = Array.from(document.querySelectorAll('.ant-select')).find(
      (s) => s.querySelector('.ant-select-placeholder')?.textContent === '函数',
    );
    if (!fnSelect) throw new Error('function select not found');
    fireEvent.mouseDown(fnSelect);
    const option = await waitFor(() => {
      const dropdown = document.querySelector(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
      );
      expect(dropdown).toBeTruthy();
      const hit = Array.from(dropdown?.querySelectorAll('.ant-select-item-option') || []).find(
        (o) => o.textContent === 'fn-alpha',
      );
      expect(hit).toBeTruthy();
      return hit as HTMLElement;
    });
    fireEvent.click(option);

    await waitFor(() =>
      expect(listOpsTasks).toHaveBeenLastCalledWith(
        expect.objectContaining({ functionId: 'fn-alpha' }),
      ),
    );
    // fn-alpha has two rows, task-run-1 / task-fail-3
    expect(await screen.findByText('已生效条件：函数 fn-alpha')).toBeInTheDocument();
    expect(screen.getByText('当前结果 2 个任务')).toBeInTheDocument();
  });

  it('操作者筛选：服务端聚合下拉选择后按 actor 拉取（#23 过滤下推）', async () => {
    renderPage();
    await awaitInitialLoad();

    // The operator filter moved from a manual Input to a server-aggregated dropdown (the distinct actor full set)
    // antd6 expansion precedent (ResourceCatalog): mouseDown lands on the placeholder element;
    // the options carry no -content suffix class, so take them by text (unique inside the overlay)
    fireEvent.mouseDown(screen.getByText('按操作者过滤'));
    const option = await screen.findByText('alice (2)');
    fireEvent.click(option);

    await waitFor(() =>
      expect(listOpsTasks).toHaveBeenLastCalledWith(expect.objectContaining({ actor: 'alice' })),
    );
    expect(await screen.findByText('已生效条件：操作者 alice')).toBeInTheDocument();
  });

  it('刷新按钮：重新请求任务列表', async () => {
    renderPage();
    await awaitInitialLoad();
    const callsBefore = listOpsTasks.mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(listOpsTasks.mock.calls.length).toBe(callsBefore + 1));
  });

  it('分页：切换到第 2 页按新 page 请求', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(screen.getByTitle('2'));
    await waitFor(() =>
      expect(listOpsTasks).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, size: 10 })),
    );
  });

  it('双击行打开详情抽屉', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.doubleClick(findRow('task-ok-2'));
    const drawer = await drawerPanel();
    expect(within(drawer).getByText('task-ok-2')).toBeInTheDocument();
  });

  it('详情抽屉（运行中任务）：自动订阅事件流，onEvent/onError 追加输出', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));

    const drawer = await drawerPanel();
    // Running: the drawer has a cancel button and a running hint
    expect(within(drawer).getAllByText('task-run-1').length).toBeGreaterThan(0);
    expect(
      within(drawer).getByText('任务仍在运行，优先观察事件流；只有确认需要中止时再取消。'),
    ).toBeInTheDocument();
    expect(within(drawer).getByText('耗时 1.50s')).toBeInTheDocument();
    // Auto-subscribe
    await waitFor(() =>
      expect(subscribeTaskEvents).toHaveBeenCalledWith('task-run-1', expect.anything()),
    );
    expect(
      within(drawer).getByText(
        '还没有事件流输出。运行中的任务可以先连接事件流；已结束任务可能不会再产生新事件。',
      ),
    ).toBeInTheDocument();

    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      handlers.onEvent?.({
        seq: 1,
        type: 'log',
        progress: 0,
        message: 'step-1',
        payload: null,
        createdAt: '',
      });
    });
    expect(await within(drawer).findByText('log: step-1')).toBeInTheDocument();

    await act(async () => {
      handlers.onError?.(new Error('poll broken'));
    });
    expect(await within(drawer).findByText('error: Error: poll broken')).toBeInTheDocument();
  });

  it('详情抽屉：onDone 拉取最终结果并刷新列表', async () => {
    renderPage();
    await awaitInitialLoad();
    const callsBefore = listOpsTasks.mock.calls.length;
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();

    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      await handlers.onDone?.();
    });

    await waitFor(() => expect(fetchTaskResult).toHaveBeenCalledWith('task-run-1'));
    expect(await within(drawer).findByText('结果（succeeded）')).toBeInTheDocument();
    await waitFor(() => {
      // The payload is rendered JSON-indented inside <pre>, matched as a substring
      const matched = within(drawer).getAllByText(
        (_, el) => el?.tagName === 'PRE' && (el.textContent || '').includes('"ok": true'),
      );
      expect(matched.length).toBeGreaterThan(0);
    });
    await waitFor(() => expect(listOpsTasks.mock.calls.length).toBeGreaterThan(callsBefore));
  });

  it('详情抽屉：onDone 拉取结果失败时静默（仍刷新列表）', async () => {
    renderPage();
    await awaitInitialLoad();
    fetchTaskResult.mockRejectedValue(new Error('result gone'));
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    await drawerPanel();

    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      await handlers.onDone?.();
    });
    await waitFor(() => expect(fetchTaskResult).toHaveBeenCalledWith('task-run-1'));
    // The result-not-loaded placeholder is still there
    expect(await screen.findByText('结果尚未加载')).toBeInTheDocument();
  });

  it('详情抽屉（失败任务）：不自动订阅，展示错误信息与 warning 提示', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-fail-3')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();

    expect(
      within(drawer).getByText('任务已经失败，建议先看错误信息，再核对结果和事件流。'),
    ).toBeInTheDocument();
    expect(within(drawer).getByText('错误：boom failure')).toBeInTheDocument();
    expect(within(drawer).getByText('耗时未知')).toBeInTheDocument();
    // A non-running task: no cancel button in the drawer, and no subscription either
    expect(within(drawer).queryByRole('button', { name: '取消' })).toBeNull();
    expect(subscribeTaskEvents).not.toHaveBeenCalled();
    expect(within(drawer).getByText('结果尚未加载')).toBeInTheDocument();
  });

  it('详情抽屉：刷新结果成功/失败与结果卡片分支', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    let drawer = await drawerPanel();
    expect(within(drawer).getByText('任务已结束，可以直接查看结果和事件流。')).toBeInTheDocument();

    // Success: the message shows the status
    fireEvent.click(within(drawer).getByRole('button', { name: '刷新结果' }));
    expect(await screen.findByText('状态：succeeded')).toBeInTheDocument();
    expect(await within(drawer).findByText('结果（succeeded）')).toBeInTheDocument();

    // Failure: a message shows the error
    fetchTaskResult.mockRejectedValueOnce(new Error('查询超时'));
    fireEvent.click(within(drawer).getByRole('button', { name: '刷新结果' }));
    expect(await screen.findByText('查询超时')).toBeInTheDocument();
  });

  it('详情抽屉：结果含 error / 无 payload 的分支', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();

    fetchTaskResult.mockResolvedValueOnce({ state: 'failed', error: 'exec boom' });
    fireEvent.click(within(drawer).getByRole('button', { name: '刷新结果' }));
    expect(await within(drawer).findByText('错误：exec boom')).toBeInTheDocument();

    fetchTaskResult.mockResolvedValueOnce({ state: 'succeeded' });
    fireEvent.click(within(drawer).getByRole('button', { name: '刷新结果' }));
    expect(await within(drawer).findByText('当前还没有结果数据')).toBeInTheDocument();
  });

  it('详情抽屉：手动连接/断开事件流', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();

    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));
    const sub = subscribeTaskEvents.mock.results[0].value as { close: jest.Mock };

    // Connect again: close the previous subscription before creating a new one
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => {
      expect(sub.close).toHaveBeenCalled();
      expect(subscribeTaskEvents).toHaveBeenCalledTimes(2);
    });
    const sub2 = subscribeTaskEvents.mock.results[1].value as { close: jest.Mock };

    fireEvent.click(within(drawer).getByRole('button', { name: '断开' }));
    await waitFor(() => expect(sub2.close).toHaveBeenCalled());

    // After a manual connect, onDone also fetches the result and refreshes
    fetchTaskResult.mockResolvedValueOnce({ state: 'succeeded', payload: [1, 2] });
    const handlers = lastSubscriptionHandlers();
    const callsBefore = listOpsTasks.mock.calls.length;
    await act(async () => {
      await handlers.onDone?.();
    });
    expect(await within(drawer).findByText('结果（succeeded）')).toBeInTheDocument();
    await waitFor(() => expect(listOpsTasks.mock.calls.length).toBeGreaterThan(callsBefore));
  });

  it('详情抽屉：运行中任务的取消入口同样走确认', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    let drawer = await drawerPanel();

    fireEvent.click(within(drawer).getByRole('button', { name: '取消' }));
    expect(
      await screen.findByText('确定取消任务 task-run-1 吗？运行中的执行将被中止。'),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '取消任务' }));

    await waitFor(() => expect(cancelTask).toHaveBeenCalledWith('task-run-1'));
    // The drawer's task status syncs to cancelled (one in the overview stub, one in the Descriptions Tag)
    drawer = await drawerPanel();
    expect((await within(drawer).findAllByText('已取消')).length).toBeGreaterThanOrEqual(1);
  });

  it('关闭抽屉：清理订阅', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    await drawerPanel();
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));
    const sub = subscribeTaskEvents.mock.results[0].value as { close: jest.Mock };

    const closeBtn = await waitFor(() => {
      const btn = document.querySelector('.ant-drawer-close');
      expect(btn).toBeTruthy();
      return btn as HTMLElement;
    });
    fireEvent.click(closeBtn);
    await waitFor(() => expect(sub.close).toHaveBeenCalled());
    // The drawer collapses (jsdom does not unmount the DOM on motion; the open class disappearing is the criterion)
    await waitFor(() => expect(document.querySelector('.ant-drawer-open')).toBeNull());
  });

  it('加载失败兜底：非 Error 拒绝提示「操作失败」，空 message 提示「加载失败」', async () => {
    listOpsTasks.mockRejectedValueOnce('backend gone' as never);
    renderPage();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    listOpsTasks.mockRejectedValueOnce(new Error(''));
    fireEvent.click(screen.getByRole('button', { name: '刷新' }));
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
  });

  it('取消失败兜底：非 Error 拒绝提示「操作失败」，空 message 提示「取消失败」', async () => {
    renderPage();
    await awaitInitialLoad();

    cancelTask.mockRejectedValueOnce('rpc gone' as never);
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '取消' }));
    fireEvent.click(await screen.findByRole('button', { name: '取消任务' }));
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    cancelTask.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '取消' }));
    fireEvent.click(await screen.findByRole('button', { name: '取消任务' }));
    expect(await screen.findByText('取消失败')).toBeInTheDocument();
  });

  it('刷新结果失败兜底：非 Error 拒绝提示「操作失败」，空 message 提示「查询失败」', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();

    fetchTaskResult.mockRejectedValueOnce('storage gone' as never);
    fireEvent.click(within(drawer).getByRole('button', { name: '刷新结果' }));
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    fetchTaskResult.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(drawer).getByRole('button', { name: '刷新结果' }));
    expect(await screen.findByText('查询失败')).toBeInTheDocument();
  });

  it('手动连接后再切运行中任务详情：自动订阅前先关闭残留的旧订阅', async () => {
    renderPage();
    await awaitInitialLoad();

    // A finished task: no auto-subscribe (the effect returns early, no cleanup); a manual connect writes subRef
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));
    const manualSub = subscribeTaskEvents.mock.results[0].value as { close: jest.Mock };
    manualSub.close.mockClear();

    // Switching to a running task: the auto-subscribe effect sees a leftover subRef, closes it first then creates a new one
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(manualSub.close).toHaveBeenCalled());
  });

  it('详情抽屉：actor 缺省时操作者显示「未知操作者」', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-blank-6')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();
    expect(await within(drawer).findByText('未知操作者')).toBeInTheDocument();
  });

  it('手动连接的事件流：message 缺省走 payload、对象 JSON 序列化、字符串直通', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));

    const handlers = lastSubscriptionHandlers();
    // An empty message -> body takes the payload; an object payload -> JSON.stringify
    await act(async () => {
      handlers.onEvent?.({
        seq: 1,
        type: 'log',
        progress: 0,
        message: '',
        payload: { a: 1 },
        createdAt: '',
      });
    });
    expect(await within(drawer).findByText('log: {"a":1}')).toBeInTheDocument();

    // A non-empty message: the string passes straight through (the typeof string branch)
    await act(async () => {
      handlers.onEvent?.({
        seq: 2,
        type: 'log',
        progress: 0,
        message: 'plain-text',
        payload: null,
        createdAt: '',
      });
    });
    expect(await within(drawer).findByText('log: plain-text')).toBeInTheDocument();
  });

  it('自动订阅事件流：message 缺省走 payload、对象 payload JSON 序列化', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));

    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      handlers.onEvent?.({
        seq: 1,
        type: 'log',
        progress: 0,
        message: '',
        payload: { a: 1 },
        createdAt: '',
      });
    });
    expect(await within(drawer).findByText('log: {"a":1}')).toBeInTheDocument();
  });

  it('脏响应兜底：tasks/total/functions 字段缺失时回退空值不崩', async () => {
    listOpsTasks.mockResolvedValueOnce({} as never);
    listOpsFunctions.mockResolvedValueOnce({} as never);
    renderPage();

    // missing tasks -> rows []; missing total -> falls back to the current page's 0 rows; the function dropdown falls back to empty options
    expect(await screen.findByText('任务 0')).toBeInTheDocument();
    expect(screen.getByText('当前结果 0 个任务')).toBeInTheDocument();
  });

  it('下拉筛选点 clear：onChange(undefined) 回退空串并按无条件重拉', async () => {
    renderPage();
    await awaitInitialLoad();

    const statusSelect = Array.from(document.querySelectorAll('.ant-select')).find(
      (s) => s.querySelector('.ant-select-placeholder')?.textContent === '状态',
    ) as HTMLElement;
    const fnSelect = Array.from(document.querySelectorAll('.ant-select')).find(
      (s) => s.querySelector('.ant-select-placeholder')?.textContent === '函数',
    ) as HTMLElement;

    // Status: select -> clear -> back to the unconditional request
    fireEvent.mouseDown(statusSelect);
    fireEvent.click(
      await waitFor(() => {
        const dropdown = document.querySelector(
          '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
        );
        const hit = Array.from(dropdown?.querySelectorAll('.ant-select-item-option') || []).find(
          (o) => o.textContent === '已取消',
        );
        expect(hit).toBeTruthy();
        return hit as HTMLElement;
      }),
    );
    await waitFor(() =>
      expect(listOpsTasks).toHaveBeenLastCalledWith(
        expect.objectContaining({ status: 'canceled' }),
      ),
    );
    fireEvent.mouseDown(statusSelect.querySelector('.ant-select-clear')!);
    fireEvent.click(statusSelect.querySelector('.ant-select-clear')!);
    await waitFor(() => expect(listOpsTasks).toHaveBeenLastCalledWith({ page: 1, size: 10 }));

    // Function: select -> clear -> likewise back to the unconditional request
    fireEvent.mouseDown(fnSelect);
    fireEvent.click(
      await waitFor(() => {
        const dropdown = document.querySelector(
          '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
        );
        const hit = Array.from(dropdown?.querySelectorAll('.ant-select-item-option') || []).find(
          (o) => o.textContent === 'fn-alpha',
        );
        expect(hit).toBeTruthy();
        return hit as HTMLElement;
      }),
    );
    await waitFor(() =>
      expect(listOpsTasks).toHaveBeenLastCalledWith(
        expect.objectContaining({ functionId: 'fn-alpha' }),
      ),
    );
    fireEvent.mouseDown(fnSelect.querySelector('.ant-select-clear')!);
    fireEvent.click(fnSelect.querySelector('.ant-select-clear')!);
    await waitFor(() => expect(listOpsTasks).toHaveBeenLastCalledWith({ page: 1, size: 10 }));
  });

  it('抽屉关闭后点击 header 残留的刷新结果：被 if (!detail) return 守卫拦截', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    await drawerPanel();
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));

    // Close the drawer: detail is set to null. The cancel button in extra disappears with the conditional render and the body's event-stream
    // card is destroyed, leaving only the header's "refresh result" button (the closure's detail is already null)
    fireEvent.click(document.querySelector('.ant-drawer-close')!);
    await waitFor(() => expect(document.querySelector('.ant-drawer-open')).toBeNull());

    const resultBefore = fetchTaskResult.mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: '刷新结果', hidden: true }));
    expect(fetchTaskResult.mock.calls.length).toBe(resultBefore);
  });

  it('订阅 close 抛错（自动订阅链）：切详情/自动订阅 onDone/cleanup 均吞错不崩', async () => {
    subscribeTaskEvents.mockImplementation(() => ({
      close: jest.fn(() => {
        throw new Error('close broken');
      }),
    }));
    renderPage();
    await awaitInitialLoad();

    // A finished task's manual connect writes a bad subscription; switching to a running task: the effect detects the leftover, swallows the close error, then auto-subscribes as usual
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));

    fireEvent.click(within(findRow('task-run-1')).getByRole('button', { name: '查看详情' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(2));

    // Auto-subscribe onDone: the sub.close error is swallowed, yet the result is still fetched and the list refreshed
    const callsBefore = listOpsTasks.mock.calls.length;
    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      await handlers.onDone?.();
    });
    await waitFor(() => expect(fetchTaskResult).toHaveBeenCalledWith('task-run-1'));
    await waitFor(() => expect(listOpsTasks.mock.calls.length).toBeGreaterThan(callsBefore));

    // Switching back to a finished task: the effect cleanup's close error is swallowed and the drawer displays normally
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer2 = await drawerPanel();
    expect(await within(drawer2).findByText('task-ok-2')).toBeInTheDocument();
  });

  it('订阅 close 抛错（手动连接链）：重复连接/断开/onDone 全链吞错', async () => {
    subscribeTaskEvents.mockImplementation(() => ({
      close: jest.fn(() => {
        throw new Error('close broken');
      }),
    }));
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();

    // Connecting again after a connect: the old subscription's close error is swallowed and a new one is still created
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(2));

    // Disconnect: the close error is swallowed
    fireEvent.click(within(drawer).getByRole('button', { name: '断开' }));

    // onDone after reconnecting: both the close and result-fetch failures are swallowed, and the list still refreshes
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(3));
    fetchTaskResult.mockRejectedValueOnce(new Error('result gone'));
    const callsBefore = listOpsTasks.mock.calls.length;
    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      await handlers.onDone?.();
    });
    await waitFor(() => expect(listOpsTasks.mock.calls.length).toBeGreaterThan(callsBefore));
  });

  it('手动连接的事件流：onError 追加错误输出（独立于自动订阅链）', async () => {
    renderPage();
    await awaitInitialLoad();
    fireEvent.click(within(findRow('task-ok-2')).getByRole('button', { name: '查看详情' }));
    const drawer = await drawerPanel();
    fireEvent.click(within(drawer).getByRole('button', { name: '连接' }));
    await waitFor(() => expect(subscribeTaskEvents).toHaveBeenCalledTimes(1));

    const handlers = lastSubscriptionHandlers();
    await act(async () => {
      handlers.onError?.(new Error('manual poll down'));
    });
    expect(await within(drawer).findByText('error: Error: manual poll down')).toBeInTheDocument();
  });
});

// Notes on unreachable branches (the two true sides of `if (!detail) return` that v8 coverage always misses):
// - The cancel button inside the drawer (index.tsx ~594): the button only renders when detail?.state === 'running';
// when detail is null the conditional render disappears outright, so if the DOM exists the closure's detail cannot be empty.
// - The event-stream "connect" button (index.tsx ~868): it sits in a Card in the Drawer body; after the drawer closes
// (detail=null) the body is destroyed, so no leftover node can be clicked.
// Both are TS closure-narrowing defenses; under jsdom there is no way to construct a click state where detail is null.

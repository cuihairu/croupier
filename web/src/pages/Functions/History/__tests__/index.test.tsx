/** function-call history page unit test (coverage sweep: Functions/History/index.tsx 739 lines at 0% -> closed).
 * Locked contract:
 * - the six stat cards (total calls / success /total suffix / failure / running / average duration reusing formatDuration / success-rate total>0 toFixed(1) and the total=0 two arms) + silent load failure (console.warn, cards not rendered);
 * - the list render matrix (six-state badges + unknown status falling back to pending, gameId/env fallback, formatDuration's three positions (ms/s/m) and the default '-', formatTime valid/invalid/default, errorMessage Tooltip red text and '-' fallback, pagination "total N items");
 * - the request payload merge (the toolbar filters merge into params.filters with the query-form fields, form-explicit input takes priority) + the failure wing (extractErrorMessage -> message.error) + the response-absent wing (calls/total || fallback);
 * - the toolbar status dropdown (antd6 Select: mouseDown on the root + visible option content) and the RangePicker (Enter to submit start/end + the clear icon's two arms: set values with startTime/endTime, clearing strips the keys and refetches);
 * - the LightFilter query form (chip -> popover input -> confirm -> submit, merging the three fields functionId/status/gameId);
 * - the refresh button (reload + fetchStats);
 * - the detail drawer (getFunctionCallDetail success-enriched rendering of all fields + response falling back to the row data + the two failure wings (Error.message passthrough / non-object fallback text) + the empty-value shapes (all optional fields '-', no error item, no payload/result card, unknown-status raw-text fallback));
 * - polling (fake timers): when the recent list contains running/pending -> auto-refetch the list and stats every 5s, and no refetch once all are terminal.
 * Mock conventions: the three services/api/function-calls functions jest.mock'd; pro-components / antd / extractErrorMessage use real implementations; @umijs/max locally mocked (defaultMessage is the text, showTotal's defaultMessage already interpolates total).
 * Measurement pitfalls (antd6): the RangePicker single panel, input must be focus + change + keyDown Enter submitted one by one (a bare change + OK does not submit); the clear icon must first mouseEnter before it is DOM-clickable. The LightFilter fields are chips (.ant-pro-core-field-label, same text as the table header, distinguished by the selector), clicking opens the popover (.ant-popover takes the non-hidden instance) whose inner is a unified "please enter" input, the footer's confirm button anchored to button[data-type="confirm"]. the stat cards' value and % suffix belong to different elements (getByText('80.0%') does not match), so anchor the card by .ant-statistic-title and assert the concatenated content. a loading-state table renders the Empty shell — the empty-state assertion must first anchor that the request has been sent. under jsdom the Drawer close animation does not finish (the shell text lingers), so the close wing locks continuity via "reopenable and refetches". the useIntl mock must return a stable instance — fetchStats's useCallback depends on intl, and a new object each render re-triggers the mount effect's stats fetch (distorting the refresh/polling-count assertions). */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import FunctionHistoryPage from '../index';
import type { FunctionCallItem } from '@/services/api/function-calls';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/function-calls', () => ({
  listFunctionCalls: jest.fn(),
  getFunctionCallDetail: jest.fn(),
  getFunctionCallStats: jest.fn(),
}));

// mock*-prefixed variables: the babel-jest hoist whitelist
// intl must be a stable instance — fetchStats's useCallback depends on [filters, intl],
// a new object each render re-triggers the mount effect's stats fetch
const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
};

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import {
  listFunctionCalls,
  getFunctionCallDetail,
  getFunctionCallStats,
} from '@/services/api/function-calls';

const mList = listFunctionCalls as jest.MockedFunction<typeof listFunctionCalls>;
const mDetail = getFunctionCallDetail as jest.MockedFunction<typeof getFunctionCallDetail>;
const mStats = getFunctionCallStats as jest.MockedFunction<typeof getFunctionCallStats>;

const call1: FunctionCallItem = {
  id: 'c1',
  taskId: 'task-aaa',
  functionId: 'fn.demo.query',
  gameId: 'demo',
  env: 'prod',
  actorId: 'admin',
  actorType: 'admin',
  status: 'succeeded',
  agentId: 'agent-1',
  serviceId: 'svc-1',
  startedAt: '2026-09-01T08:30:00Z',
  finishedAt: '2026-09-01T08:30:02Z',
  durationMs: 2500,
  payload: { a: 1 },
  result: { ok: true },
  errorMessage: '',
  retryCount: 2,
  createdAt: '2026-09-01T08:29:59Z',
};
// coverage wing: the running badge, gameId ''/env default, 500ms, startedAt default, red error text
const call2: FunctionCallItem = {
  id: 'c2',
  taskId: 'task-bbb',
  functionId: 'fn.demo.mutate',
  gameId: '',
  status: 'running',
  durationMs: 500,
  errorMessage: 'boom',
  createdAt: '2026-09-01T09:00:00Z',
};
// coverage wing: unknown status falling back to pending, 1.50m, an invalid time string, errorMessage default
const call3: FunctionCallItem = {
  id: 'c3',
  taskId: 'task-ccc',
  functionId: 'fn.other.exec',
  gameId: 'demo',
  env: 'dev',
  status: 'weird',
  durationMs: 90000,
  startedAt: 'not-a-date',
  createdAt: '2026-09-01T10:00:00Z',
};

const startedAtText = new Date('2026-09-01T08:30:00Z').toLocaleString('zh-CN', {
  hour12: false,
});

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ calls: [call1, call2, call3], total: 3, page: 1, pageSize: 20 });
  mDetail.mockResolvedValue({ ...call1 } as never);
  mStats.mockResolvedValue({
    total: 10,
    succeeded: 8,
    failed: 1,
    running: 1,
    cancelled: 0,
    timeout: 0,
    other: 0,
    avgDurationMs: 2500,
  });
});

function renderPage() {
  return render(
    <App>
      <FunctionHistoryPage />
    </App>,
  );
}

/** take the concatenated text of .ant-statistic-content by the stat-card title (value/suffix may be separate elements) */
function statContent(title: string) {
  const titleEl = Array.from(document.querySelectorAll('.ant-statistic-title')).find(
    (n) => n.textContent === title,
  ) as HTMLElement;
  expect(titleEl).not.toBeUndefined();
  const stat = titleEl.closest('.ant-statistic') as HTMLElement;
  return stat.querySelector('.ant-statistic-content')?.textContent ?? '';
}

/** wait for the first fetch to settle (the ProTable 20ms debounce: first lock the row text then anchor the count to the last call) */
async function waitFirstLoad() {
  expect(await screen.findByText('task-aaa')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

/** click the LightFilter chip (same text as the table header, anchored by .ant-pro-core-field-label) -> the popover */
async function openChip(label: string) {
  const chip = Array.from(document.querySelectorAll('.ant-pro-core-field-label')).find((c) =>
    c.textContent?.startsWith(label),
  ) as HTMLElement;
  expect(chip).not.toBeUndefined();
  fireEvent.click(chip);
  const popover = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  return within(popover);
}

/** the LightFilter field query: chip -> input -> confirm (submit triggers a refetch) */
async function searchViaChip(label: string, value: string) {
  const popover = await openChip(label);
  fireEvent.change(popover.getByPlaceholderText('请输入'), { target: { value } });
  fireEvent.click(popover.getByRole('button', { name: /确/ }) as HTMLElement);
}

/** the toolbar status dropdown selects an option (antd6: mouseDown lands on the .ant-select root, click the visible option) */
async function pickToolbarStatus(label: string) {
  const select = document.querySelector('.ant-pro-table-list-toolbar .ant-select') as HTMLElement;
  expect(select).not.toBeNull();
  fireEvent.mouseDown(select);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

/** the in-row detail button (the fixed-right action column: the row's last button) */
function detailButtonOf(rowText: string) {
  const row = screen.getByText(rowText).closest('tr') as HTMLElement;
  const btns = row.querySelectorAll('button');
  const btn = btns[btns.length - 1] as HTMLElement;
  expect(btn).not.toBeFalsy();
  return btn;
}

describe('函数调用历史 统计卡片', () => {
  it('六卡渲染：总数/成功 /total/失败/运行中/平均耗时/成功率 toFixed', async () => {
    renderPage();
    await waitFirstLoad();

    expect(statContent('总调用')).toBe('10');
    expect(statContent('成功')).toBe('8/ 10');
    expect(statContent('失败')).toBe('1');
    expect(statContent('运行中')).toBe('1');
    expect(statContent('平均耗时')).toBe('2.50s'); // avgDurationMs reuses formatDuration
    expect(statContent('成功率')).toBe('80.0%');
  });

  it('total=0 与 avgDurationMs 缺省：成功率 0、平均耗时 -', async () => {
    mStats.mockResolvedValue({
      total: 0,
      succeeded: 0,
      failed: 0,
      running: 0,
      cancelled: 0,
      timeout: 0,
      other: 0,
      avgDurationMs: 0,
    });
    renderPage();
    await waitFirstLoad();

    expect(statContent('成功率')).toBe('0%'); // total=0 -> the numeric 0 does not go through toFixed
    expect(statContent('成功')).toBe('0/ 0');
    expect(statContent('平均耗时')).toBe('-'); // formatDuration(0) fallback
  });

  it('统计加载失败：console.warn 静默、卡片不渲染、列表不受影响', async () => {
    const warnSpy = jest.spyOn(console, 'warn').mockImplementation(() => {});
    mStats.mockRejectedValue(new Error('stats-down'));
    renderPage();
    await waitFirstLoad();

    expect(warnSpy).toHaveBeenCalled();
    expect(screen.queryByText('总调用')).not.toBeInTheDocument();
    expect(screen.getByText('task-aaa')).toBeInTheDocument();
    warnSpy.mockRestore();
  });
});

describe('函数调用历史 列表渲染矩阵', () => {
  it('状态徽标（含未知回退 pending）/兜底列/时间与时长格式化/错误列/分页总数', async () => {
    renderPage();
    await waitFirstLoad();

    // status badges: succeeded/running/unknown falls back to waiting (the stat card and the badge share the same text, so count assertions)
    expect(screen.getAllByText('成功')).toHaveLength(2); // stat card + c1 badge
    expect(screen.getAllByText('运行中')).toHaveLength(2); // stat card + c2 badge
    expect(screen.getByText('等待中')).toBeInTheDocument(); // c3 unknown status falls back

    // the task/function column
    expect(screen.getByText('task-aaa')).toBeInTheDocument();
    expect(screen.getByText('fn.demo.query')).toBeInTheDocument();

    // game/environment: c1/c3 game+Tag; c2 double fallback '-'
    expect(screen.getAllByText('demo')).toHaveLength(2);
    expect(screen.getByText('prod')).toBeInTheDocument();
    expect(screen.getByText('dev')).toBeInTheDocument();

    // agent/executor
    expect(screen.getByText('agent-1')).toBeInTheDocument();
    expect(screen.getByText('admin')).toBeInTheDocument();

    // duration's three positions + default (2.50s on the stat card and inline, duplicated)
    expect(screen.getAllByText('2.50s')).toHaveLength(2);
    expect(screen.getByText('500ms')).toBeInTheDocument();
    expect(screen.getByText('1.50m')).toBeInTheDocument();

    // start time: valid formatting (same expression as the component) / invalid and default '-'
    expect(screen.getAllByText(startedAtText)).toHaveLength(1);
    const dashes = screen.getAllByText('-');
    expect(dashes.length).toBeGreaterThanOrEqual(4); // c2 gameId/startedAt, c3 startedAt, no-error row

    // the error column: red text + the no-error fallback
    expect(screen.getByText('boom')).toBeInTheDocument();

    // the pagination total
    expect(screen.getByText('共 3 条记录')).toBeInTheDocument();

    // the first-fetch payload
    expect(mList).toHaveBeenLastCalledWith({ page: 1, pageSize: 20 });
  });

  it('列表失败翼：message.error 透传后端 message', async () => {
    mList.mockRejectedValue({ response: { data: { message: 'boom-list' } } });
    renderPage();
    expect(await screen.findByText('boom-list')).toBeInTheDocument();
    await waitFor(() => expect(document.querySelector('.ant-empty-description')).not.toBeNull());
  });

  it('响应缺省翼：calls/total 缺省 → 空表 + 共 0 条', async () => {
    mList.mockResolvedValue({} as never);
    renderPage();
    // a loading state already renders the Empty shell; the in-table empty-state assertion must first anchor that the request was sent and settled
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(document.querySelector('.ant-table .ant-empty-description')).not.toBeNull(),
    );
  });
});

describe('函数调用历史 筛选', () => {
  it('LightFilter 查询表单：functionId/status/gameId 合并进载荷', async () => {
    renderPage();
    await waitFirstLoad();

    await searchViaChip('函数ID', 'fn.demo');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ functionId: 'fn.demo', page: 1 }),
      ),
    );

    await searchViaChip('状态', 'failed');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ functionId: 'fn.demo', status: 'failed' }),
      ),
    );

    await searchViaChip('游戏/环境', 'demo');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ functionId: 'fn.demo', status: 'failed', gameId: 'demo' }),
      ),
    );
  });

  it('工具栏状态筛选下拉：status 进载荷', async () => {
    renderPage();
    await waitFirstLoad();

    await pickToolbarStatus('失败');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ status: 'failed', page: 1 }),
      ),
    );
  });

  it('RangePicker：Enter 提交起止（ISO 载荷）→ 清空剥键重查', async () => {
    renderPage();
    await waitFirstLoad();

    const picker = document.querySelector('.ant-picker-range') as HTMLElement;
    const inputs = Array.from(picker.querySelectorAll('input')) as HTMLInputElement[];
    fireEvent.focus(inputs[0]);
    fireEvent.change(inputs[0], { target: { value: '2026-09-01 00:00:00' } });
    fireEvent.keyDown(inputs[0], { key: 'Enter' });
    fireEvent.focus(inputs[1]);
    fireEvent.change(inputs[1], { target: { value: '2026-09-02 12:30:00' } });
    fireEvent.keyDown(inputs[1], { key: 'Enter' });

    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({
          startTime: new Date('2026-09-01T00:00:00').toISOString(),
          endTime: new Date('2026-09-02T12:30:00').toISOString(),
        }),
      ),
    );

    // clear: strips startTime/endTime from filters then refetches
    fireEvent.mouseEnter(picker);
    const clear = picker.querySelector('.ant-picker-clear') as HTMLElement;
    expect(clear).not.toBeNull();
    fireEvent.click(clear);
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ page: 1, pageSize: 20 }));
  });

  it('刷新按钮：列表与统计双拉', async () => {
    renderPage();
    await waitFirstLoad();
    expect(mStats).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(mStats).toHaveBeenCalledTimes(2));
  });
});

describe('函数调用历史 详情抽屉', () => {
  it('主链：详情富化渲染全字段 + payload/result 卡片 + 关闭', async () => {
    mDetail.mockResolvedValue({
      ...call1,
      status: 'failed',
      retryCount: 3,
      serviceId: 'svc-9',
      finishedAt: '2026-09-01T08:30:09Z',
      errorMessage: 'det-boom',
    } as never);
    renderPage();
    await waitFirstLoad();

    fireEvent.click(detailButtonOf('task-aaa'));
    await waitFor(() => expect(mDetail).toHaveBeenCalledWith('c1'));
    expect(await screen.findByText('调用详情')).toBeInTheDocument();

    // description items (detail-enriched values take priority over the row data)
    expect(screen.getByText('svc-9')).toBeInTheDocument();
    expect(screen.getByText('det-boom')).toBeInTheDocument();
    const retryCells = screen.getAllByText('3');
    expect(retryCells.length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText(startedAtText).length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText('2.50s').length).toBeGreaterThanOrEqual(3);

    // payload/result cards (pre raw assertion of keys and values is enough)
    expect(screen.getByText('请求数据')).toBeInTheDocument();
    expect(screen.getByText('响应数据')).toBeInTheDocument();
    const pres = Array.from(document.querySelectorAll('.ant-drawer pre'));
    expect(pres.some((p) => p.textContent?.includes('"a": 1'))).toBe(true);
    expect(pres.some((p) => p.textContent?.includes('"ok": true'))).toBe(true);

    // close: onClose already triggered (under jsdom the antd6 Drawer close animation does not finish and the shell text lingers,
    // so the hidden-state assertion is unreliable — re-opening and refetching the detail locks the interaction continuity)
    fireEvent.click(document.querySelector('.ant-drawer-close') as HTMLElement);
    fireEvent.click(detailButtonOf('task-bbb'));
    await waitFor(() => expect(mDetail).toHaveBeenLastCalledWith('c2'));
  });

  it('详情 response 缺省 → 回落行数据（response || record 翼）', async () => {
    mDetail.mockResolvedValue(undefined as never);
    renderPage();
    await waitFirstLoad();

    fireEvent.click(detailButtonOf('task-bbb'));
    await waitFor(() => expect(mDetail).toHaveBeenCalledWith('c2'));
    // the row-data fallback render: c2's taskId and error message
    expect(await screen.findByText('调用详情')).toBeInTheDocument();
    expect(screen.getAllByText('task-bbb').length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText('boom').length).toBeGreaterThanOrEqual(2);
  });

  it('详情失败两翼：Error.message 透传 / 非 object 走兜底文案，抽屉不打开', async () => {
    renderPage();
    await waitFirstLoad();

    mDetail.mockRejectedValue(new Error('det-fail'));
    fireEvent.click(detailButtonOf('task-aaa'));
    expect(await screen.findByText('det-fail')).toBeInTheDocument();
    expect(screen.queryByText('调用详情')).not.toBeInTheDocument();

    mDetail.mockRejectedValue(undefined);
    fireEvent.click(detailButtonOf('task-aaa'));
    expect(await screen.findByText('获取详情失败')).toBeInTheDocument();
    expect(screen.queryByText('调用详情')).not.toBeInTheDocument();
  });

  it('空值形态：可选字段全兜底、无错误项、无数据卡片、未知状态原文兜底', async () => {
    mDetail.mockResolvedValue({
      id: 'c3',
      taskId: 'task-ccc',
      functionId: 'fn.other.exec',
      status: 'weird',
      createdAt: '',
    } as never);
    renderPage();
    await waitFirstLoad();

    fireEvent.click(detailButtonOf('task-ccc'));
    await waitFor(() => expect(mDetail).toHaveBeenCalledWith('c3'));
    expect(await screen.findByText('调用详情')).toBeInTheDocument();

    // unknown status: the Badge text falls back to the raw (fallback = raw status)
    expect(screen.getAllByText('weird').length).toBeGreaterThanOrEqual(1);
    // the fallback '-' family (gameId/env/agent/service/actor/actorType/the three times/duration)
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(9);
    // retry count default -> 0
    expect(screen.getByText('0')).toBeInTheDocument();
    // no error items and no data card
    expect(screen.queryByText('请求数据')).not.toBeInTheDocument();
    expect(screen.queryByText('响应数据')).not.toBeInTheDocument();
  });
});

describe('函数调用历史 自动刷新轮询（fake timers）', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });
  afterEach(() => {
    jest.useRealTimers();
  });

  it('最近列表含 running/pending → 5s 自动重拉列表与统计', async () => {
    renderPage();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(100);
    });
    expect(mList).toHaveBeenCalledTimes(1);
    expect(mStats).toHaveBeenCalledTimes(1);

    await act(async () => {
      await jest.advanceTimersByTimeAsync(5000);
    });
    expect(mList).toHaveBeenCalledTimes(2);
    expect(mStats).toHaveBeenCalledTimes(2);
  });

  it('全终态列表 → 5s 不自动重拉', async () => {
    mList.mockResolvedValue({ calls: [call1], total: 1, page: 1, pageSize: 20 });
    renderPage();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(100);
    });
    expect(mList).toHaveBeenCalledTimes(1);

    await act(async () => {
      await jest.advanceTimersByTimeAsync(5000);
    });
    expect(mList).toHaveBeenCalledTimes(1);
    expect(mStats).toHaveBeenCalledTimes(1);
  });
});

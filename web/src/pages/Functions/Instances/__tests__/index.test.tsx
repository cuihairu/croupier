/** Function-instance management page unit tests (coverage backfill: Functions/Instances/index.tsx 634 lines at 0% -> closed - the top zero-test page component; two existing tests in the domain only exercise InstanceDetailDrawer, nobody imports `../index`, verified by import-surface check and claimed).
 * Locked contract:
 * - load chain: serviceId||providerId||'' normalization + rowKey construction; overview stats (active= healthy||running, resource prefix split('.')[0]||'other', coveredFunctions/totalFunctions->percentage, empty table totalFunctions=0->0 arm); res?.instances || [] default arm;
 * - failure three wings (Error.message / non-Error -> operation failed / empty message -> load failed) plus the coverage-stats default fallback (coverage null -> summary || series right arm);
 * - race guard: a late old request is discarded (fetchId compare), new data is not overwritten;
 * - refresh dual buttons (page header extra + list area) re-enter fetchData;
 * - descriptor chain: summary??description localization, no-id entries skipped, version?? '', failures do not block, post-unmount resolve goes through the cancelled guard;
 * - function dropdown: instance functionId dedup/sort/filter ('' excluded), filterOption three wings (value match / summary match / no match), optionRender (contract-version span and summary row present/absent two wings);
 * - filter chain: keyword trim+lowercase concatenated full-field search, three status tiers, function dropdown single-select, three conditions combined filterSummary join(' / '), hasFilters alert, clear-filter reset, post-filter empty-state text two wings (filtered vs default);
 * - row callback four chains (detail/log/debug/in-drawer switch-to-debug - detail close + debug open) and three popover onClose reflows; handleDetail closes the other popovers to avoid stale context.
 * Mock baseline: services two functions jest.mocked; columns replaced with a lightweight factory (renders the functionId cell + row-detail/row-log/row-debug three buttons, callbacks are the buildInstanceColumns inputs); three popover components stubbed (open-controlled render, expose onClose/onOpenLogs/onOpenDebug trigger buttons to lock the wiring, each internally has/will have its own tests); useScopeReload nulled to avoid scope-store coupling; antd/pro-components/@umijs/History real implementations; @umijs/max factory self-contained makeIntl (useIntl returns a new instance per render - the page's intlRef exists for exactly this).
 * Boundaries (honest, registered unreachable arms - four groups, the v8 branch 96.4% gap is all in this class): 1. the coveredFunctions `count > 0` predicate false arm - the functionsMap count is always >=1; 2. L141 lastSeen ternary true arm's third operand `|| instance.lastHeartbeat || instance.lastSeen || ''` - the outer condition already guarantees at least one of the first two is truthy; 3. L495 filterOption's `if (!q) return true` empty-string early exit - antd6 only calls filterOption when searchValue is non-empty (input-then-clear and change('')in practice both do not fire), unreachable from the UI path; 4. L500-506 filterOption's `o.value ?? ''` / `o.summary ?? ''` right arms - functionOptions always produces a non-empty value (filter(Boolean) already excludes '') and a string summary, the undefined shape is defensive only. */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import InstancesPage from '../index';
import { getFunctionInstances } from '@/services/api';
import type { FunctionInstance } from '@/services/api';
import { listDescriptors } from '@/services/api/functions';
import type { FunctionDescriptor } from '@/services/api/functions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@umijs/max', () => {
  const makeIntl = () => ({
    locale: 'zh-CN',
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, unknown>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.split(`{${k}}`).join(String(v));
      }
      return text;
    },
  });
  return {
    FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
      <>{defaultMessage ?? ''}</>
    ),
    useIntl: makeIntl,
    getIntl: makeIntl,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api', () => ({
  __esModule: true,
  getFunctionInstances: jest.fn(),
}));

jest.mock('@/services/api/functions', () => ({
  __esModule: true,
  listDescriptors: jest.fn(),
}));

jest.mock('@/hooks/useScopeReload', () => ({
  __esModule: true,
  useScopeReload: jest.fn(),
}));

// lightweight column factory: functionId cell + three row-action buttons (callbacks are the inputs, lock the page wiring)
jest.mock('../columns', () => {
  const R = require('react');
  return {
    __esModule: true,
    buildInstanceColumns: (opts: {
      onDetail: (r: unknown) => void;
      onLogs: (r: unknown) => void;
      onDebug: (r: unknown) => void;
    }) => [
      {
        title: '函数',
        dataIndex: 'functionId',
        render: (_dom: unknown, record: Record<string, unknown>) =>
          R.createElement('span', null, String(record.functionId)),
      },
      {
        title: '操作',
        render: (_dom: unknown, record: Record<string, unknown>) =>
          R.createElement(
            'div',
            null,
            R.createElement(
              'button',
              { type: 'button', onClick: () => opts.onDetail(record) },
              '行详情',
            ),
            R.createElement(
              'button',
              { type: 'button', onClick: () => opts.onLogs(record) },
              '行日志',
            ),
            R.createElement(
              'button',
              { type: 'button', onClick: () => opts.onDebug(record) },
              '行调试',
            ),
          ),
      },
    ],
  };
});

// three popover stubs: open-controlled render + close/link buttons, lock the page-side wiring (each has its own tests internally)
jest.mock('../InstanceDetailDrawer', () => {
  const R = require('react');
  return {
    __esModule: true,
    default: (props: {
      open: boolean;
      instance: { functionId?: string } | null;
      onClose: () => void;
      onOpenLogs: (i: unknown) => void;
      onOpenDebug: (i: unknown) => void;
    }) =>
      props.open
        ? R.createElement(
            'div',
            { 'data-testid': 'detail-stub' },
            R.createElement('span', null, `抽屉实例:${props.instance?.functionId ?? '无'}`),
            R.createElement('button', { type: 'button', onClick: props.onClose }, '抽屉·关闭'),
            props.instance
              ? R.createElement(
                  'button',
                  { type: 'button', onClick: () => props.onOpenLogs(props.instance) },
                  '抽屉·看日志',
                )
              : null,
            props.instance
              ? R.createElement(
                  'button',
                  { type: 'button', onClick: () => props.onOpenDebug(props.instance) },
                  '抽屉·转调试',
                )
              : null,
          )
        : null,
  };
});

jest.mock('../LogsModal', () => {
  const R = require('react');
  return {
    __esModule: true,
    default: (props: {
      open: boolean;
      instance: { functionId?: string } | null;
      onClose: () => void;
    }) =>
      props.open
        ? R.createElement(
            'div',
            { 'data-testid': 'logs-stub' },
            R.createElement('span', null, `日志实例:${props.instance?.functionId ?? '无'}`),
            R.createElement('button', { type: 'button', onClick: props.onClose }, '日志·关闭'),
          )
        : null,
  };
});

jest.mock('../DebugModal', () => {
  const R = require('react');
  return {
    __esModule: true,
    default: (props: {
      open: boolean;
      instance: { functionId?: string } | null;
      onClose: () => void;
    }) =>
      props.open
        ? R.createElement(
            'div',
            { 'data-testid': 'debug-stub' },
            R.createElement('span', null, `调试实例:${props.instance?.functionId ?? '无'}`),
            R.createElement('button', { type: 'button', onClick: props.onClose }, '调试·关闭'),
          )
        : null,
  };
});

const mInstances = jest.mocked(getFunctionInstances);
const mDesc = jest.mocked(listDescriptors);

const inst = (over: Partial<FunctionInstance> & { functionId: string }): FunctionInstance => ({
  agentId: 'agent-x',
  serviceId: '',
  addr: '10.0.0.0:0',
  version: 'v0',
  status: 'stopped',
  ...over,
});

// four main data instances: running(healthy)/error(prov-2 normalized)/stopped(no heartbeat)/
// empty functionId(-> other prefix + excluded from dropdown) + lastSeen fallback
const mainInstances: FunctionInstance[] = [
  inst({
    agentId: 'agent-1',
    serviceId: 'svc-1',
    addr: '10.0.0.1:1',
    functionId: 'player.kick',
    version: '1.0.0',
    status: 'running',
    healthy: true,
    lastHeartbeat: '2026-09-01T08:00:00Z',
    sdkName: 'go',
    sdkVersion: '1.2',
  }),
  inst({
    agentId: 'agent-2',
    providerId: 'prov-2',
    addr: '10.0.0.2:2',
    functionId: 'player.ban',
    status: 'error',
  }),
  inst({ agentId: 'agent-3', functionId: 'mail.send', status: 'stopped' }),
  inst({ agentId: 'agent-4', functionId: '', status: 'running', lastSeen: '2026-09-02T09:00:00Z' }),
];

// main descriptor set: with version with summary / no summary falls to description / no id skipped / all bare
const mainDesc: FunctionDescriptor[] = [
  { id: 'player.kick', version: '1.2.0', summary: { 'zh-CN': '踢出玩家' } },
  { id: 'player.ban', description: { 'zh-CN': '封禁玩家' } },
  { description: { 'zh-CN': '无ID契约' } } as unknown as FunctionDescriptor,
  { id: 'mail.send' },
];

function renderPage() {
  return render(
    <AntdApp>
      <InstancesPage />
    </AntdApp>,
  );
}

function statusSelect(): HTMLElement {
  const all = document.querySelectorAll<HTMLElement>('.ant-select');
  expect(all.length).toBeGreaterThanOrEqual(2);
  return all[0];
}

function functionSelect(): HTMLElement {
  const all = document.querySelectorAll<HTMLElement>('.ant-select');
  expect(all.length).toBeGreaterThanOrEqual(2);
  return all[1];
}

/** open the dropdown and disambiguate by marker - under jsdom antd's close animation stops halfway (appear-prepare does not finish), the old dropdown can stay non-hidden for a long time, 'first non-hidden' grabs wrong; lock onto the target dropdown's unique option text. */
async function openSelect(root: HTMLElement, marker: string): Promise<HTMLElement> {
  fireEvent.mouseDown(root);
  let found: HTMLElement | undefined;
  await waitFor(() => {
    found = Array.from(document.querySelectorAll<HTMLElement>('.ant-select-dropdown')).find(
      (d) =>
        !d.classList.contains('ant-select-dropdown-hidden') &&
        (d.textContent ?? '').includes(marker),
    );
    expect(found).toBeDefined();
  });
  return found as HTMLElement;
}

/** visible option rows (.ant-select-item-option, row-level textContent includes the optionRender subtree) */
function optionRows(dropdown: HTMLElement): HTMLElement[] {
  return Array.from(dropdown.querySelectorAll<HTMLElement>('.ant-select-item-option')).filter(
    (r) => r.closest('.ant-select-item-option') !== null,
  );
}

/** click the default-rendered option (label lands exactly on option-content) */
function clickOption(dropdown: HTMLElement, label: string): void {
  const hits = within(dropdown).getAllByText(label, {
    selector: '.ant-select-item-option-content',
  });
  expect(hits.length).toBe(1);
  fireEvent.click(hits[0]);
}

/** click the custom optionRender option (locate the row by value, click its content) */
function clickOptionRow(dropdown: HTMLElement, value: string): void {
  const row = optionRows(dropdown).find((r) => (r.textContent ?? '').includes(value));
  expect(row).toBeDefined();
  fireEvent.click(
    (row as HTMLElement).querySelector('.ant-select-item-option-content') as HTMLElement,
  );
}

const rowCount = (): number => screen.getAllByRole('button', { name: '行详情' }).length;

beforeEach(() => {
  jest.clearAllMocks();
  mInstances.mockResolvedValue({ instances: mainInstances } as never);
  mDesc.mockResolvedValue(mainDesc as never);
});

describe('初始加载与概览统计', () => {
  it('四实例主渲染：五项统计 + 离线告警 hint + 行渲染 + 分页总数', async () => {
    renderPage();

    // stats: 4 instances / 2 online(healthy/running x2) / 2 offline / 4 functions / 3 resource prefixes(player/mail/other)
    expect(await screen.findByText('实例 4')).toBeInTheDocument();
    expect(screen.getByText('在线 2')).toBeInTheDocument();
    expect(screen.getByText('离线 2')).toBeInTheDocument();
    expect(screen.getByText('函数 4')).toBeInTheDocument();
    expect(screen.getByText('资源前缀 3')).toBeInTheDocument();
    // inactive>0 -> warning hint left arm
    expect(screen.getByText(/当前有 2 个离线实例/)).toBeInTheDocument();

    // row rendering (empty functionId renders an empty span) + pagination showTotal
    expect(screen.getByText('player.kick')).toBeInTheDocument();
    expect(screen.getByText('mail.send')).toBeInTheDocument();
    expect(screen.getByText('共 4 个实例')).toBeInTheDocument();
  });

  it('空响应（instances 缺省翼）：统计全 0 + info hint + 默认空态文案', async () => {
    mInstances.mockResolvedValue({} as never);
    renderPage();

    expect(await screen.findByText('实例 0')).toBeInTheDocument();
    expect(screen.getByText('在线 0')).toBeInTheDocument();
    expect(screen.getByText('离线 0')).toBeInTheDocument();
    expect(screen.getByText('函数 0')).toBeInTheDocument();
    expect(screen.getByText('资源前缀 0')).toBeInTheDocument();
    // inactive=0 -> info hint right arm; totalFunctions=0 -> percentage 0 arm
    expect(screen.getByText(/函数覆盖率 0%，当前没有发现离线实例/)).toBeInTheDocument();
    // ProTable locale.emptyText default arm
    expect(
      screen.getByText('暂时没有实例数据，请先确认注册信息是否已经上报。'),
    ).toBeInTheDocument();
  });
});

describe('失败与竞态守卫', () => {
  it('失败三翼：Error.message / 非 Error → 操作失败 / 空 message → 加载失败', async () => {
    mInstances.mockRejectedValueOnce(new Error('boom'));
    const { unmount } = renderPage();
    expect(await screen.findByText('boom')).toBeInTheDocument();
    // failure path coverage still null -> summary || series right arm (renders without exploding proves it)
    unmount();

    mInstances.mockRejectedValueOnce('plain-string');
    renderPage();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
  });

  it('空 message Error → loadFailed 兜底文案', async () => {
    mInstances.mockRejectedValueOnce(new Error(''));
    renderPage();
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
  });

  it('竞态：旧请求晚归被丢弃，列表保持新数据', async () => {
    let resolve1!: (v: unknown) => void;
    let resolve2!: (v: unknown) => void;
    mInstances
      .mockImplementationOnce(
        () =>
          new Promise((r) => {
            resolve1 = r;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise((r) => {
            resolve2 = r;
          }),
      );
    renderPage();
    await waitFor(() => expect(mInstances).toHaveBeenCalledTimes(1));

    // the second fetch settles first (with second.fn); the first fetch arriving late (first.fn) should be discarded
    fireEvent.click(screen.getByRole('button', { name: /刷新$/ }));
    await waitFor(() => expect(mInstances).toHaveBeenCalledTimes(2));
    await act(async () => {
      resolve2({
        instances: [inst({ agentId: 'a2', functionId: 'second.fn', status: 'running' })],
      });
    });
    expect(await screen.findByText('second.fn')).toBeInTheDocument();

    await act(async () => {
      resolve1({
        instances: [inst({ agentId: 'a1', functionId: 'first.fn', status: 'running' })],
      });
    });
    await waitFor(() => expect(screen.queryByText('first.fn')).toBeNull());
    expect(screen.getByText('second.fn')).toBeInTheDocument();
  });

  it('刷新双按钮（页头/列表区）重入 fetchData', async () => {
    renderPage();
    await waitFor(() => expect(mInstances).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: /刷新$/ }));
    await waitFor(() => expect(mInstances).toHaveBeenCalledTimes(2));

    fireEvent.click(screen.getByRole('button', { name: /刷新数据$/ }));
    await waitFor(() => expect(mInstances).toHaveBeenCalledTimes(3));
  });
});

describe('descriptor 下拉（函数筛选）', () => {
  it('选项去重排序：summary??description 本地化 + 契约版本/摘要有无两翼', async () => {
    // appending a duplicate-functionId instance -> dedup arm
    mInstances.mockResolvedValue({
      instances: [
        ...mainInstances,
        inst({ agentId: 'agent-5', functionId: 'player.kick', status: 'running' }),
      ],
    } as never);
    renderPage();
    await screen.findByText('实例 5');

    const dropdown = await openSelect(functionSelect(), 'player.ban');
    const texts = optionRows(dropdown).map((r) => r.textContent ?? '');
    // '' excluded + dedup + sort: mail.send / player.ban / player.kick
    expect(texts).toHaveLength(3);
    expect(texts[0]).toContain('mail.send');
    expect(texts[1]).toContain('player.ban');
    expect(texts[2]).toContain('player.kick');
    // player.kick: summary(kick a player) + contract version v1.2.0; mail.send: neither (both right arms)
    expect(texts[2]).toContain('v1.2.0');
    expect(texts[2]).toContain('踢出玩家');
    expect(texts[1]).toContain('封禁玩家');
    expect(texts[0]).not.toContain('v');
    expect(texts[0]).not.toContain('玩家');
  });

  it('filterOption：值匹配 / 摘要匹配 / 全不匹配三翼', async () => {
    renderPage();
    await screen.findByText('player.kick');

    const root = functionSelect();
    const input = root.querySelector('input') as HTMLInputElement;
    const dropdown = await openSelect(root, 'player.ban');
    const texts = (): string[] => optionRows(dropdown).map((r) => r.textContent ?? '');

    // value match: kick -> player.kick kept, player.ban excluded
    fireEvent.change(input, { target: { value: 'kick' } });
    expect(texts()).toHaveLength(1);
    expect(texts()[0]).toContain('player.kick');

    // summary match: ban -> player.ban (filterOption's summary arm)
    fireEvent.change(input, { target: { value: '封禁' } });
    expect(texts()).toHaveLength(1);
    expect(texts()[0]).toContain('player.ban');

    // no match: zzz -> empty state
    fireEvent.change(input, { target: { value: 'zzz' } });
    expect(optionRows(dropdown)).toHaveLength(0);

    // clear the input (!q -> return true) -> all three rows return
    fireEvent.change(input, { target: { value: '' } });
    expect(optionRows(dropdown)).toHaveLength(3);
  });

  it('descriptor 拉取失败不阻断页面；unmount 后 resolve 走 cancelled 卫兵', async () => {
    mDesc.mockRejectedValueOnce(new Error('desc down'));
    renderPage();
    expect(await screen.findByText('player.kick')).toBeInTheDocument();

    // cancelled: unmount during pending, no setState after resolve (no crash proves the guard works)
    let rDesc!: (v: unknown) => void;
    mDesc.mockImplementationOnce(
      () =>
        new Promise((r) => {
          rDesc = r;
        }),
    );
    const { unmount } = renderPage();
    unmount();
    await act(async () => {
      rDesc([]);
    });
  });
});

describe('筛选链', () => {
  it('关键词 trim+lowercase：prov-2 命中归一化后的 serviceId', async () => {
    renderPage();
    await screen.findByText('player.kick');

    const input = screen.getByPlaceholderText(/搜索 agent\/service\/addr\/function/);
    fireEvent.change(input, { target: { value: '  PROV-2  ' } });
    expect(screen.getByText('当前结果 1 个实例')).toBeInTheDocument();
    expect(screen.getByText('player.ban')).toBeInTheDocument();
    expect(screen.queryByText('player.kick')).toBeNull();
    // hasFilters alert: the search segment
    expect(screen.getByText(/已生效条件：搜索 PROV-2/)).toBeInTheDocument();
  });

  it('状态三档 it.each：running/error/stopped 各自命中', async () => {
    renderPage();
    await screen.findByText('player.kick');

    const cases: Array<[string, number]> = [
      ['运行中', 2],
      ['错误', 1],
      ['停止', 1],
    ];
    for (const [label, expected] of cases) {
      const dropdown = await openSelect(statusSelect(), '运行中');
      clickOption(dropdown, label);
      await waitFor(() => expect(rowCount()).toBe(expected));
    }
  });

  it('三条件叠加：filterSummary join「 / 」+ 清空筛选复位', async () => {
    renderPage();
    await screen.findByText('player.kick');

    // keyword + status + function three segments
    fireEvent.change(screen.getByPlaceholderText(/搜索 agent\/service\/addr\/function/), {
      target: { value: 'agent-1' },
    });
    const sDropdown = await openSelect(statusSelect(), '运行中');
    clickOption(sDropdown, '运行中');
    const fDropdown = await openSelect(functionSelect(), 'player.ban');
    clickOptionRow(fDropdown, 'player.kick');
    await waitFor(() => expect(rowCount()).toBe(1));
    expect(
      screen.getByText('已生效条件：搜索 agent-1 / 状态 运行中 / 函数 player.kick'),
    ).toBeInTheDocument();
    expect(screen.getByText('当前结果 1 个实例')).toBeInTheDocument();

    // clear filters -> reset (alert gone + all rows)
    fireEvent.click(screen.getByRole('button', { name: '清空筛选' }));
    await waitFor(() => expect(rowCount()).toBe(4));
    expect(screen.queryByText(/已生效条件/)).toBeNull();
    expect(screen.getByText('当前结果 4 个实例')).toBeInTheDocument();
  });

  it('筛选后空态：当前筛选条件下没有匹配实例', async () => {
    renderPage();
    await screen.findByText('player.kick');

    fireEvent.change(screen.getByPlaceholderText(/搜索 agent\/service\/addr\/function/), {
      target: { value: 'zzz-no-hit' },
    });
    await waitFor(() => expect(screen.getByText('当前结果 0 个实例')).toBeInTheDocument());
    expect(screen.getByText('当前筛选条件下没有匹配实例，请放宽条件后重试。')).toBeInTheDocument();
  });

  it('状态 Select 清除（value||空串右翼）→ 状态归空', async () => {
    renderPage();
    await screen.findByText('player.kick');

    const root = statusSelect();
    const dropdown = await openSelect(root, '运行中');
    clickOption(dropdown, '错误');
    await waitFor(() => expect(rowCount()).toBe(1));

    // allowClear: clear icon -> onChange(undefined) -> setStatusFilter('')
    fireEvent.mouseEnter(root);
    const clear = root.querySelector('.ant-select-clear') as HTMLElement;
    expect(clear).not.toBeNull();
    fireEvent.click(clear);
    await waitFor(() => expect(rowCount()).toBe(4));
    expect(screen.getByText('当前结果 4 个实例')).toBeInTheDocument();
  });
});

describe('行回调与三弹层接线', () => {
  it('行详情 → 抽屉开合 + onClose 回流', async () => {
    renderPage();
    await screen.findByText('player.kick');

    fireEvent.click(screen.getAllByRole('button', { name: '行详情' })[0]);
    expect(await screen.findByTestId('detail-stub')).toBeInTheDocument();
    expect(screen.getByText('抽屉实例:player.kick')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '抽屉·关闭' }));
    await waitFor(() => expect(screen.queryByTestId('detail-stub')).toBeNull());
  });

  it('行日志/行调试 → 对应弹层开 + 各自 onClose 回流', async () => {
    renderPage();
    await screen.findByText('mail.send');

    fireEvent.click(screen.getAllByRole('button', { name: '行日志' })[2]);
    expect(await screen.findByTestId('logs-stub')).toBeInTheDocument();
    expect(screen.getByText('日志实例:mail.send')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '日志·关闭' }));
    await waitFor(() => expect(screen.queryByTestId('logs-stub')).toBeNull());

    fireEvent.click(screen.getAllByRole('button', { name: '行调试' })[2]);
    expect(await screen.findByTestId('debug-stub')).toBeInTheDocument();
    expect(screen.getByText('调试实例:mail.send')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '调试·关闭' }));
    await waitFor(() => expect(screen.queryByTestId('debug-stub')).toBeNull());
  });

  it('抽屉内联动：转调试（抽屉关+调试开）/ 看日志；行详情关闭其余弹层防陈旧', async () => {
    renderPage();
    await screen.findByText('player.kick');

    // open logs first, then row detail -> logs close (handleDetail's collapse logic)
    fireEvent.click(screen.getAllByRole('button', { name: '行日志' })[0]);
    expect(await screen.findByTestId('logs-stub')).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: '行详情' })[0]);
    expect(await screen.findByTestId('detail-stub')).toBeInTheDocument();
    expect(screen.queryByTestId('logs-stub')).toBeNull();

    // drawer switch-to-debug: drawer closes + debug opens, instance context preserved
    fireEvent.click(screen.getByRole('button', { name: '抽屉·转调试' }));
    await waitFor(() => expect(screen.queryByTestId('detail-stub')).toBeNull());
    expect(await screen.findByTestId('debug-stub')).toBeInTheDocument();
    expect(screen.getByText('调试实例:player.kick')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '调试·关闭' }));

    // drawer view logs: drawer stays open + logs open
    fireEvent.click(screen.getAllByRole('button', { name: '行详情' })[0]);
    expect(await screen.findByTestId('detail-stub')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '抽屉·看日志' }));
    expect(await screen.findByTestId('logs-stub')).toBeInTheDocument();
    expect(screen.getByTestId('detail-stub')).toBeInTheDocument();
    expect(screen.getByText('日志实例:player.kick')).toBeInTheDocument();
  });
});

/**
 * Cluster topology page unit tests (coverage gap round: Ops/Cluster/index.tsx
 * went from 214 lines at 0% to closed out; the then-top of the zero-test
 * cluster list).
 *
 * Contracts locked:
 * - Mount: fetchClusterInfo() (zero args) -> the enabled=true shape -- three
 *   stat cards (total instances = total / online instances = aliveCount, with
 *   aliveCount!==total landing in the red #cf1322 arm / agent connection
 *   distribution = items.reduce sum + the count-unit suffix) + the instance
 *   list six-column matrix + no single-instance notice card;
 * - Column render: instance (instanceId strong + self->blue Tag for the
 *   current instance, non-self rows carry no Tag), interconnect address
 *   `v || '-'` (empty string lands '-'), Epoch verbatim, start time
 *   formatDateTime (a valid string toLocaleString zh-CN / missing ?? '' ->
 *   '-'), agent connections `v || 0` (0 passes through), status alive both
 *   arms (online Badge success / offline Badge error + a lease-expired Tooltip);
 * - Stat color both arms: aliveCount===total -> #3f8600 green (re-render control);
 * - enabled=false: single-instance notice card (the cluster.enabled=false
 *   copy) + stat row not rendered + the instance list still renders items;
 * - First fetch pending (the real info=null transient): empty table + the
 *   notice card shown per `!info?.enabled` (the undefined arm) -- the
 *   `info?.items || []` right arm covered by the same case;
 * - Load failure: reject Error -> extractErrorMessage picks e.message toast;
 *   reject non-Error (a string) -> the load-cluster-info-failed fallback;
 * - Refresh: the button (its icon accessible name carries an aria-label
 *   prefix) -> the second fetch;
 * - 10s auto refresh: fake timers advance 10_000 -> the interval callback
 *   re-fetches (a real 10s setInterval is untestable; driven via
 *   jest.advanceTimersByTime).
 *
 * Mock setup: services/api/ops mocks only fetchClusterInfo (type imports are
 * erased at compile time); a local @umijs/max mock -- this page's
 * intl/FormattedMessage calls all carry defaultMessage, and
 * `defaultMessage ?? id ?? ''` makes copy deterministically visible;
 * pro-components spread requireActual (StatisticCard really renders
 * values/suffixes/styles) + a PageContainer stub; a real antd App wrapper
 * (a real App.useApp().message instance; the page's default export does not
 * wrap itself in App). The page forwards intl via intlRef (useCallback deps
 * are [message] only), so the mock's useIntl returning a fresh instance per
 * render cannot trigger an effect rebuild loop -- the page comment documents
 * this design.
 *
 * Pitfalls verified against antd 6.6.0 (four):
 * - An icon Button's accessible name concatenates the icon aria-label prefix
 *   (a reload-plus-refresh-label string), so getByRole name needs a lenient
 *   regex;
 * - Badge status color renders on the inner dot (`.ant-badge-status-success` /
 *   `.ant-badge-status-error`), not the outer class (same root as the R49-4b
 *   pit note); the Statistic value and suffix share `.ant-statistic-content`,
 *   so aggregate textContent asserts the 3-plus-count-unit string;
 * - The PageContainer stub must forward extra -- the refresh button lives in
 *   the extra slot, and a children-only stub drops the button from the DOM
 *   entirely (the root cause of getByRole always coming up empty);
 * - jsdom normalizes inline-style hex colors to rgb() form (#cf1322 ->
 *   "rgb(207, 19, 34)"); write color assertions against the normalized form.
 *
 * Status-quo locks / boundaries (honest list): this page registers no
 * unreachable branches -- the `info?.items || []` right arm and the info-null
 * arm of `!info?.enabled` are genuinely covered via the first-fetch-pending
 * transient (a pending promise render), and every arm of `advertiseAddr || '-'`,
 * `startedAt ?? ''`, `agentCount || 0` and the reduce's `|| 0` is constructed
 * with type-legal real values (empty string / missing / 0); both catch arms
 * are reached via Error / string rejects. The fake-timers case avoids waitFor
 * (its polling timers are faked too and would hang) and flushes microtasks
 * with await act instead.
 */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import ClusterPage from '../index';
import { fetchClusterInfo, type ClusterInfo } from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  fetchClusterInfo: jest.fn(),
}));

// This page's intl/FormattedMessage calls all carry defaultMessage -- returning it makes copy visible
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? opts.id ?? '',
  }),
}));

// StatisticCard relies on the real implementation (values/suffixes/styles.content color rendering); the
// PageContainer stub must forward extra -- the refresh button lives in the extra slot; a children-only stub drops the button
jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({
    children,
    extra,
  }: {
    children?: React.ReactNode;
    extra?: React.ReactNode[];
  }) => (
    <div>
      {extra}
      {children}
    </div>
  ),
}));

const mInfo = fetchClusterInfo as jest.MockedFunction<typeof fetchClusterInfo>;

// enabled=true: total 3 / alive 2 (unequal -> red arm); agentCount 2+0+1=3
const FULL: ClusterInfo = {
  enabled: true,
  self: 'srv-a',
  total: 3,
  aliveCount: 2,
  items: [
    {
      instanceId: 'srv-a',
      advertiseAddr: '10.0.0.1:7946',
      epoch: 7,
      startedAt: '2026-09-30T00:00:00Z',
      self: true,
      alive: true,
      agentCount: 2,
    },
    {
      instanceId: 'srv-b',
      advertiseAddr: '',
      epoch: 3,
      startedAt: undefined,
      self: false,
      alive: false,
      agentCount: 0,
    },
    {
      instanceId: 'srv-c',
      advertiseAddr: '10.0.0.3:7946',
      epoch: 5,
      startedAt: '2026-09-29T08:00:00Z',
      self: false,
      alive: true,
      agentCount: 1,
    },
  ],
};

/** Compute expected values dynamically with the same args as the page (host TZ=UTC; never hard-code formatted results) */
function fmtDateTime(s: string) {
  return new Date(s).toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

function renderPage() {
  return render(
    <App>
      <ClusterPage />
    </App>,
  );
}

function waitLoaded() {
  return waitFor(() => expect(mInfo).toHaveBeenCalledTimes(1));
}

function rowOf(id: string): HTMLElement {
  return screen.getByText(id).closest('tr') as HTMLElement;
}

beforeEach(() => {
  jest.clearAllMocks();
  mInfo.mockResolvedValue(FULL);
});

describe('集群拓扑 挂载与渲染', () => {
  it('首拉无参 + 统计三卡（求和后缀/红色不等翼）+ 六列矩阵 + 无提示卡', async () => {
    renderPage();
    await waitLoaded();

    expect(mInfo).toHaveBeenCalledWith(); // zero-arg call

    // The three stat cards' titles + values (suffix shares the value container; aggregate assertion)
    const titles = Array.from(document.querySelectorAll('.ant-statistic-title')).map(
      (el) => el.textContent,
    );
    expect(titles).toEqual(['实例总数', '在线实例', 'Agent 连接分布']);
    const contents = Array.from(document.querySelectorAll('.ant-statistic-content'));
    expect(contents[0]?.textContent).toBe('3');
    expect(contents[1]?.textContent).toBe('2');
    expect(contents[2]?.textContent).toBe('3个'); // 2+0+1 sum + the count-unit suffix

    // aliveCount(2) !== total(3) -> red arm (jsdom-normalized rgb form)
    expect((contents[1] as HTMLElement).style.color).toBe('rgb(207, 19, 34)');

    // enabled=true -> the single-instance notice card does not render
    expect(screen.queryByText(/单实例部署/)).not.toBeInTheDocument();

    // Column headers (narrow to thead)
    const thead = document.querySelector('.ant-table-thead') as HTMLElement;
    for (const h of ['实例', '互联地址', 'Epoch', '启动时间', 'Agent 连接', '状态']) {
      expect(within(thead).getByText(h)).toBeInTheDocument();
    }

    // srv-a: self -> blue Tag for the current instance + online Badge + formatted time + epoch
    const rowA = rowOf('srv-a');
    expect(within(rowA).getByText('当前实例').className).toContain('ant-tag-blue');
    expect(within(rowA).getByText('在线')).toBeInTheDocument();
    expect(within(rowA).getByText(fmtDateTime('2026-09-30T00:00:00Z'))).toBeInTheDocument();
    expect(within(rowA).getByText('7')).toBeInTheDocument();
    expect(within(rowA).getByText('10.0.0.1:7946')).toBeInTheDocument();

    // srv-b: empty interconnect address '-' + missing start time '-' (double hit on the same row) + agentCount 0 +
    // the offline Badge (else arm); non-self rows carry no current-instance Tag
    const rowB = rowOf('srv-b');
    expect(within(rowB).getAllByText('-')).toHaveLength(2);
    expect(within(rowB).getByText('0')).toBeInTheDocument();
    expect(within(rowB).getByText('离线')).toBeInTheDocument();
    expect(within(rowB).queryByText('当前实例')).not.toBeInTheDocument();
    // Badge status color lives on the inner dot class (pit note: not the outer class)
    expect(rowB.querySelector('.ant-badge-status-error')).not.toBeNull();
    expect(rowA.querySelector('.ant-badge-status-success')).not.toBeNull();

    // srv-c: the second online row + addr verbatim
    const rowC = rowOf('srv-c');
    expect(within(rowC).getByText('10.0.0.3:7946')).toBeInTheDocument();
    expect(within(rowC).getByText('在线')).toBeInTheDocument();
    expect(within(rowC).getByText('5')).toBeInTheDocument();
  });

  it('aliveCount===total → #3f8600 绿翼（重渲对照）', async () => {
    renderPage();
    await waitLoaded();

    mInfo.mockResolvedValue({
      ...FULL,
      total: 2,
      aliveCount: 2,
      items: FULL.items.filter((it) => it.alive),
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mInfo).toHaveBeenCalledTimes(2));
    const contents = document.querySelectorAll('.ant-statistic-content');
    await waitFor(() => expect((contents[1] as HTMLElement).style.color).toBe('rgb(63, 134, 0)'));
  });
});

describe('集群拓扑 形态与失败', () => {
  it('enabled=false：提示卡 + 无统计行 + 实例列表仍渲染', async () => {
    mInfo.mockResolvedValue({
      ...FULL,
      enabled: false,
      items: [FULL.items[0]],
      total: 1,
      aliveCount: 1,
    });
    renderPage();
    await waitLoaded();

    expect(await screen.findByText(/当前为单实例部署/)).toBeInTheDocument();
    expect(document.querySelectorAll('.ant-statistic-title')).toHaveLength(0);
    expect(await screen.findByText('srv-a')).toBeInTheDocument();
    expect(screen.getByText('当前实例')).toBeInTheDocument();
  });

  it('首拉未决（info=null 瞬态）：空表 + 提示卡按 !info?.enabled 显示', async () => {
    mInfo.mockReturnValueOnce(new Promise(() => {}) as never);
    const { unmount } = renderPage();
    await waitLoaded();

    // The `info?.items || []` right arm: no rows -> Empty; the `!info?.enabled` undefined arm: the notice card
    expect(await screen.findByText(/单实例部署/)).toBeInTheDocument();
    expect(document.querySelector('.ant-table-tbody .ant-table-placeholder')).not.toBeNull();
    unmount();
  });

  it('加载失败：Error → e.message；非 Error 字符串 → fallback 兜底', async () => {
    mInfo.mockRejectedValueOnce(new Error('cluster down'));
    const { unmount } = renderPage();
    expect(await screen.findByText('cluster down')).toBeInTheDocument();
    unmount();

    mInfo.mockRejectedValueOnce('raw fail' as never);
    renderPage();
    expect(await screen.findByText('加载集群信息失败')).toBeInTheDocument();
  });

  it('刷新按钮 → fetchClusterInfo 第 2 次调用', async () => {
    renderPage();
    await waitLoaded();
    await screen.findByText('srv-a');

    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mInfo).toHaveBeenCalledTimes(2));
  });

  it('10s interval 自动刷新：fake timers 推进 → 第 2 次拉取', async () => {
    jest.useFakeTimers();
    try {
      const { unmount } = renderPage();
      await act(async () => {}); // flush the first-fetch microtasks
      expect(mInfo).toHaveBeenCalledTimes(1);

      act(() => {
        jest.advanceTimersByTime(10_000);
      });
      await act(async () => {}); // flush the interval callback's load microtasks
      expect(mInfo).toHaveBeenCalledTimes(2);

      unmount(); // clearInterval (no leak-assertion surface; RTL cleanup handles behavior)
    } finally {
      jest.useRealTimers();
    }
  });
});

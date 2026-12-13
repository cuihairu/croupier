/**
 * Data warehouse page unit test (coverage gap round: Analytics/Warehouse/index.tsx
 * 165 lines at 0% -> closeout, top of the zero-test cluster at the time).
 *
 * Locked contracts:
 * - Mount: three concurrent fetches fetchWarehouseDAU({days:14}) /
 *   fetchWarehouseOnline({minutes:60}) / fetchWarehouseRevenue({days:14}) ->
 *   ready form -- skeleton gone, double Line (DAU/minutes-online) + single
 *   Column (daily revenue) mounted;
 * - Data mapping: DAU points flatMap into two series (type 'DAU' and
 *   "new"), values via Number(p.dau||0) / Number(p.newUsers||0), 0 lands in
 *   the right arm); online's minute.slice(11,16) truncation + empty string
 *   lands in '' both arms; revenue's Number(p.revenueCents||0) including 0 in
 *   the right arm -- asserted through the chart mock's data-points
 *   serialization as the full mapped array;
 * - loading transient: three fetches pending -> Card skeleton (children not
 *   mounted, no charts);
 * - disabled form: three fetches reject {response:{status:503}} -> Alert
 *   info (analytics warehouse not enabled + ClickHouse description) + no
 *   charts;
 * - error form and retry: reject {response:{status:500}} (resp exists but
 *   not the 503 arm) / reject null (the `?.response` null arm) / reject
 *   Error (resp undefined arm) all land in Alert error; the retry link
 *   onClick={load} -> the three fetches re-sent and return to ready on
 *   success;
 * - points default: three fetches resolve {} -> `?.points || []` right arm ->
 *   the empty array into the chart.
 * - DATA-007 source disclosure: each of the three responses may carry a
 *   `meta` (state / timezone / freshness / authoritativeTable / approximation
 *   / note). The page keeps the three metas separately and renders, per chart
 *   card, a state tag (ready / no-data / query-failed / not-enabled) plus the
 *   timezone and as-of tags, and -- for every non-ok state -- an Alert
 *   saying the metric has no usable data (not 0). A response without `meta`
 *   renders neither, so the pre-DATA-007 payloads keep their exact form.
 *
 * Mock scope: services/api/analytics mocks only the three fetches (type
 * imports erased at compile time); @ant-design/charts mocks as a placeholder
 * div serializing data into data-points (the chart canvas cannot render in
 * jsdom; the data contract is this page's logic); @umijs/max useIntl uses
 * the zh-CN real catalog (every page id has a locale entry; the
 * disabled/error/retry three groups carry no defaultMessage);
 * pro-components stubs PageContainer only. The page does not consume
 * App.useApp -- no App wrapper needed.
 *
 * Verified pitfalls (antd 6.6.0 measured, two):
 * - Card loading state replaces children with the skeleton (charts not
 *   mounted; asserting "no charts" is more stable than asserting the
 *   skeleton -- both break); an intl id without defaultMessage falls back to
 *   the catalog under the mock, which must supply its own ZH map (the
 *   Invocations suite's same recipe);
 * - the useIntl mock must return a stable singleton -- this page's load is
 *   useCallback(..., [intl]) and there is no Cluster-page intlRef guard, so a
 *   fresh object per render rebuilds the effect every render ->
 *   setStatus('loading') infinite loop (Maximum update depth exceeded);
 *   the production umi useIntl instance is constant, so only the mock side
 *   needs this constraint.
 *
 * Status-quo locks / boundaries (honest list): this page registers no
 * unreachable branches -- the `p.dau||0` etc. four numeric default arms are
 * genuinely covered via 0-value real data (a legal business form); `p.minute
 * ? slice : ''` both arms are covered via full timestamps / empty string;
 * `?.points || []` both arms via the data / default responses; catch's three
 * arms (503 / non-503 with resp / err null) are all genuinely constructed.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import AnalyticsWarehousePage from '../index';
import {
  fetchWarehouseDAU,
  fetchWarehouseOnline,
  fetchWarehouseRevenue,
} from '@/services/api/analytics';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchWarehouseDAU: jest.fn(),
  fetchWarehouseOnline: jest.fn(),
  fetchWarehouseRevenue: jest.fn(),
}));

// the chart canvas cannot render in jsdom -- mocked as a data-serialization placeholder; the data contract is assertable
jest.mock('@ant-design/charts', () => ({
  Line: ({ data }: { data?: unknown[] }) => (
    <div data-testid="mock-line" data-points={JSON.stringify(data ?? [])} />
  ),
  Column: ({ data }: { data?: unknown[] }) => (
    <div data-testid="mock-column" data-points={JSON.stringify(data ?? [])} />
  ),
}));

// zh-CN real catalog (excerpted from locales/zh-CN/pages.ts); ids without defaultMessage
// rely on the catalog; ids with defaultMessage use it directly.
// verified pitfall: useIntl must return a stable singleton -- this page's load is useCallback(..., [intl])
// with no Cluster-page intlRef guard, a fresh object per render -> the effect rebuilds every render ->
// setStatus('loading') infinite loop (Maximum update depth exceeded); on the production side
// the umi useIntl instance is constant, so only the mock side needs this constraint.
jest.mock('@umijs/max', () => {
  const intl = {
    formatMessage: (opts: { id?: string; defaultMessage?: string }) =>
      ({
        'pages.analytics.warehouse.title': '数据仓库',
        'pages.analytics.warehouse.chart.dau': 'DAU / 新增用户（近 14 天）',
        'pages.analytics.warehouse.chart.online': '分钟在线（近 60 分钟）',
        'pages.analytics.warehouse.chart.revenue': '日收入（近 14 天，单位：分）',
        'pages.analytics.warehouse.disabled.title': '分析仓库未启用',
        'pages.analytics.warehouse.disabled.description':
          '当前部署未配置 ClickHouse 分析管道（CLICKHOUSE_DSN）。请为 Server 设置 CLICKHOUSE_DSN 并启用 analytics profile 后重试。',
        'pages.analytics.warehouse.error.title': '数据仓库查询失败',
        'pages.analytics.warehouse.retry': '重试',
        'pages.analytics.warehouse.series.newUsers': '新增',
      })[opts.id ?? ''] ??
      opts.defaultMessage ??
      opts.id ??
      '',
  };
  return { useIntl: () => intl };
});

jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mDAU = fetchWarehouseDAU as jest.MockedFunction<typeof fetchWarehouseDAU>;
const mOnline = fetchWarehouseOnline as jest.MockedFunction<typeof fetchWarehouseOnline>;
const mRevenue = fetchWarehouseRevenue as jest.MockedFunction<typeof fetchWarehouseRevenue>;

// 0-value rows land in each `|| 0` right arm; an empty-string minute lands in the ternary's left false arm
const DAU_RESP = {
  points: [
    { date: '2026-09-01', dau: 120, newUsers: 3 },
    { date: '2026-09-02', dau: 0, newUsers: 0 },
  ],
};
const ONLINE_RESP = {
  points: [
    { minute: '2026-09-30T12:34:56Z', online: 88 },
    { minute: '', online: 0 },
  ],
};
const REVENUE_RESP = {
  points: [
    { date: '2026-09-01', revenueCents: 9999, refundsCents: 0, failed: 0, currency: 'USD' },
    { date: '2026-09-01', revenueCents: 500, refundsCents: 0, failed: 0, currency: 'EUR' },
    { date: '2026-09-02', revenueCents: 0, refundsCents: 5, failed: 1 },
  ],
};

function resolveAll() {
  mDAU.mockResolvedValue(DAU_RESP as never);
  mOnline.mockResolvedValue(ONLINE_RESP as never);
  mRevenue.mockResolvedValue(REVENUE_RESP as never);
}

function rejectAll(err: unknown) {
  mDAU.mockRejectedValue(err as never);
  mOnline.mockRejectedValue(err as never);
  mRevenue.mockRejectedValue(err as never);
}

function pointsOf(el: HTMLElement): unknown[] {
  return JSON.parse(el.getAttribute('data-points') ?? '[]') as unknown[];
}

beforeEach(() => {
  jest.clearAllMocks();
  resolveAll();
});

describe('数据仓库 挂载与映射', () => {
  it('三拉并发（days/minutes 定参）→ ready：图表挂载 + 三组映射数组', async () => {
    render(<AnalyticsWarehousePage />);

    await waitFor(() => expect(mDAU).toHaveBeenCalledWith({ days: 14 }));
    expect(mOnline).toHaveBeenCalledWith({ minutes: 60 });
    expect(mRevenue).toHaveBeenCalledWith({ days: 14 });

    const lines = await screen.findAllByTestId('mock-line');
    expect(lines).toHaveLength(2);
    await waitFor(() => {
      // DAU: each point expands into two series (raw DAU + new), 0 lands in the || 0 right arm
      expect(pointsOf(lines[0])).toEqual([
        { date: '2026-09-01', value: 120, type: 'DAU' },
        { date: '2026-09-01', value: 3, type: '新增' },
        { date: '2026-09-02', value: 0, type: 'DAU' },
        { date: '2026-09-02', value: 0, type: '新增' },
      ]);
    });

    // minutes online: slice(11,16) truncation; empty-string minute lands in the '' arm; online 0 right arm
    expect(pointsOf(lines[1])).toEqual([
      { minute: '12:34', value: 88 },
      { minute: '', value: 0 },
    ]);

    // daily revenue: revenueCents verbatim; 0 lands in the || 0 right arm. DATA-004: each point carries its own
    // currency (type), undeclared currencies land in '-', different currencies are not summed into one merged total.
    const column = await screen.findByTestId('mock-column');
    expect(pointsOf(column)).toEqual([
      { date: '2026-09-01', value: 9999, type: 'USD' },
      { date: '2026-09-01', value: 500, type: 'EUR' },
      { date: '2026-09-02', value: 0, type: '-' },
    ]);

    // skeleton gone after ready
    expect(document.querySelector('.ant-skeleton')).toBeNull();
  });

  it('loading 瞬态：三拉 pending → 骨架 + 图表不挂载', async () => {
    mDAU.mockReturnValueOnce(new Promise(() => {}) as never);
    mOnline.mockReturnValueOnce(new Promise(() => {}) as never);
    mRevenue.mockReturnValueOnce(new Promise(() => {}) as never);
    const { unmount } = render(<AnalyticsWarehousePage />);

    await waitFor(() => expect(mDAU).toHaveBeenCalledTimes(1));
    expect(document.querySelector('.ant-skeleton')).not.toBeNull();
    expect(screen.queryByTestId('mock-line')).toBeNull();
    expect(screen.queryByTestId('mock-column')).toBeNull();
    unmount();
  });

  it('points 缺省（{}）→ `?.points || []` 右翼 → 空数组入图', async () => {
    mDAU.mockResolvedValueOnce({} as never);
    mOnline.mockResolvedValueOnce({} as never);
    mRevenue.mockResolvedValueOnce({} as never);
    render(<AnalyticsWarehousePage />);

    const lines = await screen.findAllByTestId('mock-line');
    const column = await screen.findByTestId('mock-column');
    await waitFor(() => {
      expect(pointsOf(lines[0])).toEqual([]);
      expect(pointsOf(lines[1])).toEqual([]);
      expect(pointsOf(column)).toEqual([]);
    });
  });
});

describe('数据仓库 形态与失败', () => {
  it('503 → disabled：Alert info + ClickHouse 描述 + 无图表', async () => {
    rejectAll({ response: { status: 503 } });
    render(<AnalyticsWarehousePage />);

    expect(await screen.findByText('分析仓库未启用')).toBeInTheDocument();
    expect(screen.getByText(/CLICKHOUSE_DSN/)).toBeInTheDocument();
    expect(document.querySelector('.ant-alert-info')).not.toBeNull();
    expect(screen.queryByTestId('mock-line')).toBeNull();
  });

  it('非 503（resp 存在 / err null / Error）→ error；重试链接重拉回 ready', async () => {
    // arm one: resp exists but status=500
    rejectAll({ response: { status: 500 } });
    const { unmount } = render(<AnalyticsWarehousePage />);
    expect(await screen.findByText('数据仓库查询失败')).toBeInTheDocument();
    expect(document.querySelector('.ant-alert-error')).not.toBeNull();
    unmount();
    jest.clearAllMocks();

    // arm two: reject null -> the `?.response` null arm -> error
    rejectAll(null);
    const second = render(<AnalyticsWarehousePage />);
    expect(await screen.findByText('数据仓库查询失败')).toBeInTheDocument();
    second.unmount();
    jest.clearAllMocks();

    // arm three: reject Error (resp undefined) -> error + retry closed loop
    rejectAll(new Error('warehouse down'));
    render(<AnalyticsWarehousePage />);
    expect(await screen.findByText('数据仓库查询失败')).toBeInTheDocument();

    resolveAll(); // recovered after retry
    // the retry action moved from <a> to a semantic link button (CR-FIX-19 a11y); the role follows the element to button
    fireEvent.click(screen.getByRole('button', { name: /重试/ }));
    await waitFor(() => expect(mDAU).toHaveBeenCalledTimes(2));
    expect(await screen.findAllByTestId('mock-line')).toHaveLength(2);
    expect(document.querySelector('.ant-alert-error')).toBeNull();
  });
});

// DATA-007: the three metrics disclose their own source so an empty chart is
// readable as "no data" instead of "everything is zero".
describe('数据仓库 来源披露（DATA-007）', () => {
  const okMeta = {
    state: 'ok',
    timezone: 'Asia/Shanghai',
    freshness: '2026-09-05T03:00:00Z',
    authoritativeTable: 'analytics.daily_users',
    approximation: 'hll',
  };

  it('ok → 已就绪 + 时区 + 数据截至；不出现无数据提示', async () => {
    mDAU.mockResolvedValue({ ...DAU_RESP, meta: okMeta } as never);
    mOnline.mockResolvedValue({ ...ONLINE_RESP, meta: okMeta } as never);
    mRevenue.mockResolvedValue({ ...REVENUE_RESP, meta: okMeta } as never);
    render(<AnalyticsWarehousePage />);

    await screen.findAllByTestId('mock-line');
    // one per card: DAU / online / revenue
    await waitFor(() => expect(screen.getAllByText('已就绪')).toHaveLength(3));
    expect(screen.getAllByText('Asia/Shanghai')).toHaveLength(3);
    expect(screen.getAllByText(/数据截至: 2026-09-05T03:00:00Z/)).toHaveLength(3);
    expect(screen.queryByText('该指标当前无可用数据（不是 0）')).toBeNull();
  });

  it('no_data / unavailable / disabled → 各自的标签 + 无数据 Alert（不是 0）', async () => {
    mDAU.mockResolvedValue({
      points: [],
      meta: { state: 'no_data', note: '窗口内没有已接入事件' },
    } as never);
    mOnline.mockResolvedValue({
      points: [],
      meta: { state: 'unavailable', note: '查询超时' },
    } as never);
    mRevenue.mockResolvedValue({ points: [], meta: { state: 'disabled' } } as never);
    render(<AnalyticsWarehousePage />);

    await screen.findAllByTestId('mock-line');
    await waitFor(() => expect(screen.getByText('窗口内无数据')).toBeInTheDocument());
    expect(screen.getByText('查询失败')).toBeInTheDocument();
    expect(screen.getByText('未启用')).toBeInTheDocument();

    // three non-ok states -> three alerts; unavailable alone uses the error tone
    expect(screen.getAllByText('该指标当前无可用数据（不是 0）')).toHaveLength(3);
    expect(document.querySelectorAll('.ant-alert-error')).toHaveLength(1);
    expect(document.querySelectorAll('.ant-alert-warning')).toHaveLength(2);
    // the backend note is carried through as the description, verbatim
    expect(screen.getByText('窗口内没有已接入事件')).toBeInTheDocument();
    expect(screen.getByText('查询超时')).toBeInTheDocument();
  });

  it('meta 缺省 → 不渲染任何来源标签（旧响应形态保持不变）', async () => {
    render(<AnalyticsWarehousePage />);
    await screen.findAllByTestId('mock-line');

    expect(screen.queryByText('已就绪')).toBeNull();
    expect(screen.queryByText('该指标当前无可用数据（不是 0）')).toBeNull();
    expect(document.querySelectorAll('.ant-alert')).toHaveLength(0);
  });
});

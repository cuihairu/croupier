/** Analytics/Overview page regression:
 * 1. the KPI cards render the fetchAnalyticsOverview data (antd Statistic's default thousands separators);
 * 2. fetchAnalyticsOverview is called with the empty filter params {};
 * 3. the PageContainer extra export button triggers exportToXLSX (two sheets, summary + series), including the value fallback ('' padding) when the series' three sequence lengths are uneven;
 * 4. the '-' placeholder and the export fallbacks (|| 0 / ?? '') on empty data;
 * 5. Spark's two render paths: an empty sequence (no svg) and one with data (the svg path). */
import React from 'react';
import { render, screen, fireEvent, waitFor, configure } from '@testing-library/react';
import AnalyticsOverviewPage from '../index';
import { fetchAnalyticsOverview } from '@/services/api/analytics';
import { exportToXLSX } from '@/utils/export';

// rendering is slower under coverage instrumentation: widen the async-query and per-case timeouts
configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

jest.mock('@umijs/max', () => {
  // same semantics as tests/setupTests.jsx: returns defaultMessage; plus {placeholder} interpolation
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage }),
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    __formatMessageMock: formatMessage,
  };
});

jest.mock('@/services/api/analytics', () => ({
  fetchAnalyticsOverview: jest.fn(),
}));

jest.mock('@/utils/export', () => ({
  exportToXLSX: jest.fn().mockResolvedValue(undefined),
}));

const mockFetchOverview = jest.mocked(fetchAnalyticsOverview);
const mockExportToXLSX = jest.mocked(exportToXLSX);
const formatMessageMock = (jest.requireMock('@umijs/max') as { __formatMessageMock: jest.Mock })
  .__formatMessageMock;

type OverviewResponse = Awaited<ReturnType<typeof fetchAnalyticsOverview>>;

/** the service-layer return type annotates registeredTotal as always null (the backend is not wired), while the page's OverviewData declares numeric support; a numeric value is injected here via an assertion to cover the KPI card and the export value branch. WAU and retention are already wired to the backend read chain (DATA-027), and retention carries an ok/pending/no_source state. */
const FULL_DATA = {
  dau: 321,
  wau: 654,
  mau: 987,
  newUsers: 58,
  registeredTotal: 1234,
  revenue: 888,
  d1: 45.2,
  d7: 28,
  d30: 12,
  retention: {
    d1: { status: 'ok', value: 45.2, cohorts: 10 },
    d7: { status: 'ok', value: 28, cohorts: 8 },
    d30: { status: 'ok', value: 12, cohorts: 2 },
  },
  payRate: 6.5,
  arpu: 2.5,
  arppu: 38.6,
  series: {
    // newUsers' first point has x=0 (falsy): the export takes t from peakOnline as a fallback; newUsers is longest (3 points):
    // short-sequence rows take '' for po/rv as a fallback; a single-point peakOnline: covers Spark's x1===x0 / y1===y0 normalization branch
    newUsers: [
      [0, 10],
      [1760086400000, 20],
      [1760172800000, 30],
    ],
    peakOnline: [[1760000000000, 100]],
    revenue: [
      [1760000000000, 5000],
      [1760086400000, 6000],
    ],
  },
} as unknown as OverviewResponse;

describe('AnalyticsOverviewPage', () => {
  beforeEach(() => {
    mockFetchOverview.mockReset();
    mockExportToXLSX.mockReset();
    mockExportToXLSX.mockResolvedValue(undefined);
    formatMessageMock.mockReset();
    formatMessageMock.mockImplementation(
      ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    );
  });

  it('渲染 KPI 卡与趋势曲线，fetchAnalyticsOverview 无筛选参数调用', async () => {
    mockFetchOverview.mockResolvedValue(FULL_DATA);
    const { container } = render(<AnalyticsOverviewPage />);

    await waitFor(() => expect(screen.getByText('DAU')).toBeInTheDocument());
    expect(mockFetchOverview).toHaveBeenCalledWith({});

    // the KPI card titles
    for (const title of [
      'DAU',
      'WAU',
      'MAU',
      '新增',
      '注册用户总数',
      '收入',
      '付费率',
      'ARPU',
      'ARPPU',
      'D1 留存',
      'D7 留存',
      'D30 留存',
    ]) {
      expect(screen.getByText(title)).toBeInTheDocument();
    }
    // the KPI values (antd Statistic splits integer/decimal into spans, take the value container's textContent;
    // thousands grouping goes the default: 1234 -> 1,234)
    await waitFor(() => {
      const values = Array.from(container.querySelectorAll('.ant-statistic-content-value')).map(
        (el) => el.textContent,
      );
      expect(values).toEqual([
        '321',
        '654',
        '987',
        '58',
        '1,234',
        '888',
        '6.5',
        '2.5',
        '38.6',
        '45.2',
        '28',
        '12',
      ]);
    });
    // the curve card title + three sparklines (multi-point and single-point both render an svg)
    for (const title of ['每日新增（曲线）', '每日峰值在线（曲线）', '每日收入（曲线）']) {
      expect(screen.getByText(title)).toBeInTheDocument();
    }
    expect(container.querySelectorAll('svg').length).toBeGreaterThanOrEqual(3);
    expect(container.querySelectorAll('svg path').length).toBeGreaterThanOrEqual(3);
  });

  it('点击「导出」：exportToXLSX 收到 summary + series 双表（序列不齐回退空串）', async () => {
    mockFetchOverview.mockResolvedValue(FULL_DATA);
    render(<AnalyticsOverviewPage />);
    await waitFor(() => expect(screen.getByText('DAU')).toBeInTheDocument());

    // antd Button auto-inserts a space into two CJK characters (the spaced export label); match the name by regex
    fireEvent.click(screen.getByRole('button', { name: /导\s*出/ }));

    await waitFor(() => expect(mockExportToXLSX).toHaveBeenCalledTimes(1));
    expect(mockExportToXLSX).toHaveBeenCalledWith('overview.csv', [
      {
        sheet: 'summary',
        rows: [
          ['metric', 'value'],
          ['dau', 321],
          ['wau', 654],
          ['mau', 987],
          ['new_users', 58],
          ['registered_total', 1234],
          ['retention_d1', 45.2],
          ['retention_d7', 28],
          ['retention_d30', 12],
          ['pay_rate', 6.5],
          ['arpu', 2.5],
          ['arppu', 38.6],
          ['revenue', 888],
        ],
      },
      {
        sheet: 'series',
        rows: [
          ['time', 'new_users', 'peak_online', 'revenue_cents'],
          // row 0's newUsers t=0 is falsy and falls back to peakOnline; rows 1/2
          // missing peakOnline/revenue each take '' as a fallback
          ['1760000000000', '10', '100', '5000'],
          ['1760086400000', '20', '', '6000'],
          ['1760172800000', '30', '', ''],
        ],
      },
    ]);
  });

  it('空数据：0/- 占位、曲线空占位（无 svg），导出走 fallback', async () => {
    mockFetchOverview.mockResolvedValue({} as unknown as OverviewResponse);
    const { container } = render(<AnalyticsOverviewPage />);

    // wau/registeredTotal/d1/d7/d30/payRate are all '-', dau/mau etc. are 0
    await waitFor(() => {
      const values = Array.from(container.querySelectorAll('.ant-statistic-content-value')).map(
        (el) => el.textContent,
      );
      expect(values).toEqual(['0', '-', '0', '0', '-', '0', '-', '0', '0', '-', '-', '-']);
    });
    // an empty sequence: Spark takes the zero-point placeholder branch, no svg renders
    expect(container.querySelectorAll('svg')).toHaveLength(0);

    fireEvent.click(screen.getByRole('button', { name: /导\s*出/ }));

    await waitFor(() => expect(mockExportToXLSX).toHaveBeenCalledTimes(1));
    expect(mockExportToXLSX).toHaveBeenCalledWith('overview.csv', [
      {
        sheet: 'summary',
        rows: [
          ['metric', 'value'],
          ['dau', 0],
          ['wau', ''],
          ['mau', 0],
          ['new_users', 0],
          ['registered_total', ''],
          ['retention_d1', ''],
          ['retention_d7', ''],
          ['retention_d30', ''],
          ['pay_rate', ''],
          ['arpu', 0],
          ['arppu', 0],
          ['revenue', 0],
        ],
      },
      { sheet: 'series', rows: [['time', 'new_users', 'peak_online', 'revenue_cents']] },
    ]);
  });

  it('接口返回空：数据降级为 {}；标题与文案走 defaultMessage', async () => {
    // defaultMessage is required: the mock returns defaultMessage, and the Card title is the zh default copy
    mockFetchOverview.mockResolvedValue(undefined as unknown as OverviewResponse);

    const { container } = render(<AnalyticsOverviewPage />);

    await waitFor(() => expect(screen.getByText('概览 KPI')).toBeInTheDocument());
    // setData({}): all KPI cards 0 / '-' placeholders, the curve has no svg
    await waitFor(() => {
      const values = Array.from(container.querySelectorAll('.ant-statistic-content-value')).map(
        (el) => el.textContent,
      );
      expect(values).toEqual(['0', '-', '0', '0', '-', '0', '-', '0', '0', '-', '-', '-']);
    });
    expect(container.querySelectorAll('svg')).toHaveLength(0);
  });
});

describe('AnalyticsOverviewPage 留存状态展示（DATA-027）', () => {
  it('真实零值显示 0%，待成熟显示文案，无来源显示 -', async () => {
    mockFetchOverview.mockResolvedValue({
      dau: 10,
      wau: 20,
      mau: 30,
      d1: 0,
      d7: null,
      d30: null,
      retention: {
        d1: { status: 'ok', value: 0, cohorts: 3 },
        d7: { status: 'pending', value: null, cohorts: 0 },
        d30: { status: 'no_source', value: null, cohorts: 0 },
      },
    } as unknown as OverviewResponse);
    const { container } = render(<AnalyticsOverviewPage />);

    await waitFor(() => expect(screen.getByText('D1 留存')).toBeInTheDocument());
    expect(screen.getByText('待成熟')).toBeInTheDocument();
    const values = Array.from(container.querySelectorAll('.ant-statistic-content-value')).map(
      (el) => el.textContent,
    );
    // the KPI order: dau/wau/mau/newUsers/registeredTotal/revenue/payRate/arpu/arppu/d1/d7/d30
    expect(values.slice(9)).toEqual(['0', '待成熟', '-']);
    // a real zero keeps its percent sign; pending-maturity / no-source shows no percent sign.
    const suffixes = Array.from(container.querySelectorAll('.ant-statistic-content-suffix')).map(
      (el) => el.textContent,
    );
    expect(suffixes).toContain('%');
  });
});

describe('AnalyticsOverviewPage 峰值在线覆盖披露（DATA-028）', () => {
  it('峰值曲线卡下方展示时区、采样粒度与覆盖天数', async () => {
    // beforeEach's mock implementation discards values; this case swaps in one with the same
    // interpolation semantics as setupTests, to verify timezone/granularity/covered/total really participate in rendering
    formatMessageMock.mockImplementation(
      ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
        Object.entries(values || {}).reduce(
          (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
          defaultMessage,
        ),
    );
    mockFetchOverview.mockResolvedValue({
      dau: 10,
      series: { peakOnline: [['2026-11-25', 120]] },
      peakOnlineMeta: {
        timezone: 'UTC',
        granularitySeconds: 60,
        totalDays: 7,
        coveredDays: 5,
      },
    } as unknown as OverviewResponse);
    render(<AnalyticsOverviewPage />);

    await waitFor(() => expect(screen.getByText('每日峰值在线（曲线）')).toBeInTheDocument());
    // the intl mock renders defaultMessage with {placeholder} interpolation; the meta row appears only after the data
    // arrives, so waitFor is needed
    await waitFor(() => expect(screen.getByText('UTC · 1m 采样 · 5/7 天')).toBeInTheDocument());
  });

  it('无 meta 时不渲染覆盖披露行（旧后端兼容形态）', async () => {
    mockFetchOverview.mockResolvedValue({
      dau: 10,
      series: { peakOnline: [] },
    } as unknown as OverviewResponse);
    render(<AnalyticsOverviewPage />);

    await waitFor(() => expect(screen.getByText('每日峰值在线（曲线）')).toBeInTheDocument());
    expect(screen.queryByText(/采样/)).not.toBeInTheDocument();
  });
});

describe('AnalyticsOverviewPage 导出兜底补充', () => {
  it('newUsers 最短：t 逐级回退 peakOnline/revenue，缺失列取空串', async () => {
    mockFetchOverview.mockResolvedValue({
      ...FULL_DATA,
      series: {
        // newUsers 1 point / peakOnline 2 points / revenue 3 points:
        // row 1 takes t from peakOnline; row 2 is missing both levels -> t takes revenue;
        // rows 1/2 lack newUsers[i] -> the new_users column takes '' as a fallback
        newUsers: [[1760000000000, 10]],
        peakOnline: [
          [1760000000000, 100],
          [1760086400000, 200],
        ],
        revenue: [
          [1760000000000, 5000],
          [1760086400000, 6000],
          [1760172800000, 7000],
        ],
      },
    } as unknown as OverviewResponse);
    render(<AnalyticsOverviewPage />);
    await waitFor(() => expect(screen.getByText('DAU')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /导\s*出/ }));

    await waitFor(() => expect(mockExportToXLSX).toHaveBeenCalledTimes(1));
    const seriesSheet = mockExportToXLSX.mock.calls[0][1].find(
      (s: { sheet: string }) => s.sheet === 'series',
    );
    expect(seriesSheet.rows).toEqual([
      ['time', 'new_users', 'peak_online', 'revenue_cents'],
      ['1760000000000', '10', '100', '5000'],
      ['1760086400000', '', '200', '6000'],
      ['1760172800000', '', '', '7000'],
    ]);
  });
});

// DATA-007: the overview used to drop the backend's `sources` map, so a
// relational mirror and a warehouse aggregate were drawn with identical visual
// weight. The page now republishes origin / business timezone / state / scope
// on the shared disclosure strip.
describe('AnalyticsOverviewPage 来源披露（DATA-007）', () => {
  const WITH_SOURCES = {
    ...FULL_DATA,
    currency: 'USD',
    currencyState: 'single',
    sources: {
      activity: {
        source: 'relational',
        authoritativeTable: 'behavior_events',
        authoritative: false,
        scope: 'game-a/prod',
        timezone: 'Asia/Shanghai',
        approximation: 'exact',
        state: 'ok',
        note: 'Server relational mirror; no automatic sync with ClickHouse warehouse',
      },
    },
    peakOnlineMeta: {
      timezone: 'Asia/Shanghai',
      granularitySeconds: 60,
      totalDays: 7,
      coveredDays: 5,
      coveredFrom: '2026-09-01',
      coveredTo: '2026-09-05',
    },
  } as unknown as OverviewResponse;

  it('业务时区 / 状态 / 单位 / 口径说明 都来自响应而不是页面猜测', async () => {
    mockFetchOverview.mockResolvedValue(WITH_SOURCES);
    render(<AnalyticsOverviewPage />);
    await waitFor(() => expect(screen.getByText('DAU')).toBeInTheDocument());

    expect(screen.getByText('业务时区: Asia/Shanghai')).toBeInTheDocument();
    expect(screen.getByText('已就绪')).toBeInTheDocument();
    expect(screen.getByText('单位: 人 · % · 金额（USD）')).toBeInTheDocument();
    // business-day span read from the returned series, not from a hardcoded default
    expect(screen.getByText('日期: 0 ~ 1760172800000')).toBeInTheDocument();
    expect(screen.getByText('口径说明')).toBeInTheDocument();
  });

  it('混合币种 → 单位标注多币种 + 口径说明；不出现合并金额单位', async () => {
    mockFetchOverview.mockResolvedValue({
      ...WITH_SOURCES,
      currencyState: 'mixed',
      revenueByCurrency: [
        { currency: 'USD', revenue: 100, transactions: 1, payers: 1 },
        { currency: 'EUR', revenue: 50, transactions: 1, payers: 1 },
      ],
    } as unknown as OverviewResponse);
    render(<AnalyticsOverviewPage />);
    await waitFor(() => expect(screen.getByText('DAU')).toBeInTheDocument());

    expect(screen.getByText('单位: 人 · % · 金额（多币种）')).toBeInTheDocument();
    expect(screen.queryByText('单位: 人 · % · 金额（USD）')).toBeNull();
  });

  it('响应不带 sources → 不渲染时区/状态/口径说明（不编造）', async () => {
    mockFetchOverview.mockResolvedValue(FULL_DATA);
    render(<AnalyticsOverviewPage />);
    await waitFor(() => expect(screen.getByText('DAU')).toBeInTheDocument());

    expect(screen.queryByText(/业务时区/)).toBeNull();
    expect(screen.queryByText('已就绪')).toBeNull();
    expect(screen.queryByText('口径说明')).toBeNull();
  });
});

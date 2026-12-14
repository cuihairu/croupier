/** Payments analytics page (Analytics/Payments) real-render unit test - this directory was the largest hand-written 0% cluster in the repo-wide coverage ranking (index 944 + charts 503 + DeltaSection 353 statements).
 * This suite covers by real-render convention:
 * - index.tsx: initial/filter-reload request parameters, the summary and dimension tables, SVG charts, the success-rate column percentage and the '-' fallback, geo dimension switching, the RangePicker range, summary/transaction export, pagination, the SKU trend query (including the missing-parameter early exit and the silent catch) and the trend CSV export.
 * - charts.tsx: the pure-SVG charts' null on empty data, the try/catch fallback on invalid data, and the dimension CSV.
 * - DeltaSection.tsx: the four comparison modes' window offsets, dimension-array selection, delta computation, the comparison report export, and the loading state.
 * Registered unreachable/untouched boundaries:
 * - DeltaSection's dim 'region'/'city' ternary branches: dim is only set by the in-card Select, whose options only contain channel/platform/country/product, so they are UI-unreachable (the component has no external dim prop - an internal dead branch; no fake case).
 * - The charts components' catch branches are only reachable with "malformed data that makes a getter throw" (normal data under the type contract never throws); beyond the normal path there is no other entry. */
import React from 'react';
import dayjs from 'dayjs';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import AnalyticsPaymentsPage from '../index';
import DeltaSection from '../DeltaSection';
import {
  ExportDimCSV,
  TopDimBar,
  TopDimCombo,
  TopDimRate,
  TopProductConv,
  TopProducts,
  TrendChart,
} from '../charts';
import {
  fetchAnalyticsPaymentsSummary,
  fetchAnalyticsTransactions,
  fetchProductTrend,
} from '@/services/api/analytics';
import { exportToCSV, exportToXLSX } from '@/utils/export';
import type {
  ChannelData,
  PaymentSummary,
  PlatformData,
  ProductData,
  Transaction,
  TransactionsResponse,
  TrendData,
} from '../types';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@umijs/max', () => {
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage, locale: 'zh-CN' }),
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => <>{defaultMessage}</>,
  };
});

jest.mock('@ant-design/pro-components', () => ({
  __esModule: true,
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

jest.mock('@/services/api/analytics', () => ({
  fetchAnalyticsPaymentsSummary: jest.fn(),
  fetchAnalyticsTransactions: jest.fn(),
  fetchProductTrend: jest.fn(),
  fetchFirstPurchaseCohorts: jest.fn().mockResolvedValue({ cohorts: [] }),
  fetchLTVCohorts: jest.fn().mockResolvedValue({ cohorts: [], currencies: [] }),
}));

jest.mock('@/utils/export', () => ({
  exportToCSV: jest.fn(),
  exportToXLSX: jest.fn(),
}));

const mockSummary = fetchAnalyticsPaymentsSummary as jest.MockedFunction<
  typeof fetchAnalyticsPaymentsSummary
>;
const mockTx = fetchAnalyticsTransactions as jest.MockedFunction<typeof fetchAnalyticsTransactions>;
const mockTrend = fetchProductTrend as jest.MockedFunction<typeof fetchProductTrend>;
const mockExportCsv = exportToCSV as jest.MockedFunction<typeof exportToCSV>;
const mockExportXlsx = exportToXLSX as jest.MockedFunction<typeof exportToXLSX>;

// —— fixtures ——————————————————————————————————————————————

const fullSummary = (): PaymentSummary => ({
  totals: { revenue: 12345, transactions: 77, users: 33 },
  byChannel: [
    // The dimension table's value-column dataIndex uses snake_case wire fields (revenue_cents/success_rate),
    // coexisting with the camel contract fields; the app row carries snake success_rate=88 to reach the `${v}%` branch
    {
      channel: 'app',
      revenueCents: 500,
      success: 40,
      total: 50,
      successRate: 80,
      revenue_cents: 500,
      success_rate: 88,
    } as unknown as ChannelData,
    {
      channel: 'web',
      revenueCents: 300,
      success: 30,
      total: 50,
      successRate: 60,
      revenue_cents: 300,
    } as unknown as ChannelData,
    // Duplicate channels (option dedupe) and empty channels (option filtering) - affects only the filter-option construction
    { channel: 'app', revenueCents: 1, success: 1, total: 1, successRate: 100 },
    { channel: '', revenueCents: 0, success: 0, total: 0, successRate: 0 },
  ],
  byPlatform: [
    {
      platform: 'ios',
      revenueCents: 700,
      success: 60,
      total: 80,
      successRate: 75,
      revenue_cents: 700,
      success_rate: 75,
    } as unknown as PlatformData,
  ],
  byCountry: [
    {
      country: '中国',
      countryCode: 'CN',
      revenueCents: 400,
      success: 30,
      total: 40,
      successRate: 75,
    },
    {
      country: '美国',
      countryCode: 'US',
      revenueCents: 200,
      success: 10,
      total: 20,
      successRate: 50,
    },
    { country: '', countryCode: 'XX', revenueCents: 0, success: 0, total: 0, successRate: 0 },
  ],
  byRegion: [{ region: '华东', revenueCents: 350, success: 25, total: 30, successRate: 83 }],
  byCity: [{ city: '上海', revenueCents: 150, success: 12, total: 15, successRate: 80 }],
  byProduct: [
    { productId: 'p1', revenueCents: 200, success: 20, total: 25, successRate: 80 },
    { productId: 'p2', revenueCents: 100, success: 5, total: 10, successRate: 50 },
  ],
  items: [{ date: '2026-09-01', revenue: 100, transactions: 5, users: 3 }],
});

const txData = (): TransactionsResponse => ({
  transactions: [
    {
      orderId: 'o1',
      userId: 'u1',
      channel: 'app',
      amount: 5,
      status: 'SUCCESS',
      time: '2026-09-01T10:00:00Z',
      amountCents: 500,
      reason: 'ok',
      // The transaction table's column dataIndex uses snake_case wire fields (order_id/user_id/amount_cents),
      // while export and rowKey read the camel contract fields again - a real row needs both shapes
      order_id: 'o1',
      user_id: 'u1',
      amount_cents: 500,
    } as unknown as Transaction,
    {
      orderId: '',
      userId: 'u2',
      channel: 'web',
      amount: 3,
      status: 'FAIL',
      time: 't2',
      // amountCents/reason absent -> export takes the '' fallback; rowKey takes the userId|time fallback
      user_id: 'u2',
    } as unknown as Transaction,
  ],
  total: 25, // > pageSize 20: the paginator shows page 2
});

const trendData = (): { products: TrendData[] } => ({
  products: [
    {
      productId: 'p1',
      points: [
        { time: '2026-09-01T00:00:00Z', amount: 10, count: 4 },
        { time: '2026-09-02T00:00:00Z', amount: 0, count: 0 },
      ],
    },
    { productId: 'p2', points: [{ time: '2026-09-01T00:00:00Z', amount: 5, count: 0 }] },
  ],
});

beforeEach(() => {
  jest.clearAllMocks();
  mockSummary.mockResolvedValue(fullSummary());
  mockTx.mockResolvedValue(txData());
  mockTrend.mockResolvedValue(trendData());
  mockExportXlsx.mockResolvedValue(undefined);
});

/** The anchor that renders the page and waits for the initial load to finish. */
const renderPage = async () => {
  render(<AnalyticsPaymentsPage />);
  await screen.findByText('o1');
};

/** Find the antd Select showing the given text and open its dropdown (excluding AutoComplete placeholder hits). */
const openSelectByText = (text: string) => {
  const select = Array.from(document.querySelectorAll('.ant-select')).find(
    (el) => el.textContent === text && !el.querySelector('.ant-select-placeholder'),
  );
  expect(select).toBeTruthy();
  fireEvent.mouseDown(select as Element);
};

/** The AutoComplete input: antd v6 renders its placeholder as .ant-select-placeholder (no input placeholder attribute); locate the selector by the placeholder text, then take its inner .ant-select-input. */
const inputByPlaceholder = (text: string): HTMLInputElement => {
  const ph = Array.from(document.querySelectorAll('.ant-select-placeholder')).find(
    (el) => el.textContent === text,
  );
  expect(ph).toBeTruthy();
  return ((ph as Element).closest('.ant-select') as Element).querySelector(
    'input.ant-select-input',
  ) as HTMLInputElement;
};

const dropdownOptions = () =>
  Array.from(
    document.querySelectorAll('.ant-select-dropdown:not(.ant-select-dropdown-hidden)'),
  ).flatMap((d) => Array.from(d.querySelectorAll('.ant-select-item-option')) as HTMLElement[]);

const clickOption = async (label: string | RegExp) => {
  await waitFor(() => expect(dropdownOptions().length).toBeGreaterThan(0));
  const opt = dropdownOptions().find((o) =>
    typeof label === 'string'
      ? (o.textContent || '').startsWith(label)
      : label.test(o.textContent || ''),
  );
  expect(opt).toBeTruthy();
  fireEvent.click(opt as Element);
};

// --- page main flow --------------------------------------------------------------------

describe('AnalyticsPaymentsPage 主流程', () => {
  it('初始加载：默认参数请求 + 汇总标签/按日/维度表/交易表/SVG 图表渲染', async () => {
    await renderPage();

    expect(mockSummary).toHaveBeenCalledWith({ page: 1, size: 20 });
    expect(mockTx).toHaveBeenCalledWith({ page: 1, size: 20 });

    expect(screen.getByText('支付分析')).toBeInTheDocument();
    expect(screen.getByText('收入: 12345')).toBeInTheDocument();
    expect(screen.getByText('交易数: 77')).toBeInTheDocument();
    expect(screen.getByText('付费用户: 33')).toBeInTheDocument();

    // Daily summary
    expect(screen.getByText('2026-09-01')).toBeInTheDocument();
    // Dimension table: '88%' is a snake_case success_rate hit on the `${v}%` branch (the app row)
    const rateCell = screen.getByText('88%');
    expect(rateCell.closest('tr')?.textContent).toContain('app');
    const webRow = document.querySelector('tr[data-row-key="web"]');
    expect(webRow?.textContent).toContain('300');
    expect(webRow?.querySelectorAll('td')[4]?.textContent).toBe('-'); // No success_rate -> the '-' fallback
    expect(document.querySelector('tr[data-row-key="ios"]')).not.toBeNull();
    // p2 appears at least in the product SVG chart (the table's product_id column is a snake_case wire field; the camel row renders empty)
    expect(screen.getAllByText('p2').length).toBeGreaterThanOrEqual(1);
    // geo defaults to the region dimension
    expect(screen.getByText('按地区（省/区域）')).toBeInTheDocument();
    expect(document.querySelector('tr[data-row-key="华东"]')).not.toBeNull();
    // Transaction table
    expect(screen.getByText('SUCCESS')).toBeInTheDocument();
    expect(screen.getByText('FAIL')).toBeInTheDocument();

    // The SVG charts (top channel/platform/geo/product series) render at least with the data
    for (const title of ['Top 渠道（按收入）', 'Top 平台（按成功率）', 'Top 商品（按收入）']) {
      const chart = screen.getByText(title).closest('div');
      expect(chart?.querySelector('svg')).not.toBeNull();
    }
  });

  it('summary/transactions 返回 null：兜底空 summary、无维度空态标签、图表全 null', async () => {
    mockSummary.mockResolvedValue(null as unknown as PaymentSummary);
    mockTx.mockResolvedValue(null as unknown as TransactionsResponse);
    render(<AnalyticsPaymentsPage />);

    expect(await screen.findByText('收入: 0')).toBeInTheDocument();
    expect(
      screen.getByText('当前后端仅提供按日支付汇总；渠道、地区和商品维度暂无可用数据。'),
    ).toBeInTheDocument();
    expect(screen.queryByText('按渠道')).not.toBeInTheDocument();
    expect(screen.queryByText('o1')).not.toBeInTheDocument();
    // With empty data each chart component returns null (inside try, !items.length -> null) - charts render their title only
    // with data, so asserting the title's absence distinguishes them from the selectors/date-icon svgs
    expect(screen.queryByText('Top 渠道（按收入）')).not.toBeInTheDocument();
    expect(screen.queryByText('收入趋势')).not.toBeInTheDocument();
  });

  it('五个筛选器输入进入重载请求参数；渠道/国家选项去重、过滤空值并带国家码标签', async () => {
    await renderPage();

    // The channel AutoComplete dropdown: duplicate 'app' deduped, empty channels filtered
    const channelInput = inputByPlaceholder('渠道');
    fireEvent.mouseDown(channelInput.closest('.ant-select') as Element);
    await waitFor(() => expect(dropdownOptions().length).toBe(2));
    expect(dropdownOptions().map((o) => o.textContent)).toEqual(['app', 'web']);

    // The country option label = `${country} (${countryCode})`
    const countryInput = inputByPlaceholder('国家');
    fireEvent.mouseDown(countryInput.closest('.ant-select') as Element);
    await waitFor(() => expect(dropdownOptions().length).toBe(2));
    expect(dropdownOptions().map((o) => o.textContent)).toEqual(['中国 (CN)', '美国 (US)']);

    // Enter each filter value -> every state change triggers a reload
    fireEvent.change(channelInput, { target: { value: 'app' } });
    fireEvent.change(inputByPlaceholder('平台'), { target: { value: 'ios' } });
    fireEvent.change(countryInput, { target: { value: '中国' } });
    fireEvent.change(inputByPlaceholder('省/区域'), { target: { value: '华东' } });
    fireEvent.change(inputByPlaceholder('城市'), { target: { value: '上海' } });

    await waitFor(() =>
      expect(mockSummary).toHaveBeenLastCalledWith({
        page: 1,
        size: 20,
        channel: 'app',
        platform: 'ios',
        country: '中国',
        region: '华东',
        city: '上海',
      }),
    );
  });

  it('RangePicker 选择范围后重载携带 start/end ISO', async () => {
    const { container } = render(<AnalyticsPaymentsPage />);
    await screen.findByText('o1');

    const startInput = container.querySelector('.ant-picker-input input') as HTMLInputElement;
    fireEvent.mouseDown(startInput);
    fireEvent.click(startInput);

    const cells = await waitFor(() => {
      const list = Array.from(
        document.querySelectorAll<HTMLElement>(
          '.ant-picker-dropdown:not(.ant-picker-dropdown-hidden) .ant-picker-cell-in-view',
        ),
      );
      expect(list.length).toBeGreaterThan(1);
      return list;
    });
    const first = cells[0];
    const last = cells[cells.length - 1];
    fireEvent.click(first);
    fireEvent.click(last);

    // In v6, after selecting both ends some paths apply automatically and collapse the panel: click OK if present, absent means already applied
    const ok = Array.from(document.querySelectorAll('.ant-picker-dropdown button')).find(
      (b) => (b.textContent || '').trim() === 'OK',
    );
    if (ok) fireEvent.click(ok);

    await waitFor(() => expect(mockSummary.mock.lastCall?.[0]?.start).toBeTruthy());
    const params = mockSummary.mock.lastCall?.[0] as Record<string, string>;
    expect(params.start).toBe(dayjs(first.getAttribute('title')).toISOString());
    expect(params.end).toBe(dayjs(last.getAttribute('title')).toISOString());
  });

  it('geo 维度切换：标题/表头联动，导出文件名按维度命名', async () => {
    await renderPage();

    // The Select shows the selected option's label ('by province/region')
    openSelectByText('按省/区域');
    await clickOption('按国家');
    expect(screen.getByText('按地区（国家）')).toBeInTheDocument();
    expect(document.querySelector('tr[data-row-key="中国"]')).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '导出 countries CSV' }));
    await waitFor(() =>
      expect(mockExportCsv).toHaveBeenCalledWith('payments_countries.csv', expect.any(Array)),
    );

    openSelectByText('按国家');
    await clickOption('按城市');
    expect(screen.getByText('按地区（城市）')).toBeInTheDocument();
    expect(document.querySelector('tr[data-row-key="上海"]')).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '导出 cities CSV' }));
    await waitFor(() =>
      expect(mockExportCsv).toHaveBeenLastCalledWith('payments_cities.csv', expect.any(Array)),
    );
  });

  it('头部「查询」按钮重置页码并重新加载', async () => {
    await renderPage();
    const callsBefore = mockSummary.mock.calls.length;
    fireEvent.click(screen.getAllByRole('button', { name: '查询' })[0]);
    await waitFor(() => expect(mockSummary.mock.calls.length).toBeGreaterThan(callsBefore));
    expect(mockSummary).toHaveBeenLastCalledWith({ page: 1, size: 20 });
  });

  it('导出汇总：六个 sheet 行内容与维度数据一致', async () => {
    await renderPage();
    fireEvent.click(screen.getByRole('button', { name: '导出汇总 CSV' }));
    await waitFor(() => expect(mockExportXlsx).toHaveBeenCalledTimes(1));

    const [name, sheets] = mockExportXlsx.mock.calls[0];
    expect(name).toBe('payments_summary.csv');
    expect(sheets.map((s) => s.sheet)).toEqual([
      'by_channel',
      'by_platform',
      'by_country',
      'by_region',
      'by_city',
      'by_product',
    ]);
    expect(sheets[0].rows).toEqual([
      ['channel', 'revenue_cents', 'success', 'total', 'success_rate(%)'],
      ['app', '500', '40', '50', '80'],
      ['web', '300', '30', '50', '60'],
      ['app', '1', '1', '1', '100'],
      ['', '0', '0', '0', '0'],
    ]);
    expect(sheets[5].rows[1]).toEqual(['p1', '200', '20', '25', '80']);
  });

  it('导出交易：缺省 amountCents/reason 以空串兜底', async () => {
    await renderPage();
    // Two "export CSV" buttons: [0] inside the trend card, [1] at the bottom of the transaction table
    fireEvent.click(screen.getAllByRole('button', { name: '导出 CSV' })[1]);
    await waitFor(() => expect(mockExportXlsx).toHaveBeenCalledTimes(1));

    const [name, sheets] = mockExportXlsx.mock.calls[0];
    expect(name).toBe('payments.csv');
    expect(sheets[0].sheet).toBe('transactions');
    expect(sheets[0].rows).toEqual([
      ['time', 'order_id', 'user_id', 'amount_cents', 'status', 'channel', 'reason'],
      ['2026-09-01T10:00:00Z', 'o1', 'u1', '500', 'SUCCESS', 'app', 'ok'],
      ['t2', '', 'u2', '', 'FAIL', 'web', ''],
    ]);
  });

  it('分页：点第 2 页携带 page=2；改页大小携带 size=50', async () => {
    await renderPage();

    fireEvent.click(document.querySelector('.ant-pagination-item-2') as Element);
    await waitFor(() => expect(mockSummary).toHaveBeenLastCalledWith({ page: 2, size: 20 }));

    // The page-size selector: antd defaults to the English locale, options '50 / page'; in v6 changing the page size resets to page 1
    fireEvent.mouseDown(document.querySelector('.ant-pagination-options .ant-select') as Element);
    await clickOption(/50\s*\/\s*page/);
    await waitFor(() => expect(mockSummary).toHaveBeenLastCalledWith({ page: 1, size: 50 }));
  });

  it('SKU 趋势：缺 range 或缺 productIds 早退；完整链路参数含 granularity/筛选，导出 CSV 含 0 增长率兜底', async () => {
    const { container } = render(<AnalyticsPaymentsPage />);
    await screen.findByText('o1');
    const skuCard = screen.getByText('SKU 转化趋势').closest('.ant-card') as HTMLElement;
    const skuQuery = within(skuCard).getByRole('button', { name: '查询' });

    // Missing range: even with a product selected no request fires. The tags Select selects a value via "type -> dropdown new item -> click"
    const ph0 = Array.from(document.querySelectorAll('.ant-select-placeholder')).find(
      (el) => el.textContent === 'product_id（支持多选）',
    );
    expect(ph0).toBeTruthy();
    const tagSelect = (ph0 as Element).closest('.ant-select') as Element;
    const tagInput = tagSelect.querySelector('input.ant-select-input') as HTMLInputElement;
    const addTag = async (text: string) => {
      fireEvent.mouseDown(tagSelect);
      fireEvent.change(tagInput, { target: { value: text } });
      await waitFor(() => expect(dropdownOptions().length).toBeGreaterThan(0));
      fireEvent.click(dropdownOptions()[dropdownOptions().length - 1]);
      await waitFor(() => expect(tagSelect.textContent).toContain(text));
    };
    await addTag('p1');
    await addTag('p2');
    fireEvent.click(skuQuery);
    expect(mockTrend).not.toHaveBeenCalled();

    // A full query after setting range + channel filters
    fireEvent.change(inputByPlaceholder('渠道'), { target: { value: 'app' } });
    await waitFor(() => expect(mockSummary.mock.lastCall?.[0]?.channel).toBe('app'));

    const startInput = container.querySelector('.ant-picker-input input') as HTMLInputElement;
    fireEvent.mouseDown(startInput);
    fireEvent.click(startInput);
    const cells = await waitFor(() => {
      const list = Array.from(
        document.querySelectorAll<HTMLElement>(
          '.ant-picker-dropdown:not(.ant-picker-dropdown-hidden) .ant-picker-cell-in-view',
        ),
      );
      expect(list.length).toBeGreaterThan(1);
      return list;
    });
    fireEvent.click(cells[0]);
    fireEvent.click(cells[cells.length - 1]);
    const ok = Array.from(document.querySelectorAll('.ant-picker-dropdown button')).find(
      (b) => (b.textContent || '').trim() === 'OK',
    );
    if (ok) fireEvent.click(ok);
    await waitFor(() => expect(mockSummary.mock.lastCall?.[0]?.start).toBeTruthy());

    // Granularity switched to minute
    openSelectByText('小时');
    await clickOption('分钟');

    // Failure is silent (catch {}): a rejecting request does not crash the page
    mockTrend.mockRejectedValueOnce(new Error('boom'));
    fireEvent.click(skuQuery);
    await waitFor(() => expect(mockTrend).toHaveBeenCalledTimes(1));
    expect(mockTrend).toHaveBeenLastCalledWith({
      start: mockSummary.mock.lastCall?.[0]?.start,
      end: mockSummary.mock.lastCall?.[0]?.end,
      productId: 'p1,p2',
      granularity: 'minute',
      channel: 'app',
    });

    // Success path: the trend chart's two panels + legend
    fireEvent.click(skuQuery);
    await waitFor(() => expect(mockTrend).toHaveBeenCalledTimes(2));
    const trendPanel = screen.getByText('收入趋势').closest('div');
    expect(trendPanel?.querySelectorAll('svg path').length).toBe(2);
    expect(screen.getByText('成功率趋势')).toBeInTheDocument();
    expect(screen.getAllByText('p1').length).toBeGreaterThanOrEqual(2); // token + legend

    // Export trend CSV: tot=0 -> the rate-0 fallback; tot>0 -> round(succ*10000/tot)/100
    fireEvent.click(within(skuCard).getByRole('button', { name: '导出 CSV' }));
    await waitFor(() =>
      expect(mockExportCsv).toHaveBeenCalledWith('product_trend.csv', [
        ['ts', 'product_id', 'success', 'total', 'revenue_cents', 'success_rate(%)'],
        ['2026-09-01T00:00:00Z', 'p1', 10, 4, 10, 250],
        ['2026-09-02T00:00:00Z', 'p1', 0, 0, 0, 0],
        ['2026-09-01T00:00:00Z', 'p2', 5, 0, 5, 0],
      ] as unknown as string[][]),
    );
  }, 90000); // Multi-segment UI interaction (two tag selections + RangePicker + two queries + export) awaits serially; the test timeout is relaxed
});

// --- charts unit boundaries ----------------------------------------------------------------

describe('charts（SVG 图表）边界', () => {
  const evil = (): unknown[] => [
    new Proxy(
      {},
      {
        get() {
          throw new Error('malformed');
        },
      },
    ),
  ];

  it('空数据全部返回 null，不渲染任何节点', () => {
    const { container } = render(
      <div>
        <TopProducts data={[]} />
        <TopDimBar data={[]} dimKey="channel" title="t" />
        <TopDimRate data={[]} dimKey="channel" title="t" />
        <TopDimCombo data={[]} dimKey="channel" title="t" />
        <TopProductConv data={[]} />
        <TrendChart data={[]} />
      </div>,
    );
    expect(container.querySelector('svg')).toBeNull();
  });

  it('畸形数据（getter 抛错）走各组件 catch 兜底 null', () => {
    const { container: c1 } = render(
      <TopDimBar
        data={[{ channel: 'a', revenueCents: Number('x'), success: 1, total: 2, successRate: NaN }]}
        dimKey="channel"
        title="t"
      />,
    );
    expect(c1.querySelector('svg')).not.toBeNull(); // max falls back to 1; NaN revenue still renders

    const { container: c2 } = render(
      <div>
        <TopProducts data={evil() as ProductData[]} />
        <TopDimBar data={evil() as never} dimKey="channel" title="t" />
        <TopDimRate data={evil() as never} dimKey="channel" title="t" />
        <TopDimCombo data={evil() as never} dimKey="channel" title="t" />
        <TopProductConv data={evil() as ProductData[]} />
        <TrendChart data={evil() as TrendData[]} />
      </div>,
    );
    expect(c2.querySelector('svg')).toBeNull();
  });

  it('TopDimRate：非有限成功率被 isFinite 过滤为空后返回 null（NaN 被 ||0 归零，仅 ±Inf 触达过滤）', () => {
    const { container } = render(
      <TopDimRate
        data={[
          {
            channel: 'a',
            revenueCents: 1,
            success: 1,
            total: 2,
            successRate: Number.POSITIVE_INFINITY,
          },
        ]}
        dimKey="channel"
        title="t"
      />,
    );
    expect(container.querySelector('svg')).toBeNull();
  });

  it('ExportDimCSV：导出行拼接；includeConv 追加空行', () => {
    const data = [
      { channel: 'app', revenueCents: 5, success: 1, total: 2, successRate: 50 },
      { channel: 'web', revenueCents: 3, success: 1, total: 3, successRate: 33 },
    ];
    const { rerender } = render(
      <ExportDimCSV data={data as never} dimKey="channel" name="channels" />,
    );
    fireEvent.click(screen.getByRole('button', { name: '导出 channels CSV' }));
    expect(mockExportCsv).toHaveBeenLastCalledWith('payments_channels.csv', [
      ['dim', 'revenue_cents', 'success', 'total', 'success_rate(%)'],
      ['app', '5', '1', '2', '50'],
      ['web', '3', '1', '3', '33'],
    ]);

    rerender(<ExportDimCSV data={data as never} dimKey="channel" name="channels" includeConv />);
    fireEvent.click(screen.getByRole('button', { name: '导出 channels CSV' }));
    const rows = mockExportCsv.mock.lastCall?.[1] as unknown[][];
    expect(rows[rows.length - 1]).toEqual([]);

    // Export failure is silent (catch {})
    mockExportCsv.mockImplementationOnce(() => {
      throw new Error('boom');
    });
    fireEvent.click(screen.getByRole('button', { name: '导出 channels CSV' }));
    expect(mockExportCsv).toHaveBeenCalledTimes(3);
  });
});

// --- DeltaSection (comparison analysis) -----------------------------------------------

const deltaRange = (): [dayjs.Dayjs, dayjs.Dayjs] => [
  dayjs('2026-01-01T00:00:00'),
  dayjs('2026-01-03T00:00:00'),
];

const renderDelta = (range: [dayjs.Dayjs, dayjs.Dayjs] | null = deltaRange()) =>
  render(<DeltaSection range={range} channel="app" platform="" country="CN" region="" city="" />);

describe('DeltaSection（环比分析）', () => {
  it('无 range：计算早退不发请求', () => {
    renderDelta(null);
    fireEvent.click(screen.getByRole('button', { name: '计算' }));
    expect(mockSummary).not.toHaveBeenCalled();
  });

  it('prev 模式：当期/上期请求参数（条件键省略 + 等长窗口）与四表 delta、导出环比报告', async () => {
    renderDelta();
    // Current period: only non-empty filter keys; the previous-window period is as long as the current one and carries the same keys
    mockSummary.mockReset();
    mockSummary
      .mockResolvedValueOnce({
        ...fullSummary(),
        byChannel: [{ channel: 'app', revenueCents: 500, success: 40, total: 50, successRate: 80 }],
        byPlatform: [],
        byCountry: [],
        byRegion: [],
        byCity: [],
        byProduct: [],
      })
      .mockResolvedValueOnce({
        ...fullSummary(),
        byChannel: [{ channel: 'app', revenueCents: 300, success: 30, total: 50, successRate: 60 }],
        byPlatform: [],
        byCountry: [],
        byRegion: [],
        byCity: [],
        byProduct: [],
      });

    fireEvent.click(screen.getByRole('button', { name: '计算' }));
    await screen.findAllByText('200'); // The increase and decrease tables appear together

    expect(mockSummary).toHaveBeenCalledTimes(2);
    const [s1, s0] = mockSummary.mock.calls.map((c) => c[0] as Record<string, string>);
    const start = deltaRange()[0].toISOString();
    const end = deltaRange()[1].toISOString();
    expect(s1).toEqual({ start, end, channel: 'app', country: 'CN' });
    expect(s0.start).toBe(new Date(new Date(start).getTime() - 2 * 24 * 3600 * 1000).toISOString());
    expect(s0.end).toBe(start);

    // Four tables: revenue increase/decrease Top5 and success-rate increase/decrease
    expect(screen.getByText('收入涨幅 Top5').closest('div')?.textContent).toContain('200');
    expect(screen.getByText('收入降幅 Top5').closest('div')?.textContent).toContain('200');
    expect(screen.getByText('成功率涨幅 Top5').closest('div')?.textContent).toContain('20');
    expect(screen.getByText('成功率降幅 Top5').closest('div')?.textContent).toContain('20');

    fireEvent.click(screen.getByRole('button', { name: '导出环比报告' }));
    expect(mockExportCsv).toHaveBeenCalledWith('payments_delta.csv', [
      [
        'dim',
        'cur_revenue_cents',
        'prev_revenue_cents',
        'delta_revenue_cents',
        'cur_success_rate(%)',
        'prev_success_rate(%)',
        'delta_success_rate(%)',
      ],
      ['app', 500, 300, 200, 80, 60, 20],
    ]);
  });

  it.each(['prev_week', 'prev_month', 'prev_year'] as const)(
    '%s 模式：上期窗口按 7/30/365 天偏移',
    async (mode) => {
      renderDelta();
      mockSummary.mockReset();
      mockSummary.mockResolvedValue(fullSummary());
      const days = mode === 'prev_week' ? 7 : mode === 'prev_month' ? 30 : 365;

      openSelectByText('上一等长窗口');
      await clickOption(
        mode === 'prev_week' ? '上一周' : mode === 'prev_month' ? '上一月(30日)' : '上一年(365日)',
      );
      fireEvent.click(screen.getByRole('button', { name: '计算' }));
      await waitFor(() => expect(mockSummary).toHaveBeenCalledTimes(2));

      const [s1, s0] = mockSummary.mock.calls.map((c) => c[0] as Record<string, string>);
      const startMs = new Date(deltaRange()[0].toISOString()).getTime();
      const endMs = new Date(deltaRange()[1].toISOString()).getTime();
      expect(s1.start).toBe(new Date(startMs).toISOString());
      expect(s0.start).toBe(new Date(startMs - days * 24 * 3600 * 1000).toISOString());
      expect(s0.end).toBe(new Date(endMs - days * 24 * 3600 * 1000).toISOString());
    },
  );

  it('维度切换：平台/国家取对应数组，商品以 product_id 为键', async () => {
    renderDelta();
    mockSummary.mockReset();
    mockSummary.mockResolvedValue({
      ...fullSummary(),
      byChannel: [],
      // The product dimension keys on snake_case product_id (a wire field outside the DimData contract)
      byProduct: [
        {
          productId: 'p1',
          product_id: 'p1',
          revenueCents: 9,
          success: 1,
          total: 2,
          successRate: 50,
        } as unknown as ProductData,
      ],
    });

    openSelectByText('渠道');
    await clickOption('平台');
    fireEvent.click(screen.getByRole('button', { name: '计算' }));
    await screen.findAllByText('ios'); // The byPlatform row enters the four tables (increase/decrease together)

    openSelectByText('平台');
    await clickOption('国家');
    fireEvent.click(screen.getByRole('button', { name: '计算' }));
    await screen.findAllByText('中国');

    openSelectByText('国家');
    await clickOption('商品');
    fireEvent.click(screen.getByRole('button', { name: '计算' }));
    await screen.findAllByText('p1');
    // The product-dimension column title is 'product' (the four tables' headers appear together)
    expect(screen.getAllByText('product').length).toBeGreaterThanOrEqual(4);
  });

  it('计算期间按钮进入 loading 态，完成后恢复', async () => {
    renderDelta();
    mockSummary.mockReset();
    let resolveCur!: (v: PaymentSummary) => void;
    mockSummary.mockImplementation(() => Promise.resolve(fullSummary()));
    mockSummary.mockImplementationOnce(() => new Promise((r) => (resolveCur = r)));

    // During loading antd injects an aria-label="loading" icon, changing the accessible name to
    // 'loading computation' - match with a regex
    const calcBtn = () => screen.getByRole('button', { name: /计算/ });
    fireEvent.click(calcBtn());
    await waitFor(() => expect(calcBtn().classList.contains('ant-btn-loading')).toBe(true));
    resolveCur(fullSummary());
    await waitFor(() => expect(calcBtn().classList.contains('ant-btn-loading')).toBe(false));
  });
});

// --- DATA-004 currency dimension -------------------------------------------------------

describe('AnalyticsPaymentsPage 币种维度 (DATA-004)', () => {
  it('mixed 窗口：收入标签展示分币种明细而非合计，按日表带币种列且 (日期,币种) 成行', async () => {
    mockSummary.mockResolvedValue({
      totals: { revenue: 0, transactions: 3, users: 4 },
      byChannel: [],
      byPlatform: [],
      byCountry: [],
      byRegion: [],
      byCity: [],
      byProduct: [],
      currencyState: 'mixed',
      revenueByCurrency: [
        { currency: 'USD', revenue: 15, transactions: 2, payers: 2 },
        { currency: 'EUR', revenue: 40, transactions: 1, payers: 1 },
      ],
      items: [
        { date: '2026-09-01', revenue: 10, transactions: 1, users: 1, currency: 'USD' },
        { date: '2026-09-01', revenue: 40, transactions: 1, users: 1, currency: 'EUR' },
        { date: '2026-09-02', revenue: 5, transactions: 1, users: 2, currency: 'USD' },
      ],
    });
    await renderPage();

    // The combined total (55) never renders; the split does.
    // The suite's intl mock interpolates into defaultMessage, so the mixed
    // branch renders the breakdown through the shared 'Revenue: {revenue}' shape.
    expect(screen.getByText('收入: USD 15 / EUR 40')).toBeInTheDocument();
    expect(screen.queryByText('收入: 55')).not.toBeInTheDocument();

    // One row per (date, currency); the currency column labels each row and
    // an undisclosed currency renders the '-' fallback.
    expect(screen.getByText('币种')).toBeInTheDocument();
    const eurRow = screen
      .getAllByText('2026-09-01')
      .find((cell) => (cell.closest('tr')?.textContent || '').includes('EUR'));
    expect(eurRow).toBeTruthy();
    expect(eurRow?.closest('tr')?.textContent).toContain('40');
  });

  it('single 窗口：收入标签回退合计数字', async () => {
    mockSummary.mockResolvedValue({
      totals: { revenue: 123, transactions: 9, users: 5 },
      byChannel: [],
      byPlatform: [],
      byCountry: [],
      byRegion: [],
      byCity: [],
      byProduct: [],
      currencyState: 'single',
      currency: 'USD',
      items: [{ date: '2026-09-01', revenue: 123, transactions: 9, users: 5, currency: 'USD' }],
    });
    await renderPage();

    expect(screen.getByText('收入: 123')).toBeInTheDocument();
  });
});

// --- DATA-007 source disclosure --------------------------------------------------------

describe('AnalyticsPaymentsPage 来源披露 (DATA-007)', () => {
  it('响应带 sources → 业务时区/状态/单位来自响应，不再是无来源的数字', async () => {
    mockSummary.mockResolvedValue({
      ...fullSummary(),
      currencyState: 'single',
      currency: 'USD',
      sources: {
        payments: {
          source: 'relational',
          authoritativeTable: 'payment_transactions',
          authoritative: true,
          scope: 'game-a/prod',
          timezone: 'Asia/Shanghai',
          approximation: 'exact',
          state: 'ok',
        },
      },
    });
    await renderPage();

    expect(screen.getByText('业务时区: Asia/Shanghai')).toBeInTheDocument();
    expect(screen.getByText('已就绪')).toBeInTheDocument();
    expect(screen.getByText('单位: 金额（USD） · 笔')).toBeInTheDocument();
    expect(screen.getByText('口径说明')).toBeInTheDocument();
    // the day range comes from the returned items, not from a hardcoded default
    expect(screen.getByText('日期: 2026-09-01 ~ 2026-09-01')).toBeInTheDocument();
  });

  it('空窗口 state=no_data → 标签显示「窗口内无数据」，与 0 收入区分', async () => {
    mockSummary.mockResolvedValue({
      totals: { revenue: 0, transactions: 0, users: 0 },
      byChannel: [],
      byPlatform: [],
      byCountry: [],
      byRegion: [],
      byCity: [],
      byProduct: [],
      items: [],
      sources: {
        payments: { source: 'relational', timezone: 'UTC', state: 'no_data' },
      },
    });
    await renderPage();

    expect(screen.getByText('窗口内无数据')).toBeInTheDocument();
    expect(screen.queryByText('已就绪')).toBeNull();
  });

  it('响应不带 sources → 不渲染时区/状态/口径说明（不编造来源）', async () => {
    mockSummary.mockResolvedValue(fullSummary());
    await renderPage();

    expect(screen.queryByText(/业务时区/)).toBeNull();
    expect(screen.queryByText('已就绪')).toBeNull();
    expect(screen.queryByText('口径说明')).toBeNull();
  });
});

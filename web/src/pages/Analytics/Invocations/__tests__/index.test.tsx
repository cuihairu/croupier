/** Invocation-statistics page unit tests (coverage sweep: Analytics/Invocations/index.tsx 396 lines at 0% -> closed, ninth on the zero-test-page ranking).
 * Locked contract:
 * - the mount chain: Promise.all([fetchInvocationsSummary({hours:24}), fetchInvocationsTrend({interval:'hour'})]); switching the window to the last 30 days -> refetch with hours 720 + interval 'day';
 * - the summary statistics cards: total/failed raw values, success rate (successRate*100).toFixed(1) + a percent suffix, avg/p95 toFixed(1); the summary missing as a whole -> DEFAULT_SUMMARY (0/0.0 fallbacks);
 * - the top-functions table: functionId/total/failed/avgDurationMs (v ? toFixed(1) : '-' two arms);
 * - trend data assembly: points flatMapped into total/failed dual series (p.total||0, p.failed||0 default right arms), points missing -> an empty array;
 * - the invocation detail (ProTable request): the {page,pageSize} payload, the outcome/functionId conditions merged in, {data: items||[], total: Number(total||0), success:true}; catch -> {data:[],total:0,success:false} (no local error popup, keeping the global interceptor semantics) - ProTable does not land data on success:false, so the detail table keeps its previous data (useFetchData early-return proven);
 * - the detail render matrix: outcome success green / everything else a red failure Tag, durationMs default '-', traceId truncated to the first 16 chars as code / default '-', timestamp via formatDateTime (default '' right arm), the error/actor columns;
 * - filtering: the function-ID search (setFunctionId after trim + return to page 1), the result dropdown (setOutcome + return to page 1) -> params changes drive a request re-query.
 * Mock baseline: services/api/analytics three functions jest.mocked; @ant-design/charts Column stubbed (jsdom has no canvas); @umijs/max local mock (the ZH table + defaultMessage fallback); antd/pro-components real implementations; formatDateTime real.
 * Registered unreachable (defensive branches, no fake cases, no deleting branches):
 * - the request's current/pageSize default-arg right arms: ProTable always passes explicit values;
 * - loadSummary has no try/catch - a reject is unhandled (the page's original semantics are like this, and the test avoids that path since there is no error boundary on the component tree).
 * Pitfall evidence (antd6): the ProTable request fires on mount with {current:1, pageSize:20}; a Radio.Group button form anchors the label text; Input.Search's search-button class is .ant-input-search-btn (not v5's -button); a Select allowClear must be cleared by mouseEnter+mouseMove then clicking .ant-select-clear; a ProTable early-returns on a success:false response without landing data - the detail table keeps its previous data (proven in pro-table's useFetchData source), and 'fn.a' shares its name in both the top-functions table (summary-sourced) and the detail table - the detail assertion must anchor the last .ant-table-container. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import AnalyticsInvocationsPage from '../index';
import type { InvocationItem, InvocationsSummary } from '@/services/api/analytics';
import { formatDateTime } from '@/utils/format';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchInvocationsList: jest.fn(),
  fetchInvocationsSummary: jest.fn(),
  fetchInvocationsTrend: jest.fn(),
}));

jest.mock('@ant-design/charts', () => ({
  Column: () => <div data-testid="mock-column-chart" />,
}));

// an id with no defaultMessage goes through the ZH table, one with a defaultMessage uses it directly
const ZH: Record<string, string> = {
  'pages.analytics.invocations.title': '调用统计',
};
const mockIntl = {
  formatMessage: (
    opts: { id?: string; defaultMessage?: string },
    values?: Record<string, string | number>,
  ) => {
    let msg = (opts.id && ZH[opts.id]) || opts.defaultMessage || opts.id || '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return msg;
  },
};
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ id, defaultMessage }: { id?: string; defaultMessage?: string }) => (
    <>{(id && ZH[id]) || defaultMessage || id || ''}</>
  ),
  useIntl: () => mockIntl,
}));

import {
  fetchInvocationsList,
  fetchInvocationsSummary,
  fetchInvocationsTrend,
} from '@/services/api/analytics';

const mList = fetchInvocationsList as jest.MockedFunction<typeof fetchInvocationsList>;
const mSummary = fetchInvocationsSummary as jest.MockedFunction<typeof fetchInvocationsSummary>;
const mTrend = fetchInvocationsTrend as jest.MockedFunction<typeof fetchInvocationsTrend>;

const SUMMARY: InvocationsSummary = {
  total: 1234,
  failed: 33,
  successRate: 0.973,
  avgDurationMs: 12.34,
  p95DurationMs: 45.6,
  topFunctions: [
    { functionId: 'fn.a', total: 100, failed: 1, avgDurationMs: 12.34 },
    // coverage wing: avgDurationMs 0 (falsy) -> '-'
    { functionId: 'fn.zero', total: 5, failed: 0, avgDurationMs: 0 },
  ],
};

const T1 = '2026-09-20T08:00:00Z';
const T2 = '2026-09-20T09:30:00Z';

// coverage wing: success/failure, durationMs default (== null -> '-'), traceId long (truncated to 16) /
// default, the error column, the timestamp field missing as a whole (the ?? '' right arm - the wire layer may omit it)
const ITEMS: InvocationItem[] = [
  {
    timestamp: T1,
    functionId: 'fn.a',
    actor: 'admin',
    outcome: 'success',
    durationMs: 12,
    traceId: 'trace-0123456789abcdefXYZ',
    error: '',
  },
  {
    timestamp: T2,
    functionId: 'fn.b',
    actor: 'op1',
    outcome: 'failure',
    error: 'boom',
    durationMs: 0,
  },
  {
    timestamp: undefined as unknown as string,
    functionId: 'fn.c',
    actor: 'op2',
    outcome: 'success',
    error: '',
  },
];

beforeEach(() => {
  jest.clearAllMocks();
  mSummary.mockResolvedValue(SUMMARY);
  mTrend.mockResolvedValue({
    points: [
      { bucket: '2026-09-20T08:00:00Z', total: 10, failed: 2 },
      // coverage wing: total/failed default -> the || 0 right arm
      { bucket: '2026-09-20T09:00:00Z' },
    ],
  });
  mList.mockResolvedValue({ items: ITEMS, total: 3, page: 1, pageSize: 20 });
});

function renderPage() {
  return render(
    <App>
      <AnalyticsInvocationsPage />
    </App>,
  );
}

/** wait for the ProTable first query to settle */
async function waitLoad() {
  await waitFor(() => expect(mList).toHaveBeenCalled());
  // fn.a appears in both the top-functions table and the detail table
  expect((await screen.findAllByText('fn.a')).length).toBeGreaterThanOrEqual(2);
}

/** the detail-table container (several tables on the page - the top-functions table comes first, the ProTable detail is always the last one) */
function detailTable() {
  const tables = document.querySelectorAll('.ant-table-container');
  return tables[tables.length - 1] as HTMLElement;
}

/** a detail-table row (anchor the last table's unique text, such as the actor) */
function detailRow(anchor: string) {
  return within(detailTable()).getByText(anchor).closest('tr') as HTMLElement;
}

describe('调用统计 摘要与趋势', () => {
  it('挂载双拉 + 统计卡五值 + Top 函数表 avg 双臂 + 明细矩阵', async () => {
    renderPage();
    await waitLoad();

    // the summary payload
    await waitFor(() => expect(mSummary).toHaveBeenCalledWith({ hours: 24 }));
    await waitFor(() => expect(mTrend).toHaveBeenCalledWith({ interval: 'hour' }));

    // the five statistics-card values (Statistic splits integer/decimal into spans, aggregate the assertion by content):
    // 1,234 / 33 / 97.3% / 12.3 / 45.6
    const stats = Array.from(document.querySelectorAll('.ant-statistic-content')).map(
      (e) => e.textContent,
    );
    expect(stats).toEqual(['1,234', '33', '97.3%', '12.3', '45.6']);

    // top-functions table: avg 12.3 and 0 -> '-'
    expect(screen.getByText('12.3')).toBeInTheDocument();
    const zeroRow = screen.getByText('fn.zero').closest('tr') as HTMLElement;
    expect(within(zeroRow).getByText('-')).toBeInTheDocument();

    // the detail render matrix
    expect(screen.getByText(formatDateTime(T1))).toBeInTheDocument();
    const okRow = detailRow('admin');
    expect(within(okRow).getByText('成功').closest('.ant-tag')).toHaveClass('ant-tag-success');
    expect(within(okRow).getByText('trace-0123456789')).toBeInTheDocument();
    const failRow = detailRow('op1');
    expect(within(failRow).getByText('失败').closest('.ant-tag')).toHaveClass('ant-tag-error');
    expect(within(failRow).getByText('boom')).toBeInTheDocument();
    // durationMs 0 renders explicitly; traceId default '-'
    expect(within(failRow).getByText('-')).toBeInTheDocument();

    // default matrix: the timestamp field missing (the ?? '' right arm), durationMs missing (== null
    // -> the '-' left arm), traceId default '-'
    const bareRow = detailRow('op2');
    expect(within(bareRow).getAllByText('-').length).toBeGreaterThanOrEqual(1);

    // the trend card title (24h default)
    expect(screen.getByText('调用趋势（近 24 小时）')).toBeInTheDocument();
  });

  it('窗口切 30 天 → hours 720 + interval day 重拉 + 标题切换', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByText('近 30 天'));
    await waitFor(() => expect(mSummary).toHaveBeenLastCalledWith({ hours: 720 }));
    await waitFor(() => expect(mTrend).toHaveBeenLastCalledWith({ interval: 'day' }));
    expect(await screen.findByText('调用趋势（近 30 天）')).toBeInTheDocument();
  });

  it('summary/points/items/total 缺省右臂 → DEFAULT + 空数组', async () => {
    mSummary.mockResolvedValueOnce(undefined as never);
    mTrend.mockResolvedValueOnce({} as never);
    mList.mockResolvedValueOnce({} as never);
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalled());

    // DEFAULT_SUMMARY: 0 / 0 / 0.0% / 0.0 / 0.0 (the content-aggregated assertion)
    await waitFor(() => {
      const stats = Array.from(document.querySelectorAll('.ant-statistic-content')).map(
        (e) => e.textContent,
      );
      expect(stats).toEqual(['0', '0', '0.0%', '0.0', '0.0']);
    });
  });
});

describe('调用统计 明细查询与筛选', () => {
  it('首查载荷 {page:1,pageSize:20}；reject → success:false 空表', async () => {
    renderPage();
    await waitLoad();
    expect(mList.mock.calls[0][0]).toEqual({ page: 1, pageSize: 20 });

    // a reject: no error popup (the catch returns success:false) - trigger a re-query via the filter.
    // a ProTable response with success:false returns directly without landing data - the detail table
    // keeps its previous data (proven in pro-table's useFetchData), assert the rows are still there
    mList.mockRejectedValueOnce(new Error('list-down'));
    fireEvent.change(screen.getByPlaceholderText('按函数 ID 过滤'), {
      target: { value: 'fn.x' },
    });
    fireEvent.click(document.querySelector('.ant-input-search-btn') as HTMLElement);
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await new Promise((r) => setTimeout(r, 50));
    expect(within(detailTable()).getByText('fn.a')).toBeInTheDocument();
    expect(within(detailTable()).getByText('fn.b')).toBeInTheDocument();
  });

  it('函数 ID 搜索（trim）+ 结果筛选 → 条件并入载荷 + 回第 1 页', async () => {
    renderPage();
    await waitLoad();

    // a function ID with whitespace -> filtered after trimming
    fireEvent.change(screen.getByPlaceholderText('按函数 ID 过滤'), {
      target: { value: '  fn.a  ' },
    });
    fireEvent.click(document.querySelector('.ant-input-search-btn') as HTMLElement);
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({ page: 1, pageSize: 20, functionId: 'fn.a' }),
    );

    // pick failure in the result dropdown
    await new Promise((r) => setTimeout(r, 60));
    const select = document.querySelector('.ant-select') as HTMLElement;
    fireEvent.mouseDown(select);
    const dropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    fireEvent.click(
      within(dropdown).getByText('失败', { selector: '.ant-select-item-option-content' }),
    );
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        page: 1,
        pageSize: 20,
        functionId: 'fn.a',
        outcome: 'failure',
      }),
    );

    // an allowClear clear -> onChange(undefined) -> the v || '' right arm -> the payload returns to no outcome
    await new Promise((r) => setTimeout(r, 60));
    const selectRoot = document.querySelector('.ant-select') as HTMLElement;
    fireEvent.mouseEnter(selectRoot);
    fireEvent.mouseMove(selectRoot);
    await waitFor(() => expect(selectRoot.querySelector('.ant-select-clear')).not.toBeNull());
    fireEvent.click(selectRoot.querySelector('.ant-select-clear') as HTMLElement);
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({ page: 1, pageSize: 20, functionId: 'fn.a' }),
    );
  });
});

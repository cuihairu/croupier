/**
 * Retention analytics page unit test (coverage-gap round: Analytics/Retention/
 * index.tsx 179 lines at 0% -> closeout, currently ranked atop the zero-test
 * cluster).
 *
 * Locked contracts:
 * - Mount: fetchAnalyticsRetention({cohort:'signup'}) (an empty range carries
 *   no start/end) -> the card title + toolbar (the cohort Select + RangePicker
 *   + query + export CSV) + the seven-column matrix
 *   (Cohort/users/D1/D3/D7/D14/D30);
 * - Column rendering: users `v?.toLocaleString() || 0` (1234 -> '1,234'), the
 *   D columns' `v != null ? (v*100).toFixed(2)+'%' : '-'` both arms, retention
 *   sparse-array out-of-range slots landing null -> '-', and the missing
 *   `c.retention || []` arm rendering all '-';
 * - Cohort switch: Select picks first-activity -> the load identity is rebuilt
 *   -> the effect auto re-fetches {cohort:'first_active'};
 * - RangePicker: setting a range -> the effect auto re-fetches with start/end
 *   (dayjs ISO); the clear icon (revealed via mouseEnter) -> onChange(null) ->
 *   re-fetch back to no start/end;
 * - The query button: calls load directly -> one more fetch with the same
 *   params;
 * - Export CSV: exportToXLSX('retention.csv', [{sheet:'retention', rows:
 *   [header, ...rows]}]) -- users verbatim numbers, defaulted D columns as
 *   null cells;
 * - Response defaults: resolve undefined -> the `r || {cohorts: []}` right
 *   arm with an empty table (the service return has no type declaration; a
 *   204/empty body is a legal form); resolve an empty object -> the
 *   `data?.cohorts || []` right arm with an empty table;
 * - Sorting: the five sorter columns (D1/D3/D7/D14/D30) each get one header
 *   click to reach them all; the D1 ascending click flips the first row to
 *   the d1=0 row.
 *
 * Mock scope: services/api/analytics mocks only fetchAnalyticsRetention (the
 * page's sole consumption; type imports are erased at compile time);
 * @/utils/export mocks exportToXLSX (asserting the payload, nothing written
 * to disk); @umijs/max uses the local defaultMessage mock; pro-components
 * spreads requireActual + the PageContainer stub (this page's PageContainer
 * has no extra slot). The page does not consume App.useApp -- no App wrapper
 * needed.
 *
 * Measured pitfalls (antd 6.6.0, reusing the existing pit notes):
 * - RangePicker per-input focus+change+Enter (a single-panel direct
 *   change+OK does not commit; same recipe as the Behavior suite); the clear
 *   icon must be revealed via mouseEnter first (the Levels pit note);
 * - Two-CJK-char Buttons auto-insert a space (the query button); lenient role
 *   name regexes;
 * - The Select option click recipe: sleep >= 60ms -> mouseDown on the
 *   .ant-select root -> click .ant-select-item-option-content inside the
 *   visible dropdown.
 *
 * Status-quo locks / boundaries (honest list: no fabricated cases, no deleted
 * defensive branches):
 * 1. The `if (range && range[0])` / `range[1]` half-open arms -- RangePicker
 *    onChange only produces a complete pair or null; a non-empty range with
 *    one null side is constructionally unreachable, registered (same
 *    conclusion as the Behavior suite).
 * 2. The users rendering's `v?.toLocaleString() || 0` falsy right arm and
 *    optional-chain null arm -- CohortData.users is a required number; an
 *    undefined value would violate the type contract, i.e. fabrication,
 *    registered (v=0 takes the left arm and renders '0').
 * 3. The `data?.cohorts` data-null arm -- state starts as an object and
 *    setData always receives an object via `r || {cohorts: []}`, structurally
 *    unreachable, registered; the `|| []` right arm is genuinely covered via
 *    resolving an empty object.
 * 4. load's try/finally has no catch -- a fetchAnalyticsRetention rejection
 *    becomes an unhandled rejection (the existing convention across sibling
 *    pages); no fabricated reject scenarios.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import dayjs from 'dayjs';
import AnalyticsRetentionPage from '../index';
import { fetchAnalyticsRetention } from '@/services/api/analytics';
import { exportToXLSX } from '@/utils/export';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchAnalyticsRetention: jest.fn(),
}));

jest.mock('@/utils/export', () => ({
  exportToXLSX: jest.fn().mockResolvedValue(undefined),
}));

// this page's intl/FormattedMessage calls all carry defaultMessage -- returning it makes the copy visible
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? opts.id ?? '',
  }),
}));

jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mFetch = fetchAnalyticsRetention as jest.MockedFunction<typeof fetchAnalyticsRetention>;
const mExport = exportToXLSX as jest.MockedFunction<typeof exportToXLSX>;

function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms));
}

// c1 full array / c2 sparse (out-of-range slots null) / c3, c4 missing the retention key (the || [] right arm;
// the two null-d1 rows give the D1 sorter null-vs-null comparisons, so the `a.d1||0`/`b.d1||0`
// both arms are reachable -- with 3 rows V8's insertion sort never produces a null-as-b comparison)
const RESP = {
  cohorts: [
    { cohort: '2026-09-01', users: 1234, retention: [0.5, 0.25, 0.1, 0.05, 0.02] },
    { cohort: '2026-09-02', users: 7, retention: [0.333] },
    { cohort: '2026-09-03', users: 0 },
    { cohort: '2026-09-04', users: 42 },
  ],
};

function renderPage() {
  return render(<AnalyticsRetentionPage />);
}

async function waitLoaded() {
  await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(screen.getByText('2026-09-01')).toBeInTheDocument());
}

/** RangePicker per-input focus+change+Enter (same recipe as the Behavior suite) */
async function setRange(start: string, end: string) {
  const inputs = () => Array.from(document.querySelectorAll('.ant-picker input'));
  fireEvent.mouseDown(document.querySelector('.ant-picker') as HTMLElement);
  const first = inputs()[0] as HTMLInputElement;
  fireEvent.focus(first);
  fireEvent.change(first, { target: { value: start } });
  fireEvent.keyDown(first, { key: 'Enter', code: 'Enter' });
  await sleep(60);
  const second = inputs()[1] as HTMLInputElement;
  fireEvent.focus(second);
  fireEvent.change(second, { target: { value: end } });
  fireEvent.keyDown(second, { key: 'Enter', code: 'Enter' });
  await sleep(60);
}

/** Select option clicks (sleep >= 60ms -> mouseDown on the .ant-select root -> click the visible option content) */
async function pickOption(label: string) {
  await sleep(60);
  fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
  const item = await waitFor(() => {
    const els = Array.from(
      document.querySelectorAll(
        '.ant-select-dropdown:not(.ant-dropdown-hidden) .ant-select-item-option-content',
      ),
    ).filter((el) => el.textContent === label);
    expect(els.length).toBeGreaterThan(0);
    return els[els.length - 1] as HTMLElement;
  });
  fireEvent.click(item);
}

beforeEach(() => {
  jest.clearAllMocks();
  mFetch.mockResolvedValue(RESP as never);
});

describe('留存分析 挂载与列表', () => {
  it('首拉 {cohort:signup} + 七列矩阵（千分位/百分率/缺省双翼）+ 工具栏', async () => {
    renderPage();
    await waitLoaded();

    expect(mFetch).toHaveBeenCalledWith({ cohort: 'signup' });
    expect(screen.getByText('留存分析')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /查\s*询/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /导出 CSV/ })).toBeInTheDocument();

    const thead = document.querySelector('.ant-table-thead') as HTMLElement;
    for (const h of ['Cohort', '用户数', 'D1', 'D3', 'D7', 'D14', 'D30']) {
      expect(within(thead).getByText(h)).toBeInTheDocument();
    }

    // users thousands-separator left arm + 0 verbatim (0 takes the toLocaleString left arm rendering '0')
    expect(screen.getByText('1,234')).toBeInTheDocument();
    expect(screen.getByText('7')).toBeInTheDocument();
    expect(screen.getByText('0')).toBeInTheDocument();

    // c1's five percentage columns
    const row1 = screen.getByText('2026-09-01').closest('tr') as HTMLElement;
    for (const pct of ['50.00%', '25.00%', '10.00%', '5.00%', '2.00%']) {
      expect(within(row1).getByText(pct)).toBeInTheDocument();
    }

    // c2 sparse: d1 has a value, d3-d30 '-' (retention out of range -> null -> the '-' right arm)
    const row2 = screen.getByText('2026-09-02').closest('tr') as HTMLElement;
    expect(within(row2).getByText('33.30%')).toBeInTheDocument();
    expect(within(row2).getAllByText('-')).toHaveLength(4);

    // c3 missing the retention key: all five columns '-' (the `c.retention || []` right arm)
    const row3 = screen.getByText('2026-09-03').closest('tr') as HTMLElement;
    expect(within(row3).getAllByText('-')).toHaveLength(5);
  });

  it('resolve undefined / {} → 空表（`r ||` 右翼 / `cohorts || []` 右翼）', async () => {
    mFetch.mockResolvedValueOnce(undefined as never);
    const { unmount } = renderPage();
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(1));
    expect(
      await screen.findByText('No data', { selector: '.ant-empty-description' }),
    ).toBeInTheDocument();
    unmount();

    mFetch.mockResolvedValueOnce({} as never);
    renderPage();
    // a second render within the same case: the cumulative 2nd fetch
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(2));
    expect(
      await screen.findByText('No data', { selector: '.ant-empty-description' }),
    ).toBeInTheDocument();
  });
});

describe('留存分析 筛选与查询', () => {
  it('cohort Select 切换 → effect 自动重拉 {cohort:first_active}', async () => {
    renderPage();
    await waitLoaded();

    await pickOption('按首次活跃');
    await waitFor(() => expect(mFetch).toHaveBeenLastCalledWith({ cohort: 'first_active' }));
  });

  it('RangePicker 设区间 → 自动重拉带 start/end；清空 → 回到无 start/end', async () => {
    renderPage();
    await waitLoaded();

    await setRange('2026-09-01', '2026-09-02');
    await waitFor(() =>
      expect(mFetch).toHaveBeenLastCalledWith({
        cohort: 'signup',
        start: dayjs('2026-09-01').toISOString(),
        end: dayjs('2026-09-02').toISOString(),
      }),
    );

    // the clear icon must be revealed via mouseEnter first (the Levels pit note)
    const picker = document.querySelector('.ant-picker') as HTMLElement;
    fireEvent.mouseEnter(picker);
    const clear = await waitFor(() => {
      const el = picker.querySelector('.ant-picker-clear') as HTMLElement;
      expect(el).not.toBeNull();
      return el;
    });
    fireEvent.click(clear);
    await waitFor(() => expect(mFetch).toHaveBeenLastCalledWith({ cohort: 'signup' }));
  });

  it('查询按钮 → +1 次同参拉取', async () => {
    renderPage();
    await waitLoaded();

    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(2));
    expect(mFetch).toHaveBeenLastCalledWith({ cohort: 'signup' });
  });
});

describe('留存分析 导出与排序', () => {
  it('导出 CSV：header + 原值 users + null 单元格', async () => {
    renderPage();
    await waitLoaded();

    fireEvent.click(screen.getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() => expect(mExport).toHaveBeenCalledTimes(1));
    expect(mExport).toHaveBeenCalledWith('retention.csv', [
      {
        sheet: 'retention',
        rows: [
          ['cohort', 'users', 'd1', 'd3', 'd7', 'd14', 'd30'],
          ['2026-09-01', 1234, 0.5, 0.25, 0.1, 0.05, 0.02],
          ['2026-09-02', 7, 0.333, null, null, null, null],
          ['2026-09-03', 0, null, null, null, null, null],
          ['2026-09-04', 42, null, null, null, null, null],
        ],
      },
    ]);
  });

  it('五列 sorter 触达：D1 升序首行翻转到 d1 最小行', async () => {
    renderPage();
    await waitLoaded();

    const ths = Array.from(document.querySelectorAll('.ant-table-thead th')) as HTMLElement[];
    // column order: Cohort/users/D1/D3/D7/D14/D30 -- one click per column reaches every sorter;
    // antd single-column sorting swaps the whole sortColumn per click, so D1 is clicked last; the final state is D1 ascending
    for (const idx of [6, 5, 4, 3, 2]) {
      fireEvent.click(ths[idx]);
      await waitFor(() => {
        expect(ths[idx].className).toContain('ant-table-column-sort');
      });
    }

    // D1's first click = ascending: the d1 null (-> 0) row 2026-09-03 < 0.333 < 0.5 lands first
    const firstRow = document.querySelector('.ant-table-tbody tr') as HTMLElement;
    expect(within(firstRow).getByText('2026-09-03')).toBeInTheDocument();
  });
});

/**
 * Retention analytics page unit test.
 *
 * DATA-007 rewrite: the page no longer reads `cohort.retention` positionally
 * (index 0 -> D1, 1 -> D3, 2 -> D7 ...). Columns are now derived from the
 * per-window states the backend persists (DATA-005), and the three "no number"
 * kinds are rendered as distinct labels:
 *   - computed            -> `(rate*100).toFixed(2)%` (a computed 0 is "0.00%")
 *   - immature            -> the 'not mature' label (window not mature, NOT 0%)
 *   - unavailable         -> the 'unavailable' label (mature but the source does not cover it)
 *   - missing             -> '-'      (nothing persisted for that window)
 *
 * Locked contracts:
 * - Mount: fetchAnalyticsRetention({cohort:'signup'}) (an empty range carries
 *   no start/end) -> card title + toolbar (cohort Select + RangePicker + query
 *   + export CSV) + the dynamic column set built from the payload's windows
 *   (1/7/30 here), so the header list is a function of the data, not a
 *   hard-coded seven-column matrix;
 * - Rendering: users `v == null ? 0 : v.toLocaleString()` (1234 -> '1,234',
 *   0 -> '0'), and the four cell kinds above;
 * - Disclosure tags: the timezone tag from the row timezone, the recompute tag from computedAt,
 *   the legacy-data tag when at least one cohort fell back to the legacy array (with the
 *   explanation tooltip) -- and all three absent when the payload has none;
 * - Legacy fallback: a cohort without windowStates maps `retention[i]` onto the
 *   default windows [1,7,30]; a short array leaves the rest as '-' (missing),
 *   which is the honest reading -- the legacy row cannot tell "not mature"
 *   from "not computed";
 * - Cohort switch: Select picks first-activity -> the load identity is rebuilt
 *   -> the effect auto re-fetches {cohort:'first_active'};
 * - RangePicker: setting a range -> the effect auto re-fetches with start/end
 *   (dayjs ISO); the clear icon (revealed via mouseEnter) -> onChange(null) ->
 *   re-fetch back to no start/end;
 * - The query button: calls load directly -> one more fetch with the same
 *   params;
 * - Export CSV: exportToXLSX('retention.csv', [{sheet:'retention', rows:
 *   [header, ...rows]}]) -- header `['cohort','users','d1','d7','d30']` keyed by
 *   the rendered windows, users verbatim, and a non-computed window exported as
 *   a null cell while a computed 0 is exported as 0 (never conflated);
 * - Response defaults: resolve undefined -> the `r || {cohorts: []}` right arm
 *   with an empty table; resolve an empty object -> the `data?.cohorts || []`
 *   right arm with an empty table;
 * - Sorting: one header click per window column reaches every sorter (ascending
 *   on the first click), and ascending D1 puts the computed-zero cohort first --
 *   i.e. a real 0 sorts as a number, it is not pushed to the "null" end.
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
 * 2. The users renderer's `v == null ? 0` left arm -- CohortData.users is a
 *    required number, so a null users would violate the type contract; kept as
 *    a defensive arm, registered.
 * 3. The `data?.cohorts` data-null arm -- state starts as an object and
 *    setData always receives an object via `r || {cohorts: []}`, structurally
 *    unreachable, registered; the `|| []` right arm is genuinely covered via
 *    resolving an empty object.
 * 4. load's try/finally has no catch -- a fetchAnalyticsRetention rejection
 *    becomes an unhandled rejection (the existing convention across sibling
 *    pages); no fabricated reject scenarios.
 * 5. `retentionModel`'s own branches (stateCells skipping a malformed entry,
 *    retentionCellKind's `missing` default) are unit-tested directly in
 *    __tests__/retentionModel.test.ts rather than constructed through the page.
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

// Four rows covering every cell kind plus both payload shapes:
// - c1: full windowStates, all computed (timezone/computedAt disclosed);
// - c2: computed D1 + immature D7 + unavailable D30;
// - c3: computed D1 = 0 (a REAL zero -> 0.00%) and immature D7, D30 not
//   persisted at all -> '-';
// - c4: legacy shape (no windowStates) with a single rate -> D1 only, the rest
//   '-', and it raises the legacy-data tag.
const RESP = {
  cohorts: [
    {
      cohort: '2026-09-01',
      users: 1234,
      timezone: 'UTC',
      computedAt: '2026-09-05T03:00:00Z',
      windowStates: [
        { window: 1, state: 'computed', users: 1234, retained: 617, rate: 0.5 },
        { window: 7, state: 'computed', users: 1234, retained: 123, rate: 0.1 },
        { window: 30, state: 'computed', users: 1234, retained: 25, rate: 0.02 },
      ],
      retention: [0.5, 0.1, 0.02],
    },
    {
      cohort: '2026-09-02',
      users: 7,
      timezone: 'UTC',
      computedAt: '2026-09-05T03:00:00Z',
      windowStates: [
        { window: 1, state: 'computed', users: 7, retained: 2, rate: 0.333 },
        { window: 7, state: 'immature', users: 7 },
        { window: 30, state: 'unavailable', users: 7 },
      ],
      retention: [0.333],
    },
    {
      cohort: '2026-09-03',
      users: 0,
      timezone: 'UTC',
      computedAt: '2026-09-05T03:00:00Z',
      windowStates: [
        { window: 1, state: 'computed', users: 0, retained: 0, rate: 0 },
        { window: 7, state: 'immature', users: 0 },
      ],
    },
    {
      cohort: '2026-09-04',
      users: 42,
      retention: [0.5],
    },
  ],
};

function renderPage() {
  return render(<AnalyticsRetentionPage />);
}

async function waitLoaded() {
  await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(screen.getByText('2026-09-01')).toBeInTheDocument());
}

function rowOf(cohort: string): HTMLElement {
  return screen.getByText(cohort).closest('tr') as HTMLElement;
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
  it('首拉 {cohort:signup} + 动态窗口列（千分位/百分率/四种单元格）', async () => {
    renderPage();
    await waitLoaded();

    expect(mFetch).toHaveBeenCalledWith({ cohort: 'signup' });
    expect(screen.getByText('留存分析')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /查\s*询/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /导出 CSV/ })).toBeInTheDocument();

    // columns come from the payload's windows (1/7/30), not from a fixed list
    const thead = document.querySelector('.ant-table-thead') as HTMLElement;
    for (const h of ['Cohort', '用户数', 'D1', 'D7', 'D30']) {
      expect(within(thead).getByText(h)).toBeInTheDocument();
    }
    expect(within(thead).queryByText('D3')).toBeNull();
    expect(within(thead).queryByText('D14')).toBeNull();

    // users: thousands separator, plain small number, and a verbatim 0
    expect(screen.getByText('1,234')).toBeInTheDocument();
    expect(screen.getByText('7')).toBeInTheDocument();
    expect(within(rowOf('2026-09-03')).getByText('0')).toBeInTheDocument();

    // c1: three computed windows
    const row1 = rowOf('2026-09-01');
    for (const pct of ['50.00%', '10.00%', '2.00%']) {
      expect(within(row1).getByText(pct)).toBeInTheDocument();
    }

    // c2: computed D1, immature D7, unavailable D30 -- three different labels
    const row2 = rowOf('2026-09-02');
    expect(within(row2).getByText('33.30%')).toBeInTheDocument();
    expect(within(row2).getByText('未成熟')).toBeInTheDocument();
    expect(within(row2).getByText('不可用')).toBeInTheDocument();

    // c3: a computed 0 is a real 0.00%, while immature D7 and the never-persisted
    // D30 stay distinguishable from it
    const row3 = rowOf('2026-09-03');
    expect(within(row3).getByText('0.00%')).toBeInTheDocument();
    expect(within(row3).getByText('未成熟')).toBeInTheDocument();
    expect(within(row3).getAllByText('-')).toHaveLength(1);

    // c4: legacy row -> only D1 is known, the rest is missing ('-'), never 0%
    const row4 = rowOf('2026-09-04');
    expect(within(row4).getByText('50.00%')).toBeInTheDocument();
    expect(within(row4).getAllByText('-')).toHaveLength(2);
  });

  it('披露标签：业务时区 / 最近回算 / 旧版数据', async () => {
    renderPage();
    await waitLoaded();

    expect(screen.getByText('业务时区: UTC')).toBeInTheDocument();
    expect(screen.getByText(/最近回算: 2026-09-05T03:00:00Z/)).toBeInTheDocument();
    // one legacy cohort is enough to raise the tag
    expect(screen.getByText('旧版数据')).toBeInTheDocument();
  });

  it('纯新数据（无 legacy 行 / 无时区）→ 三个标签都不渲染', async () => {
    mFetch.mockResolvedValueOnce({
      cohorts: [
        {
          cohort: '2026-09-01',
          users: 3,
          windowStates: [{ window: 1, state: 'computed', users: 3, retained: 3, rate: 1 }],
        },
      ],
    } as never);
    renderPage();
    await waitLoaded();

    // the single window makes D1 the only D column
    const thead = document.querySelector('.ant-table-thead') as HTMLElement;
    expect(within(thead).getByText('D1')).toBeInTheDocument();
    expect(within(thead).queryByText('D7')).toBeNull();
    expect(rowOf('2026-09-01')).toBeTruthy();
    expect(screen.getByText('100.00%')).toBeInTheDocument();

    expect(screen.queryByText('旧版数据')).toBeNull();
    expect(screen.queryByText(/业务时区/)).toBeNull();
    expect(screen.queryByText(/最近回算/)).toBeNull();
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
  it('导出 CSV：窗口键 header + 原值 users + 非 computed 为 null（computed 0 仍是 0）', async () => {
    renderPage();
    await waitLoaded();

    fireEvent.click(screen.getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() => expect(mExport).toHaveBeenCalledTimes(1));
    expect(mExport).toHaveBeenCalledWith('retention.csv', [
      {
        sheet: 'retention',
        rows: [
          ['cohort', 'users', 'd1', 'd7', 'd30'],
          ['2026-09-01', 1234, 0.5, 0.1, 0.02],
          ['2026-09-02', 7, 0.333, null, null],
          ['2026-09-03', 0, 0, null, null],
          ['2026-09-04', 42, 0.5, null, null],
        ],
      },
    ]);
  });

  it('三列 sorter 触达：D1 升序把 computed 0 排到首行（真实 0 不落 null 端）', async () => {
    renderPage();
    await waitLoaded();

    const ths = Array.from(document.querySelectorAll('.ant-table-thead th')) as HTMLElement[];
    // column order: Cohort/users/D1/D7/D30 -- one click per window column reaches
    // every sorter; antd single-column sorting swaps the whole sortColumn per click,
    // so D1 is clicked last and the final state is D1 ascending
    for (const idx of [4, 3, 2]) {
      fireEvent.click(ths[idx]);
      await waitFor(() => {
        expect(ths[idx].className).toContain('ant-table-column-sort');
      });
    }

    // ascending D1: c3's computed 0 < 0.333 < 0.5
    const firstRow = document.querySelector('.ant-table-tbody tr') as HTMLElement;
    expect(within(firstRow).getByText('2026-09-03')).toBeInTheDocument();
  });
});

/** Level-analysis page unit tests (coverage sweep: Analytics/Levels/index.tsx 683 lines at 0% -> closed, second on the zero-test-page ranking).
 * Locked contract:
 * - mount two requests (levels/episodes; maps has no mount effect, only the 'load' button triggers it) and four cards render: funnel table (step/users/rate `${v}%`), per-level table (winRate toFixed(2)%, avgDurationSec/avgRetries raw values, difficulty Tag high->red/mid->gold/else default, default '-'), per-segment win-rate SVG chart (title, four polyline paths, four-word legend, Top10 by participation descending), chapter facet (Statistic player/completion-rate%/average-progress%, episodeId empty -> title '-'), map facet (heatmap/death-point counts, heatMap/deathSpots non-array guard -> [], mapId empty -> title '-');
 * - query chain: episode input triggers refetch immediately (useEffect deps), the query button refetches manually, RangePicker start/end (focus+change+Enter per input) -> start/end ISO into the three-request payload (sub-facets refetch with the range);
 * - segment dropdown: switch to a non-all segment -> perLevelSegments empty -> table empty state;
 * - six export entries: card-header CSV export (exportToCSV levels.csv + String normalization + default empty fields), funnel-bottom export (XLSX levels_funnel.csv + rate 0 -> ''), stats-bottom export (XLSX levels_stats.csv: per_level main sheet + new/returning/payer three empty-segment sheets), chapter multi-sheet (ep_<id> + empty id -> ep_), map export (map_<id> count rows + empty id);
 * - response defaults: levels/episodes {} + maps clicking 'load' yields {} -> dual-table empty states + chart does not render + exports go through the `|| []`/`|| {}` right arms (header rows still export);
 * - export before load: with a slow interface (mLevels suspended) and data null the three export entries still emit header rows (`(data?.perLevel || [])`/`(data?.funnel || [])`/`data?.perLevelSegments || {}` right arms) + segment switching under data null (`(data?.perLevelSegments || {})` right arm);
 * - export failure is silent: exportToCSV throws / exportToXLSX rejects -> catch does not white-screen.
 * Mock baseline: services/api/analytics three functions and utils/export two functions jest.mocked; @umijs/max local mock (defaultMessage is the text).
 * Registered unreachable (defensive branches, no fake cases, no deleting branches):
 * - funnel rate render `v != null ? … : '-'` right arm: the funnel data source comes from mapping, rate is always a number (completionRate*100, default is also NaN);
 * - per-level winRate render same right arm: winRate is always a number;
 * - per-segment chart find helper `(arr || [])` right arm: callers pass the all array or a `|| []` guarded value;
 * - per-segment chart try/catch's catch: the chart body is pure computation (slice/sort/find/path concatenation), no throwable path;
 * - EpisodeFacets/MapFacets export and render `(episodes || [])`/`(maps || [])` right arms: both components' state starts [] and the setter only assigns arrays produced by the map;
 * - the stats-bottom export mk helper's `(arr || [])` right arm: arr is always an array produced by `segs[x] || []` (the empty array is also truthy).
 * Pitfall evidence (antd6): RangePicker single-panel per-input focus+change+Enter submit (direct change+OK does not submit, see the Functions/History pitfall file); multiple same-named 'export CSV' buttons in one card distinguished by DOM order (card-header/funnel-bottom/stats-bottom); segment/dual-limit Selects ordered by DOM order inside .ant-card-extra [seg, ep-limit, map-limit]. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import AnalyticsLevelsPage from '../index';
import type {
  AnalyticsEpisodeMetric,
  AnalyticsLevelMetric,
  AnalyticsMapMetric,
} from '@/services/api/analytics';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchAnalyticsLevels: jest.fn(),
  fetchAnalyticsLevelsEpisodes: jest.fn(),
  fetchAnalyticsLevelsMaps: jest.fn(),
}));

jest.mock('@/utils/export', () => ({
  exportToCSV: jest.fn(),
  exportToXLSX: jest.fn(),
}));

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
  fetchAnalyticsLevels,
  fetchAnalyticsLevelsEpisodes,
  fetchAnalyticsLevelsMaps,
} from '@/services/api/analytics';
import { exportToCSV, exportToXLSX } from '@/utils/export';

const mLevels = fetchAnalyticsLevels as jest.MockedFunction<typeof fetchAnalyticsLevels>;
const mEpisodes = fetchAnalyticsLevelsEpisodes as jest.MockedFunction<
  typeof fetchAnalyticsLevelsEpisodes
>;
const mMaps = fetchAnalyticsLevelsMaps as jest.MockedFunction<typeof fetchAnalyticsLevelsMaps>;
const mCsv = exportToCSV as jest.MockedFunction<typeof exportToCSV>;
const mXlsx = exportToXLSX as jest.MockedFunction<typeof exportToXLSX>;

// coverage wings: difficulty number/high/mid/default, winRate 0, no duration no retry, empty levelId +
// attempts 0 (rowKey empty arm), attempts default (Top sort Number(players||0) empty arm)
const levels: AnalyticsLevelMetric[] = [
  {
    levelId: 'L1',
    attempts: 100,
    completions: 80,
    completionRate: 0.8,
    avgDuration: 90.5,
    avgRetries: 2.5,
    difficulty: 7,
  },
  {
    levelId: 'L2',
    attempts: 50,
    completions: 25,
    completionRate: 0.5,
    avgDuration: 60,
    avgRetries: 1,
    difficulty: '高' as never,
  },
  {
    levelId: 'L3',
    attempts: 40,
    completions: 20,
    completionRate: 0.5,
    avgDuration: 45,
    avgRetries: 3,
    difficulty: '中' as never,
  },
  { levelId: 'L4', attempts: 10, completions: 0, completionRate: 0 },
  { levelId: '', attempts: 0, completions: 0, completionRate: 0 },
  {
    levelId: 'L6',
    attempts: undefined as never,
    completions: 1,
    completionRate: 0.9,
    avgDuration: 10,
    avgRetries: 1,
  },
];

const episodes: AnalyticsEpisodeMetric[] = [
  { episodeId: 'ep-1', players: 42, completionRate: 0.55, avgProgress: 0.3 },
  { episodeId: '', players: 1, completionRate: 0, avgProgress: 0 },
];

// coverage wings: empty mapId -> title '-', heatMap/deathSpots non-array -> [] guard
const maps: AnalyticsMapMetric[] = [
  { mapId: 'map-1', heatMap: [{ x: 1 }], deathSpots: [{ y: 1 }, { y: 2 }] },
  { mapId: '', heatMap: 'odd' as never, deathSpots: 'odd' as never },
];

beforeEach(() => {
  jest.clearAllMocks();
  mLevels.mockResolvedValue({ levels });
  mEpisodes.mockResolvedValue({ episodes });
  mMaps.mockResolvedValue({ maps });
});

function renderPage() {
  return render(<AnalyticsLevelsPage />);
}

/** wait for the first fetch to settle: levels/episodes have a mount effect; the maps facet has no mount effect */
async function waitLoad() {
  await waitFor(() => expect(mLevels).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(mEpisodes).toHaveBeenCalledTimes(1));
  expect(await screen.findByText('关卡漏斗')).toBeInTheDocument();
  expect(screen.getByText('按地图分面')).toBeInTheDocument();
}

/** (load is only wired to the 'load' button), so it must be clicked explicitly to fetch */
async function loadMaps() {
  fireEvent.click(screen.getAllByRole('button', { name: '加载' })[1]);
  await waitFor(() => expect(mMaps).toHaveBeenCalledTimes(1));
}

/** click the map facet's 'load' to trigger the first fetch (same-named buttons in DOM order [chapter, map]) */
function statContent(title: string) {
  const titleEl = Array.from(document.querySelectorAll('.ant-statistic-title')).find(
    (n) => n.textContent === title,
  ) as HTMLElement;
  expect(titleEl).not.toBeUndefined();
  const stat = titleEl.closest('.ant-statistic') as HTMLElement;
  return stat.querySelector('.ant-statistic-content')?.textContent ?? '';
}

/** read the .ant-statistic-content concatenated text by the statistics-card title (value/suffix may be split elements) */
async function pickExtraSelect(idx: number, label: string) {
  await new Promise((r) => setTimeout(r, 60));
  const selects = document.querySelectorAll('.ant-card-extra .ant-select');
  fireEvent.mouseDown(selects[idx] as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  const option = Array.from(dropdown.querySelectorAll('.ant-select-item-option')).find(
    (o) => o.textContent === label,
  ) as HTMLElement;
  expect(option).not.toBeUndefined();
  fireEvent.click(option.querySelector('.ant-select-item-option-content') as HTMLElement);
}

function cards() {
  return Array.from(document.querySelectorAll('.ant-card')) as HTMLElement[];
}

/** the idx-th card extra's Select picks an option (antd6: mouseDown on root + click visible option content) */
function csvButtons() {
  return screen.getAllByRole('button', { name: '导出 CSV' });
}

describe('关卡分析 初始渲染', () => {
  it('四卡矩阵：漏斗/分关卡/分群图/章节与地图分面', async () => {
    renderPage();
    await waitLoad();

    expect(screen.getByText('关卡漏斗')).toBeInTheDocument();
    expect(screen.getByText('分关卡统计（胜率/难度/时长/复试）')).toBeInTheDocument();
    expect(screen.getByText('按章节分面')).toBeInTheDocument();
    expect(screen.getByText('按地图分面')).toBeInTheDocument();

    // the 'export CSV' button (card-header/funnel-bottom/stats-bottom, DOM order)
    expect(screen.getByText('80%')).toBeInTheDocument();
    expect(screen.getAllByText('0%').length).toBeGreaterThanOrEqual(2);

    // funnel table: rate `${v}%` (80% / 0%) + the empty-arm rowKey row does not explode
    expect(screen.getByText('80.00%')).toBeInTheDocument();
    expect(screen.getAllByText('50.00%')).toHaveLength(2); // per-level table: winRate toFixed(2)%, duration/retries raw values, four-state difficulty Tag
    expect(screen.getByText('90.5')).toBeInTheDocument();
    expect(screen.getByText('2.5')).toBeInTheDocument();
    expect(screen.getByText('高').closest('.ant-tag')).toHaveClass('ant-tag-red');
    expect(screen.getByText('中').closest('.ant-tag')).toHaveClass('ant-tag-gold');
    expect(screen.getByText('7').closest('.ant-tag')).not.toHaveClass('ant-tag-red');
    // L2/L3 same rate
    const dashTag = screen
      .getAllByText('-')
      .find((el) => el.closest('.ant-tag') !== null) as HTMLElement;
    expect(dashTag).not.toBeUndefined();

    // '-' in multiple places (facet-title fallback + difficulty fallback), assert on the Tag instance
    expect(screen.getByText('分群胜率对比（Top 10 关卡）')).toBeInTheDocument();
    expect(screen.getByText('胜率(%)')).toBeInTheDocument();
    // per-segment chart: title + four polyline paths + legend
    const svgs = Array.from(document.querySelectorAll('svg')) as SVGSVGElement[];
    const svg = svgs.find((s) =>
      Array.from(s.querySelectorAll('text')).some((t) => t.textContent === '胜率(%)'),
    );
    expect(svg).not.toBeUndefined();
    expect(svg?.querySelectorAll('path')).toHaveLength(4); // the page's first svg is the RangePicker icon: anchor the chart body by the svg containing the y-axis label
    expect(Array.from(svg?.querySelectorAll('text') ?? []).map((t) => t.textContent)).toContain(
      'L1',
    );

    // all/new/ret/pay four polylines
    expect(cards().some((c) => c.textContent?.includes('ep-1'))).toBe(true);
    expect(statContent('玩家')).toBe('42');
    expect(statContent('完成率')).toBe('55.00%');
    expect(statContent('平均进度')).toBe('30.00%');

    // chapter facet: ep-1 stats + empty episodeId -> title '-'
    await loadMaps();
    expect(statContent('热力点')).toBe('1');
    expect(statContent('死亡点')).toBe('2');
    const dashCards = cards().filter(
      (c) => c.querySelector('.ant-card-head-title')?.textContent === '-',
    );
    expect(dashCards.length).toBeGreaterThanOrEqual(2);
    const mapDash = dashCards.find((c) => c.textContent?.includes('热力点'));
    expect(mapDash?.querySelectorAll('.ant-statistic-content')[0]?.textContent).toBe('0');

    // map facet (no mount effect, click 'load' for the first fetch): counts + non-array guard -> 0 + empty mapId -> title '-'
    expect(mLevels).toHaveBeenLastCalledWith({ episode: '' });
    expect(mEpisodes).toHaveBeenLastCalledWith({});
    expect(mMaps).toHaveBeenLastCalledWith({});
  });
});

describe('关卡分析 查询与筛选', () => {
  it('episode 输入即时重拉 + 查询按钮手动重拉', async () => {
    renderPage();
    await waitLoad();

    fireEvent.change(screen.getByPlaceholderText('章节/地图（可选）'), {
      target: { value: 'ep-x' },
    });
    await waitFor(() => expect(mLevels).toHaveBeenLastCalledWith({ episode: 'ep-x' }));

    fireEvent.click(screen.getByRole('button', { name: '查询' }));
    await waitFor(() => expect(mLevels).toHaveBeenCalledTimes(3));
    expect(mLevels).toHaveBeenLastCalledWith({ episode: 'ep-x' });
  });

  it('RangePicker 起止 → start/end ISO 进三请求（分面组件随 range 重拉）', async () => {
    renderPage();
    await waitLoad();

    const picker = document.querySelector('.ant-picker-range') as HTMLElement;
    const inputs = Array.from(picker.querySelectorAll('input')) as HTMLInputElement[];
    // first-fetch payload: empty episode string, no start/end
    fireEvent.focus(inputs[0]);
    fireEvent.change(inputs[0], { target: { value: '2026-09-01' } });
    fireEvent.keyDown(inputs[0], { key: 'Enter' });
    fireEvent.focus(inputs[1]);
    fireEvent.change(inputs[1], { target: { value: '2026-09-02' } });
    fireEvent.keyDown(inputs[1], { key: 'Enter' });

    const start = new Date('2026-09-01T00:00:00').toISOString();
    const end = new Date('2026-09-02T00:00:00').toISOString();
    await waitFor(() => expect(mLevels).toHaveBeenLastCalledWith({ episode: '', start, end }));
    await waitFor(() => expect(mEpisodes).toHaveBeenLastCalledWith({ start, end }));
    // this page's picker has no showTime: a date string must be entered (a datetime string fails to parse and is not submitted)
    fireEvent.click(screen.getAllByRole('button', { name: '加载' })[1]);
    await waitFor(() => expect(mMaps).toHaveBeenLastCalledWith({ start, end }));
  });

  it('分群下拉切非 all 段 → perLevelSegments 空 → 分关卡表空态', async () => {
    renderPage();
    await waitLoad();

    await pickExtraSelect(0, '新玩家');
    await waitFor(() => expect(screen.queryByText('80.00%')).not.toBeInTheDocument());
    expect(screen.getByText('80%')).toBeInTheDocument(); // maps has no mount effect: after a range change 'load' must be clicked, the payload carries start/end

    await pickExtraSelect(0, '付费玩家');
    expect(screen.queryByText('80.00%')).not.toBeInTheDocument();
  });
});

describe('关卡分析 导出', () => {
  it('卡头导出 CSV：exportToCSV levels.csv + String 归一 + 缺省字段空串', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(csvButtons()[0]);
    await waitFor(() => expect(mCsv).toHaveBeenCalledTimes(1));
    const [name, rows] = mCsv.mock.calls[0];
    expect(name).toBe('levels.csv');
    expect(rows[0]).toEqual(['level', 'players', 'win_rate', 'avg_duration_sec', 'avg_retries']);
    expect(rows).toContainEqual(['L1', '100', '80', '90.5', '2.5']);
    expect(rows).toContainEqual(['L4', '10', '0', '', '']);
    expect(rows).toContainEqual(['', '0', '0', '', '']);
  });

  it('漏斗底导出：XLSX levels_funnel.csv（rate 0 → 空串）', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(csvButtons()[1]);
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(1));
    const [name, sheets] = mXlsx.mock.calls[0];
    expect(name).toBe('levels_funnel.csv');
    expect(sheets[0].sheet).toBe('funnel');
    expect(sheets[0].rows).toContainEqual(['L1', '100', '80']);
    expect(sheets[0].rows).toContainEqual(['L4', '10', '']);
  });

  it('统计底导出：XLSX levels_stats.csv（主表 + 三空段 sheet）', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(csvButtons()[2]);
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(1));
    const [name, sheets] = mXlsx.mock.calls[0];
    expect(name).toBe('levels_stats.csv');
    expect(sheets).toHaveLength(4);
    expect(sheets[0].sheet).toBe('per_level');
    expect(sheets[0].rows[0]).toEqual([
      'level',
      'players',
      'win_rate',
      'avg_duration_sec',
      'avg_retries',
      'difficulty',
    ]);
    expect(sheets[0].rows).toContainEqual(['L1', '100', '80', '90.5', '2.5', '7']);
    expect(sheets[0].rows).toContainEqual(['L4', '10', '0', '', '', '']);
    expect(sheets.map((s: { sheet: string }) => s.sheet)).toEqual([
      'per_level',
      'per_level_new',
      'per_level_returning',
      'per_level_payer',
    ]);
    expect(sheets[1].rows).toEqual([['level', 'players', 'win_rate']]);
  });

  it('章节分面：加载重拉 + limit 12 → 4 列栅格 + 多 Sheet 导出', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getAllByRole('button', { name: '加载' })[0]);
    await waitFor(() => expect(mEpisodes).toHaveBeenCalledTimes(2));

    // funnel table unaffected
    await pickExtraSelect(1, '12');
    const grid = cards()[2].querySelector('div[style*="grid"]') as HTMLElement;
    expect(grid.style.gridTemplateColumns).toBe('repeat(4, 1fr)');

    fireEvent.click(screen.getByRole('button', { name: '导出 Excel（多 Sheet）' }));
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(1));
    const [name, sheets] = mXlsx.mock.calls[0];
    expect(name).toBe('levels_episodes.csv');
    expect(sheets.map((s: { sheet: string }) => s.sheet)).toEqual(['ep_ep-1', 'ep_']);
    expect(sheets[0].rows).toEqual([
      ['episode', 'players', 'completion_rate', 'avg_progress'],
      ['ep-1', '42', String(0.55 * 100), String(0.3 * 100)],
    ]);
  });

  it('地图分面：加载重拉 + limit 12 → 4 列栅格 + 导出计数行', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getAllByRole('button', { name: '加载' })[1]);
    await waitFor(() => expect(mMaps).toHaveBeenCalledTimes(1));

    await pickExtraSelect(2, '12');
    // extra Select DOM order [seg, ep-limit, map-limit]
    const grid = cards()[5].querySelector('div[style*="grid"]') as HTMLElement;
    expect(grid.style.gridTemplateColumns).toBe('repeat(4, 1fr)');

    fireEvent.click(screen.getByRole('button', { name: '导出 Excel' }));
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(1));
    const [name, sheets] = mXlsx.mock.calls[0];
    expect(name).toBe('levels_maps.csv');
    expect(sheets.map((s: { sheet: string }) => s.sheet)).toEqual(['map_map-1', 'map_']);
    expect(sheets[0].rows).toEqual([
      ['map', 'heat_points', 'death_points'],
      ['map-1', '1', '2'],
    ]);
    expect(sheets[1].rows).toEqual([
      ['map', 'heat_points', 'death_points'],
      ['', '0', '0'],
    ]);
  });

  it('导出失败静默：exportToCSV 抛错 / exportToXLSX reject → catch 不白屏', async () => {
    renderPage();
    await waitLoad();

    mCsv.mockImplementationOnce(() => {
      throw new Error('csv-boom');
    });
    fireEvent.click(csvButtons()[0]);
    await waitFor(() => expect(mCsv).toHaveBeenCalledTimes(1));
    expect(screen.getByText('关卡漏斗')).toBeInTheDocument();

    mXlsx.mockRejectedValueOnce(new Error('xlsx-boom') as never);
    fireEvent.click(screen.getAllByRole('button', { name: '加载' })[0]);
    await waitFor(() => expect(mEpisodes).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByRole('button', { name: '导出 Excel（多 Sheet）' }));
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(1));
    expect(screen.getByText('按章节分面')).toBeInTheDocument();

    // big-card DOM order: funnel/perLevel/episodes + 2 chapter small cards -> maps is the 6th card
    mXlsx.mockRejectedValueOnce(new Error('map-xlsx-boom') as never);
    fireEvent.click(screen.getAllByRole('button', { name: '加载' })[1]);
    await waitFor(() => expect(mMaps).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: '导出 Excel' }));
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(2));
    expect(screen.getByText('按地图分面')).toBeInTheDocument();
  });

  it('加载前导出：data null → 三入口 || 右翼仅表头行 + 分群段 {} 兜底', async () => {
    mLevels.mockReturnValue(new Promise(() => {}) as never);
    renderPage();

    // map-export catch: same silent reject
    fireEvent.click(csvButtons()[0]);
    fireEvent.click(csvButtons()[1]);
    fireEvent.click(csvButtons()[2]);
    await waitFor(() => expect(mCsv).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(2));
    expect(mCsv.mock.calls[0][1]).toEqual([
      ['level', 'players', 'win_rate', 'avg_duration_sec', 'avg_retries'],
    ]);
    expect(mXlsx.mock.calls[0][0]).toBe('levels_funnel.csv');
    expect(mXlsx.mock.calls[0][1][0].rows).toEqual([['step', 'users', 'rate']]);
    expect(mXlsx.mock.calls[1][0]).toBe('levels_stats.csv');
    expect(mXlsx.mock.calls[1][1]).toHaveLength(4);

    // data still null (true slow-interface shape): click the three exports -> header rows only
    await pickExtraSelect(0, '新玩家');
    const segSelect = document.querySelector('.ant-card-extra .ant-select') as HTMLElement;
    // segment switching under data null: (data?.perLevelSegments || {}) right arm -> empty table
    expect(segSelect.querySelector('.ant-select-content')?.textContent).toContain('新玩家');
    expect(mLevels).toHaveBeenCalledTimes(1); // antd6's selected-state class is .ant-select-content (not antd5's selection-item)
  });
});

describe('关卡分析 响应缺省', () => {
  it('三请求 {} → 双表空态 + 图不渲染 + 导出走 || 兜底右翼', async () => {
    mLevels.mockResolvedValue({} as never);
    mEpisodes.mockResolvedValue({} as never);
    mMaps.mockResolvedValue({} as never);
    renderPage();
    await waitLoad();

    expect(screen.queryByText('分群胜率对比（Top 10 关卡）')).not.toBeInTheDocument();
    const bigCards = cards().slice(0, 4);
    for (const c of bigCards) {
      if (c.querySelector('.ant-table')) {
        expect(c.querySelector('.ant-table .ant-empty-description')).not.toBeNull();
      }
    }

    // no refetch triggered (seg is not a load dependency)
    fireEvent.click(csvButtons()[0]);
    fireEvent.click(csvButtons()[1]);
    fireEvent.click(csvButtons()[2]);
    await waitFor(() => expect(mCsv).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(mXlsx).toHaveBeenCalledTimes(2));
    expect(mCsv.mock.calls[0][1]).toEqual([
      ['level', 'players', 'win_rate', 'avg_duration_sec', 'avg_retries'],
    ]);
    expect(mXlsx.mock.calls[0][0]).toBe('levels_funnel.csv');
    expect(mXlsx.mock.calls[0][1][0].rows).toEqual([['step', 'users', 'rate']]);

    // the three export buttons stay clickable (header-row export)
    fireEvent.click(screen.getAllByRole('button', { name: '加载' })[1]);
    await waitFor(() => expect(mMaps).toHaveBeenCalledTimes(1));
    expect(document.querySelectorAll('.ant-card')).toHaveLength(4);
  });
});

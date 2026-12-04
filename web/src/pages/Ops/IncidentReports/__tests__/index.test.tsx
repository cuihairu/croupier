/**
 * Incident-reports page unit test (docs/design/incident-reports.md sections
 * 5/6):
 * - the four-granularity Tabs + summary card rendering (the main value / the
 *   period-over-period arrow / yoy missing -> no data);
 * - the API-echoed periodKey drives the previous-period stepping (the
 *   default current period has no key and cannot step);
 * - Trends: the yoyMissing notice + a Line chart (@ant-design/charts
 *   stubbed);
 * - the owner report appears only on the week/month granularities (quarter/
 *   year neither fetches nor renders).
 *
 * Mock scope: the incident report services are fully mocked; @umijs/max uses
 * the defaultMessage catalog.
 */
import React from 'react';
import { App } from 'antd';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import IncidentReportsPage from '../index';
import {
  fetchIncidentReportLeaderboard,
  fetchIncidentReportSummary,
  fetchIncidentReportTrend,
  fetchIncidentResponsibility,
  fetchStoredIncidentReports,
  repushIncidentReport,
  type ReportSummary,
  type StoredReportItem,
} from '@/services/api/incident';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@umijs/max', () => {
  // FormattedMessage inside components like DeltaView carries only an id without defaultMessage -- the catalog is the fallback
  const DICT: Record<string, string> = {
    'pages.incidentReports.compare.prev': '环比',
    'pages.incidentReports.compare.yoy': '同比',
    'pages.incidentReports.compare.noData': '无数据',
    'pages.incidentReports.compare.missing': '对照期无数据（不与 0 比较）',
    'pages.incidentReports.period.week': '周',
    'pages.incidentReports.period.month': '月',
    'pages.incidentReports.period.quarter': '季',
    'pages.incidentReports.period.year': '年',
  };
  const fmt = ({ id, defaultMessage }: { id?: string; defaultMessage?: string }) =>
    (id && DICT[id]) || defaultMessage || '';
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage: fmt, locale: 'zh-CN' }),
    FormattedMessage: fmt,
  };
});

jest.mock('@ant-design/charts', () => ({
  Line: () => <div data-testid="trend-line" />,
}));

jest.mock('@/services/api/incident', () => ({
  fetchIncidentReportSummary: jest.fn(),
  fetchIncidentReportTrend: jest.fn(),
  fetchIncidentReportLeaderboard: jest.fn(),
  fetchIncidentResponsibility: jest.fn(),
  fetchStoredIncidentReports: jest.fn(),
  repushIncidentReport: jest.fn(),
}));

const mSummary = fetchIncidentReportSummary as jest.MockedFunction<
  typeof fetchIncidentReportSummary
>;
const mTrend = fetchIncidentReportTrend as jest.MockedFunction<typeof fetchIncidentReportTrend>;
const mBoard = fetchIncidentReportLeaderboard as jest.MockedFunction<
  typeof fetchIncidentReportLeaderboard
>;
const mResp = fetchIncidentResponsibility as jest.MockedFunction<
  typeof fetchIncidentResponsibility
>;
const mStored = fetchStoredIncidentReports as jest.MockedFunction<
  typeof fetchStoredIncidentReports
>;
const mRepush = repushIncidentReport as jest.MockedFunction<typeof repushIncidentReport>;

const SUMMARY: ReportSummary = {
  period: 'week',
  periodKey: '2026-W41',
  start: '2026-10-05T00:00:00Z',
  end: '2026-10-12T00:00:00Z',
  generatedAt: '2026-10-10T08:00:00Z',
  metrics: {
    total: { value: 12, prev: { value: 10, delta: 2, pct: 20 }, yoy: { missing: true } },
    duration: { value: 3600000, prev: { delta: 0 }, yoy: {} },
    mttr: { value: 5400000, prev: { delta: -1800000, pct: -25 }, yoy: {} },
    recurrence: { value: 0.5, prev: { delta: 0.5 }, yoy: {} },
  },
  incidents: 3,
  bugs: 9,
  categoryBreakdown: [{ categoryId: 1, slug: 'qa', name: '质量', count: 9, sharePct: 75 }],
  resolvedSample: 2,
  recurrenceChains: 1,
};

beforeEach(() => {
  jest.clearAllMocks();
  mSummary.mockResolvedValue({ ...SUMMARY });
  mTrend.mockResolvedValue({
    bucket: 'day',
    start: '2026-09-10T00:00:00Z',
    end: '2026-10-10T00:00:00Z',
    categories: [{ id: 1, slug: 'qa', name: '质量' }],
    points: [{ t: '2026-10-09', total: 2, byCategory: { qa: 2 } }],
    yoyPoints: [],
    yoyMissing: true,
  });
  mBoard.mockResolvedValue({
    period: 'week',
    periodKey: '2026-W41',
    view: 'responsible',
    board: 'incidents',
    rows: [
      {
        key: 'alice',
        label: 'alice',
        value: 2,
        incidents: 2,
        bugs: 0,
        durationMs: 7200000,
        resolved: 2,
        mttrMs: 3600000,
        prev: { delta: -1 },
      },
    ],
  });
  mResp.mockResolvedValue({
    periodType: 'week',
    periodKey: '2026-W41',
    start: '2026-10-05T00:00:00Z',
    end: '2026-10-12T00:00:00Z',
    generatedAt: '2026-10-10T08:00:00Z',
    overview: SUMMARY.metrics,
    categories: [
      {
        categoryId: 1,
        slug: 'qa',
        name: '质量',
        leader: 'carol',
        count: 9,
        byResponsible: { alice: 1, unknown: 8 },
      },
    ],
    responsibles: [
      {
        key: 'alice',
        label: 'alice',
        total: 1,
        byCategory: { qa: 1 },
        durationMs: 3600000,
        mttrMs: 3600000,
        resolved: 1,
        recurrences: 0,
      },
    ],
    unattributed: [
      {
        id: 7,
        title: '未归因事故',
        categoryId: 1,
        detectedAt: '2026-10-06T00:00:00Z',
        severity: 'info',
      },
    ],
  });
  mStored.mockResolvedValue({ items: [], total: 0 });
  mRepush.mockResolvedValue({ ...HISTORY_ROW, id: 0 });
});

describe('IncidentReports 页', () => {
  it('周档缺省：汇总卡 + periodKey 回写 + 趋势/榜单/责任人齐出', async () => {
    render(<IncidentReportsPage />);
    await screen.findByText('事故总量（含缺陷）');
    await waitFor(() => expect(screen.getByText('12')).toBeInTheDocument());
    // the period-over-period arrow + yoy missing
    expect(document.querySelector('.anticon-arrow-up')).not.toBeNull();
    expect(screen.getAllByText('无数据').length).toBeGreaterThan(0);
    // the periodKey echo
    await screen.findByText('2026-W41');
    // the trend's yoyMissing notice + chart rendering
    await screen.findByTestId('trend-line');
    expect(screen.getByText('无去年同期数据')).toBeInTheDocument();
    // leaderboard rows (alice also appears in the owner detail table -> use findAll)
    await screen.findAllByText('alice');
    // the owner report (visible on the week granularity)
    await screen.findByText('周期责任人报告');
    expect(screen.getByText('carol')).toBeInTheDocument();
    // the unattributed notice
    expect(screen.getByText(/未归因/)).toBeInTheDocument();
    // the API contract
    expect(mSummary).toHaveBeenCalledWith('week', undefined);
    expect(mTrend).toHaveBeenCalledWith({ bucket: 'day' });
    expect(mResp).toHaveBeenCalledWith('week', undefined);
  });

  it('periodKey 步进：切上月/上一期带键重查，回到当前清键', async () => {
    render(<IncidentReportsPage />);
    await screen.findByText('2026-W41');
    const prevBtn = await screen.findByRole('button', { name: '上一期' });
    expect(prevBtn).not.toBeDisabled();
    fireEvent.click(prevBtn);
    await waitFor(() => expect(mSummary).toHaveBeenCalledWith('week', '2026-W40'));
    const backBtn = await screen.findByRole('button', { name: '回到当前' });
    fireEvent.click(backBtn);
    await waitFor(() => expect(mSummary).toHaveBeenLastCalledWith('week', undefined));
  });

  it('季档：责任人不拉不渲染，趋势 bucket 升为 month', async () => {
    render(<IncidentReportsPage />);
    // the initial mount is the week granularity: the owner report fetches once; switching to quarter adds no further calls
    await screen.findByText('周期责任人报告');
    const callsBefore = mResp.mock.calls.length;
    fireEvent.click(screen.getByText('季'));
    await waitFor(() => expect(mSummary).toHaveBeenCalledWith('quarter', undefined));
    await waitFor(() => expect(mTrend).toHaveBeenCalledWith({ bucket: 'month' }));
    expect(mResp.mock.calls.length).toBe(callsBefore);
    expect(screen.queryByText('周期责任人报告')).toBeNull();
  });
});

// ---- archived reports (section 6: schedule-generated + manual re-push) ----

const HISTORY_ROW: StoredReportItem = {
  id: 42,
  periodType: 'week',
  periodStart: '2026-W40',
  reportKind: 'summary',
  generatedAt: '2026-10-05T09:00:00Z',
  level: 'warn',
  total: 12,
  pushStatus: [
    {
      slug: '',
      channel: 'internal',
      pushedAt: '2026-10-05T09:00:01Z',
      eventId: 'report:week:2026-W40:all',
      ok: true,
    },
    {
      slug: 'client',
      leader: 'zhu',
      channel: 'capture',
      pushedAt: '2026-10-05T09:00:01Z',
      eventId: 'report:week:2026-W40:client',
      ok: false,
      error: 'dial tcp: connection refused',
    },
  ],
};

/** The archived-reports Card (its title is unique, usable as the container anchor) */
const historyCard = () => screen.getByText('存量报表').closest('.ant-card') as HTMLElement;

/** The Popconfirm popup container (antd v6 tooltip + the CJK-spaced confirm
 * button; after closing, the popup node stays in the DOM with only a hidden
 * class added, so never assert the title's disappearance -- assert by side
 * effect). */
const clickPopconfirmOk = async (title: string) => {
  await screen.findByText(title);
  const root = Array.from(document.querySelectorAll('.ant-popover')).find((node) =>
    node.textContent?.includes(title),
  );
  if (!root) throw new Error(`popconfirm ${title} not mounted`);
  fireEvent.click(within(root as HTMLElement).getByRole('button', { name: /确\s?定/ }));
};

describe('IncidentReports 存量报表', () => {
  it('空列表：占位文案 + 缺省分页参数', async () => {
    render(<IncidentReportsPage />);
    expect(mStored).toHaveBeenCalledWith(undefined, 1, 10);
    await screen.findByText('暂无生成记录');
  });

  it('生成记录：期/级别/总量/分发回执摘要（含失败原因）', async () => {
    mStored.mockResolvedValue({ items: [HISTORY_ROW], total: 1 });
    render(<IncidentReportsPage />);
    const card = await screen.findByText('存量报表').then(() => historyCard());
    await within(card).findByText('2026-W40');
    expect(within(card).getByText('周')).toBeInTheDocument();
    expect(within(card).getByText('warn')).toBeInTheDocument();
    expect(within(card).getByText('12')).toBeInTheDocument();
    // receipt summary: 1/2 delivered + the failed shard with channel and error
    expect(within(card).getByText('1/2')).toBeInTheDocument();
    expect(within(card).getByText(/dial tcp: connection refused/)).toBeInTheDocument();
    // the re-push entry (antd v6 auto-inserts a space between two-CJK-char buttons: the accessible name is the spaced label)
    expect(within(card).getByRole('button', { name: /重\s?推/ })).toBeInTheDocument();
  });

  it('重推：Popconfirm 确认后按 id 调 API 并刷新列表', async () => {
    mStored.mockResolvedValue({ items: [HISTORY_ROW], total: 1 });
    render(
      <App>
        <IncidentReportsPage />
      </App>,
    );
    await screen.findByText('2026-W40');
    fireEvent.click(within(historyCard()).getByRole('button', { name: /重\s?推/ }));
    await clickPopconfirmOk('按同 event_id 重发（幂等折叠），不改 payload？');
    await waitFor(() => expect(mRepush).toHaveBeenCalledWith(42));
    await waitFor(() => expect(mStored.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it('档位过滤：切换 Select 后按 period 重查', async () => {
    render(<IncidentReportsPage />);
    await screen.findByText('存量报表');
    // the antd v6 Select has no .ant-select-selector; the combobox is the input itself
    const selector = within(historyCard()).getByRole('combobox');
    fireEvent.mouseDown(selector);
    await waitFor(() =>
      expect(
        document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length,
      ).toBeGreaterThan(0),
    );
    const week = Array.from(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
    ).find((el) => el.textContent === '周');
    fireEvent.click(week as Element);
    await waitFor(() => expect(mStored).toHaveBeenLastCalledWith('week', 1, 10));
  });
});

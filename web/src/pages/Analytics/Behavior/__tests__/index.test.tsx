/** the factory is self-contained: defaultMessage pass-through + {key} interpolation (the adoption-base row depends on values) */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import dayjs from 'dayjs';
import AnalyticsBehaviorPage from '../index';
import {
  fetchAnalyticsAdoption,
  fetchAnalyticsAdoptionBreakdown,
  fetchAnalyticsEvents,
  fetchAnalyticsFunnel,
  fetchAnalyticsPaths,
} from '@/services/api/analytics';
import { exportToXLSX } from '@/utils/export';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchAnalyticsEvents: jest.fn(),
  fetchAnalyticsFunnel: jest.fn(),
  fetchAnalyticsPaths: jest.fn(),
  fetchAnalyticsAdoption: jest.fn(),
  fetchAnalyticsAdoptionBreakdown: jest.fn(),
}));

jest.mock('@/utils/export', () => ({ exportToXLSX: jest.fn() }));

// jsdom lacks clipboard / scrollIntoView (the funnel-scroll anchor fill needs them)
jest.mock('@umijs/max', () => {
  const fmt = (opts: { defaultMessage?: string }, values?: Record<string, unknown>): string => {
    let msg = opts.defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) msg = msg.split(`{${k}}`).join(String(v));
    }
    return msg;
  };
  const intl = { formatMessage: fmt, locale: 'zh-CN' };
  return {
    FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
      <>{defaultMessage ?? ''}</>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
  };
});

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mEvents = fetchAnalyticsEvents as jest.MockedFunction<typeof fetchAnalyticsEvents>;
const mFunnel = fetchAnalyticsFunnel as jest.MockedFunction<typeof fetchAnalyticsFunnel>;
const mPaths = fetchAnalyticsPaths as jest.MockedFunction<typeof fetchAnalyticsPaths>;
const mAdoption = fetchAnalyticsAdoption as jest.MockedFunction<typeof fetchAnalyticsAdoption>;
const mBreakdown = fetchAnalyticsAdoptionBreakdown as jest.MockedFunction<
  typeof fetchAnalyticsAdoptionBreakdown
>;
const mExport = exportToXLSX as jest.MockedFunction<typeof exportToXLSX>;

// normalized output form (a service-layer product): the variable form bypasses the excess-property check,
const clipboardWrite = jest.fn();
Object.defineProperty(navigator, 'clipboard', {
  value: { writeText: clipboardWrite },
  configurable: true,
});
if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = jest.fn();
}
const scrollIntoViewMock = Element.prototype.scrollIntoView as jest.Mock;

// the user_id row covers the export double-fallback left wing
// a second row, dim ''/baseline 0/groups 0: the rowKey three-segment `||` right wing + an explicit rate-0 value
const EVENT_ROWS: Array<{
  id?: string;
  event: string;
  userId: string;
  time: string;
  data?: null;
  user_id?: string;
}> = [
  { id: 'e1', event: 'login', userId: 'u-norm', time: '2026-09-01T10:00:00Z', data: null },
  { id: 'e2', event: 'pay', userId: 'u-hidden', time: '2026-09-02T11:00:00Z', user_id: 'u-legacy' },
  { event: 'x', userId: '', time: '2026-09-03T12:00:00Z', data: null },
];

const FUNNEL = {
  steps: [
    { step: 'login', users: 100, rate: 100, conversionRate: 100, dropOffRate: 0 },
    { step: 'pay', users: 30, rate: 30, conversionRate: 30, dropOffRate: 70 },
  ],
};

const PATH_ROWS = [
  { path: 'login>pay', groups: 10 },
  { path: 'login>shop>pay', groups: 5 },
  { path: '', groups: 0 },
];

const ADOPTION = {
  features: [{ feature: 'first_pay', groups: 50, rate: 25, frequency: 3 }],
  baseline: 200,
};

const BREAKDOWN = {
  by: 'channel',
  // find the Card by its header text (the page's five cards; same-text buttons/column names narrow by it)
  rows: [
    { dim: 'ios', groups: 10, baseline: 200, rate: 5 },
    { dim: '', groups: 0, baseline: 0, rate: 0 },
  ],
};

function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms));
}

/** open the single-select dropdown and click the visible option (rc-select's close animation, leave a time gap when reopening) */
function card(title: string): HTMLElement {
  const el = Array.from(document.querySelectorAll('.ant-card')).find((c) =>
    c.querySelector('.ant-card-head')?.textContent?.includes(title),
  );
  expect(el).toBeTruthy();
  return el as HTMLElement;
}

const EVENTS_CARD = () => card('事件探索');
const FUNNEL_CARD = () => card('漏斗');
const PATH_CARD = () => card('路径分析');
const ADOPTION_CARD = () => card('功能采用率');

/** the tags-mode Select appends a tag: after typing text, click the "create new item" option in the dropdown (when antd6 tags has no options, typed text becomes a selectable option; pressing Enter on consecutive tag appends only lands the first token — empirically an rc-select microtask race, and clicking to pick is more stable) */
async function pickOption(selectRoot: HTMLElement, label: string) {
  await sleep(60);
  fireEvent.mouseDown(selectRoot);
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

/** RangePicker input focus+change+Enter step by step (a bare change+OK does not submit) */
async function typeTag(selectRoot: HTMLElement, value: string) {
  await sleep(60);
  fireEvent.mouseDown(selectRoot);
  const input = selectRoot.querySelector('input') as HTMLInputElement;
  fireEvent.change(input, { target: { value } });
  const item = await waitFor(() => {
    const els = Array.from(
      document.querySelectorAll(
        '.ant-select-dropdown:not(.ant-dropdown-hidden) .ant-select-item-option-content',
      ),
    ).filter((el) => el.textContent === value);
    expect(els.length).toBeGreaterThan(0);
    return els[els.length - 1] as HTMLElement;
  });
  fireEvent.click(item);
}

/** dataIndex='user_id': only rows with the user_id key land in the column; the normalized key userId does not land */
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

function renderPage() {
  return render(
    <App>
      <AnalyticsBehaviorPage />
    </App>,
  );
}

async function waitEvents() {
  expect(await screen.findByText('login')).toBeInTheDocument();
  await waitFor(() => expect(mEvents).toHaveBeenCalledTimes(1));
}

beforeEach(() => {
  jest.clearAllMocks();
  window.history.pushState({}, '', '/');
  mEvents.mockResolvedValue({ events: EVENT_ROWS, total: EVENT_ROWS.length });
  mFunnel.mockResolvedValue(FUNNEL);
  mPaths.mockResolvedValue({ paths: PATH_ROWS });
  mAdoption.mockResolvedValue(ADOPTION);
  mBreakdown.mockResolvedValue(BREAKDOWN);
});

describe('行为分析 事件探索', () => {
  it('挂载首拉空筛选载荷 + 表渲染 + 用户列 dataIndex 现状（user_id 键才上列）', async () => {
    renderPage();
    await waitEvents();

    expect(mEvents).toHaveBeenCalledWith({ event: '', propKey: '', propVal: '' });

    const eventsCard = EVENTS_CARD();
    expect(within(eventsCard).getByText('时间')).toBeInTheDocument();
    expect(within(eventsCard).getByText('事件')).toBeInTheDocument();
    expect(within(eventsCard).getByText('用户')).toBeInTheDocument();
    expect(within(eventsCard).getByText('login')).toBeInTheDocument();
    expect(within(eventsCard).getByText('pay')).toBeInTheDocument();
    expect(within(eventsCard).getByText('x')).toBeInTheDocument();
    // default state: no tag/switch, no sameSession/gapSec keys
    expect(within(eventsCard).getByText('u-legacy')).toBeInTheDocument();
    expect(within(eventsCard).queryByText('u-norm')).not.toBeInTheDocument();
  });

  it('三输入 + RangePicker 后查询：全参数 ISO 载荷', async () => {
    renderPage();
    await waitEvents();

    fireEvent.change(screen.getByPlaceholderText('事件名'), { target: { value: 'login' } });
    fireEvent.change(screen.getByPlaceholderText('属性Key'), { target: { value: 'channel' } });
    fireEvent.change(screen.getByPlaceholderText('属性值'), { target: { value: 'ios' } });
    await setRange('2026-09-01', '2026-09-02');
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));

    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith({
        event: 'login',
        propKey: 'channel',
        propVal: 'ios',
        start: dayjs('2026-09-01').toISOString(),
        end: dayjs('2026-09-02').toISOString(),
      }),
    );
  });

  it('导出 events.csv：header + user_id/userId 双回退 + 空 id 行', async () => {
    renderPage();
    await waitEvents();

    fireEvent.click(within(EVENTS_CARD()).getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() =>
      expect(mExport).toHaveBeenCalledWith('events.csv', [
        {
          sheet: 'events',
          rows: [
            ['time', 'event', 'user_id'],
            ['2026-09-01T10:00:00Z', 'login', 'u-norm'],
            ['2026-09-02T11:00:00Z', 'pay', 'u-legacy'],
            ['2026-09-03T12:00:00Z', 'x', ''],
          ],
        },
      ]),
    );
  });

  it('响应 {} 右翼：空表；空态导出仅 header 行', async () => {
    mEvents.mockResolvedValueOnce({} as never);
    renderPage();
    await waitFor(() => expect(mEvents).toHaveBeenCalledTimes(1));
    expect(screen.queryByText('login')).not.toBeInTheDocument();

    fireEvent.click(within(EVENTS_CARD()).getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() =>
      expect(mExport).toHaveBeenCalledWith('events.csv', [
        { sheet: 'events', rows: [['time', 'event', 'user_id']] },
      ]),
    );
  });
});

describe('行为分析 漏斗', () => {
  it('默认态计算 {steps:"",sequential:0}；全参数态四键齐 + 表 `${v}%` 渲染 + funnel.csv 导出', async () => {
    renderPage();
    await waitEvents();

    // all params: tags two-step + order + same-session + inter-step seconds
    fireEvent.click(within(FUNNEL_CARD()).getByRole('button', { name: /计\s*算/ }));
    await waitFor(() => expect(mFunnel).toHaveBeenLastCalledWith({ steps: '', sequential: 0 }));

    // table render (mock normalized product) + `${v}%`
    await typeTag(FUNNEL_CARD().querySelector('.ant-select') as HTMLElement, 'a');
    await typeTag(FUNNEL_CARD().querySelector('.ant-select') as HTMLElement, 'b');
    fireEvent.click(within(FUNNEL_CARD()).getByRole('switch'));
    fireEvent.click(within(FUNNEL_CARD()).getByRole('checkbox'));
    fireEvent.change(within(FUNNEL_CARD()).getByRole('spinbutton'), { target: { value: '300' } });
    fireEvent.click(within(FUNNEL_CARD()).getByRole('button', { name: /计\s*算/ }));

    await waitFor(() =>
      expect(mFunnel).toHaveBeenLastCalledWith({
        steps: 'a,b',
        sequential: 1,
        sameSession: 1,
        gapSec: 300,
      }),
    );

    // export: a String hard-cast
    const funnelCard = FUNNEL_CARD();
    expect(await within(funnelCard).findByText('login')).toBeInTheDocument();
    expect(within(funnelCard).getByText('100%')).toBeInTheDocument();
    expect(within(funnelCard).getByText('30%')).toBeInTheDocument();
    expect(within(funnelCard).getByText('30')).toBeInTheDocument();

    // clearing the inter-step seconds: Number(v||0) → the gapSec key disappears (the other preset states stay)
    fireEvent.click(within(funnelCard).getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() =>
      expect(mExport).toHaveBeenCalledWith('funnel.csv', [
        {
          sheet: 'funnel',
          rows: [
            ['step', 'users', 'rate', 'state'],
            ['login', '100', '100', ''],
            ['pay', '30', '30', ''],
          ],
        },
      ]),
    );

    // response {} right wing: steps || [] → the funnel table clears
    const funnelSpin = within(funnelCard).getByRole('spinbutton');
    fireEvent.change(funnelSpin, { target: { value: '' } });
    fireEvent.blur(funnelSpin);
    fireEvent.click(within(funnelCard).getByRole('button', { name: /计\s*算/ }));
    await waitFor(() =>
      expect(mFunnel).toHaveBeenLastCalledWith({
        steps: 'a,b',
        sequential: 1,
        sameSession: 1,
      }),
    );

    // empty state: all conditions false → URLSearchParams empty → pathname + '?'
    mFunnel.mockResolvedValueOnce({} as never);
    fireEvent.click(within(funnelCard).getByRole('button', { name: /计\s*算/ }));
    await waitFor(() => expect(mFunnel).toHaveBeenCalledTimes(4));
    await waitFor(() => expect(within(funnelCard).queryByText('100%')).not.toBeInTheDocument());
  });

  it('复制链接：空态仅 ?；全参态六键按插入序拼 URL', async () => {
    renderPage();
    await waitEvents();

    // current-behavior lock: the auto compute captures range=null via the mount-period closure, so start/end never enter the auto payload;
    fireEvent.click(within(FUNNEL_CARD()).getByRole('button', { name: /复制链接/ }));
    expect(clipboardWrite).toHaveBeenLastCalledWith(
      `${window.location.origin}${window.location.pathname}?`,
    );

    await typeTag(FUNNEL_CARD().querySelector('.ant-select') as HTMLElement, 'a');
    await typeTag(FUNNEL_CARD().querySelector('.ant-select') as HTMLElement, 'b');
    fireEvent.click(within(FUNNEL_CARD()).getByRole('switch'));
    fireEvent.click(within(FUNNEL_CARD()).getByRole('checkbox'));
    fireEvent.change(within(FUNNEL_CARD()).getByRole('spinbutton'), { target: { value: '300' } });
    await setRange('2026-09-01', '2026-09-02');
    fireEvent.click(within(FUNNEL_CARD()).getByRole('button', { name: /复制链接/ }));

    const expected = new URLSearchParams();
    expected.set('steps', 'a,b');
    expected.set('sequential', '1');
    expected.set('same_session', '1');
    expected.set('gap_sec', '300');
    expected.set('start', dayjs('2026-09-01').toISOString());
    expected.set('end', dayjs('2026-09-02').toISOString());
    await waitFor(() =>
      expect(clipboardWrite).toHaveBeenLastCalledWith(
        `${window.location.origin}${window.location.pathname}?${expected.toString()}`,
      ),
    );
  });
});

describe('行为分析 深链预填与自动计算', () => {
  it('全参深链：steps trim/filter 归一 + 四态预填 + setTimeout 自动漏斗（挂载闭包不含 range，现状锁定）+ range 进后续查询', async () => {
    window.history.pushState(
      {},
      '',
      '/analytics/behavior?steps=+a+,,+b+&sequential=1&same_session=1&gap_sec=120&start=2026-09-01&end=2026-09-02',
    );
    renderPage();
    await waitFor(() =>
      expect(mFunnel).toHaveBeenCalledWith({
        steps: 'a,b',
        sequential: 1,
        sameSession: 1,
        gapSec: 120,
      }),
    );
    // the range prefill only takes effect for the later manual compute/query (the two assertions below)
    // the prefilled range propagates to the event query (the mount's first fetch has no start, the refetch carries it)
    const autoCall = mFunnel.mock.calls[0]?.[0] as Record<string, unknown>;
    expect(autoCall.start).toBeUndefined();
    expect(autoCall.end).toBeUndefined();

    // manual "compute" uses the newly rendered closure: range enters the funnel payload
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(
        expect.objectContaining({
          start: dayjs('2026-09-01').toISOString(),
          end: dayjs('2026-09-02').toISOString(),
        }),
      ),
    );

    // Switch unset / range unset: the refetch carries no start
    fireEvent.click(within(FUNNEL_CARD()).getByRole('button', { name: /计\s*算/ }));
    await waitFor(() =>
      expect(mFunnel).toHaveBeenLastCalledWith(
        expect.objectContaining({
          steps: 'a,b',
          sequential: 1,
          sameSession: 1,
          gapSec: 120,
          start: dayjs('2026-09-01').toISOString(),
          end: dayjs('2026-09-02').toISOString(),
        }),
      ),
    );
  });

  it('负翼深链：无 steps 不自动算、sequential 非 1/ gap_sec 非法/日期非法均不置态', async () => {
    window.history.pushState(
      {},
      '',
      '/analytics/behavior?sequential=0&gap_sec=abc&start=notadate&end=alsobad',
    );
    renderPage();
    await waitEvents();

    expect(mFunnel).not.toHaveBeenCalled();
    // all-params assembly
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() => expect(mEvents).toHaveBeenCalledTimes(2));
    expect(mEvents).toHaveBeenLastCalledWith({ event: '', propKey: '', propVal: '' });
    expect(
      (within(FUNNEL_CARD()).getByRole('switch') as HTMLElement).getAttribute('aria-checked'),
    ).toBe('false');
  });
});

describe('行为分析 路径分析', () => {
  it('默认载荷 {per:"session",steps:5,limit:50}；全参数（tags/同会话/秒数/正则 trim）+ InputNumber 清空回默认', async () => {
    renderPage();
    await waitEvents();
    const pathCard = PATH_CARD();

    fireEvent.click(within(pathCard).getByRole('button', { name: /计算路径/ }));
    await waitFor(() =>
      expect(mPaths).toHaveBeenLastCalledWith({ per: 'session', steps: 5, limit: 50 }),
    );

    // inter-step seconds
    const selects = () => Array.from(pathCard.querySelectorAll('.ant-select'));
    await pickOption(selects()[0] as HTMLElement, '按用户');
    await typeTag(selects()[1] as HTMLElement, 'pay');
    await typeTag(selects()[2] as HTMLElement, 'ad');
    fireEvent.click(within(pathCard).getByRole('checkbox'));
    const spins = () => within(pathCard).getAllByRole('spinbutton');
    fireEvent.change(spins()[2], { target: { value: '300' } }); // InputNumber cleared: steps back to 5, TopN back to 50, inter-step seconds back to 0 (Number(v||default))
    fireEvent.change(screen.getByPlaceholderText('路径包含正则'), {
      target: { value: '  a.*b  ' },
    });
    fireEvent.change(screen.getByPlaceholderText('路径排除正则'), { target: { value: 'skip' } });
    await setRange('2026-09-01', '2026-09-02');
    fireEvent.click(within(pathCard).getByRole('button', { name: /计算路径/ }));

    await waitFor(() =>
      expect(mPaths).toHaveBeenLastCalledWith({
        per: 'user',
        steps: 5,
        limit: 50,
        include: 'pay',
        exclude: 'ad',
        sameSession: 1,
        gapSec: 300,
        pathRe: 'a.*b',
        pathNotRe: 'skip',
        start: dayjs('2026-09-01').toISOString(),
        end: dayjs('2026-09-02').toISOString(),
      }),
    );

    // fill the funnel: path split('>') → loadFunnel({steps}) + scrollIntoView + setSteps
    fireEvent.change(spins()[0], { target: { value: '' } });
    fireEvent.blur(spins()[0]);
    fireEvent.change(spins()[1], { target: { value: '' } });
    fireEvent.blur(spins()[1]);
    fireEvent.change(spins()[2], { target: { value: '' } });
    fireEvent.blur(spins()[2]);
    fireEvent.click(within(pathCard).getByRole('button', { name: /计算路径/ }));
    await waitFor(() =>
      expect(mPaths).toHaveBeenLastCalledWith(
        expect.objectContaining({ per: 'user', steps: 5, limit: 50 }),
      ),
    );
    const last = mPaths.mock.calls[mPaths.mock.calls.length - 1]?.[0] as Record<string, unknown>;
    expect(last.sameSession).toBe(1);
    expect(last.gapSec).toBeUndefined();
  });

  it('表渲染 + 操作列：填充漏斗（载荷/scrollIntoView/步骤回填）、复制步骤、导出兜底翼', async () => {
    renderPage();
    await waitEvents();
    const pathCard = PATH_CARD();

    fireEvent.click(within(pathCard).getByRole('button', { name: /计算路径/ }));
    expect(await within(pathCard).findByText('login>pay')).toBeInTheDocument();
    expect(within(pathCard).getByText('login>shop>pay')).toBeInTheDocument();
    expect(within(pathCard).getByText('10')).toBeInTheDocument();

    // copy steps
    const row = within(pathCard)
      .getAllByRole('button', { name: /填充漏斗/ })[0]
      .closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /填充漏斗/ }));
    await waitFor(() =>
      expect(mFunnel).toHaveBeenLastCalledWith(expect.objectContaining({ steps: 'login,pay' })),
    );
    await waitFor(() => expect(scrollIntoViewMock).toHaveBeenCalled());

    // export: a String fallback wing for path ''/groups 0
    fireEvent.click(within(row).getByRole('button', { name: /复制步骤/ }));
    expect(clipboardWrite).toHaveBeenLastCalledWith('login>pay');

    // illegal regex: the IIFE catch → null (no indicator)
    fireEvent.click(within(pathCard).getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() =>
      expect(mExport).toHaveBeenCalledWith('paths.csv', [
        {
          sheet: 'paths',
          rows: [
            ['path', 'groups'],
            ['login>pay', '10'],
            ['login>shop>pay', '5'],
            ['', ''],
          ],
        },
      ]),
    );
  });

  it('匹配漏斗指示器：steps+pathRe 是/否两态、非法正则无指示器、无 steps 无指示器', async () => {
    window.history.pushState({}, '', '/analytics/behavior?steps=login,pay');
    renderPage();
    await waitEvents();
    const pathCard = PATH_CARD();

    fireEvent.change(screen.getByPlaceholderText('路径包含正则'), { target: { value: 'pay' } });
    expect(await within(pathCard).findByText('与当前漏斗步骤匹配：')).toBeInTheDocument();
    expect(within(pathCard).getByText('是')).toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText('路径包含正则'), { target: { value: 'zzz' } });
    await waitFor(() => expect(within(pathCard).getByText('否')).toBeInTheDocument());

    // the default-state baseline row: per=user, baseline=0
    fireEvent.change(screen.getByPlaceholderText('路径包含正则'), { target: { value: '[' } });
    await waitFor(() =>
      expect(within(pathCard).queryByText('与当前漏斗步骤匹配：')).not.toBeInTheDocument(),
    );
  });

  it('无 steps 时指示器不渲染（!p 翼）+ 响应 {} 右翼空表', async () => {
    renderPage();
    await waitEvents();
    const pathCard = PATH_CARD();

    fireEvent.change(screen.getByPlaceholderText('路径包含正则'), { target: { value: 'pay' } });
    expect(within(pathCard).queryByText('与当前漏斗步骤匹配：')).not.toBeInTheDocument();

    mPaths.mockResolvedValueOnce({} as never);
    fireEvent.click(within(pathCard).getByRole('button', { name: /计算路径/ }));
    await waitFor(() => expect(mPaths).toHaveBeenCalledTimes(1));
    expect(within(pathCard).queryByText('login>pay')).not.toBeInTheDocument();
  });
});

describe('行为分析 功能采用率', () => {
  it('主链：默认载荷 + 基数行值内插；tags/per 切换后载荷 + 表渲染 + adoption.csv 导出', async () => {
    renderPage();
    await waitEvents();
    const adoptionCard = ADOPTION_CARD();

    // features two tags + switch to per-session
    expect(within(adoptionCard).getByText('基数（用户）：0')).toBeInTheDocument();

    fireEvent.click(within(adoptionCard).getByRole('button', { name: /计算采用率/ }));
    await waitFor(() => expect(mAdoption).toHaveBeenLastCalledWith({ features: '', per: 'user' }));

    // per-session interpolation + the table render (first_pay shares text with the Select tag, so narrow to the table)
    const selects = () => Array.from(adoptionCard.querySelectorAll('.ant-select'));
    await typeTag(selects()[0] as HTMLElement, 'first_pay');
    await typeTag(selects()[0] as HTMLElement, 'open_store');
    await pickOption(selects()[1] as HTMLElement, '按会话');
    fireEvent.click(within(adoptionCard).getByRole('button', { name: /计算采用率/ }));

    await waitFor(() =>
      expect(mAdoption).toHaveBeenLastCalledWith({
        features: 'first_pay,open_store',
        per: 'session',
      }),
    );
    // export the main table
    expect(await within(adoptionCard).findByText('基数（会话）：200')).toBeInTheDocument();
    const adoptionTable = within(adoptionCard).getAllByRole('table')[0] as HTMLElement;
    expect(within(adoptionTable).getByText('first_pay')).toBeInTheDocument();
    expect(within(adoptionCard).getByText('25%')).toBeInTheDocument();

    // range propagated via props into the load/loadDim payload (start/end wings)
    fireEvent.click(within(adoptionCard).getAllByRole('button', { name: /导出 CSV/ })[0]);
    await waitFor(() =>
      expect(mExport).toHaveBeenCalledWith('adoption.csv', [
        {
          sheet: 'adoption',
          rows: [
            ['feature', 'groups', 'rate(%)', 'baseline'],
            ['first_pay', '50', '25', '200'],
          ],
        },
      ]),
    );
  });

  it('分层：range 传播 + by 切按平台 → breakdown 载荷 + dim 表渲染 + adoption_breakdown.csv 导出；{} 右翼归零', async () => {
    renderPage();
    await waitEvents();
    const adoptionCard = ADOPTION_CARD();

    // {} double right wing: the main table empty + baseline zeroed + the layers empty (the breakdown's second call)
    await setRange('2026-09-01', '2026-09-02');
    const selects = () => Array.from(adoptionCard.querySelectorAll('.ant-select'));
    await typeTag(selects()[0] as HTMLElement, 'first_pay');
    await pickOption(selects()[2] as HTMLElement, '按平台');
    fireEvent.click(within(adoptionCard).getByRole('button', { name: /分层采用率/ }));

    await waitFor(() =>
      expect(mBreakdown).toHaveBeenLastCalledWith({
        features: 'first_pay',
        per: 'user',
        by: 'platform',
        start: dayjs('2026-09-01').toISOString(),
        end: dayjs('2026-09-02').toISOString(),
      }),
    );
    expect(await within(adoptionCard).findByText('ios')).toBeInTheDocument();
    expect(within(adoptionCard).getByText('5%')).toBeInTheDocument();

    fireEvent.click(within(adoptionCard).getAllByRole('button', { name: /导出 CSV/ })[1]);
    await waitFor(() =>
      expect(mExport).toHaveBeenCalledWith('adoption_breakdown.csv', [
        {
          sheet: 'adoption_breakdown',
          rows: [
            ['dim', 'baseline', 'groups', 'rate(%)'],
            ['ios', '200', '10', '5'],
            ['', '0', '0', '0'],
          ],
        },
      ]),
    );

    // database-monitor page unit test (coverage sweep: Ops/DBMonitor/index.tsx 667 lines at 0% → close-out, top of the zero-test-page ranking this seat).
    // Locked contract:
    // - initial load and the card matrix: a driver Tag blue, a kind label lookup table + an unknown kind falling back to the original text, an off Tag, gameId/env geekblue and the global Tag two wings, the dsnMask code text, the no-probe-result hint text, and the canManage gate (register/edit/delete three places' buttons);
    // - the empty state (items default → `res.items || []` right wing → Empty) and the two load-failure wings (Error.message passthrough / a non-object going to the "failed to load data sources" fallback);
    // - the immediate-probe main chain: probeAll → results merged by sourceId → each card's metric matrix (connections current/max and max<=0 '?' arm, the connections default '-' arm, lock-wait red Tag `{count}` / green 0, deadlock volcano>0 / green 0 / null and undefined double wings the "unavailable" Tooltip, latency `?? '-'`ms, the lock-wait table waitSecs>30 red Tag and normal text two wings); `res.results || []` right wing ({} → every card holds the hint); the two probe-failure wings (Error.message / a non-object "probe failed" fallback);
    // - the create main chain: the ModalForm title, name/dsn required interception (dsn required only on create), driver/kind/enabled defaults (mysql/self/true), two threshold InputNumbers, the createDBSource payload (the `|| ''` narrowing under a required dsn), "data source registered" + refetch + dialog close;
    // - the edit main chain: initialValues backfill (the DSN mask is not backfilled, the extra text means leave-empty-unchanged, lockWaitWarn/connWarnRatio normalized to undefined when 0) → updateDBSource(id, v) "data source updated" + refetch; two save-failure wings (Error.message / the fallback "save failed") → the dialog stays open with no refetch;
    // - the delete Popconfirm: title `delete "{name}"?`, confirm → deleteDBSource(id) + "deleted" + refetch; failure Error.message passthrough;
    // - the refresh button refetches.
    // mock conventions: the five services/api/dbmon functions + dbKindLabels jest.mock (the real module calls getIntl at module top level, so the mock surface is smaller and steadier); @umijs/max locally mocked (defaultMessage is the text + {count}/{error}/{name} values interpolation + controllable useAccess); antd/pro-components/extractErrorMessage use real implementations.
    // Registered unreachable (defensive branches, no fake cases, no branches deleted): - the create submit `dsn: v.dsn || ''` right wing: in create state dsn carries a required rule, an empty value is intercepted by ModalForm validation, and dsn is always a non-empty string at submit (the `|| ''` only satisfies type narrowing).
    mAdoption.mockResolvedValueOnce({} as never);
    mBreakdown.mockResolvedValueOnce({} as never);
    fireEvent.click(within(adoptionCard).getByRole('button', { name: /计算采用率/ }));
    await waitFor(() =>
      expect(within(adoptionCard).getByText('基数（用户）：0')).toBeInTheDocument(),
    );
    fireEvent.click(within(adoptionCard).getByRole('button', { name: /分层采用率/ }));
    await waitFor(() => expect(mBreakdown).toHaveBeenCalledTimes(2));
    expect(within(adoptionCard).queryByText('ios')).not.toBeInTheDocument();
  });
});

// DATA-038: the quest lifecycle preset reuses the funnel card and surfaces
// missing instrumentation + per-quest reconciliation instead of 0%.
describe('行为分析 任务完成漏斗（DATA-038）', () => {
  it('点击「任务漏斗」→ preset=quest + 30m 窗口；渲染缺失标记、按任务拆分表与未归因告警', async () => {
    mFunnel.mockResolvedValueOnce({
      steps: [
        { step: 'quest_start', users: 2, rate: 100, state: 'ok' },
        {
          step: 'quest_progress',
          users: 0,
          rate: null,
          state: 'missing',
          missingReason: 'no quest_progress events observed in window',
        },
        { step: 'quest_complete', users: 0, rate: null, state: 'unavailable' },
      ],
      missingSteps: ['quest_progress'],
      entityProp: 'quest_id',
      unattributedEvents: 1,
      entities: [
        { entity: 'q-main-1', startedUsers: 2, completedUsers: 0, overallConversion: null },
      ],
    } as never);
    renderPage();
    await waitEvents();

    fireEvent.click(within(FUNNEL_CARD()).getByRole('button', { name: /任务漏斗/ }));
    await waitFor(() =>
      expect(mFunnel).toHaveBeenLastCalledWith({ preset: 'quest', windowMinutes: 30 }),
    );

    const funnelCard = FUNNEL_CARD();
    // one in the Select tags input, one in the funnel table's step cell
    expect((await within(funnelCard).findAllByText('quest_start')).length).toBeGreaterThanOrEqual(
      1,
    );
    expect(within(funnelCard).getByText('事件未埋点')).toBeInTheDocument();
    expect(within(funnelCard).getByText('按任务拆分')).toBeInTheDocument();
    expect(within(funnelCard).getByText('q-main-1')).toBeInTheDocument();
    expect(within(funnelCard).getByText(/1 条步骤事件缺少 quest_id/)).toBeInTheDocument();
    // missing + unavailable rates render '-' rather than 0%
    expect(within(funnelCard).getAllByText('-').length).toBeGreaterThanOrEqual(2);
  });
});

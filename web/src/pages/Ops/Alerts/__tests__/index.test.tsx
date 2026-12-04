/** Alert center page unit test (coverage sweep: Ops/Alerts/index.tsx 765 lines at 0% -> closing it; first of the Ops/Alerts cluster; the AlertRulesTab body is in AlertRulesTab.test.tsx).
 * Contract locked:
 * - The three initial loads (alerts/config/silences) and the alert-table render matrix (three severity Tag colors + an empty-string empty severity, firing/silenced status Tags, silenced rows have no silence-1h/1d buttons, cfg double-URL conditional buttons, silence list ID/creator/start-end join);
 * - The filter matrix (severity/service selects match exactly, keyword lowercased substring over summary+labels JSON, labelKey hit emptiness check + String labelValue exact, a missing labelKey filters everything out);
 * - The two refresh buttons (alert card re-fetches load+silences / the silence card re-fetches silences only);
 * - The three external-link entries (open Grafana / open AM with /#/alerts / silence view joining `strip trailing slash + /#/silences/<encodeURIComponent(id)>` in two shapes);
 * - Inline silence 1h/24h: modal.confirm copy, matchers normalized via toStringRecord (number -> string, null -> ''), comment from summary, success "silenced" + re-fetch, three failure wings (Error.message / non-Error "operation failed" / empty message "silence failed");
 * - Unsilencing: {id} interpolation in the confirm copy, deleteSilence(id), success "unsilenced" + re-fetch, two failure wings;
 * - The detail drawer: row click opens it, severity/service-instance/summary/start-end/status/labels/annotations render, runbook typeof-string conditional button, cfg.grafanaExploreUrl conditional button, silenced rows have no three-tier silence buttons, the three-tier (1h/6h/24h) success chain (load + close-and-reopen), two failure wings (Error.message / empty message "failed");
 * - Three load-failure wings (Error.message / non-Error "operation failed" / empty message "load failed"); a silent silences/config failure does not white-screen;
 * - Switching Tabs to the rules page (AlertRulesTab stub stand-in; its body has an independent suite).
 * Mock conventions: the five services/api/ops functions are jest.mock'd; AlertRulesTab is a stub stand-in; @umijs/max is mocked locally (defaultMessage is the copy plus {id} interpolation); window.open is spied.
 * Measured pitfalls (antd6 carry-over): Select mouseDown lands on the .ant-select root and clicks the visible option content; two consecutive opens need at least a real 60ms gap (rc-select runs both open and close as message macro tasks, so reopening immediately races the previous close and the second dropdown never opens); the modal.confirm anchor is .ant-modal-confirm-btns .ant-btn-primary and dual-rendered titles need a narrowed selector; clicking a table row button bubbles into onRow (opening the drawer - real behavior, assertions unaffected; row anchors must be limited to the first card's table); the Drawer close animation never finishes in jsdom, so the closed wing is locked via "can reopen and re-fetches"; getByText only trims the content, not the query string (query the '->' cell with '->').
 * Registered unreachable (defensive branches; no fake cases, no branch deletion):
 * - L81/88's `(rows || [])` right wing: rows is a useState array and setRows only assigns the array produced by `r.alerts || []`, never falsy;
 * - L742's `(detail.annotations || {}).runbook_url` right wing: the Runbook button only renders when runbook_url is a string (i.e. annotations is already an object), so annotations cannot be absent at onClick time. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import OpsAlertsPage from '../index';
import type { OpsAlert, OpsConfig, OpsSilence } from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  fetchOpsAlerts: jest.fn(),
  fetchOpsConfig: jest.fn(),
  listSilences: jest.fn(),
  silenceOpsAlert: jest.fn(),
  deleteSilence: jest.fn(),
  handleOpsAlert: jest.fn(),
}));

jest.mock('../AlertRulesTab', () => ({
  __esModule: true,
  default: () => <div data-testid="rules-tab-stub">rules-stub</div>,
}));

// mock*-prefixed variables: the babel-jest hoist whitelist; a stable instance is required (load's useCallback depends on intl)
const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string | number>) => {
    let msg = opts.defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return msg;
  },
};

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import {
  fetchOpsAlerts,
  fetchOpsConfig,
  handleOpsAlert,
  listSilences,
  silenceOpsAlert,
  deleteSilence,
} from '@/services/api/ops';

const mAlerts = fetchOpsAlerts as jest.MockedFunction<typeof fetchOpsAlerts>;
const mConfig = fetchOpsConfig as jest.MockedFunction<typeof fetchOpsConfig>;
const mSilences = listSilences as jest.MockedFunction<typeof listSilences>;
const mSilenceOps = silenceOpsAlert as jest.MockedFunction<typeof silenceOpsAlert>;
const mDeleteSilence = deleteSilence as jest.MockedFunction<typeof deleteSilence>;
const mHandle = handleOpsAlert as jest.MockedFunction<typeof handleOpsAlert>;

// Coverage wing: critical red + number/null label values (toStringRecord normalization) + a runbook annotation
const alert1: OpsAlert = {
  severity: 'critical',
  service: 'game-api',
  instance: 'i-1',
  summary: 'CPU high',
  startsAt: '2026-09-01T00:00:00Z',
  duration: '5m',
  silenced: false,
  labels: { job: 'game', severity: 'critical', num: 7, nilv: null },
  annotations: { runbook_url: 'https://rb.example/run', note: 'see runbook' },
};
// Coverage wing: warning gold, silenced status, no labels/annotations, no runbook button
const alert2: OpsAlert = {
  severity: 'warning',
  service: 'agent-gw',
  instance: 'i-2',
  summary: 'mem pressure',
  startsAt: '2026-09-01T01:00:00Z',
  duration: '1m',
  silenced: true,
  labels: { job: 'gw' },
};
// Coverage wing: info blue, empty labels, no startsAt
const alert3: OpsAlert = {
  severity: 'info',
  service: 'game-api',
  instance: 'i-3',
  summary: 'disk usage',
  duration: '2m',
  silenced: false,
  labels: {},
  annotations: {},
};
// Coverage wing: severity absent -> empty string renders
const alert4: OpsAlert = {
  service: 'worker',
  instance: 'i-4',
  summary: 'odd alert',
  silenced: false,
};

// Coverage wing: service/instance/summary/startsAt/labels/annotations all absent
// (rowKey three-way fallback, the drawer's dual '-' for service/instance, empty three-tier comments for row/drawer,
// toStringRecord without labels, an empty-summary keyword, the service-empty arm of the svc filter)
const alert5: OpsAlert = {
  severity: 'warning',
  duration: '9m',
  silenced: false,
};

const cfg: OpsConfig = {
  grafanaExploreUrl: 'https://grafana.example/explore',
  alertmanagerUrl: 'https://am.example',
};

const silences: OpsSilence[] = [
  {
    id: 'sil-1',
    createdBy: 'admin',
    startAt: '2026-09-01T00:00:00Z',
    endAt: '2026-09-01T01:00:00Z',
  },
  // Coverage wing: startAt/endAt absent -> the time column's ' -> ' empty arm
  { id: 'sil-2', createdBy: 'ops' },
];

beforeEach(() => {
  jest.clearAllMocks();
  mAlerts.mockResolvedValue({ alerts: [alert1, alert2, alert3, alert4, alert5] });
  mConfig.mockResolvedValue(cfg);
  mSilences.mockResolvedValue({ silences });
  mSilenceOps.mockResolvedValue(undefined);
  mDeleteSilence.mockResolvedValue(undefined);
  mHandle.mockResolvedValue({
    alertId: '12',
    handleStatus: 'acknowledged',
    handledBy: 'alice',
    handledAt: '2026-10-12T08:00:00Z',
  });
  jest.spyOn(window, 'open').mockImplementation(() => null);
});

afterEach(() => {
  jest.restoreAllMocks();
});

function renderPage() {
  return render(
    <App>
      <OpsAlertsPage />
    </App>,
  );
}

/** Wait for the first fetch to settle */
async function waitLoad() {
  expect(await screen.findByText('CPU high')).toBeInTheDocument();
  await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(mSilences).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(mConfig).toHaveBeenCalledTimes(1));
}

/** Pick an option in the idx-th Select of the alert card's extra (antd6 mouseDown root + visible option).
 * Two consecutive opens need a real time gap: rc-select runs open and close as message macro tasks,
 * so reopening immediately races the previous close macro task (measured: the second dropdown never opens) */
async function pickCardSelect(idx: number, label: string) {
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
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

/** The modal.confirm confirm button */
function confirmOk() {
  const ok = document.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** An alert table row (anchored to the first card's table - a row button click bubbles and opens the drawer too, and the same text appears in two places) */
function rowOf(text: string) {
  const table = document.querySelector('.ant-card .ant-table') as HTMLElement;
  return within(table).getByText(text).closest('tr') as HTMLElement;
}

/** A silence-list row (the second card's table) */
function silenceRow(text: string) {
  const cards = document.querySelectorAll('.ant-card');
  return within(cards[1] as HTMLElement)
    .getByText(text)
    .closest('tr') as HTMLElement;
}

function drawerEl() {
  return document.querySelector('.ant-drawer') as HTMLElement;
}

/** Exact match on a drawer row's whole textContent (value and bold label share one div, so a single getByText string is unreachable).
 * antd Space wraps each child in its own .ant-space-item, so the same content hits two elements; take the first one */
function drawerLine(text: string) {
  const els = within(drawerEl()).getAllByText((_, el) => el?.textContent === text);
  expect(els.length).toBeGreaterThanOrEqual(1);
  return els[0];
}

describe('告警中心 初始渲染', () => {
  it('Tabs/双卡/告警表矩阵/静默列表/cfg 条件按钮', async () => {
    renderPage();
    await waitLoad();

    expect(screen.getByText('告警列表')).toBeInTheDocument();
    expect(screen.getByText('告警规则')).toBeInTheDocument();
    expect(screen.getByText('告警中心')).toBeInTheDocument();
    expect(screen.getByText('静默列表')).toBeInTheDocument();

    // severity Tag three colors + the empty-string fallback (undefined renders no Tag)
    expect(screen.getByText('critical').closest('.ant-tag')).toHaveClass('ant-tag-red');
    // warning twice (alert2 + alert5); asserting the color on the first row suffices
    expect(screen.getAllByText('warning')[0].closest('.ant-tag')).toHaveClass('ant-tag-gold');
    expect(screen.getByText('info').closest('.ant-tag')).toHaveClass('ant-tag-blue');

    // Status column: firing un-silenced, silenced
    expect(screen.getAllByText('firing')).toHaveLength(4);
    expect(screen.getAllByText('silenced')).toHaveLength(1);

    // Inline silence buttons only on un-silenced rows
    expect(screen.getAllByText('静默1h')).toHaveLength(4);
    expect(screen.getAllByText('静默1d')).toHaveLength(4);

    // cfg conditional buttons
    expect(screen.getByRole('button', { name: '打开 Grafana' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '打开 AM' })).toBeInTheDocument();

    // The silence list
    expect(screen.getByText('sil-1')).toBeInTheDocument();
    expect(screen.getByText('admin')).toBeInTheDocument();
    expect(screen.getByText('2026-09-01T00:00:00Z -> 2026-09-01T01:00:00Z')).toBeInTheDocument();
    // sil-2: start/end absent -> ' -> ' (the matcher only trims content; the query string must be the de-spaced form)
    expect(screen.getByText('->')).toBeInTheDocument();
  });

  it('cfg 缺省（undefined → {}）：两个外链按钮不渲染；查看仍可点但不弹窗（无合法基址）', async () => {
    mConfig.mockResolvedValue(undefined as never);
    renderPage();
    await waitLoad();

    expect(screen.queryByRole('button', { name: '打开 Grafana' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '打开 AM' })).not.toBeInTheDocument();

    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '查看' }));
    // C-007: when alertmanagerUrl is absent the deep link becomes a relative URL (/#/silences/...),
    // which fails the http/https allowlist -> no dialog (it used to navigate to a nonexistent hash route on the current origin)
    expect(window.open).not.toHaveBeenCalled();
  });
});

describe('告警中心 筛选', () => {
  it('severity 下拉精确过滤（critical → info）', async () => {
    renderPage();
    await waitLoad();

    await pickCardSelect(0, 'critical');
    expect(screen.getByText('CPU high')).toBeInTheDocument();
    expect(screen.queryByText('mem pressure')).not.toBeInTheDocument();
    expect(screen.queryByText('disk usage')).not.toBeInTheDocument();

    await pickCardSelect(0, 'info');
    expect(screen.getByText('disk usage')).toBeInTheDocument();
    expect(screen.queryByText('CPU high')).not.toBeInTheDocument();

    // Clear icon: onChange(undefined) -> the v || '' right wing resets
    const sevSelect = document.querySelector('.ant-card-extra .ant-select') as HTMLElement;
    fireEvent.mouseEnter(sevSelect);
    fireEvent.click(sevSelect.querySelector('.ant-select-clear') as HTMLElement);
    await waitFor(() => expect(screen.getByText('CPU high')).toBeInTheDocument());
  });

  it('service 下拉（选项来自行内去重）精确过滤', async () => {
    renderPage();
    await waitLoad();

    await pickCardSelect(1, 'agent-gw');
    expect(screen.getByText('mem pressure')).toBeInTheDocument();
    expect(screen.queryByText('CPU high')).not.toBeInTheDocument();
    expect(screen.queryByText('odd alert')).not.toBeInTheDocument();

    // Clear icon: onChange(undefined) -> the v || '' right wing resets
    const selects = document.querySelectorAll('.ant-card-extra .ant-select');
    fireEvent.mouseEnter(selects[1] as HTMLElement);
    fireEvent.click((selects[1] as HTMLElement).querySelector('.ant-select-clear') as HTMLElement);
    await waitFor(() => expect(screen.getByText('CPU high')).toBeInTheDocument());
  });

  it('关键词：summary 命中与 labels JSON 命中', async () => {
    renderPage();
    await waitLoad();

    fireEvent.change(screen.getByPlaceholderText('关键词'), { target: { value: 'cpu' } });
    expect(screen.getByText('CPU high')).toBeInTheDocument();
    expect(screen.getAllByText('firing')).toHaveLength(1);

    fireEvent.change(screen.getByPlaceholderText('关键词'), { target: { value: 'gw' } });
    expect(screen.getByText('mem pressure')).toBeInTheDocument();
    expect(screen.queryByText('CPU high')).not.toBeInTheDocument();
  });

  it('标签筛选：labelKey 命中 + labelValue String 精确（number 7 → "7"）', async () => {
    renderPage();
    await waitLoad();

    fireEvent.change(screen.getByPlaceholderText('标签键'), { target: { value: 'job' } });
    fireEvent.change(screen.getByPlaceholderText('标签值(可选)'), { target: { value: 'game' } });
    expect(screen.getByText('CPU high')).toBeInTheDocument();
    expect(screen.queryByText('mem pressure')).not.toBeInTheDocument();

    // A number label value is compared with the input string after String()
    fireEvent.change(screen.getByPlaceholderText('标签键'), { target: { value: 'num' } });
    fireEvent.change(screen.getByPlaceholderText('标签值(可选)'), { target: { value: '7' } });
    expect(screen.getByText('CPU high')).toBeInTheDocument();

    // labelValue mismatch -> everything filtered out
    fireEvent.change(screen.getByPlaceholderText('标签值(可选)'), { target: { value: '9' } });
    expect(screen.queryByText('CPU high')).not.toBeInTheDocument();

    // labelKey missing (the v == null wing: no such key or a null value) -> everything filtered out
    fireEvent.change(screen.getByPlaceholderText('标签键'), { target: { value: 'nilv' } });
    fireEvent.change(screen.getByPlaceholderText('标签值(可选)'), { target: { value: '' } });
    expect(screen.queryByText('CPU high')).not.toBeInTheDocument();
    expect(screen.queryByText('mem pressure')).not.toBeInTheDocument();
  });
});

describe('告警中心 工具栏动作', () => {
  it('告警卡刷新：alerts + silences 双拉', async () => {
    renderPage();
    await waitLoad();

    const extras = document.querySelectorAll('.ant-card-extra');
    fireEvent.click(within(extras[0] as HTMLElement).getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(mSilences).toHaveBeenCalledTimes(2));
  });

  it('静默卡刷新：仅 silences 重拉（{} 响应 → silences || [] 兜底）', async () => {
    mSilences.mockResolvedValue({} as never);
    renderPage();
    await waitLoad();

    const extras = document.querySelectorAll('.ant-card-extra');
    fireEvent.click(within(extras[1] as HTMLElement).getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(mSilences).toHaveBeenCalledTimes(2));
    expect(mAlerts).toHaveBeenCalledTimes(1);

    // The alert card's refresh also takes the s.silences || [] right wing under a {} response
    fireEvent.click(within(extras[0] as HTMLElement).getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(mSilences).toHaveBeenCalledTimes(3));
  });

  it('打开 Grafana / 打开 AM：window.open 载荷', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '打开 Grafana' }));
    expect(window.open).toHaveBeenCalledWith('https://grafana.example/explore', '_blank');

    fireEvent.click(screen.getByRole('button', { name: '打开 AM' }));
    expect(window.open).toHaveBeenCalledWith('https://am.example/#/alerts', '_blank');
  });
});

describe('告警中心 静默列表动作', () => {
  it('查看：alertmanagerUrl 拼接（无/有尾斜杠两形态）', async () => {
    const first = renderPage();
    await waitLoad();

    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '查看' }));
    expect(window.open).toHaveBeenCalledWith('https://am.example/#/silences/sil-1', '_blank');
    first.unmount();

    // Trailing-slash shape: joined after replace(/\/$/,'')
    mConfig.mockResolvedValue({ alertmanagerUrl: 'https://am.example/' });
    renderPage();
    expect(await screen.findByText('sil-1')).toBeInTheDocument();
    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '查看' }));
    expect(window.open).toHaveBeenCalledWith('https://am.example/#/silences/sil-1', '_blank');
  });

  it('解除静默主链：确认文案 {id} 内插 + deleteSilence + 已解除 + 重拉', async () => {
    renderPage();
    await waitLoad();

    mSilences.mockResolvedValue({} as never);
    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '解除' }));
    expect(await screen.findByText('确定解除静默 sil-1?')).toBeInTheDocument();
    confirmOk();

    await waitFor(() => expect(mDeleteSilence).toHaveBeenCalledWith('sil-1'));
    expect(await screen.findByText('已解除')).toBeInTheDocument();
    await waitFor(() => expect(mSilences).toHaveBeenCalledTimes(2));
  });

  it('解除静默失败两翼：Error.message / 非 Error 兜底', async () => {
    renderPage();
    await waitLoad();

    mDeleteSilence.mockRejectedValueOnce(new Error('del-boom'));
    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '解除' }));
    expect(await screen.findByText('确定解除静默 sil-1?')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('del-boom')).toBeInTheDocument();

    mDeleteSilence.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '解除' }));
    expect(await screen.findByText('确定解除静默 sil-1?')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    // Empty message: errMsg '' -> the || right-wing fallback "operation failed"
    mDeleteSilence.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '解除' }));
    expect(await screen.findByText('确定解除静默 sil-1?')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
    expect(mSilences).toHaveBeenCalledTimes(1);
  });
});

describe('告警中心 行内静默', () => {
  it('静默1d 主链：duration 24h + 已静默 + 重拉', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1d' }));
    expect(await screen.findByText('静默 24 小时？')).toBeInTheDocument();
    confirmOk();

    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenCalledWith(
        expect.objectContaining({ duration: '24h', comment: 'CPU high' }),
      ),
    );
    expect(await screen.findByText('已静默')).toBeInTheDocument();
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(2));
  });

  it('静默1h 失败两翼：Error.message / 空 message「静默失败」（1h 拷贝的 catch）', async () => {
    renderPage();
    await waitLoad();

    mSilenceOps.mockRejectedValueOnce(new Error('one-h-x'));
    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1h' }));
    expect(await screen.findByText('静默 1 小时？')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('one-h-x')).toBeInTheDocument();

    mSilenceOps.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1h' }));
    expect(await screen.findByText('静默 1 小时？')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('静默失败')).toBeInTheDocument();

    // Non-Error -> "operation failed" (the ternary right arm of the 1h copy)
    mSilenceOps.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1h' }));
    expect(await screen.findByText('静默 1 小时？')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
    expect(mAlerts).toHaveBeenCalledTimes(1);
  });

  it('静默1h 主链：matchers 归一（number/null）+ duration/comment + 已静默 + 重拉', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1h' }));
    expect(await screen.findByText('静默 1 小时？')).toBeInTheDocument();
    confirmOk();

    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenCalledWith({
        matchers: { job: 'game', severity: 'critical', num: '7', nilv: '' },
        duration: '1h',
        comment: 'CPU high',
      }),
    );
    expect(await screen.findByText('已静默')).toBeInTheDocument();
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(2));
  });

  it('静默1d 失败三翼：Error.message / 非 Error「操作失败」/ 空 message「静默失败」', async () => {
    renderPage();
    await waitLoad();

    mSilenceOps.mockRejectedValueOnce(new Error('sil-boom'));
    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1d' }));
    expect(await screen.findByText('静默 24 小时？')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('sil-boom')).toBeInTheDocument();
    expect(mAlerts).toHaveBeenCalledTimes(1);

    mSilenceOps.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1d' }));
    expect(await screen.findByText('静默 24 小时？')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    mSilenceOps.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(rowOf('CPU high')).getByRole('button', { name: '静默1d' }));
    expect(await screen.findByText('静默 24 小时？')).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('静默失败')).toBeInTheDocument();
    expect(mAlerts).toHaveBeenCalledTimes(1);
  });
});

describe('告警中心 详情抽屉', () => {
  it('行点击打开：全字段渲染 + runbook/grafana 条件按钮 + 外链', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();

    expect(drawerLine('严重度: critical')).toBeInTheDocument();
    expect(drawerLine('服务/实例: game-api / i-1')).toBeInTheDocument();
    expect(drawerLine('摘要: CPU high')).toBeInTheDocument();
    expect(drawerLine('开始时间: 2026-09-01T00:00:00Z 时长: 5m')).toBeInTheDocument();
    expect(drawerLine('状态: firing')).toBeInTheDocument();
    expect(within(drawerEl()).getByText('job:game')).toBeInTheDocument();
    expect(within(drawerEl()).getByText('severity:critical')).toBeInTheDocument();
    expect(within(drawerEl()).getByText('num:7')).toBeInTheDocument();
    expect(drawerLine('note: see runbook')).toBeInTheDocument();

    fireEvent.click(within(drawerEl()).getByRole('button', { name: '打开 Runbook' }));
    expect(window.open).toHaveBeenCalledWith('https://rb.example/run', '_blank');
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '打开 Grafana' }));
    expect(window.open).toHaveBeenCalledWith('https://grafana.example/explore', '_blank');
  });

  it('三档静默（1h/6h/24h）：成功链 + 抽屉关闭可重开', async () => {
    renderPage();
    await waitLoad();

    // 1h
    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1h' }));
    expect(
      await screen.findByText('静默 1 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith(expect.objectContaining({ duration: '1h' })),
    );
    expect(await screen.findByText('已静默')).toBeInTheDocument();
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(2));
    // setDetail(null) -> the content unmounts at once (detail && conditional render)
    await waitFor(() =>
      expect(within(drawerEl()).queryByRole('button', { name: '静默6h' })).not.toBeInTheDocument(),
    );

    // 6h (reopen)
    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默6h' }));
    expect(
      await screen.findByText('静默 6 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith(
        expect.objectContaining({ duration: '6h', comment: 'CPU high' }),
      ),
    );

    // 24h (reopen)
    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1d' }));
    expect(
      await screen.findByText('静默 24 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith(expect.objectContaining({ duration: '24h' })),
    );
    expect(mAlerts).toHaveBeenCalledTimes(4);
  });

  it('抽屉静默失败两翼：Error.message / 空 message「失败」，抽屉保持可操作', async () => {
    renderPage();
    await waitLoad();

    mSilenceOps.mockRejectedValueOnce(new Error('drawer-sil-x'));
    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1h' }));
    expect(
      await screen.findByText('静默 1 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('drawer-sil-x')).toBeInTheDocument();
    expect(within(drawerEl()).getByRole('button', { name: '静默6h' })).toBeInTheDocument();

    mSilenceOps.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默6h' }));
    expect(
      await screen.findByText('静默 6 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('失败')).toBeInTheDocument();
  });

  it('三档失败臂补全：1h 空 message / 6h Error.message / 24h 两翼（各档独立 catch 拷贝）', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();

    // 1h empty message -> "failed"
    mSilenceOps.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1h' }));
    expect(
      await screen.findByText('静默 1 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('失败')).toBeInTheDocument();

    // 1h non-Error -> "operation failed"
    mSilenceOps.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1h' }));
    expect(
      await screen.findByText('静默 1 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    // 6h Error.message
    mSilenceOps.mockRejectedValueOnce(new Error('six-x'));
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默6h' }));
    expect(
      await screen.findByText('静默 6 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('six-x')).toBeInTheDocument();

    // 24h Error.message
    mSilenceOps.mockRejectedValueOnce(new Error('t24-x'));
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1d' }));
    expect(
      await screen.findByText('静默 24 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('t24-x')).toBeInTheDocument();

    // 6h non-Error -> "operation failed"
    mSilenceOps.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默6h' }));
    expect(
      await screen.findByText('静默 6 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    // 24h empty message -> "failed"
    mSilenceOps.mockRejectedValueOnce(new Error(''));
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1d' }));
    expect(
      await screen.findByText('静默 24 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('失败')).toBeInTheDocument();
    // 24h non-Error -> "operation failed"
    mSilenceOps.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1d' }));
    expect(
      await screen.findByText('静默 24 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    // Failure throughout: no re-fetch, the drawer stays
    expect(mAlerts).toHaveBeenCalledTimes(1);
    expect(within(drawerEl()).getByRole('button', { name: '静默6h' })).toBeInTheDocument();
  });

  it('缺省字段行：matchers 空 + comment 空 + 抽屉 instance 兜底 + onClose 可重开', async () => {
    renderPage();
    await waitLoad();

    // Inline 1h: labels undefined -> matchers {}; summary absent -> comment ''
    fireEvent.click(within(rowOf('9m')).getByRole('button', { name: '静默1h' }));
    expect(await screen.findByText('静默 1 小时？')).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenCalledWith({ matchers: {}, duration: '1h', comment: '' }),
    );
    expect(await screen.findByText('已静默')).toBeInTheDocument();

    // The drawer (already open via the row-click bubble): service/instance both fall back to '-'
    expect(drawerLine('服务/实例: - / -')).toBeInTheDocument();
    expect(drawerLine('摘要: -')).toBeInTheDocument();
    expect(drawerLine('开始时间: - 时长: 9m')).toBeInTheDocument();

    // Drawer 1h: the comment '' arm (1h copy)
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1h' }));
    expect(
      await screen.findByText('静默 1 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith({ matchers: {}, duration: '1h', comment: '' }),
    );

    // Reopen -> drawer 6h: the comment '' arm (6h copy)
    fireEvent.click(rowOf('9m'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默6h' }));
    expect(
      await screen.findByText('静默 6 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith({ matchers: {}, duration: '6h', comment: '' }),
    );

    // Reopen -> drawer 24h: the comment '' arm (24h copy)
    fireEvent.click(rowOf('9m'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '静默1d' }));
    expect(
      await screen.findByText('静默 24 小时', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith({ matchers: {}, duration: '24h', comment: '' }),
    );

    // After closing (onClose) it can reopen + inline 1d: the comment '' arm (row 24h copy)
    fireEvent.click(document.querySelector('.ant-drawer-close') as HTMLElement);
    fireEvent.click(within(rowOf('9m')).getByRole('button', { name: '静默1d' }));
    expect(await screen.findByText('静默 24 小时？')).toBeInTheDocument();
    confirmOk();
    await waitFor(() =>
      expect(mSilenceOps).toHaveBeenLastCalledWith({ matchers: {}, duration: '24h', comment: '' }),
    );
  });

  it('空值形态：severity 缺省/无起止/无标签注释/无 runbook；静默行无三档按钮', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(rowOf('odd alert'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    expect(drawerLine('服务/实例: worker / i-4')).toBeInTheDocument();
    expect(drawerLine('摘要: odd alert')).toBeInTheDocument();
    expect(drawerLine('开始时间: - 时长: -')).toBeInTheDocument();
    expect(
      within(drawerEl()).queryByRole('button', { name: '打开 Runbook' }),
    ).not.toBeInTheDocument();
    // severity absent: the Tag renders empty text (critical/warning/info are all absent from the drawer)
    expect(within(drawerEl()).queryByText('critical')).not.toBeInTheDocument();

    // Silenced row: no three-tier buttons + status silenced
    fireEvent.click(rowOf('mem pressure'));
    await waitFor(() =>
      expect(within(drawerEl()).queryByRole('button', { name: '静默1h' })).not.toBeInTheDocument(),
    );
    expect(within(drawerEl()).queryByRole('button', { name: '静默6h' })).not.toBeInTheDocument();
    expect(within(drawerEl()).queryByRole('button', { name: '静默1d' })).not.toBeInTheDocument();
    expect(drawerLine('状态: silenced')).toBeInTheDocument();
  });

  it('cfg 无 grafana：抽屉内 Grafana 按钮不渲染', async () => {
    mConfig.mockResolvedValue({ alertmanagerUrl: 'https://am.example' });
    renderPage();
    await waitLoad();

    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    expect(
      within(drawerEl()).queryByRole('button', { name: '打开 Grafana' }),
    ).not.toBeInTheDocument();
  });
});

describe('告警中心 外链白名单（C-007）', () => {
  it('非法 scheme（javascript:）的 grafana/alertmanager/runbook 一律不弹窗', async () => {
    mConfig.mockResolvedValue({
      grafanaExploreUrl: 'javascript:alert(document.cookie)',
      alertmanagerUrl: 'javascript:alert(document.cookie)',
    });
    mAlerts.mockResolvedValue({
      alerts: [
        { ...alert1, annotations: { runbook_url: 'javascript:alert(document.cookie)' } },
        alert2,
        alert3,
        alert4,
        alert5,
      ],
    });
    renderPage();
    await waitLoad();

    // Toolbar: open Grafana / open AM (the cfg keys are truthy so the buttons still render, but clicking opens no dialog)
    fireEvent.click(screen.getByRole('button', { name: '打开 Grafana' }));
    fireEvent.click(screen.getByRole('button', { name: '打开 AM' }));
    expect(window.open).not.toHaveBeenCalled();

    // Silence-row view: still not http/https after joining the javascript: prefix -> refused
    fireEvent.click(within(silenceRow('sil-1')).getByRole('button', { name: '查看' }));
    expect(window.open).not.toHaveBeenCalled();

    // Drawer runbook / grafana: likewise refused
    fireEvent.click(rowOf('CPU high'));
    expect(await screen.findByText('告警详情')).toBeInTheDocument();
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '打开 Runbook' }));
    fireEvent.click(within(drawerEl()).getByRole('button', { name: '打开 Grafana' }));
    expect(window.open).not.toHaveBeenCalled();
  });

  it('data: 形态（grafanaExploreUrl）不弹窗', async () => {
    mConfig.mockResolvedValue({
      grafanaExploreUrl: 'data:text/html,<script>alert(1)</script>',
      alertmanagerUrl: 'https://am.example',
    });
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '打开 Grafana' }));
    expect(window.open).not.toHaveBeenCalled();
  });
});

describe('告警中心 失败翼', () => {
  it('alerts 响应缺省：空表不白屏', async () => {
    mAlerts.mockResolvedValue({} as never);
    renderPage();
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(1));
    const cards = document.querySelectorAll('.ant-card');
    await waitFor(() =>
      expect(
        (cards[0] as HTMLElement).querySelector('.ant-table .ant-empty-description'),
      ).not.toBeNull(),
    );
  });

  it('load 失败三翼：Error.message / 非 Error「操作失败」/ 空 message「加载失败」', async () => {
    mAlerts.mockRejectedValueOnce(new Error('ops-down'));
    renderPage();
    expect(await screen.findByText('ops-down')).toBeInTheDocument();

    mAlerts.mockRejectedValueOnce('plain' as never);
    renderPage();
    expect(await screen.findByText('操作失败')).toBeInTheDocument();

    mAlerts.mockRejectedValueOnce(new Error(''));
    renderPage();
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
  });

  it('silences/config 静默失败：不白屏、静默表空态', async () => {
    mSilences.mockRejectedValue(new Error('sil-down'));
    mConfig.mockRejectedValue(new Error('cfg-down'));
    renderPage();
    expect(await screen.findByText('CPU high')).toBeInTheDocument();

    const cards = document.querySelectorAll('.ant-card');
    await waitFor(() =>
      expect((cards[1] as HTMLElement).querySelector('.ant-empty-description')).not.toBeNull(),
    );

    // Both refresh buttons take the silent catch while silences keeps rejecting (no white screen, no error)
    const extras = document.querySelectorAll('.ant-card-extra');
    fireEvent.click(within(extras[0] as HTMLElement).getByRole('button', { name: '刷新' }));
    fireEvent.click(within(extras[1] as HTMLElement).getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(2));
    expect(screen.getByText('CPU high')).toBeInTheDocument();
  });
});

describe('告警中心 Tabs', () => {
  it('切换告警规则页：AlertRulesTab 挂载', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByText('告警规则'));
    expect(await screen.findByTestId('rules-tab-stub')).toBeInTheDocument();
  });
});

// Risk-event workflow (four independent columns): rows with labels.id get a "handle" entry; the flow goes Dropdown -> Modal
describe('告警中心 处理流转', () => {
  // Pending (no audit triple) / acknowledged (with handledBy) / ignored (with remark)
  const hPending: OpsAlert = {
    severity: 'critical',
    service: 'game-api',
    instance: 'i-1',
    summary: 'ledger drift',
    duration: '5m',
    silenced: false,
    labels: { id: '12', alertname: 'LedgerDrift' },
  };
  const hAcked: OpsAlert = {
    severity: 'warning',
    service: 'agent-gw',
    instance: 'i-2',
    summary: 'queue lag',
    duration: '1m',
    silenced: true,
    handleStatus: 'acknowledged',
    handledBy: 'alice',
    handledAt: '2026-10-12T08:00:00Z',
    handledRemark: 'checked',
    labels: { id: '13' },
  };
  const hIgnored: OpsAlert = {
    severity: 'info',
    service: 'game-api',
    instance: 'i-3',
    summary: 'dup noise',
    duration: '2m',
    silenced: false,
    handleStatus: 'ignored',
    handledBy: 'bob',
    handledAt: '2026-10-12T07:00:00Z',
    handledRemark: 'dup',
    labels: { id: '14' },
  };

  /** Mount a custom row set (anchored on its own summary, not sharing the default fixture's waitLoad) */
  async function loadRows(rows: OpsAlert[], anchor: string) {
    mAlerts.mockResolvedValue({ alerts: rows });
    renderPage();
    expect(await screen.findByText(anchor)).toBeInTheDocument();
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(1));
  }

  /** Open the "handle" Dropdown (hover-triggered, the menu lives in a portal) and click the menu item;
   * filter by visibility on the root .ant-dropdown-hidden (the menu item itself carries no hidden class) */
  async function pickHandleAction(itemText: string) {
    fireEvent.mouseEnter(screen.getByRole('button', { name: '处理' }));
    const item = await waitFor(() => {
      const roots = Array.from(document.querySelectorAll('.ant-dropdown')).filter(
        (d) => !d.className.includes('ant-dropdown-hidden'),
      );
      const hit = roots
        .flatMap((r) => Array.from(r.querySelectorAll('.ant-dropdown-menu-item')))
        .find((el) => el.textContent === itemText) as HTMLElement;
      expect(hit).not.toBeUndefined();
      return hit;
    });
    fireEvent.click(item);
  }

  /** The transition Modal (the FormattedMessage mock does not interpolate values, so a title anchor is unavailable - anchor the container) */
  function handleModal() {
    return waitFor(() => {
      const el = document.querySelector('.ant-modal') as HTMLElement;
      expect(el).not.toBeNull();
      return el;
    });
  }

  // The in-column Tag copy goes through intl.formatMessage (the mock returns defaultMessage = the bare status string);
  // the toolbar options go through FormattedMessage (the mock returns defaultMessage = the CJK text) - two different anchor families
  it('处理状态列渲染：pending 橙/acknowledged 绿/ignored 素 tag', async () => {
    await loadRows([hPending, hAcked, hIgnored], 'ledger drift');

    expect(screen.getByText('pending').closest('.ant-tag')).toHaveClass('ant-tag-orange');
    expect(screen.getByText('acknowledged').closest('.ant-tag')).toHaveClass('ant-tag-green');
    // ignored=default: antd renders a plain, uncolored ant-tag
    const ignored = screen.getByText('ignored').closest('.ant-tag') as HTMLElement;
    expect(ignored.className).not.toMatch(/ant-tag-(orange|green|volcano|red)/);
  });

  it('处理流转链：Dropdown 选确认 → Modal 备注提交 → handleOpsAlert + 整表刷新', async () => {
    await loadRows([hPending], 'ledger drift');

    await pickHandleAction('确认');

    const modal = await handleModal();
    fireEvent.change(modal.querySelector('textarea') as HTMLElement, {
      target: { value: 'checked ledger' },
    });
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    await waitFor(() =>
      expect(mHandle).toHaveBeenCalledWith('12', 'acknowledge', 'checked ledger'),
    );
    // Success -> the dialog closes (after the antd6 close animation the DOM lingers with display:none; jsdom has no animation end)
    // + a load() re-fetch (the audit triple updates with the row)
    await waitFor(() =>
      expect(
        (document.querySelector('.ant-modal') as HTMLElement | null)?.getAttribute('style') ?? '',
      ).toContain('display: none'),
    );
    expect(await screen.findByText('已流转')).toBeInTheDocument();
    await waitFor(() => expect(mAlerts).toHaveBeenCalledTimes(2));
  });

  it('流转失败透传：错误 message 上屏、弹窗保持打开', async () => {
    await loadRows([hPending], 'ledger drift');
    mHandle.mockRejectedValueOnce(new Error('conflict: already resolved'));

    await pickHandleAction('升级');
    const modal = await handleModal();
    fireEvent.click(within(modal).getByRole('button', { name: /确\s*定/ }));

    expect(await screen.findByText('conflict: already resolved')).toBeInTheDocument();
    expect(document.querySelector('.ant-modal')).not.toBeNull();
    expect(mAlerts).toHaveBeenCalledTimes(1);
  });

  it('处理状态过滤器：选已忽略只剩该行', async () => {
    await loadRows([hPending, hAcked, hIgnored], 'ledger drift');

    await pickCardSelect(2, '已忽略');
    await waitFor(() => expect(screen.queryByText('ledger drift')).not.toBeInTheDocument());
    expect(screen.getByText('dup noise')).toBeInTheDocument();
    expect(screen.queryByText('queue lag')).not.toBeInTheDocument();
  });
});

/** Rate-limit management page unit test (coverage sweep: Ops/RateLimits/index.tsx 513 lines at 0% -> close; the fourth zero-test page in the ranking).
 * Contract locked:
 * - Mount chain: listRateLimits + listOpsFunctions (the function-id dropdown source) + listOpsNodes (type-filtered agents + id/addr double fallback) three chained fetches; the table matrix: scope dual Tag (function blue / service purple), percent absent -> the 100 right wing, match object Tag expansion / absent '-';
 * - Edit backfill (the match decomposition contract): the standard four keys (gameId/env/region/zone) map to flat matchGameId/... fields, the remaining keys are restored as a labels JSON text (JSON.stringify(labels, null, 2)); with no extra keys matchLabels stays empty;
 * - Create main chain: resetFields + defaults (scope function / limitQps 10 / percent 100); a scope switch clears key + the key column's dual label/placeholder (function ID <-> agent_id) + the option-source switch (functions <-> agents);
 * - Submit main chain: required interception (scope/key/limitQps number min 1) -> putRateLimits([rule]) payload assembly (match four-key conditional collection, percent enters only when 0<v<=100, labels JSON merged into match) -> "saved" + dialog closes + re-fetch; invalid labels JSON -> warning "tags JSON parse failed, ignored" and submitted without labels; labels a non-object (array) -> silently ignored;
 * - Preview: manual "preview hits" - function scope -> info "service-level preview only", no call; service scope -> previewRateLimit payload (match four keys passed through) -> the hit-instance copy + agent list sorted by qps1m descending + an over-limit-only Checkbox filter; two failure wings (Error.message passed through / non-Error "preview failed");
 * - Auto preview (onValuesChange -> a 200ms debounced effect): with service+key+limitQps all set, automatically call previewRateLimit; missing any (scope function) -> setPreview(null), the panel disappears;
 * - CSV export: header row + agent rows (absent fields filled with '', qps1m toFixed(2)) -> exportToCSV('rate_limit_preview.csv', rows);
 * - Delete: modal.confirm (title "delete rate limit" substituted, content with scope:key interpolation) -> deleteRateLimit(scope, key) -> "deleted" + re-fetch;
 * - Load failure: listRateLimits rejects -> empty table (finally resets loading); listOpsFunctions/listOpsNodes each reject silently swallowed (no white screen).
 * Mock conventions: the six services/api/ops functions are jest.mock'd; utils/export's exportToCSV is jest.mock'd (jsdom has no download); @umijs/max is mocked locally (id->CJK table + defaultMessage interpolation); antd/pro-components are real.
 * Registered unreachable (defensive branches; no fake cases, no branch deletion):
 * - The CSV-export onClick try/catch catch wing: rows is built by a purely synchronous in-memory mapping and preview.agents is already normalized (no throw path);
 * - the preview panel IIFE's `preview?.agents` null side: the outer `preview &&` render condition runs first, so preview is always non-null on entry.
 * Real defects fixed this round (locked as regressions):
 * - A named Form.Item's child must be a single React element - the original code wrote five fields (limitQps/percent/matchGameId~matchZone) as `{' '}<Input/>{' '}`, making children a three-element array; antd's cloneElement value/onChange injection is skipped outright, leaving InputNumber/Input completely unmanaged (defaults 10/100 not shown, typing never persisted, submits always used the defaults limitQps 10 + percent 100, all four match keys dropped, and the user could not configure the rate-limit parameters from the UI); Select/TextArea were single-child and unaffected - exactly the "looks normal, store silently never updates" half-broken shape. Regression anchors: a submitted percent of 0 is not included, region/zone land in match, InputNumber shows its default.
 * - The edit/delete button copy is a two-CJK-character Button, and antd auto-inserts a space rendering "edit" / "delete" with a space; getByText must include the space (two-character text inside a Tag is unaffected).
 * Measured pitfalls (antd6 carry-over): this page uses a native antd Modal (not ModalForm); the onOk submit anchors to .ant-modal-footer .ant-btn-primary (OK); modal.confirm anchors to .ant-modal-confirm-btns .ant-btn-primary (the App.useApp hook version); InputNumber takes its value via fireEvent.change on the inner input (with min=1, typing 0 only changes the display and does not dispatch onChange; the falsy wing is only reachable via edit backfill); the auto-preview's 200ms debounce needs a real clock wait >200ms; the key Select rendered by Form.Item shouldUpdate is the second .ant-select in dialog DOM order; jest.clearAllMocks does not clear the mockRejectedValueOnce queue - when an outer catch short-circuits the inner fetch the pre-queued Once poisons the function source across cases (empty dropdown options), so a Once must be fully consumed inside its own case. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import OpsRateLimitsPage from '../index';
import type { RateLimitRule } from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  listRateLimits: jest.fn(),
  putRateLimits: jest.fn(),
  deleteRateLimit: jest.fn(),
  previewRateLimit: jest.fn(),
  listOpsFunctions: jest.fn(),
  listOpsNodes: jest.fn(),
}));

jest.mock('@/utils/export', () => ({
  exportToCSV: jest.fn(),
}));

// id->CJK table (most formatMessage calls on this page have no defaultMessage; anchors take the real copy)
const ZH: Record<string, string> = {
  'pages.scope': '范围',
  'pages.permissions.actions': '操作',
  'pages.permissions.edit.button': '编辑',
  'pages.permissions.save.success': '已保存权限配置',
  'pages.rate.limits.management': '限速管理',
  'pages.rate.limits.new.rule': '新建规则',
  'pages.rate.limits.edit.rule': '编辑限速规则',
  'pages.rate.limits.delete.confirm': '确定删除规则 {scope}:{key}?',
  'pages.rate.limits.qps': '限速 QPS',
  'pages.rate.limits.percentage': '比例(%)',
  'pages.rate.limits.match': '匹配（可选）',
  'pages.rate.limits.preview': '预览命中',
  'pages.rate.limits.export.csv': '导出 CSV',
  'pages.rate.limits.functions': '函数',
  'pages.rate.limits.services': '服务',
  'pages.rate.limits.key.function': 'Key（函数ID）',
  'pages.rate.limits.key.agent': 'Key（Agent ID）',
};
const mockIntl = {
  formatMessage: (
    opts: { id?: string; defaultMessage?: string },
    values?: Record<string, string | number>,
  ) => {
    let msg = opts.id && ZH[opts.id] ? ZH[opts.id] : (opts.defaultMessage ?? opts.id ?? '');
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
  listRateLimits,
  putRateLimits,
  deleteRateLimit,
  previewRateLimit,
  listOpsFunctions,
  listOpsNodes,
} from '@/services/api/ops';
import { exportToCSV } from '@/utils/export';

const mList = listRateLimits as jest.MockedFunction<typeof listRateLimits>;
const mPut = putRateLimits as jest.MockedFunction<typeof putRateLimits>;
const mDelete = deleteRateLimit as jest.MockedFunction<typeof deleteRateLimit>;
const mPreview = previewRateLimit as jest.MockedFunction<typeof previewRateLimit>;
const mFuncs = listOpsFunctions as jest.MockedFunction<typeof listOpsFunctions>;
const mNodes = listOpsNodes as jest.MockedFunction<typeof listOpsNodes>;
const mCsv = exportToCSV as jest.MockedFunction<typeof exportToCSV>;

const mk = (
  over: Partial<RateLimitRule> & Pick<RateLimitRule, 'scope' | 'key' | 'limitQps'>,
): RateLimitRule => ({
  ...over,
});

// Coverage wing: function scope + standard four-key match + percent
const r1 = mk({
  scope: 'function',
  key: 'fn.reload_item',
  limitQps: 10,
  percent: 80,
  match: { gameId: 'demo', env: 'prod', region: 'cn-east', zone: 'z1' },
});
// Coverage wing: service scope + extra-key match (the labels JSON backfill wing) + percent absent -> 100
const r2 = mk({
  scope: 'service',
  key: 'agent://game-1',
  limitQps: 500,
  match: { gameId: 'demo', channel: 'wechat', tier: 'vip' },
});
// Coverage wing: no match -> '-'
const r3 = mk({ scope: 'function', key: 'fn.bare', limitQps: 5 });
// Coverage wing: percent 0 (the falsy left wing, only reachable via edit backfill - with min=1, typing 0 is
// rc-inputnumber-clamped to an intermediate state and not dispatched)
const r4 = mk({ scope: 'function', key: 'fn.pzero', limitQps: 7, percent: 0 });
// Coverage wing: percent over 100 (the >100 right wing, likewise only reachable via edit backfill)
const r5 = mk({ scope: 'function', key: 'fn.p150', limitQps: 9, percent: 150 });

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ rules: [r1, r2, r3, r4, r5] });
  mFuncs.mockResolvedValue({
    functions: [
      { id: 'fn.reload_item' },
      { id: 'fn.kick_player' },
      // Coverage wing: an absent id is stripped by filter(Boolean)
      { id: '' },
    ],
  });
  mNodes.mockResolvedValue({
    nodes: [
      { id: 'agent://game-1', type: 'agent' },
      { id: 'agent://game-2', type: 'agent' },
      // Coverage wing: an absent type defaults to agent
      { addr: '10.0.0.3:19091' },
      // Coverage wing: non-agent types are stripped
      { id: 'srv://meta', type: 'server' },
    ],
  } as never);
  mPut.mockResolvedValue(undefined);
  mDelete.mockResolvedValue(undefined);
  mPreview.mockResolvedValue({ matched: 0, agents: [] });
});

function renderPage() {
  return render(
    <App>
      <OpsRateLimitsPage />
    </App>,
  );
}

/** Wait for the three chained fetches to settle */
async function waitLoad() {
  expect(await screen.findByText('fn.reload_item')).toBeInTheDocument();
  await waitFor(() => expect(mNodes).toHaveBeenCalled());
}

/** A table row */
function rowOf(key: string) {
  return within(document.querySelector('.ant-table') as HTMLElement)
    .getByText(key)
    .closest('tr') as HTMLElement;
}

/** The dialog footer OK button (native Modal onOk) */
function submitForm() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** Pick an option in the idx-th Select inside the dialog (rc-select renders options after the container un-hides; must wait) */
async function pickModalSelect(idx: number, matcher: (t: string) => boolean) {
  await new Promise((r) => setTimeout(r, 60));
  const selects = document.querySelectorAll('.ant-modal .ant-select');
  fireEvent.mouseDown(selects[idx] as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  const option = await waitFor(() => {
    const hit = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).find((o) =>
      matcher(o.textContent ?? ''),
    ) as HTMLElement;
    expect(hit).not.toBeUndefined();
    return hit;
  });
  fireEvent.click(option);
}

/** The modal.confirm confirm button */
function confirmDialog() {
  const btn = document.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement;
  expect(btn).not.toBeNull();
  fireEvent.click(btn);
}

/** Fill the form with service scope + agent key + qps (shared by preview/submit) */
async function fillServiceRule() {
  await pickModalSelect(0, (t) => t === '服务');
  await pickModalSelect(1, (t) => t.includes('agent://game-1'));
  const qpsInput = document.querySelector('.ant-modal .ant-input-number-input') as HTMLInputElement;
  fireEvent.change(qpsInput, { target: { value: '500' } });
}

describe('限速管理 初始渲染', () => {
  it('三连拉 + 表格矩阵：scope 双 Tag / percent 缺省 100 / match 展开与「-」', async () => {
    renderPage();
    await waitLoad();

    // scope Tag dual state
    expect(within(rowOf('fn.reload_item')).getByText('函数').closest('.ant-tag')).toHaveClass(
      'ant-tag-blue',
    );
    expect(within(rowOf('agent://game-1')).getByText('服务').closest('.ant-tag')).toHaveClass(
      'ant-tag-purple',
    );

    // percent: explicit 80 / absent -> 100
    expect(within(rowOf('fn.reload_item')).getByText('80')).toBeInTheDocument();
    expect(within(rowOf('agent://game-1')).getByText('100')).toBeInTheDocument();

    // The match object Tag expansion (standard keys + extra keys) and no-match '-'
    expect(within(rowOf('fn.reload_item')).getByText('gameId:demo')).toBeInTheDocument();
    expect(within(rowOf('fn.reload_item')).getByText('zone:z1')).toBeInTheDocument();
    expect(within(rowOf('agent://game-1')).getByText('channel:wechat')).toBeInTheDocument();
    expect(within(rowOf('fn.bare')).getByText('-')).toBeInTheDocument();

    // The QPS column
    expect(within(rowOf('fn.bare')).getByText('5')).toBeInTheDocument();

    // The toolbar
    expect(screen.getByRole('button', { name: '新建规则' })).toBeEnabled();
  });

  it('load 失败：listRateLimits reject → 提示 + 空表；funcs/nodes 各自 reject 静默吞', async () => {
    // A top-level reject takes the outer catch and short-circuits the inner funcs/nodes fetches - do not pre-queue
    // Once for it (jest.clearAllMocks does not clear the Once queue; an unconsumed reject poisons the function source of later
    // cases, showing up as empty key-dropdown options)
    mList.mockRejectedValueOnce(new Error('rl-down'));
    const { unmount } = renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('加载限速规则失败')).toBeInTheDocument();
    await waitFor(() =>
      expect(document.querySelector('.ant-table .ant-empty-description')).not.toBeNull(),
    );
    unmount();

    // Double: funcs/nodes both reject -> the inner catch stays silent, the rules still render
    mFuncs.mockRejectedValueOnce(new Error('fn-down2'));
    mNodes.mockRejectedValueOnce(new Error('nd-down2'));
    renderPage();
    expect(await screen.findByText('fn.reload_item')).toBeInTheDocument();

    // Triple: responses miss keys (the rules/functions/nodes double || right wing) -> an empty table, no crash
    mList.mockResolvedValueOnce({} as never);
    mFuncs.mockResolvedValueOnce({} as never);
    mNodes.mockResolvedValueOnce({} as never);
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(3));
    await waitFor(() =>
      expect(document.querySelector('.ant-table .ant-empty-description')).not.toBeNull(),
    );
  });
});

describe('限速管理 新建与编辑', () => {
  it('新建主链：默认值 + function 选项源 + required 拦截 → 载荷 → 已保存 + 重拉 + 关闭', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );

    // Default: function scope + key label (function ID)
    expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toBe('函数');
    expect(screen.getByText('Key（函数ID）')).toBeInTheDocument();

    // Empty submit: key required (scope/limitQps have defaults)
    submitForm();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mPut).not.toHaveBeenCalled();

    // Pick a function key + fill the four match keys
    await pickModalSelect(1, (t) => t === 'fn.kick_player');
    fireEvent.change(screen.getByPlaceholderText('game_id'), { target: { value: 'demo' } });
    fireEvent.change(screen.getByPlaceholderText('env'), { target: { value: 'prod' } });

    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(1));
    expect(mPut).toHaveBeenCalledWith([
      {
        scope: 'function',
        key: 'fn.kick_player',
        limitQps: 10,
        match: { gameId: 'demo', env: 'prod' },
        percent: 100,
      },
    ]);
    expect(await screen.findByText('已保存')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
  });

  it('scope 切换：key 清空 + 选项源切 agents + key label 切 Agent ID', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    await pickModalSelect(1, (t) => t === 'fn.reload_item');
    await pickModalSelect(0, (t) => t === '服务');
    // Switch scope clears the key: the label switches to Agent ID, placeholder agent_id
    await waitFor(() => expect(screen.getByText('Key（Agent ID）')).toBeInTheDocument());
    expect(document.querySelector('.ant-modal .ant-select-show-search')).not.toBeNull();

    // The agent option source (an absent id falls back to addr; server is stripped)
    await pickModalSelect(1, (t) => t === '10.0.0.3:19091');
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(1));
    expect(mPut.mock.calls[0][0][0]).toMatchObject({ scope: 'service', key: '10.0.0.3:19091' });
  });

  it('percent 边界：编辑回填 0/超 100 不入载荷；labels JSON 合并进 match', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    await pickModalSelect(1, (t) => t === 'fn.kick_player');

    // Create chain: region/zone land in match + labels JSON merge; percent untouched defaults to 100
    fireEvent.change(screen.getByPlaceholderText('region'), { target: { value: 'cn-east' } });
    fireEvent.change(screen.getByPlaceholderText('zone'), { target: { value: 'z1' } });
    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: '{"channel":"wechat"}' },
    });
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(1));
    expect(mPut).toHaveBeenCalledWith([
      {
        scope: 'function',
        key: 'fn.kick_player',
        limitQps: 10,
        percent: 100,
        match: { region: 'cn-east', zone: 'z1', channel: 'wechat' },
      },
    ]);

    // Edit a percent=0 rule: the falsy left wing does not collect (with min=1, typing 0 is not dispatched, only backfill reaches it)
    fireEvent.click(within(rowOf('fn.pzero')).getByText(/编 辑/));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(2));
    expect(mPut.mock.calls[1][0][0]).toEqual({ scope: 'function', key: 'fn.pzero', limitQps: 7 });

    // Edit a percent=150 rule: the >100 right wing does not collect
    fireEvent.click(within(rowOf('fn.p150')).getByText(/编 辑/));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(3));
    expect(mPut.mock.calls[2][0][0]).toEqual({ scope: 'function', key: 'fn.p150', limitQps: 9 });
  });

  it('labels 非法 JSON → 警告忽略；数组 JSON → 静默忽略', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    await pickModalSelect(1, (t) => t === 'fn.kick_player');
    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: 'not-json' },
    });
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('标签JSON解析失败，已忽略')).toBeInTheDocument();
    expect(mPut.mock.calls[0][0][0].match).toBeUndefined();

    // Array: valid JSON but not an object -> not merged and no warning
    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    await pickModalSelect(1, (t) => t === 'fn.kick_player');
    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: '[1,2]' },
    });
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(2));
    expect(mPut.mock.calls[1][0][0].match).toBeUndefined();

    // labels only, no standard keys: merged into the `rule.match || {}` right wing (match built from zero)
    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    await pickModalSelect(1, (t) => t === 'fn.kick_player');
    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: '{"solo":"1"}' },
    });
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(3));
    expect(mPut.mock.calls[2][0][0].match).toEqual({ solo: '1' });
  });

  it('编辑回填：标准四键平铺 + 多余键 labels JSON 文本；提交重组 match', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('agent://game-1')).getByText(/编 辑/));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    // Backfill: service scope + key selected + match flattened + labels JSON text
    expect(screen.getByText('Key（Agent ID）')).toBeInTheDocument();
    expect(screen.getByDisplayValue('demo')).toBeInTheDocument();
    const ta = document.querySelector('.ant-modal textarea') as HTMLTextAreaElement;
    expect(JSON.parse(ta.value)).toEqual({ channel: 'wechat', tier: 'vip' });

    // Submit as-is (the form remount's initialValues backstop percent=100)
    fireEvent.change(ta, { target: { value: '{"channel":"wechat","tier":"vip"}' } });
    submitForm();
    await waitFor(() => expect(mPut).toHaveBeenCalledTimes(1));
    expect(mPut).toHaveBeenCalledWith([
      {
        scope: 'service',
        key: 'agent://game-1',
        limitQps: 500,
        percent: 100,
        match: { gameId: 'demo', channel: 'wechat', tier: 'vip' },
      },
    ]);
    expect(await screen.findByText('已保存')).toBeInTheDocument();
  });
});

describe('限速管理 预览与导出', () => {
  it('手动预览：function 域 info 不触达；service 域 → 载荷 + 命中列表降序 + 仅超限过滤 + CSV', async () => {
    mPreview.mockResolvedValue({
      matched: 3,
      agents: [
        {
          agentId: 'a1',
          gameId: 'demo',
          env: 'prod',
          region: 'cn',
          zone: 'z1',
          addr: '1.1.1.1:1',
          qps: 100,
          qps1m: 5,
        },
        { agentId: 'a2', gameId: 'demo', env: 'dev', qps: 10, qps1m: 50 },
        { agentId: 'a3', qps: 20, qps1m: 200 },
        // Coverage wing: absent qps/qps1m double right wing (renders '' and a 0 fallback)
        { agentId: 'a4' },
      ],
    } as never);
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );

    // Preview on an empty form: validateFields rejects -> onPreview exits early (no info, no call)
    fireEvent.click(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('预览命中'),
    );
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(screen.queryByText('仅支持服务级预览')).not.toBeInTheDocument();
    expect(mPreview).not.toHaveBeenCalled();

    // function scope: preview -> info, no call
    await pickModalSelect(1, (t) => t === 'fn.kick_player');
    fireEvent.click(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('预览命中'),
    );
    expect(await screen.findByText('仅支持服务级预览')).toBeInTheDocument();
    expect(mPreview).not.toHaveBeenCalled();

    // Switch to service scope + agent + qps; let the debounced auto preview settle first then clear it to lock the manual chain
    await fillServiceRule();
    await new Promise((r) => setTimeout(r, 400));
    mPreview.mockClear();
    fireEvent.click(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('预览命中'),
    );
    await waitFor(() => expect(mPreview).toHaveBeenCalledTimes(1));
    expect(mPreview.mock.calls[0][0]).toMatchObject({
      scope: 'service',
      key: 'agent://game-1',
      limitQps: 500,
    });

    // Hit instances + descending list (a3 200 -> a2 50 -> a1 5 -> a4 0 fallback)
    expect(await screen.findByText('命中实例：3')).toBeInTheDocument();
    const modal = document.querySelector('.ant-modal') as HTMLElement;
    const order = Array.from(modal.querySelectorAll('div[style*="max-height"] > div')).map(
      (d) => d.querySelector('.ant-tag')?.textContent,
    );
    expect(order).toEqual(['a3', 'a2', 'a1', 'a4']);

    // Over-limit only: check it -> only a2 (50>10) and a3 (200>20) remain
    fireEvent.click(screen.getByLabelText('仅显示超限（当前QPS>限速）'));
    await waitFor(() => {
      const list = Array.from(
        (document.querySelector('.ant-modal') as HTMLElement).querySelectorAll(
          'div[style*="max-height"] > div',
        ),
      ).map((d) => d.querySelector('.ant-tag')?.textContent);
      expect(list).toEqual(['a3', 'a2']);
    });

    // CSV: header + rows (absent fields filled '', qps1m toFixed)
    fireEvent.click(within(modal).getByText('导出 CSV'));
    await waitFor(() => expect(mCsv).toHaveBeenCalledTimes(1));
    const [name, rows] = mCsv.mock.calls[0];
    expect(name).toBe('rate_limit_preview.csv');
    expect(rows[0]).toEqual([
      'agentId',
      'gameId',
      'env',
      'region',
      'zone',
      'addr',
      'qpsLimit',
      'qps1m',
    ]);
    expect(rows[1]).toEqual(['a1', 'demo', 'prod', 'cn', 'z1', '1.1.1.1:1', 100, '5.00']);
    // Absent qps -> '', qps1m -> the 0.00 fallback
    expect(rows[4]).toEqual(['a4', '', '', '', '', '', '', '0.00']);
  });

  it('预览失败三翼：Error.message 透传 / 空 message「预览失败」/ 非 Error「操作失败」', async () => {
    renderPage();
    await waitLoad();
    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );
    await fillServiceRule();
    await new Promise((r) => setTimeout(r, 400));
    mPreview.mockClear();

    mPreview.mockRejectedValueOnce(new Error('pv-x'));
    fireEvent.click(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('预览命中'),
    );
    expect(await screen.findByText('pv-x')).toBeInTheDocument();

    // Error with an empty message: errMsg falsy -> the "preview failed" fallback
    mPreview.mockRejectedValueOnce(new Error(''));
    fireEvent.click(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('预览命中'),
    );
    expect(await screen.findByText('预览失败')).toBeInTheDocument();

    // Non-Error: the "operation failed" fallback (truthy, no longer falls through to "preview failed")
    mPreview.mockRejectedValueOnce('plain' as never);
    fireEvent.click(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('预览命中'),
    );
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
  });

  it('自动预览防抖：service+key+qps 齐备 200ms 后自动拉；条件不齐 → 面板不出现', async () => {
    renderPage();
    await waitLoad();
    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );

    // Default function scope: even with key/qps set -> no auto preview
    await pickModalSelect(1, (t) => t === 'fn.kick_player');
    await new Promise((r) => setTimeout(r, 400));
    expect(mPreview).not.toHaveBeenCalled();

    await fillServiceRule();
    await waitFor(() => expect(mPreview).toHaveBeenCalled(), { timeout: 3000 });
    expect(await screen.findByText('命中实例：0')).toBeInTheDocument();
  });

  it('自动预览 reject 静默吞；弹窗取消 onClose 关闭 + 预览面板清空', async () => {
    renderPage();
    await waitLoad();
    fireEvent.click(screen.getByRole('button', { name: '新建规则' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑限速规则'),
    );

    // Auto preview rejects -> the effect catch stays silent (no error copy, no white screen)
    mPreview.mockRejectedValueOnce(new Error('pv-auto-x'));
    await fillServiceRule();
    await waitFor(() => expect(mPreview).toHaveBeenCalledTimes(1), { timeout: 3000 });
    await new Promise((r) => setTimeout(r, 150));
    expect(screen.queryByText('pv-auto-x')).not.toBeInTheDocument();

    // After recovery (the response has no agents key: the double || [] right wing) a new value change -> auto preview succeeds
    mPreview.mockResolvedValueOnce({ matched: 2 } as never);
    const qpsInput = document.querySelector(
      '.ant-modal .ant-input-number-input',
    ) as HTMLInputElement;
    fireEvent.change(qpsInput, { target: { value: '600' } });
    await waitFor(() => expect(screen.getByText('命中实例：2')).toBeInTheDocument(), {
      timeout: 3000,
    });
    const cancel = document.querySelector(
      '.ant-modal-footer .ant-btn:not(.ant-btn-primary)',
    ) as HTMLElement;
    fireEvent.click(cancel);
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
  });
});

describe('限速管理 删除', () => {
  it('modal.confirm → deleteRateLimit(scope, key) → 已删除 + 重拉', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('fn.bare')).getByText(/删 除/));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-confirm-title')?.textContent).toBe('删除限速'),
    );
    expect(document.querySelector('.ant-modal-confirm-content')?.textContent).toContain(
      '确定删除规则 function:fn.bare?',
    );
    confirmDialog();
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith('function', 'fn.bare'));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

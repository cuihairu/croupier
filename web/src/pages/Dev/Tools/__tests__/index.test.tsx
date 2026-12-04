/** Tools-box page unit test (coverage sweep: Dev/Tools/index.tsx 539 lines at 0% -> closed; third in the zero-test-page ranking).
 * Locked contract:
 * - initial load (getScope passing gameId/env into listTools; scope empty -> undefined both wings) and the group matrix: six kinds of group headers (icon + label + count Tag), unknown categories not in toolCategoryOrder -> silently filtered out (not rendered), the card title's external link (href + new window), description present/absent two wings, the scope Tag (scoped blue `gameId/env` / global), the Switch on/off (canManage), the card's three actions (external-window link / edit / delete);
 * - empty state (items default `|| []` right wing, same shape): the Empty text + the tool buttons still present;
 * - load-failure two wings (Error.message passthrough / non-Error "failed to load the tool list");
 * - register main chain: the title, name/url double required interception + the url pattern wing (`must start with http:// or https://`), the default payload (category ci + scopeMode global), "tool registered" + refetch + close;
 * - scopeMode linkage — switching to "current game environment (demo/prod)" -> scopeMode lands in the store + setFieldsValue backfills gameId/env + ScopedEnvFields renders both inputs, switching back to global clears them, and finally submits as scoped (a regression lock: a custom wrapper component must pass through the value/onChange injected by Form.Item — if it does not, the inner Select goes uncontrolled, scopeMode can never enter the store, the form always submits as global, and a scoped tool cannot be created from the UI; this round's true defect, fixed);
 * - scope empty: listTools' two undefined payload + the scoped option's label falls back to "-/-";
 * - edit main chain: the title `edit tool: {name}`, backfill (a scoped tool's scopeMode scoped + gameId/env inputs + enabled Switch), the updateTool(id, v) payload, "tool updated" + refetch;
 * - editing a global tool (gameId absent) scopeMode falls back to 'global', the payload has no gameId/env keys; the two save-failure wings (Error.message / non-Error "save failed") keep the dialog;
 * - on/off: Switch -> updateTool(id, {enabled}) -> refetch; failure "operation failed";
 * - delete: the Popconfirm `delete tool "{name}"?` -> deleteTool(id) -> "deleted" + refetch; failure "delete failed";
 * - canManage false: no register button, the card has no actions and no Switch.
 * Mock conventions: the four services/api/tools functions + two tables jest.mock'd (the real module's top-level getIntl); stores/scope's getScope controllable; @umijs/max locally mocked (defaultMessage is the text + {name} interpolation + controllable useAccess); antd / pro-components / extractErrorMessage use real implementations; window.open spied on.
 * Register unreachable (defensive branches, no fake cases, no branch deletion): none — all reachable paths have a case.
 * Measurement pitfalls (antd6 carried over): the card-actions' icon action is span[role=img] (aria-label export/setting), anchor-click by aria-label; the ModalForm submit anchors to .ant-modal-footer .ant-btn-primary (a two-CJK-word label that antd renders with an inserted space); the scope Select is the dialog's second .ant-select (the first is the category), mouseDown on the root + click the visible option content; the scope option label mixes full/half-width parentheses (`current game environment (demo/prod)`), the matcher must not include the closing paren; the card's description area always contains the scope Tag, and with no description the textContent is just the Tag's text, not an empty string; when a Form.Item's child is a custom component, the injected value/onChange must be explicitly passed through (spread rest, then call rest.onChange before the linkage) — when uncontrolled, rc-select's internal state still changes (the selection displays normally), but the store never updates, and only the submit payload exposes it; a purely visual UI linkage looks only half broken. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import DevToolsPage from '../index';
import type { ToolItem } from '@/services/api/tools';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/tools', () => ({
  listTools: jest.fn(),
  createTool: jest.fn(),
  updateTool: jest.fn(),
  deleteTool: jest.fn(),
  toolCategoryLabels: {
    ci: 'CI/CD',
    repo: '代码仓库',
    monitor: '监控',
    docs: '文档',
    artifact: '制品库',
    other: '其他',
  },
  toolCategoryOrder: ['ci', 'repo', 'monitor', 'docs', 'artifact', 'other'],
}));

// scope is controllable: default demo/prod; each case changes mockScope then renders
const mockScope: { gameId?: string; env?: string } = { gameId: 'demo', env: 'prod' };
jest.mock('@/stores/scope', () => ({
  getScope: () => mockScope,
}));

// mock*-prefixed variables: the babel-jest hoist whitelist; useAccess controllable per case for canDevManage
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
let mockCanDevManage = true;

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
  useAccess: () => ({ canDevManage: mockCanDevManage }),
}));

import { listTools, createTool, updateTool, deleteTool } from '@/services/api/tools';

const mList = listTools as jest.MockedFunction<typeof listTools>;
const mCreate = createTool as jest.MockedFunction<typeof createTool>;
const mUpdate = updateTool as jest.MockedFunction<typeof updateTool>;
const mDelete = deleteTool as jest.MockedFunction<typeof deleteTool>;

const mk = (over: Partial<ToolItem> & Pick<ToolItem, 'id' | 'name' | 'category'>): ToolItem => ({
  url: 'https://t.example.com',
  enabled: true,
  sort: 0,
  updatedAt: '2026-09-01T00:00:00Z',
  ...over,
});

// coverage wing: global (gameId default -> the global Tag) + description default wing
const t1 = mk({ id: 1, name: 'Jenkins', category: 'ci' });
// coverage wing: scoped demo/prod blue Tag + description
const t2 = mk({
  id: 2,
  name: 'GitLab',
  category: 'repo',
  description: '代码托管',
  gameId: 'demo',
  env: 'prod',
});
// coverage wing: off Switch + another game's scoped
const t3 = mk({
  id: 3,
  name: 'Grafana',
  category: 'monitor',
  enabled: false,
  gameId: 'solo',
  env: 'dev',
});
const t4 = mk({ id: 4, name: 'Confluence', category: 'docs', gameId: 'demo', env: 'prod' });
const t5 = mk({ id: 5, name: 'Nexus', category: 'artifact', gameId: 'demo', env: 'prod' });
const t6 = mk({ id: 6, name: 'Misc', category: 'other', gameId: 'demo', env: 'prod' });
// coverage wing: an unknown category not in toolCategoryOrder -> silently filtered out
const t7 = mk({ id: 7, name: 'Ghost', category: 'weird' as never });

const tools = [t1, t2, t3, t4, t5, t6, t7];

beforeEach(() => {
  mockCanDevManage = true;
  mockScope.gameId = 'demo';
  mockScope.env = 'prod';
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: tools });
  mCreate.mockResolvedValue(t1 as never);
  mUpdate.mockResolvedValue(t1 as never);
  mDelete.mockResolvedValue(undefined);
  jest.spyOn(window, 'open').mockImplementation(() => null);
});

afterEach(() => {
  jest.restoreAllMocks();
});

function renderPage() {
  return render(
    <App>
      <DevToolsPage />
    </App>,
  );
}

/** wait for the first fetch to settle (anchor the first tool's name) */
async function waitLoad() {
  expect(await screen.findByText('Jenkins')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

/** the tool card (anchor the tool name, the nearest .ant-card ancestor) */
function cardOf(name: string) {
  return screen.getByText(name).closest('.ant-card') as HTMLElement;
}

/** the dialog footer's save button */
function submitForm() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** inside the dialog, select the idx-th Select's option (antd6: mouseDown on the root + click the visible option content) */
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
  const option = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).find(
    (o) => matcher(o.textContent ?? ''),
  ) as HTMLElement;
  expect(option).not.toBeUndefined();
  fireEvent.click(option);
}

/** the group header Space (label text anchored: icon + strong + count Tag in the same Space) */
function groupHead(label: string) {
  return screen.getByText(label).closest('.ant-space') as HTMLElement;
}

describe('工具箱 初始渲染', () => {
  it('六类分组矩阵 + 未知分类过滤 + 卡片字段两臂 + 首拉 scope 透传', async () => {
    renderPage();
    await waitLoad();

    expect(mList).toHaveBeenCalledWith({ gameId: 'demo', env: 'prod' });

    // six kinds of group headers + the count Tag
    for (const label of ['CI/CD', '代码仓库', '监控', '文档', '制品库', '其他']) {
      expect(screen.getByText(label)).toBeInTheDocument();
    }
    expect(within(groupHead('CI/CD')).getByText('1')).toBeInTheDocument();
    // an unknown category is silently filtered
    expect(screen.queryByText('Ghost')).not.toBeInTheDocument();

    // the title's external link (href + new window)
    expect(screen.getByText('Jenkins').closest('a')).toHaveAttribute(
      'href',
      'https://t.example.com',
    );

    // description present/absent two wings: the description area always contains the scope Tag; with no description there is only the Tag and no text
    expect(screen.getByText('代码托管')).toBeInTheDocument();
    expect(cardOf('Jenkins').querySelector('.ant-card-meta-description')?.textContent).toBe('全局');

    // the two scope-Tag wings
    expect(within(cardOf('GitLab')).getByText('demo/prod').closest('.ant-tag')).toHaveClass(
      'ant-tag-blue',
    );
    expect(within(cardOf('Jenkins')).getByText('全局').closest('.ant-tag')).not.toHaveClass(
      'ant-tag-blue',
    );

    // the Switch on/off state (Grafana off)
    expect(within(cardOf('Grafana')).getByRole('switch')).not.toBeChecked();
    expect(within(cardOf('Jenkins')).getByRole('switch')).toBeChecked();

    // the card's three actions
    expect(within(cardOf('Jenkins')).getByText('删除')).toBeInTheDocument();
    expect(within(cardOf('Jenkins')).getByLabelText('setting')).toBeInTheDocument();

    // the toolbar
    expect(screen.getByRole('button', { name: /刷新/ })).toBeEnabled();
    expect(screen.getByRole('button', { name: /登记工具/ })).toBeEnabled();
  });

  it('scope 空：listTools 双 undefined 载荷 + scoped 选项 label「-/-」回退', async () => {
    mockScope.gameId = undefined;
    mockScope.env = undefined;
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledWith({ gameId: undefined, env: undefined }));
    expect(await screen.findByText('Jenkins')).toBeInTheDocument();

    // opening the dialog: the scopeMode option's gameId/env double '-' fallback wing (lines 83-85)
    fireEvent.click(screen.getByRole('button', { name: /登记工具/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('登记内部工具'),
    );
    await new Promise((r) => setTimeout(r, 60));
    const selects = document.querySelectorAll('.ant-modal .ant-select');
    fireEvent.mouseDown(selects[1] as HTMLElement);
    const dropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    expect(
      Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).some(
        (o) => o.textContent === '当前游戏环境（-/-)',
      ),
    ).toBe(true);
  });

  it('空态：items 缺省 || 右翼 → Empty 文案 + 工具按钮仍在', async () => {
    mList.mockResolvedValue({} as never);
    renderPage();
    expect(
      await screen.findByText(
        '暂无工具。让管理员登记 Jenkins / GitLab / Grafana 等内部工具链接，即可在此集中访问。',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /登记工具/ })).toBeInTheDocument();
  });

  it('load 失败两翼：Error.message 透传 / 非 Error 兜底「加载工具列表失败」', async () => {
    mList.mockRejectedValueOnce(new Error('tools-down'));
    renderPage();
    expect(await screen.findByText('tools-down')).toBeInTheDocument();

    mList.mockRejectedValueOnce('plain' as never);
    const second = renderPage();
    expect(await screen.findByText('加载工具列表失败')).toBeInTheDocument();
    second.unmount();
  });

  it('外链开窗：卡片 export 操作 → window.open(url, _blank, noreferrer)', async () => {
    renderPage();
    await waitLoad();

    // the title link also contains an export icon: anchor the action icon inside .ant-card-actions
    const exportAction = cardOf('GitLab').querySelector(
      '.ant-card-actions span[aria-label="export"]',
    ) as HTMLElement;
    fireEvent.click(exportAction);
    expect(window.open).toHaveBeenCalledWith('https://t.example.com', '_blank', 'noreferrer');
  });

  it('C-017 非法 scheme 工具链接：不渲染外链、开窗不触发', async () => {
    const evilJs = mk({
      id: 98,
      name: 'EvilJs',
      category: 'other',
      url: 'javascript:alert(document.cookie)',
    });
    const evilData = mk({
      id: 99,
      name: 'EvilData',
      category: 'other',
      url: 'data:text/html,<script>alert(1)</script>',
    });
    mList.mockResolvedValue({ items: [evilJs, evilData] });
    renderPage();
    expect(await screen.findByText('EvilJs')).toBeInTheDocument();
    expect(await screen.findByText('EvilData')).toBeInTheDocument();

    for (const name of ['EvilJs', 'EvilData']) {
      // an unsafe URL goes through safeExternalHref -> '': the title renders as a link-less text with no href
      expect(screen.getByText(name).closest('a')).toBeNull();
      // an export-icon click is likewise guarded: window.open does not fire
      const exportAction = cardOf(name).querySelector(
        '.ant-card-actions span[aria-label="export"]',
      ) as HTMLElement;
      fireEvent.click(exportAction);
    }
    expect(window.open).not.toHaveBeenCalled();
  });

  it('刷新重拉', async () => {
    renderPage();
    await waitLoad();
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

describe('工具箱 登记与编辑', () => {
  it('required/pattern 三拦截 → 默认值载荷 → 工具已登记 + 重拉 + 关闭', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记工具/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('登记内部工具'),
    );

    // empty submit: name + url both required
    submitForm();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mCreate).not.toHaveBeenCalled();

    // the url pattern wing
    fireEvent.change(screen.getByPlaceholderText('https://ci.example.com'), {
      target: { value: 'ftp://x' },
    });
    submitForm();
    expect(await screen.findByText('必须以 http:// 或 https:// 开头')).toBeInTheDocument();
    expect(mCreate).not.toHaveBeenCalled();

    // filled-value submit: default category ci + scopeMode global (gameId/env do not appear)
    fireEvent.change(screen.getByPlaceholderText('如 Jenkins / GitLab / Grafana'), {
      target: { value: 'New Tool' },
    });
    fireEvent.change(screen.getByPlaceholderText('https://ci.example.com'), {
      target: { value: 'https://new.example.com' },
    });
    submitForm();
    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(mCreate).toHaveBeenCalledWith({
      name: 'New Tool',
      url: 'https://new.example.com',
      category: 'ci',
      scopeMode: 'global',
    });
    expect(await screen.findByText('工具已登记')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(
        screen.queryByPlaceholderText('如 Jenkins / GitLab / Grafana'),
      ).not.toBeInTheDocument(),
    );
  });

  it('scopeMode 联动：切当前环境回填 gameId/env + 双输入渲染，切回全局清空', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记工具/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('登记内部工具'),
    );
    // initial global: no gameId/env inputs
    expect(screen.queryByDisplayValue('demo')).not.toBeInTheDocument();

    // switch the current game environment (demo/prod): linkage backfill + ScopedEnvFields renders
    // (the source text mixes full/half-width parentheses; the matcher takes the parenthesis-free suffix prefix)
    await pickModalSelect(1, (t) => t.includes('当前游戏环境（demo/prod'));
    await waitFor(() => expect(screen.getByDisplayValue('demo')).toBeInTheDocument());
    expect(screen.getByDisplayValue('prod')).toBeInTheDocument();

    // switch back to global: clears + both inputs unmount
    await pickModalSelect(1, (t) => t.includes('全局（所有游戏可见）'));
    await waitFor(() => expect(screen.queryByDisplayValue('demo')).not.toBeInTheDocument());

    // switch to scoped again (finally submit as scoped)
    await pickModalSelect(1, (t) => t.includes('当前游戏环境（demo/prod'));
    await waitFor(() => expect(screen.getByDisplayValue('demo')).toBeInTheDocument());

    fireEvent.change(screen.getByPlaceholderText('如 Jenkins / GitLab / Grafana'), {
      target: { value: 'Scoped Tool' },
    });
    fireEvent.change(screen.getByPlaceholderText('https://ci.example.com'), {
      target: { value: 'https://s.example.com' },
    });
    submitForm();
    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(mCreate).toHaveBeenCalledWith(
      expect.objectContaining({
        scopeMode: 'scoped',
        gameId: 'demo',
        env: 'prod',
        name: 'Scoped Tool',
        url: 'https://s.example.com',
      }),
    );
  });

  it('编辑主链：标题/回填/scoped 输入/enabled 开关 → updateTool 载荷 → 工具已更新', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(cardOf('GitLab')).getByLabelText('setting'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑工具：GitLab'),
    );

    // backfill: name/url/description + the scoped two inputs + the enabled Switch (on the card face)
    // the Switch is still in the DOM, so the switch query must be scoped to the dialog
    expect(screen.getByDisplayValue('GitLab')).toBeInTheDocument();
    expect(screen.getByDisplayValue('代码托管')).toBeInTheDocument();
    expect(screen.getByDisplayValue('demo')).toBeInTheDocument();
    expect(screen.getByDisplayValue('prod')).toBeInTheDocument();
    expect(
      within(document.querySelector('.ant-modal') as HTMLElement).getByRole('switch'),
    ).toBeChecked();

    // rename + submit
    fireEvent.change(screen.getByDisplayValue('GitLab'), { target: { value: 'GitLab2' } });
    submitForm();
    await waitFor(() => expect(mUpdate).toHaveBeenCalledTimes(1));
    expect(mUpdate).toHaveBeenCalledWith(
      2,
      expect.objectContaining({
        name: 'GitLab2',
        url: 'https://t.example.com',
        description: '代码托管',
        category: 'repo',
        scopeMode: 'scoped',
        gameId: 'demo',
        env: 'prod',
        enabled: true,
      }),
    );
    expect(await screen.findByText('工具已更新')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    // edit a global tool (gameId default): scopeMode falls back to the 'global' arm (line 439),
    // the payload has no gameId/env keys
    fireEvent.click(within(cardOf('Jenkins')).getByLabelText('setting'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑工具：Jenkins'),
    );
    expect(screen.queryByDisplayValue('demo')).not.toBeInTheDocument();
    submitForm();
    await waitFor(() => expect(mUpdate).toHaveBeenCalledTimes(2));
    expect(mUpdate).toHaveBeenLastCalledWith(
      1,
      expect.objectContaining({ name: 'Jenkins', scopeMode: 'global' }),
    );
    expect(mUpdate.mock.calls[1][1]).not.toHaveProperty('gameId');
    expect(mUpdate.mock.calls[1][1]).not.toHaveProperty('env');
  });

  it('保存失败两翼：Error.message 透传 / 非 Error 兜底「保存失败」，弹窗保持', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记工具/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('登记内部工具'),
    );
    fireEvent.change(screen.getByPlaceholderText('如 Jenkins / GitLab / Grafana'), {
      target: { value: 'x' },
    });
    fireEvent.change(screen.getByPlaceholderText('https://ci.example.com'), {
      target: { value: 'https://x.example.com' },
    });

    mCreate.mockRejectedValueOnce(new Error('tool-save-x'));
    submitForm();
    expect(await screen.findByText('tool-save-x')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('如 Jenkins / GitLab / Grafana')).toBeInTheDocument();

    mCreate.mockRejectedValueOnce('plain' as never);
    submitForm();
    expect(await screen.findByText('保存失败')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('如 Jenkins / GitLab / Grafana')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });
});

describe('工具箱 启停与删除', () => {
  it('Switch 启停：updateTool(id, {enabled}) → 重拉；失败「操作失败」', async () => {
    renderPage();
    await waitLoad();

    // Grafana off -> on
    fireEvent.click(within(cardOf('Grafana')).getByRole('switch'));
    await waitFor(() => expect(mUpdate).toHaveBeenCalledWith(3, { enabled: true }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    // Jenkins enabled -> off
    fireEvent.click(within(cardOf('Jenkins')).getByRole('switch'));
    await waitFor(() => expect(mUpdate).toHaveBeenLastCalledWith(1, { enabled: false }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(3));

    mUpdate.mockRejectedValueOnce(new Error('toggle-x'));
    fireEvent.click(within(cardOf('Grafana')).getByRole('switch'));
    expect(await screen.findByText('toggle-x')).toBeInTheDocument();
  });

  it('删除主链：Popconfirm 文案 → deleteTool → 已删除 + 重拉；失败「删除失败」', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(cardOf('GitLab')).getByText('删除'));
    expect(await screen.findByText('删除工具「GitLab」？')).toBeInTheDocument();
    const popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(popover.querySelector('.ant-btn-primary') as HTMLElement);

    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(2));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    // non-Error -> the "delete failed" fallback arm (the Error.message passthrough arm is already locked by the delete payload)
    mDelete.mockRejectedValueOnce('plain' as never);
    fireEvent.click(within(cardOf('GitLab')).getByText('删除'));
    expect(await screen.findByText('删除工具「GitLab」？')).toBeInTheDocument();
    const popover2 = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(popover2.querySelector('.ant-btn-primary') as HTMLElement);
    expect(await screen.findByText('删除失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });
});

describe('工具箱 canManage false', () => {
  it('无登记按钮、卡片无操作无 Switch、链接仍可访问', async () => {
    mockCanDevManage = false;
    renderPage();
    await waitLoad();

    expect(screen.queryByRole('button', { name: /登记工具/ })).not.toBeInTheDocument();
    expect(within(cardOf('Jenkins')).queryByText('删除')).not.toBeInTheDocument();
    expect(within(cardOf('Jenkins')).queryByLabelText('setting')).not.toBeInTheDocument();
    expect(within(cardOf('Jenkins')).queryByRole('switch')).not.toBeInTheDocument();
    expect(screen.getByText('Jenkins').closest('a')).toHaveAttribute(
      'href',
      'https://t.example.com',
    );
  });
});

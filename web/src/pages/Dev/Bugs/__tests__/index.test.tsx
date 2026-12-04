/**
 * Dev/Bugs bug tracking page regression (1113 lines, previously 0 tests and 0% coverage).
 *
 * Locked contracts: list rendering matrix (5 link icon kinds + overflow +N,
 * status/severity/priority known and unknown value fallbacks, three source states,
 * empty value column '-'), six toolbar filters each triggering a refetch, real
 * ModalForm submit payload (create with source:'internal' + links assembly, edit
 * via updateBug, required validation interception, success/failure messages),
 * delete Popconfirm, detail modal (tag matrix, meta concatenation, external link
 * buttons, linked ticket add/remove/navigation, Empty after close), ?bugId= deep
 * link positioning, canManage=false read-only shape.
 *
 * Mock approach: pro-components rendered for real (same precedent as the
 * Ops/Notifications suites); the bugs service uses requireActual to keep
 * labels/options/deriveBugLinkTitle and mocks only the 12 async functions. Labels
 * in bugs.ts are evaluated through the module-level getIntl (not this file's
 * intl mock), so assertions avoid its output text and assert the raw fallback
 * text for unknown enum values.
 *
 * Boundaries (honest):
 * 1. Guards and defensive branches that are unreachable through the UI:
 *    addDetailTicket's `if (!detail || !ticketDraft) return` (the button is
 *    disabled={!ticketDraft}, clicks in the disabled state do not fire onClick);
 *    removeDetailTicket's `if (!detail) return` (the button only exists while the
 *    detail is open); the request wrapper's `?? ''` right-hand branch for params
 *    (ProTable always passes the params key, this only guards against a missing
 *    dynamic key); the link `l.title || l.url` right-hand branch
 *    (deriveBugLinkTitle also falls back to the raw text for urls that fail to
 *    parse, so title is never empty); the InputNumber
 *    `typeof v === 'number' ? v : null` right-hand branch (under antd 6 jsdom,
 *    clearing the input does not call onChange(null)).
 * 2. The detail Modal's `<Empty />` fallback (index.tsx L1108): after closing
 *    with detail=null the container is display:none but children stay mounted, and
 *    Empty renders in the hidden state (counted toward v8 coverage); the test
 *    asserts the observable onCancel consequences (hidden → list state → can reopen).
 * 3. Inline link icons (github_issue/github_pr→Github, 5 branches in total) go
 *    through antd Icon's aria-label and have no text node, so assertions anchor
 *    on the visible '+N' overflow badge and the link title.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import DevBugsPage from '../index';
import type { BugItem, BugLinkedTicket } from '@/services/api/bugs';
import { useAccess, useLocation } from '@umijs/max';

jest.setTimeout(40000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/bugs', () => ({
  ...jest.requireActual('@/services/api/bugs'),
  listBugs: jest.fn(),
  getBug: jest.fn(),
  createBug: jest.fn(),
  updateBug: jest.fn(),
  deleteBug: jest.fn(),
  listBugTickets: jest.fn(),
  linkBugTicket: jest.fn(),
  unlinkBugTicket: jest.fn(),
}));

jest.mock('@/services/api/permissions', () => ({
  listAdmins: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({
    defaultMessage,
    values,
  }: {
    defaultMessage?: string;
    values?: Record<string, unknown>;
  }) => {
    let text = defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) text = text.split(`{${k}}`).join(String(v));
    }
    return <>{text}</>;
  },
  // bugs.ts evaluates labels through the module-level getIntl() (still routed through this mock under requireActual)
  getIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
    locale: 'zh-CN',
  }),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        opts.defaultMessage ?? '',
      ),
  }),
  history: { push: jest.fn(), back: jest.fn() },
  useAccess: jest.fn(),
  useLocation: jest.fn(),
}));

import {
  createBug,
  deleteBug,
  getBug,
  linkBugTicket,
  listBugTickets,
  listBugs,
  unlinkBugTicket,
  updateBug,
} from '@/services/api/bugs';
import { listAdmins } from '@/services/api/permissions';
import { history } from '@umijs/max';

const mListBugs = listBugs as jest.MockedFunction<typeof listBugs>;
const mGetBug = getBug as jest.MockedFunction<typeof getBug>;
const mCreate = createBug as jest.MockedFunction<typeof createBug>;
const mUpdate = updateBug as jest.MockedFunction<typeof updateBug>;
const mDelete = deleteBug as jest.MockedFunction<typeof deleteBug>;
const mListTickets = listBugTickets as jest.MockedFunction<typeof listBugTickets>;
const mLinkTicket = linkBugTicket as jest.MockedFunction<typeof linkBugTicket>;
const mUnlinkTicket = unlinkBugTicket as jest.MockedFunction<typeof unlinkBugTicket>;
const mListAdmins = listAdmins as jest.MockedFunction<typeof listAdmins>;
const mockedUseAccess = useAccess as unknown as jest.Mock;
const mockedUseLocation = useLocation as unknown as jest.Mock;

let mockLocationQuery: Record<string, string | undefined> = {};

const bug = (over: Partial<BugItem> & Pick<BugItem, 'id' | 'title'>): BugItem => ({
  status: 'triage',
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-02T00:00:00Z',
  ...over,
});

const listResponse = (items: BugItem[]) => ({ items, total: items.length, page: 1, pageSize: 20 });

function renderPage() {
  return render(
    <App>
      <ConfigProvider button={{ autoInsertSpace: false }}>
        <DevBugsPage />
      </ConfigProvider>
    </App>,
  );
}

/** Open the inline "bug detail" entry */
async function openDetail() {
  fireEvent.click(await screen.findByText('详情缺陷'));
}

/** Popconfirm popover (the confirm button text rendered in this environment is "OK") */
async function popconfirmOk(title: string) {
  await screen.findByText(title);
  await waitFor(() => {
    const root = Array.from(document.querySelectorAll('.ant-popover')).find((node) =>
      node.textContent?.includes(title),
    );
    expect(root).toBeTruthy();
  });
  const root = Array.from(document.querySelectorAll('.ant-popover')).find((node) =>
    node.textContent?.includes(title),
  ) as HTMLElement;
  fireEvent.click(within(root).getByRole('button', { name: '确定' }));
}

/** Drive the index-th toolbar Select on the page (0=status 1=severity 2=priority 3=assignee) to pick the nth option */
async function pickToolbarSelect(index: number, nth = 0) {
  const selects = document.querySelectorAll('.ant-select');
  fireEvent.mouseDown(selects[index] as HTMLElement);
  await waitFor(() => {
    const dropdown = document.querySelector(
      '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
    );
    expect(dropdown).toBeTruthy();
  });
  const dropdown = document.querySelector(
    '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
  ) as HTMLElement;
  await waitFor(() => {
    expect(dropdown.querySelectorAll('.ant-select-item-option').length).toBeGreaterThan(nth);
  });
  const option = dropdown.querySelectorAll('.ant-select-item-option')[nth] as HTMLElement;
  fireEvent.click(option);
}

beforeEach(() => {
  jest.clearAllMocks();
  mockLocationQuery = {};
  mockedUseAccess.mockReturnValue({ canDevManage: true });
  mockedUseLocation.mockReturnValue({ query: mockLocationQuery });
  mListBugs.mockResolvedValue(listResponse([]));
  mGetBug.mockRejectedValue(new Error('not found'));
  mCreate.mockResolvedValue(bug({ id: 99, title: 'new' }));
  mUpdate.mockResolvedValue(bug({ id: 1, title: 'updated' }));
  mDelete.mockResolvedValue(undefined);
  mListTickets.mockResolvedValue([]);
  mLinkTicket.mockResolvedValue(undefined);
  mUnlinkTicket.mockResolvedValue(undefined);
  mListAdmins.mockResolvedValue({
    items: [
      { id: 1, username: 'alice' },
      { id: 2, username: 'bob' },
    ] as never[],
    total: 2,
    page: 1,
    pageSize: 200,
  });
});

describe('DevBugs 列表渲染矩阵', () => {
  it('链接图标 5 类 + 溢出 +N、已知/未知枚举兜底、source 三态、空值列 -、操作列管理形态', async () => {
    mListBugs.mockResolvedValue(
      listResponse([
        bug({
          id: 1,
          title: '崩溃缺陷',
          status: 'fixing',
          severity: 'blocker',
          priority: 'urgent',
          assignee: 'alice',
          platform: 'pc',
          affectsVersion: '1.4.2',
          fixVersion: '1.4.3',
          source: 'ticket',
          links: [
            { url: 'https://github.com/o/r/issues/1', kind: 'github_issue', title: 'o/r#1' },
            { url: 'https://jira.example.com/B-2', kind: 'jira' },
            { url: 'https://wiki.example.com/p3', kind: 'wiki' },
            { url: 'https://mon.example.com/d/4', kind: 'monitor' },
          ],
        }),
        bug({
          id: 2,
          title: '未知枚举缺陷',
          status: 'mystery_state',
          severity: 'cosmic',
          priority: 'p-nine',
          source: 'player',
        }),
        bug({
          id: 3,
          title: '极简缺陷',
          source: 'internal',
          links: [
            { url: 'https://other.example.com/x', kind: 'other' },
            { url: 'https://mon.example.com/d/9', kind: 'monitor' },
          ],
        }),
      ]),
    );
    renderPage();

    expect(await screen.findByText('崩溃缺陷')).toBeInTheDocument();
    // Row 1: 4 link icon links (first 3 inline + overflow +1 badge)
    expect(screen.getByText('+1')).toBeInTheDocument();
    // Enum fallback: unknown status/severity/priority assert the raw text (label map fallback branch)
    expect(screen.getByText('mystery_state')).toBeInTheDocument();
    expect(screen.getByText('cosmic')).toBeInTheDocument();
    expect(screen.getByText('p-nine')).toBeInTheDocument();
    // Empty value column '-': six places in row 2 (severity/priority/assignee/platform/affects/fix)
    const row2 = screen.getByText('未知枚举缺陷').closest('tr') as HTMLElement;
    expect(within(row2).getAllByText('-').length).toBeGreaterThanOrEqual(4);
    // Three source states
    expect(screen.getByText('工单')).toBeInTheDocument();
    expect(screen.getByText('玩家')).toBeInTheDocument();
    expect(screen.getByText('内部')).toBeInTheDocument();
    // platform uppercased
    expect(screen.getByText('PC')).toBeInTheDocument();
    // Management shape of the actions column: edit + delete
    const row1 = screen.getByText('崩溃缺陷').closest('tr') as HTMLElement;
    expect(within(row1).getByRole('button', { name: '编辑' })).toBeInTheDocument();
    expect(within(row1).getByRole('button', { name: '删除' })).toBeInTheDocument();
  });

  it('列表加载失败：提示「加载缺陷列表失败」且不崩', async () => {
    mListBugs.mockRejectedValue(new Error('db down'));
    renderPage();
    // extractErrorMessage extracts Error.message and surfaces it
    expect(await screen.findByText('db down')).toBeInTheDocument();
    expect(screen.queryByText('崩溃缺陷')).not.toBeInTheDocument();
  });

  it('listAdmins 兜底两翼（items 缺省 → 空数组 / 失败静默），列表照常渲染', async () => {
    mListAdmins.mockResolvedValue({} as never); // items undefined → `|| []` right-hand branch
    mListBugs.mockResolvedValue(listResponse([bug({ id: 3, title: '极简缺陷' })]));
    const first = renderPage();
    expect(await screen.findByText('极简缺陷')).toBeInTheDocument();
    first.unmount();

    mListAdmins.mockRejectedValue(new Error('admins unavailable'));
    const second = renderPage();
    expect(await screen.findByText('极简缺陷')).toBeInTheDocument();
    second.unmount();
  });
});

describe('DevBugs 工具栏筛选与刷新', () => {
  it('关键词、四个筛选下拉、修复版本、刷新按钮各自触发重拉；回车仅回第一页不重复拉取', async () => {
    renderPage();
    await screen.findByRole('table');
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(1));

    // Keyword input: ProTable params deep comparison + debounce triggers a refetch (wait for the first fetch to settle first, so debounce does not merge the counts)
    fireEvent.change(screen.getByPlaceholderText('标题/描述关键词'), {
      target: { value: '崩溃' },
    });
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(2));
    expect(mListBugs).toHaveBeenLastCalledWith(expect.objectContaining({ q: '崩溃' }));

    // Enter = onSearch only calls setPageInfo back to page 1 (already on page 1, no new request)
    fireEvent.keyDown(screen.getByPlaceholderText('标题/描述关键词'), { key: 'Enter' });
    expect(mListBugs).toHaveBeenCalledTimes(2);

    // Status/severity/priority/assignee: select the first option in each of the four dropdowns
    await pickToolbarSelect(0);
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(3));
    await pickToolbarSelect(1);
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(4));
    await pickToolbarSelect(2);
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(5));
    await pickToolbarSelect(3);
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(6));

    // Fix version input
    fireEvent.change(screen.getByPlaceholderText('修复版本'), { target: { value: '1.4.3' } });
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(7));
    expect(mListBugs).toHaveBeenLastCalledWith(
      expect.objectContaining({ fixVersion: '1.4.3', status: 'triage' }),
    );

    // Refresh button
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(8));

    // Clear filters (allowClear): the v is undefined → '' branch, each of the four dropdowns refetches once
    for (let i = 0; i < 4; i++) {
      const sel = document.querySelectorAll('.ant-select')[i] as HTMLElement;
      fireEvent.mouseOver(sel);
      await waitFor(() => expect(sel.querySelector('.ant-select-clear')).toBeTruthy());
      fireEvent.click(sel.querySelector('.ant-select-clear') as HTMLElement);
      await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(9 + i));
    }
    expect(mListBugs).toHaveBeenLastCalledWith(expect.objectContaining({ assignee: '' }));
  });
});

describe('DevBugs 提交/编辑缺陷（真实 ModalForm）', () => {
  it('required 校验拦截空提交；填标题+添加链接后保存，createBug 携带 source:internal 与 links 载荷', async () => {
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: /提交缺陷/ }));
    await screen.findByPlaceholderText('一句话描述缺陷');

    // Empty submit: title required validation intercepts
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('请输入标题')).toBeInTheDocument();
    expect(mCreate).not.toHaveBeenCalled();

    // Link editor: clicking add with an empty url has no effect (addLink guard)
    fireEvent.click(screen.getByRole('button', { name: '添加' }));
    expect(
      screen.getByText('暂无链接；GitHub 链接会自动生成「owner/repo#编号」标题'),
    ).toBeInTheDocument();

    // GitHub issue link auto-generates the title
    fireEvent.change(screen.getByPlaceholderText('https://github.com/owner/repo/issues/1'), {
      target: { value: 'https://github.com/o/r/issues/42' },
    });
    fireEvent.click(screen.getByRole('button', { name: '添加' }));
    expect(screen.getByText('o/r#42')).toBeInTheDocument();
    // After the input is cleared, adding an empty value again still has no effect
    fireEvent.click(screen.getByRole('button', { name: '添加' }));

    fireEvent.change(screen.getByPlaceholderText('一句话描述缺陷'), {
      target: { value: '新手教程卡死' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() =>
      expect(mCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          title: '新手教程卡死',
          source: 'internal',
          links: [
            { url: 'https://github.com/o/r/issues/42', kind: 'github_issue', title: 'o/r#42' },
          ],
        }),
      ),
    );
    expect(await screen.findByText('缺陷已提交')).toBeInTheDocument();
    // Reload after success
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(2));
  });

  it('链接 kind 切换 + Tag 可移除（移除后回空态提示）', async () => {
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: /提交缺陷/ }));
    await screen.findByPlaceholderText('一句话描述缺陷');

    // Switch kind to Jira: deriveBugLinkTitle takes the hostname+path branch
    const kindSelect = document.querySelector('.ant-space-compact .ant-select') as HTMLElement;
    fireEvent.mouseDown(kindSelect);
    await waitFor(() => {
      const dropdown = document.querySelector(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
      );
      expect(dropdown).toBeTruthy();
    });
    const jiraOption = Array.from(
      document.querySelectorAll(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option',
      ),
    ).find((o) => o.textContent === 'Jira') as HTMLElement;
    fireEvent.click(jiraOption);
    fireEvent.change(screen.getByPlaceholderText('https://github.com/owner/repo/issues/1'), {
      target: { value: 'https://jira.example.com/browse/B-7' },
    });
    fireEvent.click(screen.getByRole('button', { name: '添加' }));
    expect(screen.getByText('jira.example.com/browse/B-7')).toBeInTheDocument();

    // Remove Tag: pendingLinks filter branch + empty state echo
    fireEvent.click(
      screen
        .getByText('jira.example.com/browse/B-7')
        .closest('.ant-tag')!
        .querySelector('.anticon-close') as HTMLElement,
    );
    await waitFor(() =>
      expect(
        screen.getByText('暂无链接；GitHub 链接会自动生成「owner/repo#编号」标题'),
      ).toBeInTheDocument(),
    );
  });

  it('编辑：弹窗预填标题与既有链接，updateBug 携带表单值 + links，成功「缺陷已更新」', async () => {
    const editing = bug({
      id: 7,
      title: '既有缺陷',
      status: 'confirmed',
      links: [{ url: 'https://wiki.example.com/a', kind: 'wiki', title: 'WIKI' }],
    });
    mListBugs.mockResolvedValue(listResponse([editing]));
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: '编辑' }));
    await screen.findByText('编辑缺陷 #7');
    expect((screen.getByPlaceholderText('一句话描述缺陷') as HTMLInputElement).value).toBe(
      '既有缺陷',
    );
    expect(screen.getByText('WIKI')).toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText('一句话描述缺陷'), {
      target: { value: '改名后的缺陷' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() =>
      expect(mUpdate).toHaveBeenCalledWith(
        7,
        expect.objectContaining({
          title: '改名后的缺陷',
          links: [{ url: 'https://wiki.example.com/a', kind: 'wiki', title: 'WIKI' }],
        }),
      ),
    );
    expect(await screen.findByText('缺陷已更新')).toBeInTheDocument();
  });

  it('创建失败「提交失败」/ 编辑失败「更新失败」均保持弹窗不崩', async () => {
    mCreate.mockRejectedValue(new Error('quota exceeded'));
    mListBugs.mockResolvedValue(listResponse([bug({ id: 11, title: '可编辑缺陷' })]));
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: /提交缺陷/ }));
    await screen.findByPlaceholderText('一句话描述缺陷');
    fireEvent.change(screen.getByPlaceholderText('一句话描述缺陷'), { target: { value: 'X' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('quota exceeded')).toBeInTheDocument();
    // Modal stays open: the title input is still mounted
    expect(screen.getByPlaceholderText('一句话描述缺陷')).toBeInTheDocument();

    // Edit failure: nothing to extract from (undefined rejection) → "update failed" fallback (editing=true branch)
    mUpdate.mockRejectedValue(undefined);
    fireEvent.click(await screen.findByRole('button', { name: '编辑' }));
    await screen.findByPlaceholderText('一句话描述缺陷');
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('更新失败')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('一句话描述缺陷')).toBeInTheDocument();
  });

  it('删除：Popconfirm 确认后 deleteBug + 「已删除」+ 重拉；失败「删除失败」', async () => {
    mListBugs.mockResolvedValue(listResponse([bug({ id: 5, title: '待删缺陷' })]));
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: '删除' }));
    await popconfirmOk('删除缺陷「待删缺陷」？');
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(5));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mListBugs).toHaveBeenCalledTimes(2));

    // Failure branch
    mDelete.mockRejectedValue(new Error('locked'));
    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    await popconfirmOk('删除缺陷「待删缺陷」？');
    expect(await screen.findByText('locked')).toBeInTheDocument();
  });
});

describe('DevBugs 详情弹窗与关联工单', () => {
  const detailBug = bug({
    id: 11,
    title: '详情缺陷',
    status: 'verify',
    severity: 'critical',
    priority: 'p-weird',
    platform: 'ios',
    reproducibility: 'always',
    affectsVersion: '2.0.0',
    fixVersion: '2.0.1',
    content: '点击抽卡按钮闪退',
    steps: '1. 打开抽卷\n2. 点抽卡',
    assignee: 'alice',
    playerId: '10086',
    serverId: 's1',
    device: 'iPhone 15',
    os: 'iOS 18',
    links: [{ url: 'https://github.com/o/r/issues/9', kind: 'github_pr', title: 'o/r#9' }],
  });

  it('详情 tag 矩阵 + meta 拼接（玩家/区服/设备）+ 外链按钮；关联工单空态', async () => {
    mListBugs.mockResolvedValue(listResponse([detailBug]));
    renderPage();
    openDetail();
    await screen.findByText('#11 详情缺陷');

    expect(screen.getByText('点击抽卡按钮闪退')).toBeInTheDocument();
    expect(screen.getByText(/1\. 打开抽卷/)).toBeInTheDocument();
    expect(screen.getByText('影响 2.0.0')).toBeInTheDocument();
    expect(screen.getByText('修复于 2.0.1')).toBeInTheDocument();
    expect(screen.getByText('o/r#9')).toBeInTheDocument();
    // Unknown priority: label map fallback asserts the raw text (`|| detail.priority` right-hand
    // branch; the list row shows the same text, so scope the query to the modal)
    expect(
      within(document.querySelector('.ant-modal') as HTMLElement).getByText('p-weird'),
    ).toBeInTheDocument();
    // meta concatenation: the assignee/created/updated trio + the playerId/serverId/device trio (same text node)
    expect(
      screen.getByText(
        '负责人 alice · 创建 2026-09-01T00:00:00Z · 更新 2026-09-02T00:00:00Z · 玩家 10086 · 区服 s1 · iPhone 15 (iOS 18)',
      ),
    ).toBeInTheDocument();
    // Linked tickets empty state
    expect(await screen.findByText('暂无关联工单')).toBeInTheDocument();

    // Add-link guard: the button is disabled while ticketDraft is empty
    expect(screen.getByRole('button', { name: /添加关联/ })).toBeDisabled();
  });

  it('关联工单列表渲染：状态/priority/gameId 翼矩阵 + 工单标题点击跳转', async () => {
    const tickets: BugLinkedTicket[] = [
      {
        id: 7,
        title: '无法登录',
        status: 'in_progress',
        priority: 'hot',
        gameId: 'demo',
        env: 'prod',
      },
      { id: 8, title: '掉线反馈', status: 'weird_status' },
    ];
    mListTickets.mockResolvedValue(tickets);
    mListBugs.mockResolvedValue(listResponse([detailBug]));
    renderPage();
    await openDetail();

    expect(await screen.findByText('#7 无法登录')).toBeInTheDocument();
    // Known status goes through intl messages, unknown status asserts the raw text
    expect(screen.getByText('处理中')).toBeInTheDocument();
    expect(screen.getByText('weird_status')).toBeInTheDocument();
    // Unknown priority Tag falls back to the raw text (ticket 7); ticket 8 has no priority so no Tag renders
    expect(screen.getByText('hot')).toBeInTheDocument();
    // gameId branch + no-gameId branch (ticket 8 has no priority/gameId Tag)
    expect(screen.getByText('demo/prod')).toBeInTheDocument();
    // Navigation
    fireEvent.click(screen.getByText('#7 无法登录'));
    expect(history.push).toHaveBeenCalledWith('/support/tickets/7');
  });

  it('添加关联：InputNumber 输入后 linkBugTicket + 「已关联工单 #9」+ 重拉；失败「关联失败」', async () => {
    mListBugs.mockResolvedValue(listResponse([detailBug]));
    renderPage();
    await openDetail();
    await screen.findByText('#11 详情缺陷');
    await screen.findByText('暂无关联工单');

    const ticketInput = screen.getByPlaceholderText('工单 ID');
    fireEvent.change(ticketInput, { target: { value: '9' } });
    const addBtn = screen.getByRole('button', { name: /添加关联/ });
    await waitFor(() => expect(addBtn).toBeEnabled());
    fireEvent.click(addBtn);

    await waitFor(() => expect(mLinkTicket).toHaveBeenCalledWith(11, 9));
    expect(await screen.findByText('已关联工单 #9')).toBeInTheDocument();
    await waitFor(() => expect(mListTickets).toHaveBeenCalledTimes(2));
    // Input reset (draft cleared → button disabled again)
    await waitFor(() => expect(screen.getByRole('button', { name: /添加关联/ })).toBeDisabled());

    // Failure branch
    fireEvent.change(ticketInput, { target: { value: '10' } });
    mLinkTicket.mockRejectedValue(new Error('ticket gone'));
    fireEvent.click(screen.getByRole('button', { name: /添加关联/ }));
    expect(await screen.findByText('ticket gone')).toBeInTheDocument();
  });

  it('解除关联：Popconfirm 确认后 unlinkBugTicket + 行内移除；失败「解除失败」', async () => {
    mListTickets.mockResolvedValue([{ id: 7, title: '无法登录', status: 'open' }]);
    mListBugs.mockResolvedValue(listResponse([detailBug]));
    renderPage();
    await openDetail();
    fireEvent.click(await screen.findByRole('button', { name: '解除关联' }));
    await popconfirmOk('解除与工单 #7 的关联？');

    await waitFor(() => expect(mUnlinkTicket).toHaveBeenCalledWith(11, 7));
    expect(await screen.findByText('已解除关联')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText('#7 无法登录')).not.toBeInTheDocument());

    // Failure branch: reopen the detail and retry
    mListTickets.mockResolvedValue([{ id: 7, title: '无法登录', status: 'open' }]);
    mUnlinkTicket.mockRejectedValue(new Error('busy'));
    fireEvent.click(screen.getByText('详情缺陷'));
    await screen.findByText('#11 详情缺陷');
    fireEvent.click(await screen.findByRole('button', { name: '解除关联' }));
    await popconfirmOk('解除与工单 #7 的关联？');
    expect(await screen.findByText('busy')).toBeInTheDocument();
  });

  it('关联工单加载失败不阻塞详情展示（静默空态，可重开重试）', async () => {
    mListTickets.mockRejectedValue(new Error('tickets svc down'));
    // Shape without device/playerId/serverId: the meta device ternary `: ''` right-hand branch
    mListBugs.mockResolvedValue(listResponse([bug({ id: 11, title: '详情缺陷' })]));
    renderPage();
    await openDetail();
    expect(await screen.findByText('#11 详情缺陷')).toBeInTheDocument();
    expect(await screen.findByText('暂无关联工单')).toBeInTheDocument();
  });

  it('关闭详情：onCancel 后 detail 置 null，弹窗隐藏（children 随 detail 卸载）并可再次打开', async () => {
    mListBugs.mockResolvedValue(listResponse([detailBug]));
    renderPage();
    await openDetail();
    await screen.findByText('#11 详情缺陷');

    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLElement);
    // open={Boolean(detail)} → detail=null closes it: under antd 6 the container is display:none after close
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-wrap')).toHaveStyle({ display: 'none' }),
    );
    // List state restored, detail can be opened again (verifies detail resets rather than sticking)
    await openDetail();
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-wrap')).not.toHaveStyle({ display: 'none' }),
    );
    expect(screen.getByText('#11 详情缺陷')).toBeInTheDocument();
  });

  it('?bugId= 深链：挂载时 getBug 定位并打开详情；非法 id 与加载失败静默', async () => {
    mListBugs.mockResolvedValue(listResponse([detailBug]));
    mGetBug.mockResolvedValue(detailBug);
    mockLocationQuery = { bugId: '11' };
    mockedUseLocation.mockReturnValue({ query: mockLocationQuery });
    const first = renderPage();
    await waitFor(() => expect(mGetBug).toHaveBeenCalledWith(11));
    expect(await screen.findByText('#11 详情缺陷')).toBeInTheDocument();
    first.unmount();

    // Invalid value branch: non-numeric / negative / no query never trigger getBug
    for (const q of [{ bugId: 'abc' }, { bugId: '-3' }, {}]) {
      mockLocationQuery = q;
      mockedUseLocation.mockReturnValue({ query: mockLocationQuery });
      const inst = renderPage();
      await screen.findByRole('table');
      inst.unmount();
    }
    expect(mGetBug).toHaveBeenCalledTimes(1);

    // getBug failure is silent
    mGetBug.mockRejectedValue(new Error('gone'));
    mockLocationQuery = { bugId: '99' };
    mockedUseLocation.mockReturnValue({ query: mockLocationQuery });
    const last = renderPage();
    await screen.findAllByRole('table');
    expect(screen.queryByText('#99 详情缺陷')).not.toBeInTheDocument();
    last.unmount();
  });
});

describe('DevBugs 只读形态（canManage=false）', () => {
  it('无「提交缺陷」按钮、操作列仅「详情」、详情内无添加关联/解除关联', async () => {
    mockedUseAccess.mockReturnValue({ canDevManage: false });
    mListTickets.mockResolvedValue([{ id: 7, title: '无法登录', status: 'open' }]);
    mListBugs.mockResolvedValue(
      listResponse([bug({ id: 11, title: '详情缺陷', device: '收银机' })]),
    );
    renderPage();

    expect(await screen.findByText('详情缺陷')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /提交缺陷/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '编辑' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '删除' })).not.toBeInTheDocument();

    // Read-only shape opens through the inline "detail" button (covers that button's onClick)
    fireEvent.click(await screen.findByRole('button', { name: '详情' }));
    await screen.findByText('#11 详情缺陷');
    expect(await screen.findByText('#7 无法登录')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /添加关联/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /解除关联/ })).not.toBeInTheDocument();
  });
});

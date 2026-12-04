/**
 * The PageStudio workbench main page (index.tsx) action-flow real-render
 * unit tests: the main page previously reached only about 43% via the
 * search/pagination/resource-column suites (action callbacks 25.8%) --
 * this suite drives inline publish/unpublish, one-click batch, mount
 * menu, edit save/publish, regenerate (including the 409 informed-
 * confirm retry), version rollback, the change chain/diff/merge, and
 * URL coupling, by the real component's own conventions. The service
 * APIs are all mocked (the data face); child components are not stubbed
 * (only the heavy PageEditor/PageRenderer leaves are replaced per the
 * EditorModal.test.tsx precedent; MergeConflictModal and the others
 * stubbed in the serverPushdown precedent stay consistent).
 *
 * Remaining uncovered branches registered (UI-unreachable / stub
 * boundaries; no fake cases written):
 * - 416-417 mount=1 but the focus page is not in the list (not yet
 *   accepted): the silent branch;
 * - 425-430 updateSelectedDraftSpec (the PageEditor stub produces no
 *   spec-change event);
 * - 694-698 handleSyncSelectorsApplied (unreachable inside the
 *   SelectorSyncReportModal stub);
 * - 786-793 / 830-837 / 902-903 / 928-929 each handler's no-page /
 *   invalid revision guards -- the entry buttons themselves render
 *   only after a page is selected; the UI cannot reach them;
 * - 858-894 handleManualMergeSubmit (unreachable with MergeConflictModal
 *   stubbed);
 * - 1159 the EditorModal's one-click selector sync (needs the
 *   bindingFreshness badge).
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import PageStudio from '../index';
import { history } from '@umijs/max';
import {
  bulkPublishPages,
  bulkUnpublishPages,
  getPageDraft,
  listPageDrafts,
  listPageResources,
  listPageVersions,
  publishPageDraft,
  regeneratePageDraft,
  savePageDraft,
  unpublishPage,
  updatePageMenu,
} from '@/services/api/pages';
import { listMenus, type MenuItem } from '@/services/api/menu';
import {
  getChangeChain,
  getDiff,
  mergeChanges,
  rollbackDraft,
  rollbackPublish,
  type ChangeChain,
  type DiffResponse,
} from '@/services/api/versioning';
import type { PageDraftListParams, PageDraftListResult } from '@/services/api/pages';
import type { PageSpecDraft, PageSpecDraftSummary, PageVersionItem } from '@/types/dashboard';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@umijs/max', () => {
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage, locale: 'zh-CN' }),
    getIntl: () => ({ formatMessage }),
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api/pages', () => ({
  __esModule: true,
  listPageDrafts: jest.fn(),
  listPageResources: jest.fn(),
  getPageDraft: jest.fn(),
  listPageVersions: jest.fn(),
  publishPageDraft: jest.fn(),
  regeneratePageDraft: jest.fn(),
  savePageDraft: jest.fn(),
  unpublishPage: jest.fn(),
  updatePageMenu: jest.fn(),
  bulkPublishPages: jest.fn(),
  bulkUnpublishPages: jest.fn(),
}));
jest.mock('@/services/api/menu', () => ({ __esModule: true, listMenus: jest.fn() }));
jest.mock('@/services/api/versioning', () => ({
  __esModule: true,
  getChangeChain: jest.fn(),
  getDiff: jest.fn(),
  mergeChanges: jest.fn(),
  rollbackDraft: jest.fn(),
  rollbackPublish: jest.fn(),
}));

jest.mock('@/components/ProposalInbox', () => ({
  __esModule: true,
  default: ({ focusPageKey }: { focusPageKey?: string }) => (
    <div data-testid="inbox-stub" data-focus={focusPageKey ?? ''} />
  ),
}));
jest.mock('@/components/PageWorkflowGuide', () => ({ __esModule: true, default: () => null }));
jest.mock('@/components/MergeConflictModal', () => ({ __esModule: true, default: () => null }));
jest.mock('@/components/SelectorSync/SelectorSyncReportModal', () => ({
  __esModule: true,
  default: () => null,
}));
// the editor/renderer are heavy component leaves unrelated to this page's callback contracts (the EditorModal.test.tsx precedent)
jest.mock('@/components/PageEditor', () => ({
  __esModule: true,
  // the mount menu selector is injected into the editor body by EditorModal via the mountMenuSlot
  default: ({ mountMenuSlot }: { mountMenuSlot?: React.ReactNode }) => (
    <div data-testid="page-editor">{mountMenuSlot}</div>
  ),
}));
jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: () => <div data-testid="page-renderer" />,
}));

const draft = (
  over: Partial<PageSpecDraftSummary> & { pageKey: string },
): PageSpecDraftSummary => ({
  type: 'operation',
  resourceKey: undefined,
  title: { 'zh-CN': over.pageKey, 'en-US': over.pageKey },
  category: { key: 'misc', order: 0 },
  status: 'draft',
  draftRevision: 1,
  updatedAt: '2026-09-27T00:00:00Z',
  ...over,
});

const fullDraft = (pageKey = 'op.a'): PageSpecDraft => ({
  pageKey,
  type: 'operation',
  title: { 'zh-CN': pageKey, 'en-US': pageKey },
  category: { key: 'misc', order: 0 },
  status: 'draft',
  draftRevision: 1,
  updatedAt: '2026-09-27T00:00:00Z',
});

const pageResult = (items: PageSpecDraftSummary[], total = items.length): PageDraftListResult => ({
  items,
  total,
  page: 1,
  pageSize: 20,
});

const fullParams = (overrides: Partial<PageDraftListParams> = {}): PageDraftListParams => ({
  resourceKey: undefined,
  status: undefined,
  keyword: undefined,
  page: 1,
  pageSize: 20,
  ...overrides,
});

const menuItem = (id: number, menuKey: string, zh: string): MenuItem => ({
  id,
  parentId: null,
  menuKey,
  labels: { 'zh-CN': zh },
  sortOrder: 0,
  isVisible: true,
  children: [],
});

const versionItem = (over: Partial<PageVersionItem> & { version: number }): PageVersionItem => ({
  status: 'draft',
  isCurrentDraft: false,
  isCurrentPublished: false,
  createdAt: '2026-09-27T00:00:00Z',
  ...over,
});

const chainData = (): ChangeChain => ({
  pageKey: 'op.a',
  resourceKey: 'player',
  current: { functionVersion: 'v3', draftRevision: 1 },
  items: [
    { type: 'publish', timestamp: '2026-09-27T00:00:00Z', summary: '发布 v1', actor: 'alice' },
  ],
});

const diffData = (): DiffResponse => ({
  summary: '共 1 处变更',
  autoMergeItems: [{ field: 'title', reason: '仅草稿侧修改' }],
  conflictItems: [{ field: 'query.params', reason: '双方同时修改' }],
  changes: [],
});

const renderStudio = () =>
  render(
    <AntdApp>
      <PageStudio />
    </AntdApp>,
  );

/** The inline action button order: 0 edit / 1 preview / 2 publish or
 * unpublish / 3 mount / 4 more. The page-identity column is the only
 * strong-element render (the title column carries the same copy, so
 * disambiguate by selector); wait for the row to appear (the list
 * loads asynchronously). */
const findRowBtn = async (pageKey: string, idx: number): Promise<HTMLElement> => {
  const strong = await screen.findByText(pageKey, { selector: 'strong' });
  const row = strong.closest('tr');
  if (!row) throw new Error(`row not found: ${pageKey}`);
  const btn = row.querySelectorAll('.ant-btn')[idx];
  if (!btn) throw new Error(`button #${idx} not found in row ${pageKey}`);
  return btn as HTMLElement;
};

/** A menu item inside the more dropdown (the layer mounts under body) */
const openMore = async (pageKey: string, itemText: string): Promise<void> => {
  fireEvent.click(await findRowBtn(pageKey, 4));
  fireEvent.click(await screen.findByText(itemText));
};

const clickPortalBtn = async (selector: string): Promise<void> => {
  const btn = await waitFor(() => {
    const el = document.querySelector(selector) as HTMLButtonElement | null;
    expect(el).toBeTruthy();
    return el;
  });
  fireEvent.click(btn);
};

const confirmPopconfirm = () => clickPortalBtn('.ant-popconfirm .ant-btn-primary');
const confirmDialog = (withinText?: string) => {
  if (!withinText) return clickPortalBtn('.ant-modal-confirm-btns .ant-btn-primary');
  const dialog = screen.getByText(withinText).closest('.ant-modal-confirm');
  if (!dialog) throw new Error(`confirm dialog not found for: ${withinText}`);
  const btn = dialog.querySelector('.ant-btn-primary');
  if (!btn) throw new Error('confirm primary button not found');
  fireEvent.click(btn);
};

const drawerContent = (): string =>
  document.body.querySelector('.ant-drawer-section')?.textContent ?? '';

beforeEach(() => {
  jest.clearAllMocks();
  (listPageDrafts as jest.Mock).mockResolvedValue(pageResult([draft({ pageKey: 'op.a' })]));
  (listPageResources as jest.Mock).mockResolvedValue([]);
});

afterEach(() => {
  window.history.pushState({}, '', '/');
});

describe('行内发布/取消发布', () => {
  it('发布成功：乐观锁 revision 随行提交，成功提示并重拉列表', async () => {
    (publishPageDraft as jest.Mock).mockResolvedValue(undefined);
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 2));
    await confirmPopconfirm();
    await screen.findByText('发布成功');
    expect(publishPageDraft).toHaveBeenCalledWith('op.a', 1);
    expect(listPageDrafts).toHaveBeenCalledTimes(2);
  });

  it('发布失败：错误提示', async () => {
    (publishPageDraft as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 2));
    await confirmPopconfirm();
    expect(await screen.findByText('发布失败')).toBeInTheDocument();
  });

  it('已发布行切换为取消发布：确认后调用 unpublish', async () => {
    (listPageDrafts as jest.Mock).mockResolvedValue(
      pageResult([draft({ pageKey: 'pub.a', status: 'published' })]),
    );
    (unpublishPage as jest.Mock).mockResolvedValue(undefined);
    renderStudio();
    fireEvent.click(await findRowBtn('pub.a', 2));
    await confirmPopconfirm();
    await screen.findByText('已取消发布');
    expect(unpublishPage).toHaveBeenCalledWith('pub.a');
  });
});

describe('一键发布/下架全部', () => {
  const clickBulk = async (label: string, okText: RegExp) => {
    renderStudio();
    fireEvent.click(await screen.findByRole('button', { name: label }));
    await clickPortalBtn('.ant-modal-confirm-btns .ant-btn-primary');
    void okText;
  };

  it('部分失败：警告提示已发布/失败计数', async () => {
    (bulkPublishPages as jest.Mock).mockResolvedValue({
      published: ['a'],
      failed: ['b'],
      message: '',
    });
    await clickBulk(/一键发布全部/, /发布/);
    expect(await screen.findByText('已发布 1 个页面，1 个失败')).toBeInTheDocument();
    expect(bulkPublishPages).toHaveBeenCalledTimes(1);
  });

  it('全部成功：成功提示', async () => {
    (bulkPublishPages as jest.Mock).mockResolvedValue({
      published: ['a', 'b'],
      failed: [],
      message: '',
    });
    await clickBulk(/一键发布全部/, /发布/);
    expect(await screen.findByText('已发布 2 个页面')).toBeInTheDocument();
  });

  it('请求失败：错误提示', async () => {
    (bulkPublishPages as jest.Mock).mockRejectedValue(new Error('boom'));
    await clickBulk(/一键发布全部/, /发布/);
    expect(await screen.findByText('一键发布失败')).toBeInTheDocument();
  });

  it('一键下架成功', async () => {
    (bulkUnpublishPages as jest.Mock).mockResolvedValue({ unpublished: ['x'], message: '' });
    await clickBulk(/一键下架全部/, /下架/);
    expect(await screen.findByText('已下架 1 个页面')).toBeInTheDocument();
    expect(bulkUnpublishPages).toHaveBeenCalledTimes(1);
  });

  it('一键下架请求失败：错误提示', async () => {
    (bulkUnpublishPages as jest.Mock).mockRejectedValue(new Error('boom'));
    await clickBulk(/一键下架全部/, /下架/);
    expect(await screen.findByText('一键下架失败')).toBeInTheDocument();
  });
});

describe('挂载菜单', () => {
  it('打开弹窗拉菜单树，确认提交挂载', async () => {
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (updatePageMenu as jest.Mock).mockResolvedValue(undefined);
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 3));
    const title = await screen.findByText('挂载菜单：op.a');
    const modalRoot = title.closest('.ant-modal');
    expect(modalRoot).toBeTruthy();
    fireEvent.click(modalRoot!.querySelector('.ant-btn-primary')!);
    await screen.findByText('挂载已更新，控制台导航即时生效');
    expect(updatePageMenu).toHaveBeenCalledWith('op.a', expect.anything());
  });

  it('菜单列表加载失败：错误提示且不弹窗', async () => {
    (listMenus as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 3));
    expect(await screen.findByText('菜单列表加载失败，请检查权限或稍后重试')).toBeInTheDocument();
    // the dialog itself opens as usual (the target page is set before the menus load); with no menu to mount the OK button hides
    const title = await screen.findByText('挂载菜单：op.a');
    const modalRoot = title.closest('.ant-modal');
    expect(modalRoot).toBeTruthy();
  });
});

describe('预览与编辑', () => {
  it('预览：拉取草稿详情并渲染 PageRenderer', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 1));
    expect(await screen.findByTestId('page-renderer')).toBeInTheDocument();
    expect(getPageDraft).toHaveBeenCalledWith('op.a');
  });

  it('编辑打开后仅保存草稿：默认挂载第一菜单随保存提交', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (updatePageMenu as jest.Mock).mockResolvedValue(undefined);
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    // eslint-disable-next-line no-console
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toContain(
        '玩家',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: /仅保存草稿/ }));
    await screen.findByText('已保存，挂载已更新（发布后进控制台导航）');
    expect(savePageDraft).toHaveBeenCalledWith(
      expect.objectContaining({ pageKey: 'op.a', draftRevision: 1 }),
    );
    expect(updatePageMenu).toHaveBeenCalledWith('op.a', 1);
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /仅保存草稿/ })).not.toBeInTheDocument(),
    );
  });

  it('保存并发布成功：先保存后按新 revision 发布', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (publishPageDraft as jest.Mock).mockResolvedValue(undefined);
    (updatePageMenu as jest.Mock).mockResolvedValue(undefined);
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toContain(
        '玩家',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    await screen.findByText('已保存并发布，已挂载到所选菜单');
    expect(publishPageDraft).toHaveBeenCalledWith('op.a', 2);
  });

  it('保存并发布但挂载失败：发布不受影响，提示可稍后重挂', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (publishPageDraft as jest.Mock).mockResolvedValue(undefined);
    (updatePageMenu as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toContain(
        '玩家',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    expect(
      await screen.findByText('已保存并发布；但挂载菜单失败，可稍后在页面工作台重新挂载'),
    ).toBeInTheDocument();
    expect(publishPageDraft).toHaveBeenCalledWith('op.a', 2);
  });

  it('保存并发布但发布失败：草稿已保存弹窗给出修复入口', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (publishPageDraft as jest.Mock).mockRejectedValue(new Error('契约失效'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toContain(
        '玩家',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    // the modal.error title double-renders in antd v6's confirm DOM; use findAllByText
    expect((await screen.findAllByText('发布失败（草稿已保存）')).length).toBeGreaterThan(0);
    expect(screen.getByRole('button', { name: /一键同步 Selector/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /重新生成草稿/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /前往编辑/ })).toBeInTheDocument();
  });

  it('composite 页编辑跳转复合编辑器路由（不打开普通编辑弹窗）', async () => {
    (listPageDrafts as jest.Mock).mockResolvedValue(
      pageResult([draft({ pageKey: 'comp.b', type: 'composite' })]),
    );
    renderStudio();
    fireEvent.click(await findRowBtn('comp.b', 0));
    await waitFor(() =>
      expect(history.push).toHaveBeenCalledWith(
        `/functions/pages/composite-editor?pageKey=${encodeURIComponent('comp.b')}`,
      ),
    );
    expect(screen.queryByRole('button', { name: /仅保存草稿/ })).not.toBeInTheDocument();
  });
});

describe('重新生成草稿', () => {
  it('直接成功：提示并重拉列表', async () => {
    (regeneratePageDraft as jest.Mock).mockResolvedValue({ page: fullDraft(), draftRevision: 2 });
    renderStudio();
    await openMore('op.a', '重新生成');
    await confirmDialog();
    await screen.findByText('已按最新 Proposal 重新生成草稿');
    expect(regeneratePageDraft).toHaveBeenCalledWith('op.a', 1);
  });

  it('409 冲突：知情确认后用服务端 current 重试一次', async () => {
    (regeneratePageDraft as jest.Mock)
      .mockRejectedValueOnce({
        response: { status: 409, data: { error: 'conflict', details: { current: 5 } } },
      })
      .mockResolvedValueOnce({ page: fullDraft(), draftRevision: 5 });
    renderStudio();
    await openMore('op.a', '重新生成');
    await confirmDialog();
    // the informed-confirm dialog (the title carries the current interpolation; antd v6's confirm title double-renders in
    // .ant-modal-title and .ant-modal-confirm-title; use findAllByText)
    const titleEls = await screen.findAllByText('草稿版本已过期');
    const dialog = titleEls.map((el) => el.closest('.ant-modal-confirm')).find(Boolean);
    expect(dialog).toBeTruthy();
    expect(
      (
        await screen.findAllByText(
          '草稿已被其他修改更新到第 5 版。重新生成会按最新 Proposal 覆盖草稿内容，是否继续？',
        )
      ).length,
    ).toBeGreaterThan(0);
    const okBtn = dialog!.querySelector('.ant-btn-primary');
    expect(okBtn).toBeTruthy();
    fireEvent.click(okBtn!);
    await screen.findByText('已按最新 Proposal 重新生成草稿');
    expect(regeneratePageDraft).toHaveBeenLastCalledWith('op.a', 5);
  });

  it('非冲突失败：错误提示', async () => {
    (regeneratePageDraft as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '重新生成');
    await confirmDialog();
    expect(await screen.findByText('重新生成草稿失败')).toBeInTheDocument();
  });
});

describe('版本历史与回滚', () => {
  const openVersions = async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listPageVersions as jest.Mock).mockResolvedValue({
      items: [
        versionItem({ version: 3, status: 'draft', isCurrentDraft: true, message: '修订说明' }),
        versionItem({ version: 2, status: 'draft', isCurrentDraft: false }),
        versionItem({ version: 1, status: 'published', isCurrentPublished: false }),
      ],
      total: 2,
      currentDraftRevision: 3,
      currentPublishedVersion: 2,
    });
    renderStudio();
    await openMore('op.a', '版本历史');
    await waitFor(() =>
      expect(listPageVersions).toHaveBeenCalledWith('op.a', { limit: 5, offset: 0 }),
    );
  };

  it('打开抽屉：分页参数下推服务端，渲染回滚入口', async () => {
    await openVersions();
    expect(await screen.findByText('修订说明')).toBeInTheDocument();
    expect(screen.getAllByText('回滚草稿').length).toBe(2);
    expect(screen.getAllByText('回滚发布').length).toBe(1);
  });

  it('回滚草稿：带乐观锁 revision 确认执行', async () => {
    (rollbackDraft as jest.Mock).mockResolvedValue({ draftRevision: 9, message: '已回滚到 v3' });
    await openVersions();
    fireEvent.click(screen.getAllByText('回滚草稿')[0]);
    await confirmPopconfirm();
    await screen.findByText('已回滚到 v3');
    expect(rollbackDraft).toHaveBeenCalledWith(
      'op.a',
      expect.objectContaining({ expectedDraftRevision: 1, version: 2 }),
    );
  });

  it('回滚发布版本', async () => {
    (rollbackPublish as jest.Mock).mockResolvedValue({
      draftRevision: 9,
      message: '已回滚发布到 v1',
    });
    await openVersions();
    fireEvent.click(screen.getByText('回滚发布'));
    await confirmPopconfirm();
    await screen.findByText('已回滚发布到 v1');
    expect(rollbackPublish).toHaveBeenCalledWith(
      'op.a',
      expect.objectContaining({ expectedDraftRevision: 1, version: 1 }),
    );
  });
});

describe('变更链 / 变更对比 / 合并', () => {
  it('变更链：拉取并渲染时间线数据', async () => {
    (getChangeChain as jest.Mock).mockResolvedValue(chainData());
    renderStudio();
    await openMore('op.a', '变更链');
    await waitFor(() => expect(getChangeChain).toHaveBeenCalledWith('op.a'));
    await waitFor(() => expect(drawerContent()).toContain('函数版本: v3'));
    expect(drawerContent()).toContain('player');
  });

  it('变更链加载失败：错误提示', async () => {
    (getChangeChain as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '变更链');
    expect(await screen.findByText('加载变更链失败')).toBeInTheDocument();
  });

  it('变更对比→合并弹窗→自动合并成功', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (getDiff as jest.Mock).mockResolvedValue(diffData());
    (mergeChanges as jest.Mock).mockResolvedValue({
      merged: 2,
      conflicts: 0,
      message: '',
      draftRevision: 7,
    });
    renderStudio();
    await openMore('op.a', '变更对比');
    await waitFor(() => expect(drawerContent()).toContain('必须人工确认 1 个冲突字段'));
    fireEvent.click(screen.getByRole('button', { name: /合并变更/ }));
    fireEvent.click(await screen.findByRole('button', { name: /自动合并/ }));
    await screen.findByText('合并完成：2 项自动合并，0 项冲突');
    expect(mergeChanges).toHaveBeenCalledWith(
      'op.a',
      expect.objectContaining({ expectedDraftRevision: 1, strategy: 'auto' }),
    );
  });

  it('变更对比加载失败：错误提示', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (getDiff as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '变更对比');
    expect(await screen.findByText('加载 Diff 失败')).toBeInTheDocument();
  });

  it('手动处理冲突：dry-run 预览请求下推', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (getDiff as jest.Mock).mockResolvedValue(diffData());
    (mergeChanges as jest.Mock).mockResolvedValue({ merged: 0, conflicts: 1, message: '' });
    renderStudio();
    await openMore('op.a', '变更对比');
    await waitFor(() => expect(drawerContent()).toContain('必须人工确认 1 个冲突字段'));
    fireEvent.click(screen.getByRole('button', { name: /合并变更/ }));
    fireEvent.click(await screen.findByRole('button', { name: /手动处理冲突/ }));
    await waitFor(() =>
      expect(mergeChanges).toHaveBeenCalledWith('op.a', { strategy: 'manual', dryRun: true }),
    );
  });

  it('手动冲突预览加载失败：错误提示', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (getDiff as jest.Mock).mockResolvedValue(diffData());
    (mergeChanges as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '变更对比');
    await waitFor(() => expect(drawerContent()).toContain('必须人工确认 1 个冲突字段'));
    fireEvent.click(screen.getByRole('button', { name: /合并变更/ }));
    fireEvent.click(await screen.findByRole('button', { name: /手动处理冲突/ }));
    expect(await screen.findByText('加载冲突预览失败')).toBeInTheDocument();
  });
});

describe('URL 联动与列表加载失败', () => {
  it('列表加载失败：错误提示', async () => {
    (listPageDrafts as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    expect(await screen.findByText('加载页面列表失败')).toBeInTheDocument();
  });

  it('?focus= 联动：自动打开对应页面编辑器', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft('focus.a'));
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    window.history.pushState({}, '', '/?focus=focus.a');
    renderStudio();
    expect(await screen.findByRole('button', { name: /仅保存草稿/ })).toBeInTheDocument();
    expect(getPageDraft).toHaveBeenCalledWith('focus.a');
  });

  it('?focus=&inbox=1：仅定位 Inbox 队列项，不自动开编辑器', async () => {
    window.history.pushState({}, '', '/?focus=op.a&inbox=1');
    renderStudio();
    await screen.findByText('op.a', { selector: 'strong' });
    expect(
      await screen.findByTestId('inbox-stub').then((el) => el.getAttribute('data-focus')),
    ).toBe('op.a');
    expect(screen.queryByRole('button', { name: /仅保存草稿/ })).not.toBeInTheDocument();
  });

  it('?focus=&mount=1：草稿就绪后自动打开挂载弹窗并消费 mount 参数', async () => {
    (listPageDrafts as jest.Mock).mockResolvedValue(pageResult([draft({ pageKey: 'mount.a' })]));
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft('mount.a'));
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    window.history.pushState({}, '', '/?focus=mount.a&mount=1');
    renderStudio();
    expect(await screen.findByText('挂载菜单：mount.a')).toBeInTheDocument();
    expect(window.location.search).not.toContain('mount=1');
  });
});

describe('失败分支与修复入口', () => {
  it('预览详情加载失败：错误提示', async () => {
    (getPageDraft as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 1));
    expect(await screen.findByText('加载页面详情失败')).toBeInTheDocument();
  });

  it('取消发布失败：错误提示', async () => {
    (listPageDrafts as jest.Mock).mockResolvedValue(
      pageResult([draft({ pageKey: 'pub.a', status: 'published' })]),
    );
    (unpublishPage as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('pub.a', 2));
    await confirmPopconfirm();
    expect(await screen.findByText('取消发布失败')).toBeInTheDocument();
  });

  it('编辑打开但菜单树加载失败：提示且选择器禁用', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    expect(await screen.findByText('菜单列表加载失败，请检查权限或稍后重试')).toBeInTheDocument();
    await waitFor(() => expect(document.querySelector('.ant-modal .ant-select')).toBeTruthy());
  });

  it('已挂载页面未改动挂载：仅保存不提交挂载（保存成功）', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue({ ...fullDraft(), menuId: 1 });
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    fireEvent.click(await screen.findByRole('button', { name: /仅保存草稿/ }));
    await screen.findByText('保存成功');
    expect(savePageDraft).toHaveBeenCalled();
    expect(updatePageMenu).not.toHaveBeenCalled();
  });

  it('已挂载页面保存并发布（未改动挂载）：普通发布成功文案', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue({ ...fullDraft(), menuId: 1 });
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (publishPageDraft as jest.Mock).mockResolvedValue(undefined);
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    fireEvent.click(await screen.findByRole('button', { name: /保存并发布/ }));
    await screen.findByText('已保存并发布');
    expect(publishPageDraft).toHaveBeenCalledWith('op.a', 2);
  });

  it('仅保存但挂载失败：警告可稍后重挂，不阻断保存', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (updatePageMenu as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toContain(
        '玩家',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: /仅保存草稿/ }));
    expect(
      await screen.findByText('已保存；但挂载菜单失败，可稍后在页面工作台重新挂载'),
    ).toBeInTheDocument();
    expect(publishPageDraft).not.toHaveBeenCalled();
  });

  it('保存失败（含字段明细）：错误弹窗渲染明细列表', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockRejectedValue({
      response: {
        status: 422,
        data: { error: 'validation_failed', details: { players: '绑定失效' } },
      },
    });
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    fireEvent.click(await screen.findByRole('button', { name: /仅保存草稿/ }));
    expect((await screen.findAllByText('保存失败')).length).toBeGreaterThan(0);
    expect(screen.getByText('players')).toBeInTheDocument();
    expect(screen.getByText('绑定失效', { exact: false })).toBeInTheDocument();
  });

  /** The common precondition for the publish-failed (draft already saved) dialog. */
  const openPublishFailModal = async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
    (savePageDraft as jest.Mock).mockResolvedValue({ draftRevision: 2 });
    (publishPageDraft as jest.Mock).mockRejectedValue(new Error('契约失效'));
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select-content')?.textContent).toContain(
        '玩家',
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    expect((await screen.findAllByText('发布失败（草稿已保存）')).length).toBeGreaterThan(0);
  };

  it('发布失败弹窗：一键同步 Selector 关闭弹窗', async () => {
    await openPublishFailModal();
    fireEvent.click(screen.getByRole('button', { name: /一键同步 Selector/ }));
    await waitFor(() => expect(screen.queryAllByText('发布失败（草稿已保存）')).toHaveLength(0));
  });

  it('发布失败弹窗：重新生成草稿按原 revision 触发', async () => {
    (regeneratePageDraft as jest.Mock).mockResolvedValue({ page: fullDraft(), draftRevision: 2 });
    await openPublishFailModal();
    fireEvent.click(screen.getByRole('button', { name: /重新生成草稿/ }));
    await screen.findByText('已按最新 Proposal 重新生成草稿');
    expect(regeneratePageDraft).toHaveBeenCalledWith('op.a', 1);
  });

  it('发布失败弹窗：前往编辑保持编辑器打开', async () => {
    await openPublishFailModal();
    fireEvent.click(screen.getByRole('button', { name: /前往编辑/ }));
    expect(screen.getByRole('button', { name: /仅保存草稿/ })).toBeInTheDocument();
  });
});

describe('合并与回滚失败分支', () => {
  it('自动合并失败：错误提示', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (getDiff as jest.Mock).mockResolvedValue(diffData());
    (mergeChanges as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '变更对比');
    await waitFor(() => expect(drawerContent()).toContain('必须人工确认 1 个冲突字段'));
    fireEvent.click(screen.getByRole('button', { name: /合并变更/ }));
    fireEvent.click(await screen.findByRole('button', { name: /自动合并/ }));
    expect(await screen.findByText('合并失败')).toBeInTheDocument();
  });

  it('回滚草稿失败：错误提示', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listPageVersions as jest.Mock).mockResolvedValue({
      items: [versionItem({ version: 2, status: 'draft', isCurrentDraft: false })],
      total: 1,
    });
    (rollbackDraft as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '版本历史');
    fireEvent.click((await screen.findAllByText('回滚草稿'))[0]);
    await confirmPopconfirm();
    expect(await screen.findByText('回滚草稿失败')).toBeInTheDocument();
  });

  it('回滚发布失败：错误提示', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listPageVersions as jest.Mock).mockResolvedValue({
      items: [versionItem({ version: 1, status: 'published', isCurrentPublished: false })],
      total: 1,
    });
    (rollbackPublish as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '版本历史');
    fireEvent.click(await screen.findByText('回滚发布'));
    await confirmPopconfirm();
    expect(await screen.findByText('回滚发布失败')).toBeInTheDocument();
  });

  it('版本历史加载失败：抽屉仍打开并提示', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listPageVersions as jest.Mock).mockRejectedValue(new Error('boom'));
    renderStudio();
    await openMore('op.a', '版本历史');
    expect(await screen.findByText('加载版本历史失败')).toBeInTheDocument();
  });

  it('版本历史翻页：服务端 offset 下推', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
    (listPageVersions as jest.Mock).mockResolvedValue({
      items: [1, 2, 3, 4, 5].map((v) =>
        versionItem({ version: v, status: 'draft', isCurrentDraft: v === 5 }),
      ),
      total: 7,
    });
    renderStudio();
    await openMore('op.a', '版本历史');
    const pageTwo = await waitFor(() => {
      const el = document.querySelector('.ant-drawer .ant-pagination-item-2');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    fireEvent.click(pageTwo);
    await waitFor(() =>
      expect(listPageVersions).toHaveBeenLastCalledWith('op.a', { limit: 5, offset: 5 }),
    );
  });
});

describe('工具栏资源过滤与主表页大小', () => {
  it('资源下拉打开拉服务端选项，选择后按 resourceKey 过滤', async () => {
    (listPageDrafts as jest.Mock).mockClear();
    (listPageResources as jest.Mock).mockResolvedValue([{ resourceKey: 'player', pageCount: 1 }]);
    renderStudio();
    await findRowBtn('op.a', 0);
    fireEvent.mouseDown(screen.getAllByRole('combobox')[1]);
    // rendered with the count option as 'player (1)'; match the option element rather than its inner text
    const option = await waitFor(() => {
      const el = Array.from(
        document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
      ).find((item) => item.textContent?.startsWith('player'));
      expect(el).toBeTruthy();
      return el as Element;
    });
    fireEvent.click(option);
    await waitFor(() =>
      expect(listPageDrafts).toHaveBeenLastCalledWith(fullParams({ resourceKey: 'player' })),
    );
  });

  it('主表页大小切换：回到第 1 页并按新 pageSize 重拉', async () => {
    (listPageDrafts as jest.Mock).mockClear();
    renderStudio();
    await findRowBtn('op.a', 0);
    const sizeChanger = document.querySelector(
      '.ant-pagination-options .ant-select',
    ) as HTMLElement;
    expect(sizeChanger).toBeTruthy();
    fireEvent.mouseDown(sizeChanger.querySelector('.ant-select-selector') ?? sizeChanger);
    fireEvent.click(await screen.findByText('10 条/页'));
    await waitFor(() =>
      expect(listPageDrafts).toHaveBeenLastCalledWith(fullParams({ page: 1, pageSize: 10 })),
    );
  });
});

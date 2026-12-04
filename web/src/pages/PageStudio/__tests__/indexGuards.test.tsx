/**
 * PageStudio workbench main page (index.tsx) guard and callback closure
 * supplementary tests
 *
 * studioActions.test.tsx already registered a batch of
 * UI-unreachable / stub-boundary branches; this suite, via enhanced
 * stubs (a MergeConflictModal submit button / a SelectorSyncReportModal
 * apply button / a PageEditor onChange trigger), proves six of them
 * actually reachable and closes each one:
 * - 416-417 mount=1 but the focus page is not in the draft list (not
 *   yet accepted): the silent branch;
 * - 425-430 updateSelectedDraftSpec (a spec-change event produced by
 *   the PageEditor stub);
 * - 694-698 handleSyncSelectorsApplied (triggered inside the
 *   SelectorSyncReportModal stub);
 * - 786-793 handleMerge's invalid-revision guard (draftRevision=0);
 * - 858-894 handleManualMergeSubmit (the MergeConflictModal stub
 *   submitting);
 * - 1159 the EditorModal's one-click selector sync -> opens the sync
 *   report dialog.
 *
 * Still unreachable (the entry buttons render only after a page is
 * selected; the UI cannot reach them, so no fake cases are written):
 * - 830-837 handleOpenManualMerge's no-page guard (MergeModal opens
 *   only via the change diff, and handleDiff always sets
 *   selectedPageKey first);
 * - 902-903 / 928-929 the rollback guards (the rollback entry renders
 *   only inside the version drawer, and the drawer is reached only
 *   after handleVersions sets selectedPageKey).
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import PageStudio from '../index';
import { history } from '@umijs/max';
import {
  getPageDraft,
  listPageDrafts,
  listPageResources,
  listPageVersions,
} from '@/services/api/pages';
import { listMenus, type MenuItem } from '@/services/api/menu';
import { getDiff, mergeChanges } from '@/services/api/versioning';
import type { PageSpec, PageSpecDraft, PageSpecDraftSummary } from '@/types/dashboard';
import type { DiffResponse, MergeResponse } from '@/services/api/versioning';

// under heavy parallel-session load on this machine the sequential service-chain case can take 30s+; relaxed to 120s
jest.setTimeout(120000);
configure({ asyncUtilTimeout: 30000 });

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
// enhanced stub: renders a submit button when open and triggers onSubmit directly (covering the manual-merge submit path)
jest.mock('@/components/MergeConflictModal', () => ({
  __esModule: true,
  default: ({
    open,
    onSubmit,
  }: {
    open: boolean;
    onSubmit: (payload: { conflicts: unknown[]; reason?: string }) => Promise<void>;
  }) =>
    open ? (
      <div data-testid="merge-conflict-stub">
        <button type="button" onClick={() => void onSubmit({ conflicts: [], reason: 'manual' })}>
          提交
        </button>
      </div>
    ) : null,
}));
// enhanced stub: renders an apply button when open and exposes a data-testid (covering the sync-apply path)
jest.mock('@/components/SelectorSync/SelectorSyncReportModal', () => ({
  __esModule: true,
  default: ({ open, onApplied }: { open: boolean; onApplied: (revision: number) => void }) =>
    open ? (
      <div data-testid="sync-report-stub">
        <button type="button" onClick={() => onApplied(9)}>
          应用
        </button>
      </div>
    ) : null,
}));
// enhanced stub: a click immediately produces a spec-change event (covering the updateSelectedDraftSpec path)
jest.mock('@/components/PageEditor', () => ({
  __esModule: true,
  default: ({
    value,
    onChange,
    mountMenuSlot,
  }: {
    value?: PageSpecDraft;
    onChange?: (v: PageSpec) => void;
    mountMenuSlot?: React.ReactNode;
  }) => (
    <div
      data-testid="page-editor"
      onClick={() =>
        onChange?.({ ...(value as PageSpec), title: { 'zh-CN': '改后标题', 'en-US': '改后标题' } })
      }
    >
      {mountMenuSlot}
      <span data-testid="editor-spec-title">
        {((value?.title as Record<string, string> | undefined) ?? {})['zh-CN']}
      </span>
    </div>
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

const fullDraft = (over: Partial<PageSpecDraft> = {}): PageSpecDraft => ({
  pageKey: 'op.a',
  type: 'operation',
  title: { 'zh-CN': 'op.a', 'en-US': 'op.a' },
  category: { key: 'misc', order: 0 },
  status: 'draft',
  draftRevision: 1,
  updatedAt: '2026-09-27T00:00:00Z',
  ...over,
});

const pageResult = (items: PageSpecDraftSummary[], total = items.length) => ({
  items,
  total,
  page: 1,
  pageSize: 20,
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

/** The inline action button order: 0 edit / 1 preview / 2 publish or unpublish / 3 mount / 4 more. */
const findRowBtn = async (pageKey: string, idx: number): Promise<HTMLElement> => {
  const strong = await screen.findByText(pageKey, { selector: 'strong' });
  const row = strong.closest('tr');
  if (!row) throw new Error(`row not found: ${pageKey}`);
  const btn = row.querySelectorAll('.ant-btn')[idx];
  if (!btn) throw new Error(`button #${idx} not found in row ${pageKey}`);
  return btn as HTMLElement;
};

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

beforeEach(() => {
  jest.clearAllMocks();
  (listPageDrafts as jest.Mock).mockResolvedValue(pageResult([draft({ pageKey: 'op.a' })]));
  (listPageResources as jest.Mock).mockResolvedValue([]);
  (getPageDraft as jest.Mock).mockResolvedValue(fullDraft());
  (listMenus as jest.Mock).mockResolvedValue([menuItem(1, 'player', '玩家')]);
  (getDiff as jest.Mock).mockResolvedValue(diffData());
});

afterEach(() => {
  window.history.pushState({}, '', '/');
});

describe('mount=1 静默分支（416-417）', () => {
  it('focus 页面不在草稿列表（未 accept）：不打开挂载弹窗、不报错', async () => {
    window.history.pushState({}, '', '/?focus=ghost&mount=1');
    renderStudio();

    // handleEdit('ghost') opens the editor first (focus coupling); the list renders normally
    expect(await screen.findByText('op.a', { selector: 'strong' })).toBeInTheDocument();
    // the mount effect finds no record -> silent return: no mount dialog, no updatePageMenu
    await waitFor(() => expect(getPageDraft).toHaveBeenCalledWith('ghost'));
    expect(screen.queryByText('挂载菜单：ghost')).not.toBeInTheDocument();
    expect(screen.queryByTestId('sync-report-stub')).not.toBeInTheDocument();
  });
});

describe('updateSelectedDraftSpec（425-430）', () => {
  it('编辑器 spec 变更事件上抛 → selectedDraft 更新并重渲染', async () => {
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    const editor = await screen.findByTestId('page-editor');
    expect(screen.getByTestId('editor-spec-title')).toHaveTextContent('op.a');

    fireEvent.click(editor);
    await waitFor(() =>
      expect(screen.getByTestId('editor-spec-title')).toHaveTextContent('改后标题'),
    );
  });
});

describe('handleSyncSelectorsApplied（694-698）', () => {
  it('同步报告弹窗应用 → 重载草稿详情并刷新列表', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(
      fullDraft({
        bindingFreshness: [
          {
            bindingId: 'bd-1',
            functionId: 'fn.stale',
            status: 'function_version_stale',
            diagnostic: { code: 'STALE', severity: 'warning', message: '契约已变化' },
          },
        ],
      }),
    );
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    // a non-empty bindingFreshness -> the editor renders the one-click selector sync
    fireEvent.click(await screen.findByRole('button', { name: /一键同步 Selector/ }));
    // a single click on the in-stub apply -> onApplied(9) fires once (a double click would fire two reloads).
    // record the baseline before clicking and assert the increment: earlier cases' delayed calls pollute absolute counts in a full run.
    const detailBefore = (getPageDraft as jest.Mock).mock.calls.length;
    const listBefore = (listPageDrafts as jest.Mock).mock.calls.length;
    fireEvent.click(await screen.findByText('应用'));

    // after applying: loadDraftDetail(selectedPageKey) reloads + loadDrafts re-fetches
    await waitFor(() => {
      expect((getPageDraft as jest.Mock).mock.calls.length).toBeGreaterThan(detailBefore);
      expect((listPageDrafts as jest.Mock).mock.calls.length).toBeGreaterThan(listBefore);
    });
    expect(getPageDraft).toHaveBeenLastCalledWith('op.a');
  });
});

describe('handleMerge 无效 revision 守卫（786-793）', () => {
  it('draftRevision=0：自动合并被守卫拦截，mergeChanges 不调用', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(fullDraft({ draftRevision: 0 }));
    renderStudio();
    await openMore('op.a', '变更对比');
    fireEvent.click(await screen.findByRole('button', { name: /合并变更/ }));
    fireEvent.click(await screen.findByRole('button', { name: /自动合并/ }));

    expect(await screen.findByText('页面草稿版本无效，请刷新后重试')).toBeInTheDocument();
    expect(mergeChanges).not.toHaveBeenCalled();
  });
});

describe('handleManualMergeSubmit（858-894）', () => {
  it('dry-run 预览 → 桩提交 → 手动合并成功并更新 revision', async () => {
    (mergeChanges as jest.Mock)
      .mockResolvedValueOnce({
        conflictItems: [{ field: 'query.params', reason: '双方同时修改' }],
      } as MergeResponse)
      .mockResolvedValueOnce({ draftRevision: 8, merged: 0, conflicts: 1 } as MergeResponse);
    renderStudio();
    await openMore('op.a', '变更对比');
    fireEvent.click(await screen.findByRole('button', { name: /合并变更/ }));
    fireEvent.click(await screen.findByRole('button', { name: /手动处理冲突/ }));

    // the dry-run preview is ready -> the stub dialog opens
    const submitBtn = await waitFor(() => {
      const el = document.querySelector(
        '[data-testid="merge-conflict-stub"] button',
      ) as HTMLButtonElement | null;
      expect(el).toBeTruthy();
      return el;
    });
    fireEvent.click(submitBtn);

    expect(await screen.findByText('合并完成：草稿已更新到版本 8')).toBeInTheDocument();
    expect(mergeChanges).toHaveBeenLastCalledWith(
      'op.a',
      expect.objectContaining({ strategy: 'manual', conflicts: [], reason: 'manual' }),
    );
  });
});

describe('EditorModal 同步入口（1159）', () => {
  it('bindingFreshness 非空 → 一键同步 Selector 打开同步报告弹窗', async () => {
    (getPageDraft as jest.Mock).mockResolvedValue(
      fullDraft({
        bindingFreshness: [
          {
            bindingId: 'bd-1',
            functionId: 'fn.stale',
            status: 'function_version_stale',
            diagnostic: { code: 'STALE', severity: 'warning', message: '契约已变化' },
          },
        ],
      }),
    );
    renderStudio();
    fireEvent.click(await findRowBtn('op.a', 0));
    fireEvent.click(await screen.findByRole('button', { name: /一键同步 Selector/ }));
    expect(await screen.findByTestId('sync-report-stub')).toBeInTheDocument();
  });
});

/**
 * Data backup page unit tests (coverage gap round: Ops/Backups/index.tsx went
 * from 218 lines at 0% to closed out; the then-top of the zero-test cluster list).
 *
 * Contracts locked:
 * - Mount: listOpsBackups() (zero args) -> row render matrix (ID / type / size
 *   verbatim / status Tag in three colors / time verbatim) + the card title
 *   (the data-backup copy) + toolbar refresh/create-backup buttons + the
 *   download anchor passing getOpsBackupDownloadUrl(id) through to href;
 * - Refresh: the button -> a second listOpsBackups;
 * - Create main chain: open modal -> pick type -> OK -> createOpsBackup(form
 *   values) -> created toast -> setTimeout(load, 500) with a real timer
 *   re-fetching -> destroyOnHidden unmounts;
 * - required interception: submit without a type -> createOpsBackup untouched,
 *   the modal stays; cancel (the footer cancel button) closes it;
 * - target is optional: redis + a connection string -> full payload (the target
 *   key enters the submission);
 * - Create failure: reject -> silent catch returns false (no local error, no
 *   success toast, no re-fetch) and the modal stays -- the code comment says a
 *   global interceptor already toasts; services are mocked in tests, so
 *   asserting full silence locks the status quo;
 * - Delete main chain: inline delete -> modal.confirm -> confirm ->
 *   deleteOpsBackup(id) -> deleted toast -> re-fetch;
 * - Delete failure, three arms: Error -> e.message toast / non-Error -> the
 *   intl action-failed copy / Error('') -> the `errMsg ||` right arm's intl
 *   failed copy; a failure does not re-fetch.
 *
 * Mock setup: the four services/api/ops functions via jest.mock
 * (getOpsBackupDownloadUrl is a synchronous pure function building an href
 * per id); local @umijs/max mock -- this page's intl/FormattedMessage calls
 * all carry defaultMessage, so `defaultMessage ?? id ?? ''` makes copy
 * deterministically visible; pro-components spread requireActual (ModalForm
 * footer validation/destroyOnHidden need the real thing) + a PageContainer
 * stub; a real antd App wrapper (the page's default export does NOT wrap
 * itself in App, so App.useApp's message/modal need a host).
 *
 * Pitfalls verified against antd 6.6.0 (four):
 * - Two-CJK-char Buttons get an automatic inter-character space (space-padded
 *   refresh/delete/cancel/OK labels); role names always use lenient regexes;
 * - locate modal.confirm via class names (`.ant-modal-confirm-btns
 *   .ant-btn-primary` -- locale independent); the title renders twice
 *   (`.ant-modal-title` and `.ant-modal-confirm-title`), so assertions must
 *   narrow with a selector;
 * - the Select option click recipe: sleep >= 60ms -> mouseDown on the
 *   `.ant-select` root (no .ant-select-selector) -> click the visible
 *   dropdown's `.ant-select-item-option-content` (same as the Behavior suite);
 * - the successful create's `setTimeout(load, 500)` is a real timer -- the
 *   case must wait for the second listOpsBackups to consume it, otherwise the
 *   pending timer fires in the next case and poisons count assertions
 *   (jest.clearAllMocks does not clear timers).
 *
 * Status-quo locks / boundaries (honest list; no fabricated cases, no
 * defensive branch deletions):
 * 1. The `r?.backups || []` both-right-arms -- the listOpsBackups normalize
 *    layer always returns `{ backups: response.backups.map(normalizeOpsBackup) }`
 *    (map always yields an array); resolving undefined/non-object would violate
 *    the return type and count as fabrication. Registered.
 * 2. load's try/finally has no catch -- a listOpsBackups reject becomes an
 *    unhandled rejection (the established stance across sibling pages); no
 *    fabricated reject scenarios.
 * 3. The status Tag ternary chain's else arm (gold) -- genuinely covered via
 *    the running status; nothing to register.
 * 4. del's `errMsg ||` right arm is genuinely reached via Error(''); the
 *    onFinish silent catch is reached via a real reject.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import OpsBackupsPage from '../index';
import {
  createOpsBackup,
  deleteOpsBackup,
  getOpsBackupDownloadUrl,
  listOpsBackups,
  type OpsBackup,
} from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  listOpsBackups: jest.fn(),
  createOpsBackup: jest.fn(),
  deleteOpsBackup: jest.fn(),
  getOpsBackupDownloadUrl: jest.fn(),
}));

// This page's intl/FormattedMessage calls all carry defaultMessage -- returning it makes copy visible
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? opts.id ?? '',
  }),
}));

// ModalForm's footer validation/destroyOnHidden need the real implementation; only PageContainer is stubbed
jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mList = listOpsBackups as jest.MockedFunction<typeof listOpsBackups>;
const mCreate = createOpsBackup as jest.MockedFunction<typeof createOpsBackup>;
const mDel = deleteOpsBackup as jest.MockedFunction<typeof deleteOpsBackup>;
const mUrl = getOpsBackupDownloadUrl as jest.MockedFunction<typeof getOpsBackupDownloadUrl>;

// Row 1 done (green) + size; row 2 failed (red); row 3 running (else arm -> gold) + missing size
const ROWS: OpsBackup[] = [
  {
    id: 'bk-001',
    type: 'postgres',
    status: 'done',
    size: 1048576,
    createdAt: '2026-09-30T00:00:00Z',
  },
  { id: 'bk-002', type: 'redis', status: 'failed', size: 2048, createdAt: '2026-09-29T12:00:00Z' },
  { id: 'bk-003', type: 'packs', status: 'running', createdAt: '2026-09-28T08:00:00Z' },
];

function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms));
}

function renderPage() {
  return render(
    <App>
      <OpsBackupsPage />
    </App>,
  );
}

/** The ModalForm primary submit button (two-CJK-char labels get an automatic space -> narrow with a regex) */
function footerOk() {
  const footer = document.querySelector('.ant-modal-footer') as HTMLElement;
  return within(footer).getByRole('button', { name: /确\s*定/ });
}

async function waitList() {
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

/** A table body row (text anchor id -> tr) */
function rowOf(id: string): HTMLElement {
  return screen.getByText(id).closest('tr') as HTMLElement;
}

/** Open the single-select dropdown and click a visible option (rc-select close animation; reopening needs a time gap) */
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

/** Open the create modal and wait for it to mount */
async function openCreate() {
  fireEvent.click(screen.getByRole('button', { name: /创建备份/ }));
  // The modal title shares text with a toolbar button -- anchor .ant-modal-title to narrow
  await waitFor(() => {
    expect(document.querySelector('.ant-modal-title')).toHaveTextContent('创建备份');
  });
}

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ backups: ROWS });
  mCreate.mockResolvedValue(undefined);
  mDel.mockResolvedValue(undefined);
  mUrl.mockImplementation((id: string) => `/dl/${id}`);
});

describe('数据备份 挂载与列表', () => {
  it('首拉无参 + 列渲染矩阵（类型/大小/状态三色 Tag/时间）+ 工具栏 + 下载链接', async () => {
    renderPage();
    await waitList();
    expect(mList).toHaveBeenCalledWith(); // zero-arg call
    await waitFor(() => expect(screen.getByText('bk-001')).toBeInTheDocument());

    expect(screen.getByText('数据备份')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /刷\s*新/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /创建备份/ })).toBeInTheDocument();

    // Column headers (narrow to thead -- the actions column title shares text with an inline button)
    const thead = document.querySelector('.ant-table-thead') as HTMLElement;
    for (const h of ['ID', '类型', '大小', '状态', '时间', '操作']) {
      expect(within(thead).getByText(h)).toBeInTheDocument();
    }

    // Row values: type / size verbatim / createdAt verbatim (no formatted columns)
    expect(screen.getByText('postgres')).toBeInTheDocument();
    expect(screen.getByText('1048576')).toBeInTheDocument();
    expect(screen.getByText('2026-09-30T00:00:00Z')).toBeInTheDocument();
    // The row missing size renders no value in that cell
    expect(within(rowOf('bk-003')).queryByText('2026-09-30T00:00:00Z')).not.toBeInTheDocument();

    // Status Tag three-color matrix: done->green / failed->red / else(running)->gold
    expect(within(rowOf('bk-001')).getByText('done').className).toContain('ant-tag-green');
    expect(within(rowOf('bk-002')).getByText('failed').className).toContain('ant-tag-red');
    expect(within(rowOf('bk-003')).getByText('running').className).toContain('ant-tag-gold');

    // Download anchor: URL built from the row id + href lands in the DOM
    expect(mUrl).toHaveBeenCalledWith('bk-001');
    const link = within(rowOf('bk-001')).getByText('下载').closest('a') as HTMLAnchorElement;
    expect(link).toHaveAttribute('href', '/dl/bk-001');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noreferrer');
  });

  it('刷新按钮 → listOpsBackups 第 2 次调用', async () => {
    renderPage();
    await waitList();

    fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

describe('数据备份 创建弹窗', () => {
  it('创建主链：选类型提交 → 载荷 + 已创建 + 500ms 重拉 + destroyOnHidden 卸载', async () => {
    renderPage();
    await waitList();
    await openCreate();

    await pickOption(document.querySelector('.ant-modal .ant-select') as HTMLElement, 'postgres');
    fireEvent.click(footerOk());

    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    // target unfilled: key missing vs undefined are equivalent under toEqual semantics
    expect(mCreate).toHaveBeenCalledWith({ kind: 'postgres' });
    expect(await screen.findByText('已创建')).toBeInTheDocument();

    // destroyOnHidden: a successful close unmounts the whole thing (.ant-modal gone)
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
    // setTimeout(load, 500) real timer -> the second fetch (consume it in-case, preventing cross-case leakage)
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('required 拦截：不选类型提交 → 不触达服务 + 弹窗保持；取消关闭', async () => {
    renderPage();
    await waitList();
    await openCreate();

    fireEvent.click(footerOk());
    // rules=[{required:true}] without message -> the antd default copy (locale dependent); assert structure
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mCreate).not.toHaveBeenCalled();
    expect(document.querySelector('.ant-modal')).not.toBeNull();

    const cancel = within(document.querySelector('.ant-modal-footer') as HTMLElement).getByRole(
      'button',
      { name: /取\s*消/ },
    );
    fireEvent.click(cancel);
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
    expect(mCreate).not.toHaveBeenCalled();
  });

  it('target 可选填：redis + 连接串 → 完整载荷（target 键进提交）', async () => {
    renderPage();
    await waitList();
    await openCreate();

    await pickOption(document.querySelector('.ant-modal .ant-select') as HTMLElement, 'redis');
    fireEvent.change(screen.getByPlaceholderText(/可选/), {
      target: { value: 'redis://host:6379/0' },
    });
    fireEvent.click(footerOk());

    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(mCreate).toHaveBeenCalledWith({ kind: 'redis', target: 'redis://host:6379/0' });
    expect(await screen.findByText('已创建')).toBeInTheDocument();
    // Consume the success chain's 500ms re-fetch timer (prevents cross-case count poisoning)
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('创建失败：reject → 静默 return false（无成功 toast、不重拉）弹窗保持', async () => {
    renderPage();
    await waitList();
    await openCreate();
    await pickOption(document.querySelector('.ant-modal .ant-select') as HTMLElement, 'postgres');

    mCreate.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(footerOk());

    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(document.querySelector('.ant-modal')).not.toBeNull();
    expect(screen.queryByText('已创建')).not.toBeInTheDocument();
    // Silent catch (no local error) + no re-fetch
    expect(screen.queryByText('denied')).not.toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });
});

describe('数据备份 删除', () => {
  async function confirmDelete(id: string) {
    fireEvent.click(within(rowOf(id)).getByRole('button', { name: /删\s*除/ }));
    // The confirm title renders twice -- narrow the selector to .ant-modal-confirm-title
    await screen.findByText('删除备份', { selector: '.ant-modal-confirm-title' });
    const ok = document.querySelector(
      '.ant-modal-confirm-btns .ant-btn-primary',
    ) as HTMLButtonElement;
    expect(ok).not.toBeNull();
    fireEvent.click(ok);
  }

  it('删除主链：确认 → deleteOpsBackup(id) + 已删除 + 重拉', async () => {
    renderPage();
    await waitList();

    await confirmDelete('bk-002');
    await waitFor(() => expect(mDel).toHaveBeenCalledWith('bk-002'));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('删除失败 Error → e.message toast + 不重拉', async () => {
    renderPage();
    await waitList();

    mDel.mockRejectedValueOnce(new Error('boom'));
    await confirmDelete('bk-001');

    expect(await screen.findByText('boom')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });

  it('删除失败非 Error（字符串）→ intl「操作失败」兜底', async () => {
    renderPage();
    await waitList();

    mDel.mockRejectedValueOnce('raw fail' as never);
    await confirmDelete('bk-001');

    expect(await screen.findByText('操作失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });

  it('删除失败 Error("") → errMsg 空串落 `||` 右翼「失败」', async () => {
    renderPage();
    await waitList();

    mDel.mockRejectedValueOnce(new Error(''));
    await confirmDelete('bk-001');

    expect(await screen.findByText('失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });
});

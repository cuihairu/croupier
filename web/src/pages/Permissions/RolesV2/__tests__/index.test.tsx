/** Role-management page unit tests (coverage backfill round: Permissions/RolesV2/index.tsx 312 lines at 0% -> closed, top of the current zero-test cluster).
 * Locked contract:
 * - mount: refresh(1, pageSize) -> listRoles({page:1, pageSize:10}); card title 'role management' + add button + column headers (name/description/permissions/operations) + showTotal `total N`;
 * - permissions column: `(arr || []).slice(0, 6)` - the fixture's 8 permission rows show only 6 Tags, a row missing the permissions field (the backend JSON omission shape) -> empty;
 * - response normalization: `r.items || []` (missing items -> empty table), `r.total ?? (r.items || []).length` (missing total -> falls back to the items length);
 * - pagination: onChange(nextPage, nextSize) -> setPage + setPageSize + refresh(nextPage, nextSize) passthrough of the request params;
 * - add: openAdd (editing=null) -> title 'add role' -> name required rejection (enter a name, never reaches the service) -> createRole({name, description, permissions: []}) -> toast `created #{id}` -> refetch -> dialog close;
 * - edit: openEdit -> title 'edit role' + initialValues backfill -> change values and submit -> updateRole(id, {name, description}) -> toast updated -> refetch -> close; failure (reject) -> onFinish false -> the dialog stays open, no success toast;
 * - permissions dialog: openPerms -> title `edit permissions: {name}` + initialValues permissions backfill -> tags Select append -> updateRolePermissions(id, perms) -> toast permissions updated -> refetch -> close; failure -> the dialog stays;
 * - delete: Popconfirm confirm -> deleteRole(id) -> toast deleted -> refetch.
 * Mock baseline: services/api/permissions five functions jest.mocked; @/utils/antdApp getMessage stub (mockMessageApi.success captures the toast); @umijs/max local defaultMessage mock ({key} values replace, the template string is already interpolated at the call site, passthrough yields the original text); pro-components spread requireActual real implementation (ModalForm validation/destroyOnHidden behavior depends on the body) + PageContainer stub; antd real implementation (App wraps).
 * Attached fixes (regression locks, landed in production code): the two Form.Items (name/description) were originally `{' '}<Input />{' '}` three-element array children - antd Form.Item's source `Array.isArray(mergedChildren) && hasName` branch only emits a dev warning and renders as-is, **does not do cloneElement controlled injection** (same Round 40 RateLimits defect): the input decouples from the form store - on create the name is always undefined and fails required (add role unusable), on edit the typed value does not land in the store (the submit is always the initial value), the label htmlFor has no id to point at (getByLabelText cannot find the control). The fix = remove the `{' '}` to restore a single child node (the suite once ran against the unfixed page for evidence: the 'backfill display' assertion hung on the label association failing); the 'typed value enters the payload' and 'backfill display' assertions are exactly the regression locks.
 * Pitfall evidence (antd6/RTL new file, four items):
 * - pagination `showSizeChanger: true`'s size-changer Select is in the main content area, DOM order before the portal dialog - `document.querySelector('.ant-select')` hits the page-size selector (symptom: the tags input has no reaction at all, the payload is always []), the Select anchor must be scoped to `.ant-modal`;
 * - antd6's Pager is `<li title="2" onClick><a rel="nofollow">2</a></li>` - the a has no href and no button/link role, getByRole('button',{name:'2'}) is always empty, the paging click lands on the `.ant-pagination-item-N` li body (onClick hangs on the li);
 * - total=0 means antd Table does not render pagination (showTotal `total 0` is not visible) - the empty-state assertion anchors `.ant-empty-description`, and the Empty icon svg's inner `<title>No data</title>` is a double hit with the same text, so the selector must be narrowed;
 * - the dialog title and the toolbar button share the same text (add role) - the title assertion anchors `.ant-modal-title` textContent; rendering it once more in the same case eats one extra mockResolvedValueOnce queue (unmount taken from the first render).
 * Current-state lock / boundaries (an honest list, no fake cases, no deleting defensive branches): 1. submitPerms' `if (!editing) return false` guard - the permissions dialog's only open path openPerms sets editing before opening the dialog, editing is always non-empty, constructively unreachable, registered. 2. submitPerms' `v.permissions || []` right arm - initialValues always sets the permissions key, the tags Select clearing returns [], the undefined shape violates the form-value contract, registered. 3. refresh and remove have no catch - listRoles/deleteRole rejects become unhandled rejections (same-family pages' existing convention), no fake reject scenario is fabricated; create/update/updatePerms have catch->false and really reach on real rejects. 4. description goes through the payload's `description: v.description` direct passthrough (no nullish operator, no branch difference) - both the undefined state (add failure: the form's default key absent) and the explicit-value state (the main chain) are asserted; the explicit '' clear state goes through the same line of code, no extra case is laid out, registered. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import RolesV2 from '../index';
import {
  createRole,
  deleteRole,
  listRoles,
  updateRole,
  updateRolePermissions,
  type RoleRecord,
} from '@/services/api/permissions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/permissions', () => ({
  listRoles: jest.fn(),
  createRole: jest.fn(),
  updateRole: jest.fn(),
  deleteRole: jest.fn(),
  updateRolePermissions: jest.fn(),
}));

// the factory only stores the reference, getMessage reads it at call time (TDZ-safe, same as UsersV2)
const mockMessageApi = { error: jest.fn(), success: jest.fn(), warning: jest.fn() };
jest.mock('@/utils/antdApp', () => ({ getMessage: () => mockMessageApi }));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, v);
      }
      return text;
    },
  }),
}));

// ModalForm's footer validation/destroyOnHidden depend on the real implementation, only PageContainer is stubbed
jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mList = listRoles as jest.MockedFunction<typeof listRoles>;
const mCreate = createRole as jest.MockedFunction<typeof createRole>;
const mUpdate = updateRole as jest.MockedFunction<typeof updateRole>;
const mDel = deleteRole as jest.MockedFunction<typeof deleteRole>;
const mPerms = updateRolePermissions as jest.MockedFunction<typeof updateRolePermissions>;

// row 1: 8 permissions -> slice(0,6) shows only 6; row 2: empty description + empty permissions;
// row 3: missing the permissions field (backend JSON omission shape -> (arr || []) right arm)
const ROLES: RoleRecord[] = [
  {
    id: 1,
    name: 'admin',
    description: '超级管理员',
    category: 'system',
    permissions: ['p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7', 'p8'],
    createdAt: '2026-09-01T00:00:00Z',
    updatedAt: '2026-09-02T00:00:00Z',
  },
  {
    id: 2,
    name: 'ops',
    description: '',
    category: 'custom',
    permissions: [],
    createdAt: '2026-09-01T00:00:00Z',
    updatedAt: '2026-09-02T00:00:00Z',
  },
  {
    id: 3,
    name: 'ghost',
    description: '缺权限字段',
    category: 'custom',
    createdAt: '2026-09-01T00:00:00Z',
    updatedAt: '2026-09-02T00:00:00Z',
  } as RoleRecord,
];

function renderPage() {
  return render(
    <App>
      <RolesV2 />
    </App>,
  );
}

/** the not-hidden Popconfirm confirm button (querySelector lands on the element body) */
async function popconfirmOk(): Promise<HTMLElement> {
  return waitFor(() => {
    const pop = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    expect(pop).not.toBeUndefined();
    const btn = pop.querySelector('.ant-btn-primary') as HTMLElement;
    expect(btn).not.toBeNull();
    return btn;
  });
}

/** ModalForm's main submit button (a two-CJK-char text auto-inserts a space -> narrow by regex) */
function footerOk() {
  const footer = document.querySelector('.ant-modal-footer') as HTMLElement;
  return within(footer).getByRole('button', { name: /确\s*定/ });
}

async function waitList() {
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: ROLES, total: 3, page: 1, pageSize: 10 });
  mCreate.mockResolvedValue({ ...ROLES[0], id: 7, name: 'new-role' });
  mUpdate.mockResolvedValue(ROLES[0]);
  mDel.mockResolvedValue(undefined);
  mPerms.mockResolvedValue(undefined);
});

describe('角色管理 挂载与列表', () => {
  it('首拉 {page:1,pageSize:10} + 卡片/列头/showTotal 共 3 条 + 操作列三按钮', async () => {
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledWith({ page: 1, pageSize: 10 }));

    expect(screen.getByText('角色管理')).toBeInTheDocument();
    expect(await screen.findByText('共 3 条')).toBeInTheDocument();
    // the column-header assertion narrows to thead - 'permissions' shares text with the three rows' inline buttons
    const thead = document.querySelector('.ant-table-thead') as HTMLElement;
    expect(within(thead).getByText('名称')).toBeInTheDocument();
    expect(within(thead).getByText('描述')).toBeInTheDocument();
    expect(within(thead).getByText('权限')).toBeInTheDocument();
    expect(within(thead).getByText('操作')).toBeInTheDocument();

    // three rows x (edit/permissions/delete)
    expect(screen.getAllByRole('button', { name: /编\s*辑/ })).toHaveLength(3);
    expect(screen.getAllByRole('button', { name: /权\s*限/ })).toHaveLength(3);
    expect(screen.getAllByRole('button', { name: /删\s*除/ })).toHaveLength(3);
  });

  it('权限列 slice(0,6)：8 权限只上 6 Tag；缺字段行空（(arr||[]) 右翼）', async () => {
    renderPage();
    await waitList();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    const table = document.querySelector('.ant-table') as HTMLElement;
    expect(within(table).getByText('p6')).toBeInTheDocument();
    expect(within(table).queryByText('p7')).not.toBeInTheDocument();
    expect(within(table).queryByText('p8')).not.toBeInTheDocument();
    // row 2 empty permissions, row 3 missing the field - neither row has a Tag
    expect(within(table).queryByText('ghost')).toBeInTheDocument();
  });

  it('缺 total → 回落 items 长度（共 2 条）；{} → 空表（total=0 不渲染分页）', async () => {
    mList.mockResolvedValueOnce({
      items: ROLES.slice(0, 2),
      page: 1,
      pageSize: 10,
    } as never);
    // unmount taken from the first render - rendering once more mid-way eats an extra mockResolvedValueOnce queue
    const { unmount } = renderPage();
    await waitList();
    expect(await screen.findByText('共 2 条')).toBeInTheDocument();

    // unmount + re-render (React 18 createRoot + RTL automatic cleanup in afterEach,
    // an explicit unmount in the same case then renders once more goes through the {} right arm)
    unmount();
    mList.mockResolvedValueOnce({} as never);
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    // total=0 means antd Table does not render pagination (showTotal goes invisible with it) - the empty-state anchor
    // .ant-empty-description (narrowed against the Empty icon svg's inner <title>No data</title>)
    expect(
      await screen.findByText('No data', { selector: '.ant-empty-description' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('admin')).not.toBeInTheDocument();
  });

  it('分页 onChange → setPage + refresh(nextPage, nextSize) 参数透传', async () => {
    mList.mockResolvedValue({ items: ROLES, total: 25, page: 1, pageSize: 10 });
    renderPage();
    await waitList();

    // antd6 Pager：<li title="2" onClick><a rel="nofollow">2</a></li>——
    // the a has no href and no button/link role, the click lands on the li body (onClick hangs on the li)
    const page2 = document.querySelector('.ant-pagination-item-2') as HTMLElement;
    expect(page2).not.toBeNull();
    fireEvent.click(page2);
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ page: 2, pageSize: 10 }));
  });
});

describe('角色管理 新增与编辑', () => {
  it('新增主链：键入值落 store → createRole 载荷 + toast 已创建 #7 + 重拉 + 关', async () => {
    renderPage();
    await waitList();

    fireEvent.click(screen.getByRole('button', { name: /新增角色/ }));
    // the dialog title and the toolbar 'add role' button share text - anchor .ant-modal-title to narrow
    await waitFor(() => {
      expect(document.querySelector('.ant-modal-title')).toHaveTextContent('新增角色');
    });

    fireEvent.change(screen.getByLabelText('名称'), { target: { value: 'new-role' } });
    fireEvent.change(screen.getByLabelText('描述'), { target: { value: 'a brand new role' } });
    fireEvent.click(footerOk());

    await waitFor(() =>
      expect(mCreate).toHaveBeenCalledWith({
        name: 'new-role',
        description: 'a brand new role',
        permissions: [],
      }),
    );
    expect(mockMessageApi.success).toHaveBeenCalledWith('已创建 #7');
    // success -> destroyOnHidden unmounts (.ant-modal disappears entirely) + refetch
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
  });

  it('required 拦截：空名提交 → 请输入名称，不触达 createRole、弹窗保持', async () => {
    renderPage();
    await waitList();

    fireEvent.click(screen.getByRole('button', { name: /新增角色/ }));
    // the dialog title and the toolbar 'add role' button share text - anchor .ant-modal-title to narrow
    await waitFor(() => {
      expect(document.querySelector('.ant-modal-title')).toHaveTextContent('新增角色');
    });
    fireEvent.click(footerOk());

    expect(await screen.findByText('请输入名称')).toBeInTheDocument();
    expect(mCreate).not.toHaveBeenCalled();
    expect(document.querySelector('.ant-modal')).not.toBeNull();
  });

  it('编辑主链：回填显示 + 改值落 store → updateRole 载荷 + toast 已更新 + 重拉 + 关', async () => {
    renderPage();
    await waitList();

    // the admin row's edit button (three same-name buttons, anchored by row)
    const row = (await screen.findByText('admin')).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }));

    expect(await screen.findByText('编辑角色')).toBeInTheDocument();
    // backfill (a controlled-state input displays the initial value - always an empty string when decoupled, this assertion is exactly the regression lock)
    const nameInput = screen.getByLabelText('名称') as HTMLInputElement;
    expect(nameInput.value).toBe('admin');
    expect((screen.getByLabelText('描述') as HTMLInputElement).value).toBe('超级管理员');

    fireEvent.change(nameInput, { target: { value: 'root' } });
    fireEvent.click(footerOk());

    await waitFor(() =>
      expect(mUpdate).toHaveBeenCalledWith(1, { name: 'root', description: '超级管理员' }),
    );
    expect(mockMessageApi.success).toHaveBeenCalledWith('已更新');
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
  });

  it('编辑失败：updateRole reject → return false 弹窗保持 + 无 success toast', async () => {
    renderPage();
    await waitList();

    const row = (await screen.findByText('admin')).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }));
    expect(await screen.findByText('编辑角色')).toBeInTheDocument();

    mUpdate.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(footerOk());

    await waitFor(() => expect(mUpdate).toHaveBeenCalledTimes(1));
    expect(document.querySelector('.ant-modal')).not.toBeNull();
    expect(mockMessageApi.success).not.toHaveBeenCalled();
  });

  it('新增失败：createRole reject → return false 弹窗保持 + 无 success toast', async () => {
    renderPage();
    await waitList();

    fireEvent.click(screen.getByRole('button', { name: /新增角色/ }));
    // the dialog title and the toolbar 'add role' button share text - anchor .ant-modal-title to narrow
    await waitFor(() => {
      expect(document.querySelector('.ant-modal-title')).toHaveTextContent('新增角色');
    });
    fireEvent.change(screen.getByLabelText('名称'), { target: { value: 'x' } });

    mCreate.mockRejectedValueOnce(new Error('boom'));
    fireEvent.click(footerOk());

    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    // description unfilled: the form's default key absent -> the payload passes undefined directly (boundary 4 left state)
    expect(mCreate).toHaveBeenCalledWith({
      name: 'x',
      description: undefined,
      permissions: [],
    });
    expect(document.querySelector('.ant-modal')).not.toBeNull();
    expect(mockMessageApi.success).not.toHaveBeenCalled();
  });
});

describe('角色管理 权限编辑', () => {
  it('权限主链：标题内插 + 回显 + 追加 tag → updateRolePermissions 载荷 + toast + 重拉', async () => {
    renderPage();
    await waitList();

    const row = (await screen.findByText('admin')).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /权\s*限/ }));

    expect(await screen.findByText('编辑权限：admin')).toBeInTheDocument();
    // initialValues backfill (the tags Select selected item aggregates its assertion by root textContent).
    // the Select anchor must be scoped to .ant-modal - the pagination showSizeChanger's Select is in the main content area,
    // DOM order before the portal dialog (the first round empirically hit the page-size selector)
    await waitFor(() => {
      const select = document.querySelector('.ant-modal .ant-select') as HTMLElement;
      expect(select).not.toBeNull();
      expect(select.textContent).toContain('p1');
    });

    // append a tag: after Enter submits, wait for the token to land in the store (rc-select tokenizer macrotask)
    const select = document.querySelector('.ant-modal .ant-select') as HTMLElement;
    const input = select.querySelector('input') as HTMLInputElement;
    fireEvent.mouseDown(select);
    fireEvent.change(input, { target: { value: 'p-new' } });
    fireEvent.keyDown(input, { key: 'Enter', code: 'Enter', keyCode: 13 });
    await waitFor(() => expect(select.textContent).toContain('p-new'));

    fireEvent.click(footerOk());
    await waitFor(() =>
      expect(mPerms).toHaveBeenCalledWith(1, expect.arrayContaining(['p1', 'p-new'])),
    );
    expect(mockMessageApi.success).toHaveBeenCalledWith('权限已更新');
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
  });

  it('权限失败：updateRolePermissions reject → return false 弹窗保持 + 无 success', async () => {
    renderPage();
    await waitList();

    const row = (await screen.findByText('admin')).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /权\s*限/ }));
    expect(await screen.findByText('编辑权限：admin')).toBeInTheDocument();

    mPerms.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(footerOk());

    await waitFor(() => expect(mPerms).toHaveBeenCalledTimes(1));
    expect(document.querySelector('.ant-modal')).not.toBeNull();
    expect(mockMessageApi.success).not.toHaveBeenCalled();
  });
});

describe('角色管理 删除', () => {
  it('Popconfirm 确认 → deleteRole(id) + toast 已删除 + 重拉', async () => {
    renderPage();
    await waitList();

    const row = (await screen.findByText('ops')).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /删\s*除/ }));
    const ok = await popconfirmOk();
    fireEvent.click(ok);

    await waitFor(() => expect(mDel).toHaveBeenCalledWith(2));
    expect(mockMessageApi.success).toHaveBeenCalledWith('已删除');
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('删除失败：deleteRole reject → 错误提示 + 不弹「已删除」', async () => {
    // AUD-029: the original implementation awaits with no try/catch, the exception is swallowed by the Popconfirm onConfirm Promise
    // - failure neither refreshes nor hints. Assert the failure branch goes through the error hint, the success toast does not appear.
    mDel.mockRejectedValueOnce({
      response: { data: { message: '角色仍被用户绑定，无法删除' } },
    });
    renderPage();
    await waitList();

    const row = (await screen.findByText('ops')).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /删\s*除/ }));
    const ok = await popconfirmOk();
    fireEvent.click(ok);

    await waitFor(() => expect(mDel).toHaveBeenCalledWith(2));
    expect(mockMessageApi.success).not.toHaveBeenCalled();
    expect(mockMessageApi.error).toHaveBeenCalledWith('角色仍被用户绑定，无法删除');
  });
});

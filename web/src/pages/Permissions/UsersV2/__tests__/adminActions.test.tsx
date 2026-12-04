/**
 * Full unit coverage of the UsersV2 admin actions (worktree coverage gap fill)
 *
 * Action surface beyond index.test.tsx (inline disable/unseal, bootstrap
 * protection) and createForm.test.tsx (#20 create/edit form):
 * 1. Set-password modal: submits resetAdminPassword(id, password); the modal stays open on failure;
 * 2. Delete: Popconfirm confirm then deleteAdmin + refresh;
 * 3. Game assignment modal: openScope prefetch (getAdminGames/listGameEnvs), switching
 *    games, controlled env state on submit, merged write-back via updateAdminGames, no-game warning, prefetch failure silent;
 * 4. Pagination onChange triggers refresh(page, pageSize);
 * 5. Operation-log / login-log window.open entries;
 * 6. #19 role dropdown description sub-line rendering (including the no-description role branch);
 * 7. Create submit failure: silent catch, the modal stays open.
 * 8. Coverage fill round: empty refresh response, openScope/onChange empty and
 *    failure branches, edit disabled, gameName fallback, the no-role user row cells, submitScope failure.
 *
 * ModalForm is replicated by an antd Form stand-in honoring the open/onFinish contract (same pattern as createForm.test.tsx).
 */
import React from 'react';
import { App as AntdApp, ConfigProvider, Form } from 'antd';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import UsersV2Page from '../index';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@/services/api/permissions', () => ({
  // Constants get factory-mocked along with the module: the status constants the page imports must be kept faithful here
  ADMIN_STATUS_DISABLED: 0,
  ADMIN_STATUS_ACTIVE: 1,
  ADMIN_STATUS_UNCHANGED: -1,
  listAdmins: jest.fn(),
  listRoles: jest.fn(),
  createAdmin: jest.fn(),
  updateAdmin: jest.fn(),
  deleteAdmin: jest.fn(),
  resetAdminPassword: jest.fn(),
  getAdminGames: jest.fn(),
  updateAdminGames: jest.fn(),
}));
jest.mock('@/services/api/games', () => ({ listGamesMeta: jest.fn() }));
jest.mock('@/services/api/envs', () => ({ listGameEnvs: jest.fn() }));
jest.mock('@/utils/antdApp', () => ({ getMessage: () => mockMessageApi }));
jest.mock('@umijs/max', () => ({
  __esModule: true,
  FormattedMessage: ({ defaultMessage }: { id: string; defaultMessage?: string }) => (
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
// ModalForm replicated by an antd Form stand-in: mounts only when open, calls onOpenChange(false) only when onFinish succeeds
jest.mock('@ant-design/pro-components', () => ({
  __esModule: true,
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  ModalForm: ({
    open,
    children,
    onFinish,
    onOpenChange,
    initialValues,
  }: {
    open: boolean;
    children?: React.ReactNode;
    onFinish?: (values: Record<string, unknown>) => Promise<boolean | void> | boolean | void;
    onOpenChange?: (value: boolean) => void;
    initialValues?: Record<string, unknown>;
  }) => {
    if (!open) return null;
    return (
      <Form
        layout="vertical"
        initialValues={initialValues}
        onFinish={async (values: Record<string, unknown>) => {
          const ok = onFinish ? await onFinish(values) : true;
          if (ok) onOpenChange?.(false);
        }}
      >
        {children}
        <button type="submit" data-testid="modal-form-submit">
          提交
        </button>
      </Form>
    );
  },
}));

const mockMessageApi = { error: jest.fn(), success: jest.fn(), warning: jest.fn() };

const {
  listAdmins,
  listRoles,
  createAdmin,
  updateAdmin,
  deleteAdmin,
  resetAdminPassword,
  getAdminGames,
  updateAdminGames,
} = jest.requireMock('@/services/api/permissions') as {
  listAdmins: jest.Mock;
  listRoles: jest.Mock;
  createAdmin: jest.Mock;
  updateAdmin: jest.Mock;
  deleteAdmin: jest.Mock;
  resetAdminPassword: jest.Mock;
  getAdminGames: jest.Mock;
  updateAdminGames: jest.Mock;
};
const { listGamesMeta } = jest.requireMock('@/services/api/games') as { listGamesMeta: jest.Mock };
const { listGameEnvs } = jest.requireMock('@/services/api/envs') as { listGameEnvs: jest.Mock };

const USERS = [
  {
    id: 1,
    username: 'admin',
    nickname: 'Administrator',
    roles: ['admin'],
    status: 1,
    bootstrap: true,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  },
  {
    id: 2,
    username: 'ops1',
    nickname: 'Ops',
    roles: ['ops'],
    status: 1,
    bootstrap: false,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  },
  // No roles key: the vehicle for the roles column's `(arr || [])` fallback and the edit initialValues fallback branch
  {
    id: 9,
    username: 'noroles',
    nickname: 'NoRoles',
    status: 1,
    bootstrap: false,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  },
];

const ROLES = [
  { id: 1, name: 'admin', description: '平台管理员' },
  { id: 2, name: 'ops', description: '运营执行' },
  { id: 3, name: 'viewer' },
];

const GAMES = {
  games: [
    { id: 5, displayName: '演示游戏 A', name: 'demo-a' },
    { id: 6, displayName: '演示游戏 B', name: 'demo-b' },
  ],
};

const ADMIN_GAMES = {
  games: [
    { gameId: '5', gameName: '演示游戏 A', envs: ['prod'] },
    { gameId: '6', gameName: '演示游戏 B', envs: ['stage'] },
  ],
};

/** Grab a control by its form item label (multi-child Form.Item markup injects no control id; #name lookups cannot work) */
const fieldByLabel = (label: string): HTMLElement => {
  const item = Array.from(document.querySelectorAll('.ant-form-item')).find((n) =>
    n.querySelector('label')?.textContent?.includes(label),
  );
  if (!item) throw new Error(`form item ${label} not mounted`);
  const control = item.querySelector('.ant-input, .ant-select, button.ant-switch');
  if (!control) throw new Error(`control for ${label} not mounted`);
  return control as HTMLElement;
};

/** Wait for the modal form to mount (wait on the label; table column headers live outside .ant-form-item and cannot false-match) */
const waitForField = async (label: string) => {
  await waitFor(() => {
    const mounted = Array.from(document.querySelectorAll('.ant-form-item')).some((n) =>
      n.querySelector('label')?.textContent?.includes(label),
    );
    expect(mounted).toBe(true);
  });
};

/** Popconfirm overlay container (antd default English locale: OK / Cancel) */
const clickPopconfirmOk = async (title: string) => {
  await screen.findByText(title);
  const root = Array.from(document.querySelectorAll('.ant-popover')).find((node) =>
    node.textContent?.includes(title),
  );
  if (!root) throw new Error(`popconfirm ${title} not mounted`);
  fireEvent.click(within(root as HTMLElement).getByRole('button', { name: 'OK' }));
};

/** Locate the table row holding the given username */
const findRow = (username: string) => {
  const row = Array.from(document.querySelectorAll('.ant-table-row')).find((r) =>
    r.textContent?.includes(username),
  );
  if (!row) throw new Error(`row for ${username} not found`);
  return row as HTMLElement;
};

const renderPage = () =>
  render(
    <AntdApp>
      <ConfigProvider button={{ autoInsertSpace: false }}>
        <UsersV2Page />
      </ConfigProvider>
    </AntdApp>,
  );

beforeEach(() => {
  jest.clearAllMocks();
  listAdmins.mockResolvedValue({ items: USERS, total: USERS.length, page: 1, pageSize: 10 });
  listRoles.mockResolvedValue({ items: ROLES, total: ROLES.length });
  listGamesMeta.mockResolvedValue(GAMES);
  listGameEnvs.mockImplementation(async (gid: number) =>
    gid === 5 ? { envs: [{ env: 'prod' }, { env: 'stage' }] } : { envs: [{ env: 'stage' }] },
  );
  getAdminGames.mockResolvedValue(ADMIN_GAMES);
  updateAdminGames.mockResolvedValue(undefined);
  deleteAdmin.mockResolvedValue(undefined);
  resetAdminPassword.mockResolvedValue(undefined);
  createAdmin.mockResolvedValue({ id: 9 });
  updateAdmin.mockResolvedValue({ id: 1 });
});

describe('UsersV2 设置密码弹窗', () => {
  it('提交 resetAdminPassword(id, password) 并关闭弹窗', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('设置密码'));
    await waitForField('新密码');
    fireEvent.change(fieldByLabel('新密码'), { target: { value: 'newPass123' } });
    fireEvent.click(screen.getByTestId('modal-form-submit'));

    await waitFor(() => expect(resetAdminPassword).toHaveBeenCalledWith(2, 'newPass123'));
    expect(mockMessageApi.success).toHaveBeenCalledWith('密码已设置');
    // onFinish returning true -> the modal closes (the stand-in unmounts)
    await waitFor(() => expect(screen.queryByTestId('modal-form-submit')).toBeNull());
  });

  it('重置失败：静默 catch，弹窗保持开启', async () => {
    resetAdminPassword.mockRejectedValueOnce(new Error('boom'));
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('设置密码'));
    await waitForField('新密码');
    fireEvent.change(fieldByLabel('新密码'), { target: { value: 'newPass123' } });
    fireEvent.click(screen.getByTestId('modal-form-submit'));

    await waitFor(() => expect(resetAdminPassword).toHaveBeenCalledTimes(1));
    expect(mockMessageApi.success).not.toHaveBeenCalled();
    // onFinish returning false -> the modal stays
    expect(screen.getByTestId('modal-form-submit')).toBeInTheDocument();
  });
});

describe('UsersV2 删除用户', () => {
  it('Popconfirm 确认后 deleteAdmin 并刷新列表', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('删除'));
    await clickPopconfirmOk('确定删除该用户？');

    await waitFor(() => expect(deleteAdmin).toHaveBeenCalledWith(2));
    expect(mockMessageApi.success).toHaveBeenCalledWith('已删除');
    await waitFor(() => expect(listAdmins.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it('删除失败时不弹「已删除」且展示后端错误消息', async () => {
    // AUD-029: the original implementation awaited without try/catch and the Popconfirm
    // onConfirm Promise swallowed the exception -- a failure neither refreshed nor notified. Assert here that the failure branch shows the error message and the success toast never appears.
    deleteAdmin.mockRejectedValueOnce({
      response: { data: { message: '用户正在使用中，无法删除' } },
    });
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('删除'));
    await clickPopconfirmOk('确定删除该用户？');

    await waitFor(() => expect(deleteAdmin).toHaveBeenCalledWith(2));
    expect(mockMessageApi.success).not.toHaveBeenCalled();
    expect(mockMessageApi.error).toHaveBeenCalledWith('用户正在使用中，无法删除');
  });
});

describe('UsersV2 游戏分配弹窗', () => {
  it('openScope 预取游戏与环境，提交合并写回 updateAdminGames', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    // Prefetch: the current assignments (deciding the initially selected game 5) + that game's env options
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledWith(2));
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    // Merged write-back: replaces the gameId=5 assignment (controlled envSel=['prod'] comes from the prefetch)
    expect(updateAdminGames).toHaveBeenCalledWith(2, [
      { gameId: '6', gameName: '演示游戏 B', envs: ['stage'] },
      { gameId: '5', gameName: '演示游戏 A', envs: ['prod'] },
    ]);
    expect(mockMessageApi.success).toHaveBeenCalledWith('已保存');
    await waitFor(() => expect(screen.queryByTestId('modal-form-submit')).toBeNull());
  });

  it('切换游戏：重拉环境选项与该游戏已分配环境', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.mouseDown(fieldByLabel('选择游戏'));
    fireEvent.click(await screen.findByText('演示游戏 B'));
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(6));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    // Switch to game 6: the controlled envSel comes from getAdminGames' gameId=6 ['stage']
    expect(updateAdminGames).toHaveBeenCalledWith(
      2,
      expect.arrayContaining([expect.objectContaining({ gameId: '6', envs: ['stage'] })]),
    );
  });

  it('环境多选走受控 state：勾选后随提交写回', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('环境范围');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.mouseDown(fieldByLabel('环境范围'));
    // The multi-select renders both a11y role=option nodes and option-content; scope to the content node
    const stageOption = await screen.findByText('stage', {
      selector: '.ant-select-item-option-content',
    });
    fireEvent.click(stageOption);
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    expect(updateAdminGames).toHaveBeenCalledWith(
      2,
      expect.arrayContaining([expect.objectContaining({ gameId: '5', envs: ['stage'] })]),
    );
  });

  it('无任何游戏：提交告警「请选择游戏」，不写回', async () => {
    listGamesMeta.mockResolvedValue({ games: [] });
    getAdminGames.mockResolvedValue({ games: [] });
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledWith(2));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(mockMessageApi.warning).toHaveBeenCalledWith('请选择游戏'));
    expect(updateAdminGames).not.toHaveBeenCalled();
    expect(screen.getByTestId('modal-form-submit')).toBeInTheDocument();
  });

  it('预取失败（getAdminGames 拒绝）：静默，提交同样走告警分支', async () => {
    getAdminGames.mockRejectedValueOnce(new Error('boom'));
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(mockMessageApi.warning).toHaveBeenCalledWith('请选择游戏'));
    expect(updateAdminGames).not.toHaveBeenCalled();
  });
});

describe('UsersV2 表格行为', () => {
  it('分页 onChange 触发 refresh(page, pageSize)', async () => {
    listAdmins.mockResolvedValue({ items: USERS, total: 11, page: 1, pageSize: 10 });
    renderPage();
    await screen.findByText('Administrator');

    const page2 = document.querySelector('.ant-pagination-item-2');
    expect(page2).not.toBeNull();
    fireEvent.click(page2 as Element);

    await waitFor(() => expect(listAdmins).toHaveBeenCalledWith({ page: 2, pageSize: 10 }));
  });

  it('操作日志/登录日志按钮带 actor 跳转新窗口', async () => {
    const openSpy = jest.spyOn(window, 'open').mockImplementation(() => null);
    renderPage();
    await screen.findByText('Administrator');

    const row = findRow('ops1');
    fireEvent.click(within(row).getByText('操作日志'));
    expect(openSpy).toHaveBeenCalledWith('/admin/operation-logs?actor=ops1', '_blank');
    fireEvent.click(within(row).getByText('登录日志'));
    expect(openSpy).toHaveBeenCalledWith('/admin/login-logs?actor=ops1', '_blank');
    openSpy.mockRestore();
  });
});

describe('UsersV2 角色下拉说明副行（OPEN-ISSUES #19）', () => {
  it('有说明的角色渲染副行，无说明的角色不渲染', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(screen.getByRole('button', { name: '新增用户' }));
    await waitForField('用户名');

    fireEvent.mouseDown(fieldByLabel('角色'));
    await screen.findByText('平台管理员');
    // With a description: the sub-line is visible; without one (viewer): only the role name itself
    expect(screen.getByText('平台管理员')).toBeInTheDocument();
    expect(screen.getByText('运营执行')).toBeInTheDocument();
    expect(screen.getByText('viewer')).toBeInTheDocument();
  });
});

describe('UsersV2 新增失败静默', () => {
  it('createAdmin 拒绝：catch 静默，弹窗保持开启', async () => {
    createAdmin.mockRejectedValueOnce(new Error('boom'));
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(screen.getByRole('button', { name: '新增用户' }));
    await waitForField('用户名');
    fireEvent.change(fieldByLabel('用户名'), { target: { value: 'newbie' } });
    fireEvent.change(fieldByLabel('初始密码'), { target: { value: 'initPass123' } });
    fireEvent.click(screen.getByTestId('modal-form-submit'));

    await waitFor(() => expect(createAdmin).toHaveBeenCalledTimes(1));
    expect(mockMessageApi.success).not.toHaveBeenCalled();
    expect(screen.getByTestId('modal-form-submit')).toBeInTheDocument();
  });
});

/**
 * Coverage fill round (residual branches)
 *
 * Unreachable branches registered as-is (no cases constructed; reasons below):
 * - openScope's inner setEnvSel([]) catch: the L120 `.map` already proves cur.games
 *   is an array (a truthy non-array would throw at 120 first and take the outer catch), and `.find` on an array never throws;
 * - the create form's `username ?? ''` / `password ?? ''`: required rules guarantee
 *   non-empty before onFinish (the code comment says the same: required rules guarantee runtime presence);
 * - `passwordExpiresDays ?? 0`: create initialValues is always 0, the left side always wins;
 * - submitPwd/submitScope `!editing` guards: the two modals open only via openPwd/openScope,
 *   both of which setEditing first, so editing is always set while a modal is open;
 * - the game dropdown `(games || [])`: refresh's `setGames(g.games || [])` already normalizes to an array;
 * - the env multi-select `arr || []`: antd multi-select onChange always passes an array;
 * - `envs: envSel || []`: envSel starts as useState([]) and is only updated by setEnvSel(array);
 *   an empty array is truthy in JS, so the right `|| []` side never wins.
 */
describe('UsersV2 分支补齐：加载与弹窗预取', () => {
  it('refresh 空响应（items/total/roles/games 缺省）不崩，空表渲染', async () => {
    listAdmins.mockResolvedValue({});
    listRoles.mockResolvedValue({});
    listGamesMeta.mockResolvedValue({});
    renderPage();

    // With total=0 antd renders no pagination bar; the empty state uses the Empty placeholder (title and description share the same text; scope to the description node)
    await screen.findByText('No data', { selector: '.ant-empty-description' });
    expect(screen.queryByText('Administrator')).toBeNull();
    expect(mockMessageApi.error).not.toHaveBeenCalled();
  });

  it('管理员无任何游戏分配：回退首个 meta 游戏，envs 空数组写回', async () => {
    getAdminGames.mockResolvedValue({ games: undefined });
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    // matchedGame miss -> ?? fallbackId (games[0].id=5); assignedGame miss -> envs []
    expect(updateAdminGames).toHaveBeenCalledWith(2, [
      { gameId: '5', gameName: '演示游戏 A', envs: [] },
    ]);
  });

  it('openScope 环境响应缺 envs 键：环境选项走兜底列表', async () => {
    listGameEnvs.mockResolvedValueOnce({ envs: undefined });
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('环境范围');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.mouseDown(fieldByLabel('环境范围'));
    expect(await screen.findByText('dev')).toBeInTheDocument();
  });

  it('openScope 环境预取拒绝：静默置空，环境选项走兜底列表', async () => {
    listGameEnvs.mockRejectedValueOnce(new Error('boom'));
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('环境范围');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.mouseDown(fieldByLabel('环境范围'));
    expect(await screen.findByText('dev')).toBeInTheDocument();
  });
});

describe('UsersV2 分支补齐：切换游戏与提交失败', () => {
  it('切换游戏后环境选项拉取拒绝：静默置空，envs 空数组写回', async () => {
    listGameEnvs
      .mockResolvedValueOnce({ envs: [{ env: 'prod' }, { env: 'stage' }] })
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValue({ envs: [] });
    getAdminGames.mockResolvedValueOnce(ADMIN_GAMES).mockResolvedValue({ games: undefined });
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.mouseDown(fieldByLabel('选择游戏'));
    fireEvent.click(await screen.findByText('演示游戏 B'));
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(6));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    // Switch to 6: env options fetch fails -> envSel falls back to [] (same-shape fallback as an assignedGame miss)
    expect(updateAdminGames).toHaveBeenCalledWith(
      2,
      expect.arrayContaining([expect.objectContaining({ gameId: '6', envs: [] })]),
    );
  });

  it('切换游戏后已分配环境读取拒绝：envSel 兜底空数组写回（响应缺 games 键）', async () => {
    listGameEnvs
      .mockResolvedValueOnce({ envs: [{ env: 'prod' }, { env: 'stage' }] })
      .mockResolvedValueOnce({ envs: undefined })
      .mockResolvedValue({ envs: [] });
    getAdminGames
      .mockResolvedValueOnce(ADMIN_GAMES)
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValue(ADMIN_GAMES);
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(listGameEnvs).toHaveBeenCalledWith(5));

    fireEvent.mouseDown(fieldByLabel('选择游戏'));
    fireEvent.click(await screen.findByText('演示游戏 B'));
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledTimes(2));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    expect(updateAdminGames).toHaveBeenCalledWith(
      2,
      expect.arrayContaining([expect.objectContaining({ gameId: '6', envs: [] })]),
    );
  });

  it('写回 updateAdminGames 拒绝：静默 catch，弹窗保持开启', async () => {
    updateAdminGames.mockRejectedValueOnce(new Error('boom'));
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledWith(2));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    expect(mockMessageApi.success).not.toHaveBeenCalled();
    expect(screen.getByTestId('modal-form-submit')).toBeInTheDocument();
  });
});

describe('UsersV2 分支补齐：表单与列渲染', () => {
  it('编辑表单关闭「启用」：提交 status=DISABLED', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('编辑'));
    await waitForField('显示名');

    const activeSwitch = fieldByLabel('启用');
    expect(activeSwitch.getAttribute('aria-checked')).toBe('true');
    fireEvent.click(activeSwitch);
    expect(activeSwitch.getAttribute('aria-checked')).toBe('false');

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdmin).toHaveBeenCalledTimes(1));
    expect(updateAdmin).toHaveBeenCalledWith(2, expect.objectContaining({ status: 0 }));
  });

  it('无 roles 键用户：角色列不崩，编辑提交 roles 空数组', async () => {
    renderPage();
    expect(await screen.findByText('NoRoles')).toBeInTheDocument();

    fireEvent.click(within(findRow('noroles')).getByText('编辑'));
    await waitForField('显示名');
    fireEvent.click(screen.getByTestId('modal-form-submit'));

    await waitFor(() => expect(updateAdmin).toHaveBeenCalledWith(9, expect.anything()));
    expect(updateAdmin).toHaveBeenCalledWith(9, expect.objectContaining({ roles: [] }));
  });

  it('meta 游戏无 displayName：选项名走 name 回退，gameName 回退 gid 字符串', async () => {
    listGamesMeta.mockResolvedValue({ games: [{ id: 5, name: 'demo-a' }] });
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('游戏分配'));
    await waitForField('选择游戏');
    await waitFor(() => expect(getAdminGames).toHaveBeenCalledWith(2));

    fireEvent.click(screen.getByTestId('modal-form-submit'));
    await waitFor(() => expect(updateAdminGames).toHaveBeenCalledTimes(1));
    // games.find(...)?.displayName miss -> String(gid)='5' (the option label falls back to name 'demo-a')
    expect(updateAdminGames).toHaveBeenCalledWith(
      2,
      expect.arrayContaining([expect.objectContaining({ gameId: '5', gameName: '5' })]),
    );
  });
});

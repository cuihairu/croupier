/*
 * The Permissions/UsersV2 user-management page BUG-028
 * regression test.
 *
 * 1. The bootstrap account row (declared in admins.json,
 *    bootstrap=true) renders no "delete" entry and carries the
 *    "bootstrap" badge; ordinary account rows keep their delete
 *    entry unchanged;
 * 2. The "disable" / "unban" row actions submit
 *    updateAdmin(id, {status: 0|1}) respectively (disabling
 *    also revokes issued tokens; after unbanning the account
 *    can log in again).
 *
 * ModalForm is heavy under jsdom and this group does not
 * cover the dialog, so it is stubbed uniformly.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import UsersV2Page from '../index';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/permissions', () => ({
  // constants are mocked along with the module by the factory: the status constants the page imports must stay faithful here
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
// this group covers only in-table row actions; the dialog shell is stubbed (rendering null) to avoid ModalForm side effects
jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  ModalForm: () => null,
}));

const mockMessageApi = { error: jest.fn(), success: jest.fn(), warning: jest.fn() };

const { listAdmins, listRoles, updateAdmin, deleteAdmin } = jest.requireMock(
  '@/services/api/permissions',
) as {
  listAdmins: jest.Mock;
  listRoles: jest.Mock;
  updateAdmin: jest.Mock;
  deleteAdmin: jest.Mock;
};
const { listGamesMeta } = jest.requireMock('@/services/api/games') as {
  listGamesMeta: jest.Mock;
};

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
  {
    id: 3,
    username: 'locked',
    nickname: 'Locked',
    roles: [],
    status: 0,
    bootstrap: false,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  },
];

/** The Popconfirm overlay container (antd's default English locale: OK / Cancel);
 *  the overlay may stay mounted in a hidden state after closing, so no
 *  disappearance assertion is made -- the updateAdmin call is the arbiter */
const clickPopconfirmOk = async (title: string) => {
  await screen.findByText(title);
  const root = Array.from(document.querySelectorAll('.ant-popover')).find((node) =>
    node.textContent?.includes(title),
  );
  if (!root) throw new Error(`popconfirm ${title} not mounted`);
  fireEvent.click(within(root as HTMLElement).getByRole('button', { name: 'OK' }));
};

/** Locate the table row containing the given username */
const findRow = (username: string) => {
  const row = Array.from(document.querySelectorAll('.ant-table-row')).find((r) =>
    r.textContent?.includes(username),
  );
  if (!row) throw new Error(`row for ${username} not found`);
  return row as HTMLElement;
};

const renderPage = () =>
  render(
    <App>
      <ConfigProvider button={{ autoInsertSpace: false }}>
        <UsersV2Page />
      </ConfigProvider>
    </App>,
  );

beforeEach(() => {
  jest.clearAllMocks();
  listAdmins.mockResolvedValue({ items: USERS, total: USERS.length, page: 1, pageSize: 10 });
  listRoles.mockResolvedValue({ items: [], total: 0 });
  listGamesMeta.mockResolvedValue({ games: [] });
  updateAdmin.mockResolvedValue({ id: 0 });
  deleteAdmin.mockResolvedValue(undefined);
});

describe('UsersV2 BUG-028 bootstrap 保护与禁用/解封', () => {
  it('bootstrap 行无「删除」并带「引导」标识，普通行保留删除', async () => {
    renderPage();
    await screen.findByText('Administrator');

    const bootstrapRow = findRow('Administrator');
    expect(within(bootstrapRow).getByText('引导')).toBeInTheDocument();
    expect(within(bootstrapRow).queryByText('删除')).not.toBeInTheDocument();

    const plainRow = findRow('ops1');
    expect(within(plainRow).queryByText('引导')).not.toBeInTheDocument();
    expect(within(plainRow).getByText('删除')).toBeInTheDocument();
  });

  it('启用中的账号显示「禁用」，确认后提交 status=0', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('ops1')).getByText('禁用'));
    await clickPopconfirmOk(
      '禁用后该账号将无法登录，已签发的登录凭证立即失效，之后可随时解封。确认禁用？',
    );

    await waitFor(() => expect(updateAdmin).toHaveBeenCalledWith(2, { status: 0 }));
    expect(deleteAdmin).not.toHaveBeenCalled();
  });

  it('已禁用账号显示「解封」，确认后提交 status=1', async () => {
    renderPage();
    await screen.findByText('Administrator');

    fireEvent.click(within(findRow('locked')).getByText('解封'));
    await clickPopconfirmOk('确认解封该账号？解封后可重新登录。');

    await waitFor(() => expect(updateAdmin).toHaveBeenCalledWith(3, { status: 1 }));
  });
});

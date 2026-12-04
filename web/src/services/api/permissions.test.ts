import { request } from '@umijs/max';
import * as api from './permissions';

jest.mock('@umijs/max', () => ({ request: jest.fn() }));

const mockedRequest = request as jest.MockedFunction<typeof request>;

// table-driven request-shape assertions: [name, call, expected URL, expected options (Authorization excluded)]
type Case = {
  name: string;
  call: () => Promise<unknown>;
  url: string;
  options: Record<string, unknown>;
};

const cases: Case[] = [
  {
    name: 'listPermissions',
    call: () => api.listPermissions({ page: 1, resource: 'player' }),
    url: '/api/v1/permissions',
    options: { params: { page: 1, resource: 'player' } },
  },
  {
    name: 'getPermission',
    call: () => api.getPermission('player:read'),
    url: '/api/v1/permissions/player:read',
    options: { method: 'GET' },
  },
  {
    name: 'listAdmins',
    call: () => api.listAdmins({ search: 'op', status: 1 }),
    url: '/api/v1/admin',
    options: { params: { search: 'op', status: 1 } },
  },
  {
    name: 'createAdmin',
    call: () => api.createAdmin({ username: 'u', password: 'p', roles: ['ops'] }),
    url: '/api/v1/admin',
    options: { method: 'POST', data: { username: 'u', password: 'p', roles: ['ops'] } },
  },
  {
    name: 'getAdmin',
    call: () => api.getAdmin(7),
    url: '/api/v1/admin/7',
    options: { method: 'GET' },
  },
  {
    name: 'updateAdmin',
    call: () => api.updateAdmin(7, { status: 0 }),
    url: '/api/v1/admin/7',
    options: { method: 'PUT', data: { status: 0 } },
  },
  {
    name: 'deleteAdmin',
    call: () => api.deleteAdmin(7),
    url: '/api/v1/admin/7',
    options: { method: 'DELETE' },
  },
  {
    name: 'resetAdminPassword',
    call: () => api.resetAdminPassword(7, 'new-pw'),
    url: '/api/v1/admin/7/password-reset',
    options: { method: 'POST', data: { newPassword: 'new-pw' } },
  },
  {
    name: 'listRoles',
    call: () => api.listRoles({ category: 'ops' }),
    url: '/api/v1/roles',
    options: { params: { category: 'ops' } },
  },
  {
    name: 'createRole',
    call: () => api.createRole({ name: 'ops', permissions: ['player:read'] }),
    url: '/api/v1/roles',
    options: { method: 'POST', data: { name: 'ops', permissions: ['player:read'] } },
  },
  {
    name: 'getRole',
    call: () => api.getRole(3),
    url: '/api/v1/roles/3',
    options: { method: 'GET' },
  },
  {
    name: 'updateRole',
    call: () => api.updateRole(3, { name: 'ops2' }),
    url: '/api/v1/roles/3',
    options: { method: 'PUT', data: { name: 'ops2' } },
  },
  {
    name: 'deleteRole',
    call: () => api.deleteRole(3),
    url: '/api/v1/roles/3',
    options: { method: 'DELETE' },
  },
  {
    name: 'updateRolePermissions',
    call: () => api.updateRolePermissions(3, ['player:read']),
    url: '/api/v1/roles/3/permissions',
    options: { method: 'PUT', data: { permissions: ['player:read'] } },
  },
  {
    name: 'getAdminGames',
    call: () => api.getAdminGames(7),
    url: '/api/v1/admin/7/games',
    options: { method: 'GET' },
  },
  {
    name: 'updateAdminGames',
    call: () => api.updateAdminGames(7, [{ gameId: 'demo', envs: ['dev'] }]),
    url: '/api/v1/admin/7/games',
    options: { method: 'PUT', data: { games: [{ gameId: 'demo', envs: ['dev'] }] } },
  },
];

describe('permissions & role/admin API adapters', () => {
  beforeEach(() => {
    mockedRequest.mockReset().mockResolvedValue(undefined);
  });

  // Authorization is injected uniformly by the requestErrorConfig request interceptor (including the omission when
  // there is no token); the adapter layer only owns the URL/method/param shape -- no hand-written token/headers.
  it.each(cases)('$name hits the right URL, method and payload', async ({ call, url, options }) => {
    await call();
    expect(mockedRequest).toHaveBeenCalledTimes(1);
    const [calledUrl, calledOptions] = mockedRequest.mock.calls[0];
    expect(calledUrl).toBe(url);
    expect(calledOptions).toEqual(options);
    expect(calledOptions).not.toHaveProperty('headers');
  });

  it('适配层不注入 Authorization/headers 键（拦截器职责）', async () => {
    await api.listPermissions();
    await api.deleteAdmin(7);

    for (const call of mockedRequest.mock.calls) {
      expect(call[1]).not.toHaveProperty('headers');
    }
  });

  it('passes scope filters to the profile permissions and check endpoints', async () => {
    await api.getUserPermissions({ gameId: 'demo', env: 'prod' });
    expect(mockedRequest).toHaveBeenLastCalledWith('/api/v1/profile/permissions', {
      params: { gameId: 'demo', env: 'prod' },
    });

    await api.checkPermission({ resource: 'player', action: 'read' });
    expect(mockedRequest).toHaveBeenLastCalledWith('/api/v1/auth/check', {
      method: 'POST',
      data: { resource: 'player', action: 'read' },
    });

    await api.batchCheckPermissions([{ resource: 'player', action: 'write' }]);
    expect(mockedRequest).toHaveBeenLastCalledWith('/api/v1/auth/check/batch', {
      method: 'POST',
      data: { checks: [{ resource: 'player', action: 'write' }] },
    });
  });
});

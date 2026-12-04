/**
 * The GamesTab permissions-section regression
 * (docs/BUGS.md BUG-018).
 *
 * Before the fix the backend hardcoded
 * `ProfileGame.Permissions` to `[]string{}`, empty for
 * every user on every game -- the admin's game-access
 * section was therefore always blank, showing neither "all
 * permissions" nor "no permissions". Now:
 *   - accessLevel=full -> a green all-permissions tag;
 *   - accessLevel=none -> a gray no-explicit-permissions
 *     tag + a concrete explanation (never blank);
 *   - real permissions -> one tag each.
 */
import React from 'react';
import { render, screen, within } from '@testing-library/react';
import GamesTab from '../GamesTab';
import type { ProfileGame } from '@/services/api/me';

function renderTab(games: ProfileGame[]) {
  return render(<GamesTab games={games} loading={false} />);
}

const base = { gameId: 'demo', gameName: 'Demo', envs: ['production'] };

describe('GamesTab 权限区', () => {
  it('accessLevel=full：显示绿色「全部权限」而不是空白', () => {
    renderTab([{ ...base, permissions: ['*'], accessLevel: 'full', permissionScope: 'role' }]);
    expect(screen.getByTestId('game-access-full-demo')).toHaveTextContent('全部权限');
    expect(screen.getByTestId('game-perm-demo-*')).toHaveTextContent('全部');
    // the key point: the blank permissions section must not reappear
    expect(
      within(screen.getByTestId('game-permissions-demo')).queryByText('无显式权限'),
    ).toBeNull();
  });

  it('accessLevel=none：明确说明「无显式权限」并给出原因，不得留白', () => {
    renderTab([{ ...base, permissions: [], accessLevel: 'none', permissionScope: 'role' }]);
    expect(screen.getByTestId('game-access-none-demo')).toBeInTheDocument();
    expect(screen.getByTestId('game-permissions-demo')).toHaveTextContent(
      '实际可访问范围由管理员分配的游戏/环境决定',
    );
  });

  it('旧的空 permissions 且无 accessLevel：按 none 处理而不是空白', () => {
    // the compatibility path when the backend is not yet upgraded: a missing field must not render an empty area
    renderTab([{ ...base, permissions: [] }]);
    expect(screen.getByTestId('game-access-none-demo')).toBeInTheDocument();
  });

  it('scoped：逐条列出真实权限 id', () => {
    renderTab([
      {
        ...base,
        permissions: ['user:read', 'pages:write'],
        accessLevel: 'scoped',
        permissionScope: 'role',
      },
    ]);
    expect(screen.getByTestId('game-perm-demo-user:read')).toHaveTextContent('user:read');
    expect(screen.getByTestId('game-perm-demo-pages:write')).toHaveTextContent('pages:write');
    expect(screen.queryByTestId('game-access-full-demo')).toBeNull();
    expect(screen.queryByTestId('game-access-none-demo')).toBeNull();
  });

  it('permissionScope=role 时说明授权维度，避免误解为可按游戏单独授权', () => {
    renderTab([{ ...base, permissions: ['*'], accessLevel: 'full', permissionScope: 'role' }]);
    expect(screen.getByTestId('game-permissions-demo')).toHaveTextContent('权限按角色授予');
  });
});

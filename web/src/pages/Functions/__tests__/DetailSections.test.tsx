/**
 * DetailSections' PermissionsTab:
 * the roles dropdown options must come from the roles API
 * (listRoles); a load failure degrades to free-form tags input.
 * gameId/env are dead fields absent from the backend DTO -- the
 * form must no longer render them (the section 12.7 broken link,
 * see docs/architecture/game-environment-scope.md).
 */
import React from 'react';
import { render, screen, fireEvent, waitFor, configure } from '@testing-library/react';
import { Form } from 'antd';
import { PermissionsTab } from '../DetailSections';
import { listRoles } from '@/services/api/permissions';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

jest.mock('@/services/api/permissions', () => ({
  listRoles: jest.fn(),
}));
const mockListRoles = jest.mocked(listRoles);

function Harness() {
  const [form] = Form.useForm();
  React.useEffect(() => {
    // same as useFunctionDetailPage: after load at least one default rule row is fed in
    form.setFieldsValue({ items: [{ resource: 'function', actions: ['invoke'], roles: [] }] });
  }, [form]);
  return (
    <PermissionsTab
      functionId="inventory.consume"
      permError=""
      permLoading={false}
      permSaving={false}
      permForm={form}
      onSave={jest.fn().mockResolvedValue(undefined)}
    />
  );
}

describe('PermissionsTab', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('roles 下拉从角色 API 拉取选项', async () => {
    mockListRoles.mockResolvedValue({
      items: [
        { id: 1, name: 'ops' } as { id: number; name: string },
        { id: 2, name: 'game-master' } as { id: number; name: string },
      ],
      total: 2,
      page: 1,
      pageSize: 200,
    });
    render(<Harness />);
    await waitFor(() => expect(mockListRoles).toHaveBeenCalledWith({ pageSize: 200 }));

    // roles is the form's last Select (actions come first); the role options should appear when expanded
    const combos = await screen.findAllByRole('combobox');
    expect(combos.length).toBe(2); // actions + roles
    const rolesRoot = combos[combos.length - 1].closest('.ant-select') as HTMLElement;
    expect(rolesRoot).not.toBeNull();
    fireEvent.mouseDown(rolesRoot);
    fireEvent.click(rolesRoot);
    // antd v6's option is a two-layer node (role=option outer + content inner); use AllByText
    const opts = await screen.findAllByText('game-master');
    expect(opts.length).toBeGreaterThan(0);
  });

  it('角色 API 失败时降级：不渲染 gameId/env 死字段，权限表单仍可用', async () => {
    mockListRoles.mockRejectedValue(new Error('boom'));
    render(<Harness />);
    await waitFor(() => expect(mockListRoles).toHaveBeenCalled());
    // the broken-link fields are removed: the gameId / env inputs should no longer appear
    expect(screen.queryByText('gameId')).not.toBeInTheDocument();
    expect(screen.queryByText('env')).not.toBeInTheDocument();
    // the save button still exists (the form is usable)
    expect(await screen.findByText('保存权限')).toBeInTheDocument();
  });
});

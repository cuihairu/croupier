/** C1: game-ops template player-workbench CRUD fixture-level end-to-end
 * acceptance.
 *
 * Without touching the PageRenderer main chain, this drives
 * ResourcePageRenderer directly with the player-manage entry (a PageSpec
 * constant) of the gameOpsTemplates registry, paired with an independent
 * gameOpsDemo in-memory fixture, walking the real render-interaction chain:
 * list query -> detail -> create -> edit -> delete confirm -> refresh on
 * success.
 *
 * Also asserts the explicit missing-capability notice: the player template
 * has full CRUD roles, while the other templates' gaps are exposed
 * explicitly by missingTemplateCrudRoles (visible in the template list and
 * before adoption) instead of judging usability by the tree having no
 * nodes.
 *
 * @module components/PageRenderer/templates/gameOpsCrudFixture
 */

import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { App } from 'antd';
import ResourcePageRenderer from '@/components/PageRenderer/ResourcePageRenderer';
import {
  gameOpsTemplateCrudRoles,
  gameOpsTemplates,
  missingTemplateCrudRoles,
} from './gameOpsTemplates';
import { createPlayerManageDemoExecute } from './playerManage';
import { createOrderReviewDemoExecute } from './orderReview';
import { createGameOpsDemoStore } from './gameOpsDemoData';
import type { PageExecuteFn } from '@/types/dashboard';

jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: () => null,
}));

jest.mock('@/components/SchemaFormRenderer', () => {
  const formMockState = { validate: true, values: {} as Record<string, unknown> };
  const Stub = React.forwardRef<unknown, Record<string, unknown>>((_props, ref) => {
    React.useImperativeHandle(ref, () => ({
      validate: () => formMockState.validate,
      getValues: () => formMockState.values,
      getSubmitValues: () => formMockState.values,
    }));
    return <div data-testid="schema-form-stub" />;
  });
  Stub.displayName = 'SchemaFormRendererStub';
  return { __esModule: true, default: Stub, formMockState };
});

jest.mock('@ant-design/pro-components', () => {
  const ProTableStub = ({
    request,
    columns,
    rowKey,
    actionRef,
    toolBarRender,
    headerTitle,
    pagination,
  }: {
    request?: (params: Record<string, unknown>) => Promise<{ data: unknown[]; total: number }>;
    columns?: Array<{
      key?: string;
      dataIndex?: string;
      render?: (dom: unknown, record: Record<string, unknown>) => React.ReactNode;
    }>;
    rowKey?: (record: Record<string, unknown>) => string;
    actionRef?: React.MutableRefObject<{ reload?: () => void } | null>;
    toolBarRender?: () => React.ReactNode[];
    headerTitle?: React.ReactNode;
    pagination?:
      false | { showTotal?: (total: number) => React.ReactNode; defaultPageSize?: number };
  }) => {
    const [rows, setRows] = React.useState<Record<string, unknown>[]>([]);
    const reload = React.useCallback(() => {
      void request?.({}).then((r) => setRows(r.data as Record<string, unknown>[]));
    }, [request]);
    React.useEffect(() => {
      void reload();
    }, [reload]);
    React.useEffect(() => {
      if (actionRef) actionRef.current = { reload };
    }, [actionRef, reload]);
    return (
      <div>
        <div data-testid="protable-title">{headerTitle}</div>
        <div>{toolBarRender?.()}</div>
        <div data-testid="rows-loaded" data-count={String(rows.length)} />
        {pagination ? (
          <div data-testid="pagination-bar">{pagination.showTotal?.(rows.length)}</div>
        ) : null}
        <table>
          <tbody>
            {rows.map((row) => (
              <tr key={rowKey?.(row) ?? 'row'}>
                {columns?.map((column) => (
                  <td key={column.key ?? ''}>
                    {column.render
                      ? column.render(null, row)
                      : String(row[column.dataIndex ?? ''] ?? '')}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  };
  const ProDescriptionsStub = ({ children }: { children?: React.ReactNode }) => (
    <div data-testid="prodescriptions">{children}</div>
  );
  (
    ProDescriptionsStub as unknown as {
      Item: React.FC<{ label?: React.ReactNode; children?: React.ReactNode }>;
    }
  ).Item = ({ label, children }) => (
    <div data-testid="prodescriptions-item">
      <span>{label}</span>
      <span>{children}</span>
    </div>
  );
  const PageContainerStub = ({ children }: { children?: React.ReactNode }) => <div>{children}</div>;
  const ProFormShellStub: React.FC<{
    open?: boolean;
    title?: React.ReactNode;
    children?: React.ReactNode;
    onOpenChange?: (open: boolean) => void;
    onFinish?: (values: Record<string, unknown>) => Promise<boolean>;
  }> = ({ open, title, children, onOpenChange, onFinish }) => {
    if (!open) return null;
    return (
      <div data-testid="proform-shell">
        {title}
        {children}
        <button type="button" onClick={() => onOpenChange?.(false)}>
          Cancel
        </button>
        <button type="button" onClick={() => void onFinish?.({})}>
          OK
        </button>
      </div>
    );
  };
  return {
    ProTable: jest.fn(ProTableStub),
    ProDescriptions: ProDescriptionsStub,
    PageContainer: PageContainerStub,
    ModalForm: ProFormShellStub,
    DrawerForm: ProFormShellStub,
  };
});

const { formMockState } = jest.requireMock('@/components/SchemaFormRenderer') as {
  formMockState: { validate: boolean; values: Record<string, unknown> };
};

const playerEntry = gameOpsTemplates.find((entry) => entry.key === 'player-manage');

describe('C1 gameOps 玩家模板 CRUD fixture 端到端', () => {
  beforeEach(() => {
    formMockState.validate = true;
    formMockState.values = {};
  });

  it('列表查询 → 详情 → 新建/编辑 → 删除确认 → 成功刷新', async () => {
    expect(playerEntry).toBeDefined();
    const entry = playerEntry!;
    const resourceSpec = entry.pageSpec.resource;
    expect(resourceSpec).toBeDefined();

    const store = createGameOpsDemoStore();
    const onExecute = jest.fn(createPlayerManageDemoExecute(store));
    render(
      <App>
        <ResourcePageRenderer
          spec={resourceSpec!}
          bindings={entry.pageSpec.bindings}
          onExecute={onExecute as unknown as PageExecuteFn}
        />
      </App>,
    );

    // 1. list query: the default pagination's first page, the fixture's first row visible
    await waitFor(() => expect(screen.getByText('玩家1号')).toBeInTheDocument());
    expect(screen.getByTestId('rows-loaded')).toHaveAttribute('data-count', '10');
    expect(onExecute).toHaveBeenCalledWith('list', { form: {} });

    // 2. detail: click view -> the drawer pulls the same fixture row
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() => expect(screen.getByText('详情')).toBeInTheDocument());
    expect(screen.getByTestId('prodescriptions')).toBeInTheDocument();
    expect(screen.getAllByText('玩家 ID').length).toBeGreaterThan(0);
    await waitFor(() => expect(screen.getAllByText('玩家1号').length).toBeGreaterThanOrEqual(2));
    expect(onExecute.mock.calls.filter(([id]) => id === 'detail')).toHaveLength(1);
    expect(onExecute).toHaveBeenCalledWith('detail', {
      row: expect.objectContaining({ id: '20001' }),
    });

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));

    // 3. create: the toolbar entry -> form submit -> success -> the table refreshes with the new row
    fireEvent.click(screen.getByRole('button', { name: /新\s*建/ }));
    await waitFor(() => expect(screen.getByTestId('proform-shell')).toBeInTheDocument());
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    formMockState.values = { nickname: 'fixture-new', level: 7, vip: 2 };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('创建成功')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('create', {
      form: { nickname: 'fixture-new', level: 7, vip: 2 },
    });
    await waitFor(() => expect(screen.getByText('fixture-new')).toBeInTheDocument());

    // 4. edit: the row-action drawer's form submit -> success -> the table refreshes showing the new value.
    // GUX-009 action hierarchy: with more than 4 row entries, edit/ban/delete collapse into the more dropdown,
    // the menu renders to document via a portal; open the dropdown first, then click the menu item.
    fireEvent.click(screen.getAllByTestId('row-action-more')[0]);
    fireEvent.click(await screen.findByRole('menuitem', { name: /编\s*辑/ }));
    await waitFor(() => expect(screen.getByTestId('proform-shell')).toBeInTheDocument());
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    formMockState.values = { nickname: 'fixture-edited', level: 8, vip: 3 };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('更新成功')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('update', {
      form: { nickname: 'fixture-edited', level: 8, vip: 3 },
      row: expect.objectContaining({ id: '20027', nickname: 'fixture-new' }),
    });
    await waitFor(() => expect(screen.getByText('fixture-edited')).toBeInTheDocument());

    // 5. delete: the dropdown menu item triggers a modal confirm (the same deleteAction copy; the confirm
    // semantics are not downgraded) -> confirm -> success -> after the refresh the new row is gone and the original first row is back
    expect(resourceSpec?.deleteAction).toMatchObject({ bindingId: 'delete', risk: 'high' });
    fireEvent.click(screen.getAllByTestId('row-action-more')[0]);
    fireEvent.click(await screen.findByRole('menuitem', { name: /删\s*除/ }));
    // the antd6 confirm popup: the title lands in both the container and the inner span, so getByText double-matches
    await waitFor(() => expect(screen.getAllByText('删除玩家').length).toBeGreaterThan(0));
    expect(screen.getByText('删除后不可恢复，确认删除该玩家？')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /确认删除/ }));
    await waitFor(() => expect(screen.getByText('删除成功')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('delete', {
      row: expect.objectContaining({ id: '20027', nickname: 'fixture-edited' }),
    });
    await waitFor(() => expect(screen.queryByText('fixture-edited')).not.toBeInTheDocument());
    await waitFor(() => expect(screen.getByText('玩家1号')).toBeInTheDocument());

    // 6. refresh on success: initial + create/edit/delete reloads, the list is really re-queried four times
    expect(onExecute.mock.calls.filter(([id]) => id === 'list')).toHaveLength(4);
    // heavy DOM suite: the whole chain exceeds 30s under coverage instrumentation and parallel load; relax the budget against false reds
  }, 90000);

  it('缺 CRUD 角色显式提示：玩家齐备，其余模板缺口可查', () => {
    expect(gameOpsTemplateCrudRoles).toEqual(['create', 'update', 'delete']);
    expect(gameOpsTemplates.map((entry) => missingTemplateCrudRoles(entry))).toEqual([
      [],
      ['delete'],
      ['update', 'delete'],
      ['create', 'update', 'delete'],
      ['update', 'delete'],
    ]);
    for (const entry of gameOpsTemplates) {
      expect(entry.capabilitiesNote['zh-CN'].length).toBeGreaterThan(0);
      expect(entry.capabilitiesNote['en-US'].length).toBeGreaterThan(0);
    }
  });

  it('订单详情用 Drawer+ProDescriptions；补发行操作用 DrawerForm+同一 RJSF', async () => {
    const orderEntry = gameOpsTemplates.find((entry) => entry.key === 'order-review');
    expect(orderEntry).toBeDefined();
    const entry = orderEntry!;
    expect(entry.pageSpec.resource).toBeDefined();
    const store = createGameOpsDemoStore();
    const onExecute = jest.fn(createOrderReviewDemoExecute(store));
    render(
      <App>
        <ResourcePageRenderer
          spec={entry.pageSpec.resource!}
          bindings={entry.pageSpec.bindings}
          onExecute={onExecute as unknown as PageExecuteFn}
        />
      </App>,
    );

    // detail: Drawer + ProDescriptions; the field titles come from the detail template
    await waitFor(() => expect(screen.getAllByText('2026102301').length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() => expect(screen.getByText('详情')).toBeInTheDocument());
    expect(screen.getByTestId('prodescriptions')).toBeInTheDocument();
    expect(screen.getAllByText('订单号').length).toBeGreaterThan(0);
    expect(onExecute).toHaveBeenCalledWith('detail', {
      row: expect.objectContaining({ orderNo: '2026102301' }),
    });
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));

    // the extra publish action: D1 uses a DrawerForm shell whose inside is still an RJSF SchemaForm collecting dynamic params
    fireEvent.click(screen.getAllByRole('button', { name: /补发奖励/ })[0]);
    await waitFor(() => expect(screen.getByTestId('proform-shell')).toBeInTheDocument());
    expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument();
    formMockState.values = { reason: '客诉核实' };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('action.recredit', {
        form: { reason: '客诉核实' },
        row: expect.objectContaining({ orderNo: '2026102301' }),
      }),
    );
  }, 90000);
});

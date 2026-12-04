/** PropsPanel editor bucketing and VarNameInput coverage:
 * the staticSchema bucket (ConstantFieldsEditor rendering + changes landing
 * in the patch), the condition bucket (ConditionEditor rendering),
 * VarNameInput (the legacy-key hint / legal renames going through
 * onRenameVariable / the no-callback fallback to onPatch / format and
 * conflict errors not submitting / unchanged empty strings not submitting /
 * Enter submitting), and ParamMappingEditor changes landing in the patch. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import PropsPanel from '../PropsPanel';
import { registerBuiltinComponents } from '../components/builtin';
import type { PageNode } from '../model';
import type { FunctionDescriptor } from '@/services/api/functions';

// the heavy DOM suite (PropsPanel rendering all editors) hits the default 5s case budget under full parallel load
// (always green in isolation); relaxed the same way as heavy suites like Ops/Jobs and Tickets/Detail
jest.setTimeout(20000);

beforeAll(() => registerBuiltinComponents());

const banFn: FunctionDescriptor = {
  id: 'player.ban',
  operation: 'update',
  resource: 'player',
  inputSchema: {
    type: 'object',
    properties: { playerId: { type: 'string' } },
    required: ['playerId'],
  },
};

const STATIC_SCHEMA = JSON.stringify({
  type: 'object',
  properties: { env: { type: 'string', title: '环境', enum: ['prod'] } },
});

interface PanelOpts {
  nodes?: PageNode[];
  fns?: FunctionDescriptor[];
  onPatch?: jest.Mock;
  onRenameVariable?: (name: string) => void;
  onOpenBinding?: (fn: FunctionDescriptor) => void;
}

function renderPanel(node: PageNode, opts: PanelOpts = {}) {
  const { nodes = [node], fns = [], onPatch = jest.fn(), onRenameVariable, onOpenBinding } = opts;
  const fnById = new Map(fns.map((f) => [f.id, f]));
  render(
    <App>
      <PropsPanel
        node={node}
        nodes={nodes}
        allFns={fns}
        fnById={fnById}
        onPatch={onPatch}
        onDelete={jest.fn()}
        onRenameVariable={onRenameVariable}
        onOpenBinding={onOpenBinding}
      />
    </App>,
  );
  return { onPatch };
}

describe('PropsPanel 空态', () => {
  it('无选中节点：空态提示（点击画布组件进行配置）', () => {
    render(
      <App>
        <PropsPanel
          node={undefined}
          nodes={[]}
          allFns={[]}
          fnById={new Map()}
          onPatch={jest.fn()}
          onDelete={jest.fn()}
        />
      </App>,
    );
    expect(screen.getByText('点击画布组件进行配置')).toBeInTheDocument();
  });
});

describe('PropsPanel staticSchema / condition 分桶', () => {
  const staticFormNode: PageNode = {
    id: 'sf-1',
    type: 'staticForm',
    props: { title: '筛选', span: 12, staticSchema: STATIC_SCHEMA },
  };

  it('staticSchema 分桶：ConstantFieldsEditor 渲染，添加常量落 patch', async () => {
    const { onPatch } = renderPanel(staticFormNode);
    // the bucket titles (distinct from the plain title field)
    expect(await screen.findByText('字段定义（JSON Schema）')).toBeInTheDocument();
    expect(await screen.findByDisplayValue('环境')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /添加常量/ }));
    await waitFor(() =>
      expect(
        onPatch.mock.calls.some(
          ([p]) => typeof (p as Record<string, unknown>).staticSchema === 'string',
        ),
      ).toBe(true),
    );
  });

  it('staticSchema prop 非字符串（遗留对象）：JSON 序列化兜底进编辑器', async () => {
    renderPanel({
      ...staticFormNode,
      props: {
        title: '筛选',
        span: 12,
        staticSchema: {
          type: 'object',
          properties: { env: { type: 'string', title: '环境', enum: ['prod'] } },
        } as unknown as string,
      },
    });
    expect(await screen.findByDisplayValue('环境')).toBeInTheDocument();
  });

  it('condition 分桶：ConditionEditor 渲染（显示条件标题）', async () => {
    renderPanel(staticFormNode);
    expect(await screen.findByText(/显示条件（按页面状态显隐本区块）/)).toBeInTheDocument();
  });

  it('condition 分桶：设置初始条件落 patch（visibleWhen）', async () => {
    const { onPatch } = renderPanel(staticFormNode);
    fireEvent.click(await screen.findByRole('button', { name: '+ 设置显示条件' }));
    await waitFor(() =>
      expect(
        onPatch.mock.calls.some(([p]) => 'visibleWhen' in (p as Record<string, unknown>)),
      ).toBe(true),
    );
  });

  it('staticForm 无 staticSchema prop：空对象序列化兜底进编辑器', async () => {
    renderPanel({
      id: 'sf-2',
      type: 'staticForm',
      props: { title: '筛选', span: 12 },
    });
    // the empty-object fallback -> an empty constant list + the add button still usable
    expect(await screen.findByText(/暂无常量/)).toBeInTheDocument();
  });
});

describe('VarNameInput（变量名改名）', () => {
  const fnTableNode = (sectionKey?: string): PageNode => ({
    id: 'tb-1',
    type: 'fnTable',
    props: { functionId: 'player.list', ...(sectionKey ? { sectionKey } : {}) },
  });

  const fnOf = (id: string): FunctionDescriptor => ({ id, operation: 'list', resource: 'player' });
  const fns = [fnOf('player.list'), banFn];

  /** The variable-name input (located by placeholder to avoid colliding with other inputs). */
  const varInput = () => screen.getByPlaceholderText('留空自动分配') as HTMLInputElement;

  it('遗留非 camelCase key：琥珀提示（未编辑态）', async () => {
    renderPanel(fnTableNode('player.list'), { fns });
    expect(await screen.findByText(/旧 key（非 camelCase）/)).toBeInTheDocument();
  });

  it('合法改名：hint 出现，回车提交走 onRenameVariable', async () => {
    const onRenameVariable = jest.fn();
    renderPanel(fnTableNode('playerList'), { fns, onRenameVariable });
    const input = await screen.findByPlaceholderText('留空自动分配');
    fireEvent.change(input, { target: { value: 'newName' } });
    expect(await screen.findByText(/回车确认改名（同步重写引用）/)).toBeInTheDocument();
    fireEvent.keyDown(input, { key: 'Enter' });
    fireEvent.blur(input); // in jsdom a native blur() does not dispatch the focusout React listens for; fire it explicitly
    await waitFor(() => expect(onRenameVariable).toHaveBeenCalledWith('newName'));
  });

  it('无 onRenameVariable 回退：onPatch 直接改 sectionKey', async () => {
    const { onPatch } = renderPanel(fnTableNode('playerList'), { fns });
    const input = await screen.findByPlaceholderText('留空自动分配');
    fireEvent.change(input, { target: { value: 'newName' } });
    fireEvent.blur(input);
    await waitFor(() =>
      expect(onPatch).toHaveBeenCalledWith(expect.objectContaining({ sectionKey: 'newName' })),
    );
  });

  it('格式非法：错误提示 + 不提交', async () => {
    const onRenameVariable = jest.fn();
    const { onPatch } = renderPanel(fnTableNode('playerList'), { fns, onRenameVariable });
    const input = await screen.findByPlaceholderText('留空自动分配');
    fireEvent.change(input, { target: { value: '1abc' } });
    expect(await screen.findByText(/格式：小写字母开头的 camelCase/)).toBeInTheDocument();
    fireEvent.blur(input);
    expect(onRenameVariable).not.toHaveBeenCalled();
    expect(onPatch).not.toHaveBeenCalledWith(expect.objectContaining({ sectionKey: '1abc' }));
  });

  it('与他组件冲突：错误提示 + 不提交', async () => {
    const other: PageNode = {
      id: 'tb-2',
      type: 'fnTable',
      props: { functionId: 'player.list', sectionKey: 'takenName' },
    };
    const onRenameVariable = jest.fn();
    renderPanel(fnTableNode('playerList'), {
      nodes: [fnTableNode('playerList'), other],
      fns,
      onRenameVariable,
    });
    const input = await screen.findByPlaceholderText('留空自动分配');
    fireEvent.change(input, { target: { value: 'takenName' } });
    expect(await screen.findByText(/与其他组件的变量名冲突/)).toBeInTheDocument();
    fireEvent.blur(input);
    expect(onRenameVariable).not.toHaveBeenCalled();
  });

  it('清空/未修改：blur 不提交', async () => {
    const onRenameVariable = jest.fn();
    const { onPatch } = renderPanel(fnTableNode('playerList'), { fns, onRenameVariable });
    const input = await screen.findByPlaceholderText('留空自动分配');
    fireEvent.change(input, { target: { value: '  ' } });
    fireEvent.blur(input);
    fireEvent.change(varInput(), { target: { value: 'playerList' } }); // changing back to the original value = unchanged
    fireEvent.blur(varInput());
    expect(onRenameVariable).not.toHaveBeenCalled();
    expect(onPatch).not.toHaveBeenCalledWith(expect.objectContaining({ sectionKey: '  ' }));
  });
});

describe('动作 Tab 集成（按钮事件 + 行操作）', () => {
  it('选中按钮自动切动作 Tab；选择动作落 patch（onClick）', async () => {
    const node: PageNode = { id: 'btn-1', type: 'button', props: { title: '发邮件' } };
    const { onPatch } = renderPanel(node, { nodes: [node] });
    // buttons auto-activate the actions Tab: the events area is directly visible
    expect(await screen.findByText(/onClick/)).toBeInTheDocument();
    fireEvent.mouseDown(screen.getByText('选择动作'));
    fireEvent.click(await screen.findByText('关闭弹窗'));
    await waitFor(() =>
      expect(onPatch.mock.calls.some(([p]) => 'onClick' in (p as Record<string, unknown>))).toBe(
        true,
      ),
    );
  });

  it('fnTable 行操作添加落 patch（rowActions）', async () => {
    const node: PageNode = {
      id: 'tb-9',
      type: 'fnTable',
      props: { functionId: 'player.list' },
    };
    // adding a row action needs an available modal (the modal containing fnForm)
    const modal: PageNode = {
      id: 'm-1',
      type: 'modal',
      props: { title: '封禁弹窗' },
      children: [{ id: 'ff-in-modal', type: 'fnForm', props: { functionId: 'player.ban' } }],
    };
    const { onPatch } = renderPanel(node, { nodes: [node, modal], fns: [banFn] });
    // only button-type components auto-switch to the actions Tab; fnTable defaults to the config Tab -> switch manually
    fireEvent.click(await screen.findByRole('tab', { name: '动作' }));
    fireEvent.click(await screen.findByRole('button', { name: /添加行操作/ }));
    await waitFor(() =>
      expect(onPatch.mock.calls.some(([p]) => 'rowActions' in (p as Record<string, unknown>))).toBe(
        true,
      ),
    );
  });

  it('事件目标清除按钮：动作置空落 patch（onClick: undefined）', async () => {
    const modal: PageNode = {
      id: 'm-clr',
      type: 'modal',
      props: { title: '封禁弹窗' },
      children: [{ id: 'ff-clr', type: 'fnForm', props: { functionId: 'player.ban' } }],
    };
    const node: PageNode = {
      id: 'btn-clr',
      type: 'button',
      props: { title: '发邮件', onClick: { kind: 'openModal', target: 'm-clr' } },
    };
    const { onPatch } = renderPanel(node, { nodes: [node, modal], fns: [banFn] });
    // the button auto-switches to the actions Tab; locate the actions pane by the event label
    await screen.findByText(/onClick/);
    const pane = screen.getByText(/onClick/).closest('[role="tabpanel"]') as HTMLElement;
    // openModal with a target -> the target dropdown + the adjacent clear button (inside Compact)
    const clearBtn = pane.querySelector('.ant-select + button') as HTMLElement;
    expect(clearBtn).toBeTruthy();
    fireEvent.click(clearBtn);
    await waitFor(() => expect(onPatch).toHaveBeenCalledWith({ onClick: undefined }));
  });

  it('行操作 rowFields：幽灵函数（fnById 未登记）兜底空表，添加映射禁用', async () => {
    const modal: PageNode = {
      id: 'm-raf',
      type: 'modal',
      props: { title: '封禁弹窗' },
      children: [{ id: 'ff-raf', type: 'fnForm', props: { functionId: 'player.ban' } }],
    };
    const node: PageNode = {
      id: 'tb-ghost',
      type: 'fnTable',
      props: {
        functionId: 'ghost.fn',
        rowActions: [{ label: '封禁', targetSection: 'm-raf', params: {}, danger: false }],
      },
    };
    renderPanel(node, { nodes: [node, modal], fns: [banFn] });
    fireEvent.click(await screen.findByRole('tab', { name: '动作' }));
    // an fn miss -> outputSchema undefined -> rowFields=[] (the mapping area renders but has no selectable fields)
    expect(await screen.findByRole('button', { name: '+ 添加映射' })).toBeDisabled();
  });

  it('行操作 rowFields：无 functionId 走条件 falsy 侧兜底空表', async () => {
    const modal: PageNode = {
      id: 'm-raf2',
      type: 'modal',
      props: { title: '封禁弹窗' },
      children: [{ id: 'ff-raf2', type: 'fnForm', props: { functionId: 'player.ban' } }],
    };
    const node: PageNode = {
      id: 'tb-nofn',
      type: 'fnTable',
      props: {
        rowActions: [{ label: '封禁', targetSection: 'm-raf2', params: {}, danger: false }],
      },
    };
    renderPanel(node, { nodes: [node, modal], fns: [banFn] });
    fireEvent.click(await screen.findByRole('tab', { name: '动作' }));
    expect(await screen.findByRole('button', { name: '+ 添加映射' })).toBeDisabled();
  });
});

describe('ParamMappingEditor 集成（参数映射变更落 patch）', () => {
  it('切换参数来源 → onPatch({ inputAssignments })', async () => {
    const node: PageNode = {
      id: 'ff-1',
      type: 'fnForm',
      props: { functionId: 'player.ban' },
    };
    const { onPatch } = renderPanel(node, {
      nodes: [node],
      fns: [banFn],
    });
    // the param-mapping section renders (both the PropsPanel title and the editor hint) + the param name (the required marker)
    await waitFor(() => expect(screen.getAllByText(/参数映射/).length).toBeGreaterThan(0));
    expect(await screen.findByText('playerId *')).toBeInTheDocument();
    // auto -> switching to fixed-value triggers onChange
    fireEvent.mouseDown(screen.getAllByText('自动')[0]);
    const literal = await screen.findByText('固定值');
    fireEvent.click(literal);
    await waitFor(() =>
      expect(
        onPatch.mock.calls.some(([p]) =>
          Array.isArray((p as Record<string, unknown>).inputAssignments),
        ),
      ).toBe(true),
    );
  });
});

describe('unbound 绑定提示（T9）', () => {
  const unboundFn: FunctionDescriptor = {
    id: 'listplayers',
    operation: 'list',
    resource: 'player',
    executionState: 'unbound',
  };
  const node: PageNode = {
    id: 'tb-9',
    type: 'fnTable',
    props: { functionId: 'listplayers' },
  };

  it('unbound 函数：警示 Alert +「去绑定」以该函数描述符回调', async () => {
    const onOpenBinding = jest.fn();
    renderPanel(node, { nodes: [node], fns: [unboundFn], onOpenBinding });
    expect(await screen.findByText('执行器：未绑定')).toBeInTheDocument();
    expect(screen.getByText(/409 executor_unbound/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '去绑定' }));
    expect(onOpenBinding).toHaveBeenCalledWith(unboundFn);
  });

  it('bound 函数：不出现绑定提示', async () => {
    renderPanel(node, {
      nodes: [node],
      fns: [{ ...unboundFn, executionState: undefined }],
    });
    await screen.findByText('配置');
    expect(screen.queryByText('执行器：未绑定')).not.toBeInTheDocument();
  });

  it('未传 onOpenBinding 回调：不渲染提示（无入口场景不空挂 Alert）', async () => {
    renderPanel(node, { nodes: [node], fns: [unboundFn] });
    await screen.findByText('配置');
    expect(screen.queryByText('执行器：未绑定')).not.toBeInTheDocument();
  });
});

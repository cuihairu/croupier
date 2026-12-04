/** RowActionsEditor (the row-action editor) coverage: dialog option construction (a missing title falls back / the functionId passes through), adding/removing/editing row actions, re-picking targetSection resetting params, the danger switch, the add button disabled with a hint when there is no dialog, param mapping (the Select form / the hand-typed rename validation: empty, same name, and colliding names do not take effect, blur and Enter submit, row field value updates, entry deletion, adding a mapping: disabled with no row fields, none added when all are used, an idle field is brought in automatically), contract param extraction (a missing / unregistered functionId falls back to empty). */
import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { App } from 'antd';
import RowActionsEditor from '../RowActionsEditor';
import type { PageNode } from '../model';
import type { FunctionDescriptor } from '@/services/api/functions';

// the ExpressionInput stand-in: a controlled input passing onChange through; it calls the rootsOf probe on mount
// (covering the RowActionsEditor-injected rootsOf={() => []} function path into ParamMapping)
jest.mock('../ExpressionInput', () => {
  // the capital-name convention: react-hooks/rules-of-hooks identifies components by function name
  const MockExpressionInput: React.FC<{
    value?: string;
    onChange: (v: string) => void;
    rootsOf?: (name: string) => string[];
  }> = ({ value, onChange, rootsOf }) => {
    const { useEffect } = require('react') as typeof React;
    useEffect(() => {
      rootsOf?.('__probe__');
    }, [rootsOf]);
    return (
      <input
        type="text"
        data-testid="expr-input"
        value={value ?? ''}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  };
  return { __esModule: true, default: MockExpressionInput };
});

const banFn: FunctionDescriptor = {
  id: 'player.ban',
  operation: 'update',
  resource: 'player',
  inputSchema: {
    type: 'object',
    required: ['playerId'],
    properties: { playerId: { type: 'string' }, reason: { type: 'string' } },
  },
  outputSchema: { type: 'object', properties: { ok: { type: 'boolean' } } },
};

const modalNode = (id: string, title: string | undefined, functionId: string): PageNode => ({
  id,
  type: 'modal',
  props: title === undefined ? {} : { title },
  children: [{ id: `${id}-f`, type: 'fnForm', props: { functionId } }],
});

const nodes = (): PageNode[] => [
  // a dialog hitting fnById + a dialog with no title + a dialog with an empty functionId + a non-modal node
  modalNode('m1', '封禁弹窗', 'player.ban'),
  modalNode('m2', undefined, 'player.ban'),
  modalNode('m3', '空函数', ''),
  { id: 't1', type: 'fnTable', props: {} },
  // a modal with no fnForm child (not in the options)
  { id: 'm4', type: 'modal', props: { title: '坏弹窗' }, children: [] },
  // an fnForm with no functionId key (the undefined side of ?? ''; m3 is an empty string taking the left side)
  {
    id: 'm5',
    type: 'modal',
    props: { title: '缺函数键' },
    children: [{ id: 'm5-f', type: 'fnForm', props: {} }],
  },
];

const fnById = new Map([['player.ban', banFn]]);

interface RenderOptions {
  value?: unknown;
  rowFields?: string[];
}

function renderEditor(options: RenderOptions = {}) {
  const onChange = jest.fn();
  const utils = render(
    <App>
      <RowActionsEditor
        value={options.value}
        nodes={nodes()}
        fnById={fnById}
        rowFields={options.rowFields ?? ['uid', 'nickname']}
        onChange={onChange as never}
      />
    </App>,
  );
  return { onChange, ...utils };
}

describe('行操作编辑主体', () => {
  it('value 非数组与空：无条目，添加按钮可用（有弹窗）', () => {
    const { onChange } = renderEditor({ value: 'not-array' });
    expect(screen.getByRole('button', { name: /添加行操作/ })).toBeEnabled();

    fireEvent.click(screen.getByRole('button', { name: /添加行操作/ }));
    expect(onChange).toHaveBeenCalledWith([
      { label: '', targetSection: '', params: {}, danger: false },
    ]);
  });

  it('弹窗选项：title 缺省回退「弹窗」；含 fnForm 的 modal 才进选项', async () => {
    renderEditor({
      value: [{ label: '封禁', targetSection: '', params: {}, danger: false }],
    });
    fireEvent.mouseDown(screen.getByText('打开弹窗'));
    // m1 has a title; m2 has no title and falls back; m3's empty functionId gives an empty bracket; m4 is absent
    expect(await screen.findByText('封禁弹窗（player.ban）')).toBeInTheDocument();
    expect(screen.getByText('弹窗（player.ban）')).toBeInTheDocument();
    expect(screen.getByText('空函数（）')).toBeInTheDocument();
    expect(screen.queryByText('坏弹窗')).not.toBeInTheDocument();
    // m5: fnForm props have no functionId key -> the functionId ?? '' fallback
    expect(screen.getByText('缺函数键（）')).toBeInTheDocument();
  });

  it('多条行操作编辑非首条：patch map 的其余条目原样保位', () => {
    const first = { label: '甲', targetSection: 'm1', params: {}, danger: false };
    const second = { label: '乙', targetSection: 'm2', params: {}, danger: false };
    const { onChange } = renderEditor({ value: [first, second] });
    fireEvent.change(screen.getByDisplayValue('乙'), { target: { value: '丙' } });
    // a non-edited entry (idx 0) takes the map's else side and returns as-is
    expect(onChange).toHaveBeenCalledWith([first, { ...second, label: '丙' }]);
  });

  it('无可用弹窗：添加禁用并提示', () => {
    const onChange = jest.fn();
    render(
      <App>
        <RowActionsEditor
          value={[]}
          nodes={[{ id: 't1', type: 'fnTable', props: {} }]}
          fnById={fnById}
          rowFields={['uid']}
          onChange={onChange as never}
        />
      </App>,
    );
    const add = screen.getByRole('button', { name: /先创建含表单的弹窗/ });
    expect(add).toBeDisabled();
    fireEvent.click(add);
    expect(onChange).not.toHaveBeenCalled();
  });

  it('编辑 label / danger / 删除；换选弹窗重置 params', async () => {
    const { onChange } = renderEditor({
      value: [{ label: '封禁', targetSection: 'm1', params: { playerId: 'uid' }, danger: false }],
    });
    // the label input
    fireEvent.change(screen.getByDisplayValue('封禁'), { target: { value: '禁言' } });
    expect(onChange).toHaveBeenLastCalledWith([expect.objectContaining({ label: '禁言' })]);

    // the danger switch
    fireEvent.click(screen.getByRole('switch'));
    expect(onChange).toHaveBeenLastCalledWith([expect.objectContaining({ danger: true })]);

    // re-picking the dialog: params reset
    fireEvent.mouseDown(screen.getByText('封禁弹窗（player.ban）'));
    const option = await screen.findAllByText('弹窗（player.ban）');
    fireEvent.click(option[0]);
    expect(onChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ targetSection: 'm2', params: {} }),
    ]);

    // deleting the row action
    fireEvent.click(screen.getByRole('button', { name: /删\s*除/ }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });
});

describe('参数映射（ParamMapping）', () => {
  const withMapping = (
    params: Record<string, string>,
    rowFields: string[] = ['uid', 'nickname'],
    target = 'm1',
  ) => {
    const onChange = jest.fn();
    render(
      <App>
        <RowActionsEditor
          value={[{ label: '封禁', targetSection: target, params, danger: false }]}
          nodes={nodes()}
          fnById={fnById}
          rowFields={rowFields}
          onChange={onChange as never}
        />
      </App>,
    );
    return { onChange };
  };

  it('契约参数字段 → Select 形态；行字段值经 ExpressionInput 更新', async () => {
    const { onChange } = withMapping({ playerId: 'uid' });
    // m1 -> the player.ban contract has playerId/reason -> the Select shows the param names
    expect(await screen.findByText('参数带入（表单参数 ← 行字段）')).toBeInTheDocument();

    const expr = screen.getByTestId('expr-input') as HTMLInputElement;
    expect(expr.value).toBe('uid');
    fireEvent.change(expr, { target: { value: 'row.uid' } });
    expect(onChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ params: { playerId: 'row.uid' } }),
    ]);

    // renaming the param in the Select: the position-preserving rename (the option click target must be the content div - the aria div does not dispatch)
    fireEvent.mouseDown(screen.getByText('playerId'));
    const reasonOption = (await screen.findAllByText('reason')).find((el) =>
      el.className.includes('ant-select-item-option'),
    ) as HTMLElement;
    fireEvent.mouseDown(reasonOption);
    fireEvent.click(reasonOption);
    // position-preserving rename: the value keeps the original entry (the ExpressionInput's edit has not flowed back into the component, still the initial uid)
    expect(onChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ params: { reason: 'uid' } }),
    ]);
  });

  it('契约缺失（functionId 空）→ 手输参数名：合法改名/空名不生效/撞名不生效', async () => {
    const { onChange } = withMapping({ foo: 'uid' }, ['uid', 'nickname'], 'm3');
    await screen.findByText('参数带入（表单参数 ← 行字段）');
    const nameInput = screen.getByDisplayValue('foo') as HTMLInputElement;

    // an empty name: blur does not take effect
    fireEvent.change(nameInput, { target: { value: '   ' } });
    fireEvent.blur(nameInput);
    expect(onChange).not.toHaveBeenCalled();

    // the same name: does not take effect
    fireEvent.change(nameInput, { target: { value: ' foo ' } });
    fireEvent.blur(nameInput);
    expect(onChange).not.toHaveBeenCalled();

    // a legal rename: position preserved (the order is unchanged)
    fireEvent.change(nameInput, { target: { value: 'bar' } });
    fireEvent.keyDown(nameInput, { key: 'Enter' });
    expect(onChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ params: { bar: 'uid' } }),
    ]);
  });

  it('手输形态撞名标红且不生效；删除条目', async () => {
    // m3 (an empty functionId) -> paramFields=[], the param name is hand-typed
    const { onChange } = withMapping({ a: 'uid', b: 'nickname' }, ['uid', 'nickname'], 'm3');
    await screen.findByText('参数带入（表单参数 ← 行字段）');

    // the first param name becomes b (which exists) -> the error state + blur does not take effect
    const first = screen.getByDisplayValue('a') as HTMLInputElement;
    fireEvent.change(first, { target: { value: 'b' } });
    expect(first.className).toContain('status-error');
    fireEvent.blur(first);
    expect(onChange).not.toHaveBeenCalled();

    // blurring a param-name box never typed in: there is no draft (draft undefined) and it returns directly
    const second = screen.getByDisplayValue('b') as HTMLInputElement;
    fireEvent.blur(second);
    expect(onChange).not.toHaveBeenCalled();

    // a legal rename a->c: the other key b keeps its position (the rename map's else side)
    fireEvent.change(first, { target: { value: 'c' } });
    fireEvent.blur(first);
    expect(onChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ params: { c: 'uid', b: 'nickname' } }),
    ]);

    // delete the second one (the x button) - the controlled component has not fed the rename result back, still based on the initial {a,b}
    const removes = screen.getAllByRole('button', { name: '×' });
    fireEvent.click(removes[1]);
    expect(onChange).toHaveBeenLastCalledWith([expect.objectContaining({ params: { a: 'uid' } })]);
  });

  it('rowFields 空：添加映射禁用', () => {
    withMapping({}, []);
    expect(screen.getByRole('button', { name: '+ 添加映射' })).toBeDisabled();
  });

  it('有空闲行字段：添加映射自动带入（参数名=行字段名）', () => {
    const { onChange } = withMapping({ playerId: 'uid' });
    fireEvent.click(screen.getByRole('button', { name: '+ 添加映射' }));
    // an idle row field = uid (used contains only the param name playerId)
    expect(onChange).toHaveBeenLastCalledWith([
      expect.objectContaining({ params: { playerId: 'uid', uid: 'uid' } }),
    ]);
  });

  it('行字段全被参数名占用：添加映射不产生调用', () => {
    const { onChange } = withMapping({ uid: 'uid', nickname: 'nickname' });
    fireEvent.click(screen.getByRole('button', { name: '+ 添加映射' }));
    expect(onChange).not.toHaveBeenCalled();
  });
});

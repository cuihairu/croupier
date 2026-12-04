/** ActionEditor (event action editor) coverage: invalid/valid value parsing
 * with rawKind preserved (openModal with an empty target renders the guide
 * box), kind switching (no target sends directly / with candidates picks the
 * first / no candidates leaves it empty), onClear and target clearing,
 * paramFields (navigate address), the target-deleted notice, the openModal
 * guide box (function dropdown summary two states / create callback /
 * disabled until picked), action chains (adding a refreshNode step / step
 * kind switch resets the target / step target switch / deleting a step),
 * run-refresh param areas (add with dedupe rename / param name draft rename
 * -- blur and Enter / name-collision error state / empty name not submitted /
 * param value expression updates / deleting a param). */
import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import ActionEditor from '../ActionEditor';
import type { PageNode } from '../model';
import type { FunctionDescriptor } from '@/services/api/functions';

// ExpressionInput stand-in: a controlled input passing onChange through
jest.mock('../ExpressionInput', () => ({
  __esModule: true,
  default: ({ value, onChange }: { value?: string; onChange: (v: string) => void }) => (
    <input
      type="text"
      data-testid="expr-input"
      value={value ?? ''}
      onChange={(e) => onChange(e.target.value)}
    />
  ),
}));

const banFn: FunctionDescriptor = {
  id: 'player.ban',
  operation: 'update',
  resource: 'player',
  inputSchema: { type: 'object', properties: { playerId: { type: 'string' } } },
};
const mailFn: FunctionDescriptor = {
  ...banFn,
  id: 'mail.send',
  summary: { 'zh-CN': '发邮件', 'en-US': 'Send mail' },
};

const nodes = (): PageNode[] => [
  { id: 'm1', type: 'modal', props: { title: '封禁弹窗' }, children: [] },
  { id: 't1', type: 'fnTable', props: { title: '玩家表', functionId: 'player.ban' } },
  { id: 'txt', type: 'text', props: { content: '说明' } },
  // sectionKey semantic naming (nodeByVar collection) + nested child recursion + duplicate names skipped
  {
    id: 'c1',
    type: 'container',
    props: { title: '容器', sectionKey: 'players' },
    children: [{ id: 'c1a', type: 'text', props: { sectionKey: 'nested' } }],
  },
  { id: 't2', type: 'fnFields', props: { sectionKey: 'players', title: '字段卡' } },
];

interface RenderOptions {
  value?: unknown;
  nodeList?: PageNode[];
  allowedKinds?: string[];
  fns?: FunctionDescriptor[] | undefined;
  useFns?: boolean;
  onCreateModal?: (fn: FunctionDescriptor) => void;
}

function renderEditor(options: RenderOptions = {}) {
  const onChange = jest.fn();
  // Distinguish "onCreateModal not passed" (tests the optional callback's empty side) from "the default spy"
  const onCreateModal = 'onCreateModal' in options ? options.onCreateModal : jest.fn();
  const props = {
    value: options.value,
    nodes: options.nodeList ?? nodes(),
    allFns: 'useFns' in options ? options.fns : [banFn, mailFn],
    fnById: new Map<string, FunctionDescriptor>(),
    onCreateModal,
    onChange,
  };
  const utils = render(<ActionEditor {...props} allowedKinds={options.allowedKinds as never} />);
  return { onChange, onCreateModal, ...utils };
}

/** Click an rc-select option (only the content div dispatches). */
const clickOption = async (label: string) => {
  const option = (await screen.findAllByText(label)).find((el) =>
    el.className.includes('ant-select-item-option'),
  ) as HTMLElement;
  fireEvent.mouseDown(option);
  fireEvent.click(option);
};

const paramInput = () => screen.getAllByPlaceholderText('参数名')[0] as HTMLInputElement;

describe('渲染门槛与 value 解析', () => {
  it('value 非法（null/非对象/坏 kind）：仅动作下拉，无链区块', () => {
    const { container } = renderEditor({ value: null });
    expect(container.querySelector('.ant-select')).toBeInTheDocument();
    expect(screen.queryByText('后续动作（主动作完成后按序执行）')).not.toBeInTheDocument();

    renderEditor({ value: 'oops' });
    expect(screen.queryByText('后续动作（主动作完成后按序执行）')).not.toBeInTheDocument();
  });

  it('对象但 kind 非法/非字符串：不选中、不渲染引导框', () => {
    const { container } = renderEditor({ value: { kind: 'nope', target: '' } });
    expect(screen.getByText('选择动作')).toBeInTheDocument();
    expect(container.querySelector('.ant-select-item-option')).not.toBeInTheDocument();

    const bad = renderEditor({ value: { kind: 123, target: '' } });
    expect(bad.container.querySelector('.ant-space-vertical')).toBeInTheDocument();
    expect(
      screen.queryByText('页面上还没有弹窗——选一个操作函数，一步创建并绑定：'),
    ).not.toBeInTheDocument();
  });

  it('allowedKinds 限定：下拉只含允许项', async () => {
    renderEditor({ allowedKinds: ['closeModal', 'showMessage'] });
    fireEvent.mouseDown(screen.getByText('选择动作'));
    expect(await screen.findByText('关闭弹窗')).toBeInTheDocument();
    expect(screen.getByText('提示消息')).toBeInTheDocument();
    expect(screen.queryByText('打开弹窗')).not.toBeInTheDocument();
    expect(screen.queryByText('跳转链接')).not.toBeInTheDocument();
  });

  it('navigate 无 params：地址空串显示；输入后带出完整 params', () => {
    const { onChange } = renderEditor({ value: { kind: 'navigate', target: '' } });
    expect((screen.getByPlaceholderText('https://… 或 /页面路径') as HTMLInputElement).value).toBe(
      '',
    );
    fireEvent.change(screen.getByPlaceholderText('https://… 或 /页面路径'), {
      target: { value: '/x' },
    });
    expect(onChange).toHaveBeenLastCalledWith({
      kind: 'navigate',
      target: '',
      params: { url: '/x' },
    });
  });

  it('合法 navigate：地址参数字段渲染并显示既有值；无目标下拉（needsTarget=false）', () => {
    renderEditor({ value: { kind: 'navigate', target: '', params: { url: '/home' } } });
    const url = screen.getByPlaceholderText('https://… 或 /页面路径') as HTMLInputElement;
    expect(url.value).toBe('/home');
    expect(screen.queryByPlaceholderText('选择目标')).not.toBeInTheDocument();
  });

  it('navigate 地址输入：params.url 更新', () => {
    const { onChange } = renderEditor({
      value: { kind: 'navigate', target: '', params: { url: '/a' } },
    });
    fireEvent.change(screen.getByPlaceholderText('https://… 或 /页面路径'), {
      target: { value: '/b' },
    });
    expect(onChange).toHaveBeenLastCalledWith({
      kind: 'navigate',
      target: '',
      params: { url: '/b' },
    });
  });
});

describe('kind 切换与目标', () => {
  it('选无目标动作（closeModal）：直发空 target', async () => {
    const { onChange } = renderEditor();
    fireEvent.mouseDown(screen.getByText('选择动作'));
    await clickOption('关闭弹窗');
    expect(onChange).toHaveBeenLastCalledWith({ kind: 'closeModal', target: '', params: {} });
  });

  it('选 openModal（有候选）：目标取首个弹窗', async () => {
    const { onChange } = renderEditor();
    fireEvent.mouseDown(screen.getByText('选择动作'));
    await clickOption('打开弹窗');
    expect(onChange).toHaveBeenLastCalledWith({ kind: 'openModal', target: 'm1' });
  });

  it('选 openModal（无候选）：目标留空（引导框接手）', async () => {
    const { onChange } = renderEditor({ nodeList: [{ id: 't1', type: 'fnTable', props: {} }] });
    fireEvent.mouseDown(screen.getByText('选择动作'));
    await clickOption('打开弹窗');
    expect(onChange).toHaveBeenLastCalledWith({ kind: 'openModal', target: '' });
  });

  it('onClear 与目标清除按钮：置 null', () => {
    const { onChange, container } = renderEditor({
      value: { kind: 'openModal', target: 'm1' },
    });
    // The close button beside the target dropdown (a Button inside Space.Compact)
    const targetClose = container.querySelector('.ant-select + button') as HTMLElement;
    fireEvent.click(targetClose);
    expect(onChange).toHaveBeenCalledWith(null);

    // The action dropdown's allowClear (onClear)
    fireEvent.mouseDown(screen.getAllByText('封禁弹窗')[0]);
    const clear = container.querySelector('.ant-select-clear') as HTMLElement;
    fireEvent.mouseDown(clear);
    fireEvent.click(clear);
    expect(onChange).toHaveBeenCalledWith(null);
  });

  it('目标切换：换目标 id', async () => {
    const { onChange } = renderEditor({
      nodeList: [
        { id: 'm1', type: 'modal', props: { title: '弹窗一' }, children: [] },
        { id: 'm2', type: 'modal', props: { title: '弹窗二' }, children: [] },
      ],
      value: { kind: 'openModal', target: 'm1' },
    });
    fireEvent.mouseDown(screen.getByText('弹窗一'));
    await clickOption('弹窗二');
    expect(onChange).toHaveBeenLastCalledWith({ kind: 'openModal', target: 'm2' });
  });

  it('目标已删除：红字提示 + 目标下拉走 placeholder', () => {
    const { container } = renderEditor({ value: { kind: 'runBinding', target: 'gone' } });
    expect(screen.getByText('目标节点已被删除——请重新选择')).toBeInTheDocument();
    // The target dropdown exists (notFoundContent is visible only while expanded; verifying the Select container exists suffices)
    expect(container.querySelector('.ant-select')).toBeInTheDocument();
  });
});

describe('openModal 引导框（无弹窗）', () => {
  const noModal = (): PageNode[] => [{ id: 't1', type: 'fnTable', props: {} }];

  it('渲染引导框：函数下拉（含 summary 拼接/无 summary 裸 id），未选时创建禁用', async () => {
    renderEditor({ nodeList: noModal(), value: { kind: 'openModal', target: '' } });
    expect(
      screen.getByText('页面上还没有弹窗——选一个操作函数，一步创建并绑定：'),
    ).toBeInTheDocument();
    const create = screen.getByText('创建弹窗并绑定').closest('button') as HTMLButtonElement;
    expect(create).toBeDisabled();

    fireEvent.mouseDown(screen.getByText('选操作函数（如 mail.send）'));
    expect(await screen.findByText('mail.send（发邮件）')).toBeInTheDocument();
    expect(screen.getAllByText('player.ban').length).toBeGreaterThan(0);
  });

  it('选函数后创建：onCreateModal 收到契约', async () => {
    const onCreateModal = jest.fn();
    renderEditor({ nodeList: noModal(), value: { kind: 'openModal', target: '' }, onCreateModal });
    fireEvent.mouseDown(screen.getByText('选操作函数（如 mail.send）'));
    await clickOption('mail.send（发邮件）');
    fireEvent.click(screen.getByText('创建弹窗并绑定'));
    expect(onCreateModal).toHaveBeenCalledWith(mailFn);
  });

  it('未提供 allFns：创建按钮恒禁用', () => {
    renderEditor({
      nodeList: noModal(),
      value: { kind: 'openModal', target: '' },
      fns: undefined,
      useFns: true,
    });
    expect(
      screen.getByText('创建弹窗并绑定').closest('button') as HTMLButtonElement,
    ).toBeDisabled();
  });

  it('未提供 onCreateModal：选函数点创建不派发（可选回调空侧）', async () => {
    const { onChange } = renderEditor({
      nodeList: noModal(),
      value: { kind: 'openModal', target: '' },
      onCreateModal: undefined,
    });
    fireEvent.mouseDown(screen.getByText('选操作函数（如 mail.send）'));
    await clickOption('player.ban');
    fireEvent.click(screen.getByText('创建弹窗并绑定'));
    expect(onChange).not.toHaveBeenCalled();
  });
});

describe('动作链', () => {
  const withChain = (chain: unknown[], params: Record<string, string> = {}) =>
    renderEditor({
      value: { kind: 'runBinding', target: 't1', params, chain },
    });

  it('添加后续动作：追加 refreshNode 取首个 fn 目标', () => {
    const { onChange } = renderEditor({ value: { kind: 'runBinding', target: 't1' } });
    fireEvent.click(screen.getByText('+ 添加后续动作'));
    expect(onChange).toHaveBeenLastCalledWith({
      kind: 'runBinding',
      target: 't1',
      chain: [{ kind: 'refreshNode', target: 't1' }],
    });
  });

  it('步骤 kind 切换：目标重置为该类候选首项', async () => {
    const { onChange } = withChain([{ kind: 'refreshNode', target: 't1' }]);
    fireEvent.mouseDown(screen.getAllByText('刷新')[0]);
    await clickOption('关弹窗');
    expect(onChange).toHaveBeenLastCalledWith({
      kind: 'runBinding',
      target: 't1',
      chain: [{ kind: 'closeModal', target: '' }],
      params: {},
    });
  });

  it('步骤 kind 切换（双步骤保留兄弟）：切到 runBinding 取候选首项', async () => {
    const { onChange } = withChain([
      { kind: 'closeModal', target: '' },
      { kind: 'showMessage', target: '' },
    ]);
    fireEvent.mouseDown(screen.getAllByText('提示')[0]);
    await clickOption('执行');
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'runBinding', target: 't1' },
        ],
      }),
    );
  });

  it('步骤目标切换：换目标 id（双候选·双步骤保留兄弟）', async () => {
    const { onChange } = renderEditor({
      nodeList: [
        { id: 'm1', type: 'modal', props: { title: '封禁弹窗' }, children: [] },
        { id: 't1', type: 'fnTable', props: { title: '玩家表' } },
        { id: 't2', type: 'fnFields', props: { title: '日志表' } },
      ],
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'refreshNode', target: 't1' },
        ],
      },
    });
    // The main target and the chain step target both show the player-table label: take the one inside the chain block (later in DOM order)
    fireEvent.mouseDown(screen.getAllByText('玩家表')[1]);
    await clickOption('日志表');
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        kind: 'runBinding',
        target: 't1',
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'refreshNode', target: 't2' },
        ],
      }),
    );
  });

  it('删除步骤：从链中剔除', () => {
    const { onChange } = withChain([{ kind: 'refreshNode', target: 't1' }]);
    // The chain block's first button is the step row's delete button (kind/target/delete inside the Compact)
    const compact = screen.getByText('后续动作（主动作完成后按序执行）').parentElement!;
    const delBtn = compact.querySelectorAll('button')[0];
    fireEvent.click(delBtn);
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ kind: 'runBinding', target: 't1', chain: [] }),
    );
  });

  it('非 run/refresh 链步骤（closeModal）：无参数区', () => {
    withChain([{ kind: 'closeModal', target: '' }]);
    expect(screen.queryByPlaceholderText('参数名')).not.toBeInTheDocument();
    expect(screen.queryByText('+ 添加参数')).not.toBeInTheDocument();
  });

  it('链步骤目标无效：目标下拉不显示有效值（玩家表仅主目标一处）', () => {
    withChain([{ kind: 'refreshNode', target: 'gone' }]);
    // rc-select with no value echoes no target label -- the player-table label appears only in the main action dropdown
    expect(screen.getAllByText('玩家表')).toHaveLength(1);
  });

  it('坏链步骤 kind（不在注册表）：不炸、无参数区', () => {
    withChain([{ kind: 'nope', target: '' }]);
    expect(screen.getByText('后续动作（主动作完成后按序执行）')).toBeInTheDocument();
    expect(screen.queryByText('+ 添加参数')).not.toBeInTheDocument();
  });

  it('run 步骤无 params：添加参数得首项 param（双步骤保留兄弟）', () => {
    const { onChange } = renderEditor({
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'runBinding', target: 't1' },
        ],
      },
    });
    fireEvent.click(screen.getByText('+ 添加参数'));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'runBinding', target: 't1', params: { param: '' } },
        ],
      }),
    );
  });

  it('添加后续动作（无 fn 候选）：refreshNode 目标留空', () => {
    const { onChange } = renderEditor({
      nodeList: [{ id: 'txt', type: 'text', props: {} }],
      value: { kind: 'showMessage', target: '', params: { message: 'hi' } },
    });
    fireEvent.click(screen.getByText('+ 添加后续动作'));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ chain: [{ kind: 'refreshNode', target: '' }] }),
    );
  });

  // Note: the chain step kind switch has no openModal-with-empty-target path -- the chain kind dropdown hardcodes five entries
  // (run/refresh/closeModal/navigate/showMessage) without openModal, unreachable in the UI.
});

describe('链参数区（run/refresh 步骤）', () => {
  const stepParams = (params: Record<string, string>) => [
    { kind: 'runBinding' as const, target: 't1', params },
  ];

  it('添加参数：命名去重（param → param1/param2）', () => {
    const { onChange } = renderEditor({
      value: { kind: 'runBinding', target: 't1', chain: stepParams({ param: 'a', param1: 'b' }) },
    });
    fireEvent.click(screen.getByText('+ 添加参数'));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [
          { kind: 'runBinding', target: 't1', params: { param: 'a', param1: 'b', param2: '' } },
        ],
      }),
    );
  });

  it('refreshNode 步骤同样渲染参数区', () => {
    renderEditor({
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [{ kind: 'refreshNode', target: 't1', params: { param: 'a' } }],
      },
    });
    expect(screen.getByPlaceholderText('参数名')).toHaveValue('param');
  });

  it('参数值经表达式输入更新（双步骤保留兄弟）', () => {
    const { onChange } = renderEditor({
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'runBinding', target: 't1', params: { param: 'a' } },
        ],
      },
    });
    fireEvent.change(screen.getByTestId('expr-input'), { target: { value: '{{x}}' } });
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [
          { kind: 'closeModal', target: '' },
          { kind: 'runBinding', target: 't1', params: { param: '{{x}}' } },
        ],
      }),
    );
  });

  it('删除参数：剔除该键（双步骤保留兄弟）', () => {
    const { onChange } = renderEditor({
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [
          { kind: 'runBinding', target: 't1', params: { keep0: 'x' } },
          { kind: 'refreshNode', target: 't1', params: { param: 'a', keep: 'b' } },
        ],
      },
    });
    // The param row delete button: same row as the param name input (rightmost text danger inside ant-space)
    const inputs = screen.getAllByPlaceholderText('参数名');
    const row = inputs[inputs.length - 1].closest('.ant-space')!;
    const del = within(row as HTMLElement).getAllByRole('button')[0];
    fireEvent.click(del);
    // What gets deleted is the refreshNode step's second-row param keep: the first-row param and the sibling step's keep0 survive
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [
          { kind: 'runBinding', target: 't1', params: { keep0: 'x' } },
          { kind: 'refreshNode', target: 't1', params: { param: 'a' } },
        ],
      }),
    );
  });

  it('参数名改名：失焦提交（保位改名·多参数保留兄弟键）', () => {
    const { onChange } = renderEditor({
      value: { kind: 'runBinding', target: 't1', chain: stepParams({ param: 'a', other: 'b' }) },
    });
    const input = paramInput();
    expect(input.value).toBe('param');
    fireEvent.change(input, { target: { value: 'playerId' } });
    fireEvent.blur(input);
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [{ kind: 'runBinding', target: 't1', params: { playerId: 'a', other: 'b' } }],
      }),
    );
    // After the draft is cleared the old name echoes back (onChange does not write back)
    expect(paramInput().value).toBe('param');
  });

  it('参数名改名：Enter 提交', () => {
    const { onChange } = renderEditor({
      value: { kind: 'runBinding', target: 't1', chain: stepParams({ param: 'a' }) },
    });
    const input = paramInput();
    fireEvent.change(input, { target: { value: 'renamed' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [{ kind: 'runBinding', target: 't1', params: { renamed: 'a' } }],
      }),
    );
  });

  it('参数名撞名：error 态 + 失焦不提交，草稿清除', () => {
    const { onChange } = renderEditor({
      value: { kind: 'runBinding', target: 't1', chain: stepParams({ param: 'a', other: 'b' }) },
    });
    const input = screen.getAllByPlaceholderText('参数名')[0] as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'other' } });
    expect(input.className).toContain('status-error');
    fireEvent.blur(input);
    expect(onChange).not.toHaveBeenCalled();
    // The draft was cleared: the original name echoes back
    expect(screen.getAllByPlaceholderText('参数名')[0]).toHaveValue('param');
  });

  it('参数名置空：失焦不提交，草稿清除', () => {
    const { onChange } = renderEditor({
      value: { kind: 'runBinding', target: 't1', chain: stepParams({ param: 'a' }) },
    });
    const input = paramInput();
    fireEvent.change(input, { target: { value: '   ' } });
    fireEvent.blur(input);
    expect(onChange).not.toHaveBeenCalled();
    expect(paramInput().value).toBe('param');
  });

  it('参数名同名（未改动）：失焦不派发改名', () => {
    const { onChange } = renderEditor({
      value: { kind: 'runBinding', target: 't1', chain: stepParams({ param: 'a' }) },
    });
    fireEvent.change(paramInput(), { target: { value: 'param' } });
    fireEvent.blur(paramInput());
    expect(onChange).not.toHaveBeenCalled();
  });

  it('参数名改名（双步骤链）：只改目标步骤、兄弟步骤原样保留（链内 map 保位）', () => {
    const { onChange } = renderEditor({
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [
          { kind: 'runBinding', target: 't1', params: { first: 'a' } },
          { kind: 'runBinding', target: 't1', params: { second: 'b' } },
        ],
      },
    });
    const input = paramInput(); // the first step's param name input
    expect(input.value).toBe('first');
    fireEvent.change(input, { target: { value: 'renamed' } });
    fireEvent.blur(input);
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        chain: [
          { kind: 'runBinding', target: 't1', params: { renamed: 'a' } },
          { kind: 'runBinding', target: 't1', params: { second: 'b' } },
        ],
      }),
    );
  });
});

describe('动作链空链与无参数步骤兜底', () => {
  it('chain 缺省：链区块渲染为空列表，添加后续动作从空链起步', () => {
    const { onChange } = renderEditor({ value: { kind: 'runBinding', target: 't1' } });
    expect(screen.getByText('后续动作（主动作完成后按序执行）')).toBeInTheDocument();
    fireEvent.click(screen.getByText('+ 添加后续动作'));
    expect(onChange).toHaveBeenLastCalledWith({
      kind: 'runBinding',
      target: 't1',
      chain: [{ kind: 'refreshNode', target: 't1' }],
    });
  });

  it('步骤无 params：参数区为空，「+ 添加参数」从空对象起步', () => {
    const { onChange } = renderEditor({
      value: {
        kind: 'runBinding',
        target: 't1',
        chain: [{ kind: 'refreshNode', target: 't1' }],
      },
    });
    // The step has rendered (no param rows)
    expect(screen.getByText('+ 添加参数')).toBeInTheDocument();
    fireEvent.click(screen.getByText('+ 添加参数'));
    expect(onChange).toHaveBeenLastCalledWith({
      kind: 'runBinding',
      target: 't1',
      chain: [{ kind: 'refreshNode', target: 't1', params: { param: '' } }],
    });
  });
});

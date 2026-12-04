/** The empty-canvas start modes (start from template /
 * start from blank) two-way switching.
 *
 * Regression points (fixed this round; must stay
 * guarded):
 * 1. the start-from-template guide panel offers a
 *    start-from-blank entry -- a blank start is no longer
 *    silently replaced by the template guide (11913ff0d
 *    once swapped the whole empty state for template
 *    selection with no blank entry);
 * 2. blank mode renders the root drop zone (RootDropZone,
 *    droppable('canvas-root')) -- previously Canvas
 *    rendered only when tree.length > 0 and RootDropZone
 *    was mutually exclusive with the outer condition,
 *    becoming dead code: dragging on an empty canvas had
 *    no drop zone, making the template guide's "drag in
 *    directly" claim ineffective;
 * 3. the root drop zone's view-composite-templates action
 *    can return to the template guide (two-way switching,
 *    not a one-way discard). */
import { render, screen, fireEvent } from '@testing-library/react';
import { App } from 'antd';
import Canvas from '../Canvas';
import TemplateQuickStart from '../TemplateQuickStart';
import type { ComponentTemplateDTO } from '../ComponentLibrary';
import type { PageNode } from '../model';

function tpl(partial: Partial<ComponentTemplateDTO> & { key: string }): ComponentTemplateDTO {
  return {
    name: { 'zh-CN': partial.key, 'en-US': partial.key },
    builtin: false,
    tree: [],
    ...partial,
  } as ComponentTemplateDTO;
}

const combo = tpl({
  key: 'crud--player',
  description: { 'zh-CN': '列表+详情+弹窗', 'en-US': 'crud combo' },
  requiredFunctions: ['player.list', 'player.get'],
  tree: [
    { id: 't1', type: 'fnTable', props: { functionId: 'player.list', title: '列表' } },
    { id: 't2', type: 'fnFields', props: { functionId: 'player.get', title: '详情' } },
  ],
});
const single = tpl({
  key: 'fn--mail.send',
  tree: [{ id: 's1', type: 'fnForm', props: { functionId: 'mail.send', title: '发邮件' } }],
});

describe('TemplateQuickStart（空画布模板引导）', () => {
  it('组合与单区块模板都列出（D1），点击卡片回调 onPick（节点 + 模板）', () => {
    const onPick = jest.fn();
    render(
      <App>
        <TemplateQuickStart templates={[combo, single]} onPick={onPick} />
      </App>,
    );
    expect(screen.getByText('crud--player')).toBeInTheDocument();
    // D1: a single-function-block page is legal -- a single-node template renders the same
    expect(screen.getByText('fn--mail.send')).toBeInTheDocument();
    // the dependent-function Tag renders
    expect(screen.getByText('player.list')).toBeInTheDocument();

    fireEvent.click(screen.getByText('crud--player'));
    expect(onPick).toHaveBeenCalledTimes(1);
    const [nodes, picked] = onPick.mock.calls[0] as unknown as [PageNode[], ComponentTemplateDTO];
    expect(nodes).toHaveLength(2);
    expect(picked.key).toBe('crud--player');
  });

  it('无组合模板时显示降级文案（指向左栏拖入与模板页）', () => {
    render(
      <App>
        <TemplateQuickStart templates={[]} onPick={() => undefined} />
      </App>,
    );
    expect(screen.getByText(/暂无组合模板/)).toBeInTheDocument();
  });

  it('「从空白开始」入口触发 onStartBlank', () => {
    const onStartBlank = jest.fn();
    render(
      <App>
        <TemplateQuickStart
          templates={[combo]}
          onPick={() => undefined}
          onStartBlank={onStartBlank}
        />
      </App>,
    );
    fireEvent.click(screen.getByRole('button', { name: '从空白开始' }));
    expect(onStartBlank).toHaveBeenCalledTimes(1);
  });

  it('未提供 onStartBlank 时不渲染「从空白开始」入口', () => {
    render(
      <App>
        <TemplateQuickStart templates={[combo]} onPick={() => undefined} />
      </App>,
    );
    expect(screen.queryByRole('button', { name: '从空白开始' })).not.toBeInTheDocument();
  });
});

describe('Canvas 空树根落区（RootDropZone）', () => {
  function renderEmptyCanvas(onShowTemplates?: () => void) {
    return render(
      <App>
        <Canvas
          tree={[]}
          selectedId={null}
          fnById={new Map()}
          onSelect={() => undefined}
          onDelete={() => undefined}
          onDuplicate={() => undefined}
          onSpanChange={() => undefined}
          onEnterModal={() => undefined}
          canvasWidthRef={{ current: null }}
          onShowTemplates={onShowTemplates}
        >
          {null}
        </Canvas>
      </App>,
    );
  }

  it('空树渲染根落区提示（拖入落区激活，不再是死代码路径）', () => {
    renderEmptyCanvas();
    expect(screen.getByText('从左侧点击或拖入组件，开始搭建页面')).toBeInTheDocument();
  });

  it('提供 onShowTemplates 时渲染「查看组合模板」并回调', () => {
    const onShowTemplates = jest.fn();
    renderEmptyCanvas(onShowTemplates);
    fireEvent.click(screen.getByRole('button', { name: '查看组合模板' }));
    expect(onShowTemplates).toHaveBeenCalledTimes(1);
  });

  it('未提供 onShowTemplates 时不渲染返回模板入口（弹窗级空态）', () => {
    renderEmptyCanvas();
    expect(screen.queryByRole('button', { name: '查看组合模板' })).not.toBeInTheDocument();
  });
});

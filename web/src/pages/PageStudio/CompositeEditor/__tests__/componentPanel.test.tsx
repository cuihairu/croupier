/** ComponentPanel coverage: the basic component grid + clicking onAddBasic,
 * the function tree (resource group sorting / missing resource grouped under the
 * fallback group / search filtering / leaf clicks onAddFunction / no-match empty
 * state), listDescriptors failure silently falling back to ScopeGuide, the
 * empty-state scope guide (probing the function distribution per scope: array/
 * envelope/failure shapes, another scope having functions -> the switch link setScope + reload, none -> hint copy, getMyGames failure fallback). */
import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { request } from '@umijs/max';
import ComponentPanel, { type AddFnEvent } from '../ComponentPanel';
import { setScope } from '@/stores/scope';
import type { FunctionDescriptor } from '@/services/api/functions';

jest.mock('@dnd-kit/core', () => ({
  useDraggable: () => ({
    attributes: { role: 'button', tabIndex: 0 },
    listeners: {},
    setNodeRef: jest.fn(),
    isDragging: false,
  }),
}));

jest.mock('@/services/api/functions', () => ({
  ...jest.requireActual('@/services/api/functions'),
  listDescriptors: jest.fn(),
}));

jest.mock('@/services/api/me', () => ({
  ...jest.requireActual('@/services/api/me'),
  getMyGames: jest.fn(),
}));

import { listDescriptors } from '@/services/api/functions';
import { getMyGames } from '@/services/api/me';
import { resetRegistryForTest } from '../registry';
import { registerBuiltinComponents } from '../components/builtin';

const mockedList = listDescriptors as jest.Mock;
const mockedGames = getMyGames as jest.Mock;
const mockedRequest = request as unknown as jest.Mock;

beforeAll(() => {
  resetRegistryForTest();
  registerBuiltinComponents();
});

const fn = (id: string, operation: string, resource?: string): FunctionDescriptor =>
  resource ? { id, operation, resource } : { id, operation };

const fns = [fn('player.list', 'list', 'player'), fn('player.ban', 'update', 'player')];

function renderPanel(onAddBasic = jest.fn(), onAddFunction = jest.fn()) {
  render(
    <App>
      <ComponentPanel onAddBasic={onAddBasic} onAddFunction={onAddFunction} />
    </App>,
  );
  return { onAddBasic, onAddFunction };
}

beforeEach(() => {
  setScope({ gameId: 'demo', env: 'prod' });
  mockedList.mockReset().mockResolvedValue(fns);
  mockedGames.mockReset().mockResolvedValue({ games: [] });
  mockedRequest.mockReset().mockImplementation(async () => ({}));
});

describe('ComponentPanel 基础组件与函数树', () => {
  it('基础组件网格：点击回调 onAddBasic（不含常量表单）', async () => {
    const { onAddBasic } = renderPanel();
    await screen.findByText('player (2)');
    // basics: button/modal/container/tabs/text (staticForm excluded);
    // the button's icon Tag shares its label with the component name, take the first (the click bubbles to the outer <a>)
    fireEvent.click(screen.getAllByText('按钮')[0]);
    expect(onAddBasic).toHaveBeenCalledWith('button');
    fireEvent.click(screen.getByText('分组容器'));
    expect(onAddBasic).toHaveBeenCalledWith('container');
  });

  it('函数树：资源分组排序 + 叶子点击 onAddFunction（视图映射）', async () => {
    mockedList.mockResolvedValue([
      ...fns,
      fn('player.kick', 'kick', 'player'),
      fn('mail.sendAll', 'update', 'mail'),
    ]);
    const onAddFunction = jest.fn();
    renderPanel(jest.fn(), onAddFunction);
    // Groups sort by resource name: mail < player; counts follow the rows
    expect(await screen.findByText('mail (1)')).toBeInTheDocument();
    expect(screen.getByText('player (3)')).toBeInTheDocument();
    // Leaf label = operation (kick); click -> onAddFunction
    fireEvent.click(await screen.findByText('kick'));
    const calls = onAddFunction.mock.calls as unknown as [AddFnEvent][];
    expect(calls.some(([e]) => e.fn.id === 'player.kick' && e.componentType === 'fnForm')).toBe(
      true,
    );
    expect(calls.some(([e]) => e.fn.id === 'player.list' && e.componentType === 'fnTable')).toBe(
      false, // this case only clicked kick
    );
  });

  it('list 视图映射：点击走 fnTable', async () => {
    mockedList.mockResolvedValue([fn('player.query', 'list', 'player')]);
    const onAddFunction = jest.fn();
    renderPanel(jest.fn(), onAddFunction);
    fireEvent.click(await screen.findByText('list'));
    expect(onAddFunction.mock.calls[0]?.[0].componentType).toBe('fnTable');
  });

  it('叶子二次点击：直达 onAddFunction（二击 deselect 走 keys 空分支）', async () => {
    mockedList.mockResolvedValue(fns);
    const onAddFunction = jest.fn();
    renderPanel(jest.fn(), onAddFunction);
    const leaf = await screen.findByText('list');
    fireEvent.click(leaf);
    // One click can hit both PanelDraggable onClick and Tree onSelect (selection);
    // we only require at-least-once firing. A second click triggers deselect (keys empty -> fnMap misses)
    await waitFor(() => expect(onAddFunction.mock.calls.length).toBeGreaterThanOrEqual(2));
    fireEvent.click(leaf);
    expect(onAddFunction.mock.calls.length).toBeGreaterThanOrEqual(3);
  });

  it('搜索过滤：按函数 id（组内叶子过滤）；无匹配出空态', async () => {
    renderPanel();
    await screen.findByText('player (2)');
    fireEvent.change(screen.getByPlaceholderText('搜索函数 / 资源'), {
      target: { value: 'ban' },
    });
    // player.ban matched: it is the only leaf left (label=operation update); player.list (list) disappears.
    // Note: group title counts are group totals and do not follow the filter
    await waitFor(() => expect(screen.getByText('update')).toBeInTheDocument());
    expect(screen.queryByText('list')).not.toBeInTheDocument();
    // No filter match -> empty state
    fireEvent.change(screen.getByPlaceholderText('搜索函数 / 资源'), {
      target: { value: 'nope' },
    });
    await waitFor(() => expect(screen.getByText('无匹配函数')).toBeInTheDocument());
  });

  it('resource 与 operation 均缺省：归入「其他」分组，叶子 label 回退 id 末段', async () => {
    mockedList.mockResolvedValue([...fns, { id: 'misc.tool' } as FunctionDescriptor]);
    renderPanel();
    expect(await screen.findByText('其他 (1)')).toBeInTheDocument();
    expect(screen.getByText('tool')).toBeInTheDocument();
  });

  it('T7 unbound 物料：叶子带「未绑定」Tag（不置灰）；bound 不带', async () => {
    mockedList.mockResolvedValue([
      ...fns,
      { id: 'player.query', operation: 'get', resource: 'player', executionState: 'unbound' },
      { id: 'player.kick', operation: 'kick', resource: 'player', executionState: 'bound' },
    ]);
    const onAddFunction = jest.fn();
    renderPanel(jest.fn(), onAddFunction);
    expect(await screen.findByText('player (4)')).toBeInTheDocument();
    // The unbound leaf carries the unbound tag (only 1: bound/default leaves are not tagged)
    expect(screen.getAllByText('未绑定')).toHaveLength(1);
    // Not dimmed: the unbound leaf remains clickable to join the canvas (click -> onAddFunction)
    fireEvent.click(screen.getByText('get'));
    const calls = onAddFunction.mock.calls as unknown as [AddFnEvent][];
    expect(calls.some(([e]) => e.fn.id === 'player.query')).toBe(true);
    // opacity is driven by isDragging, not by execution state -- the Tag only annotates, it never dims
  });

  it('listDescriptors 失败：静默回退空态引导（无未捕获异常）', async () => {
    mockedList.mockRejectedValue(new Error('boom'));
    const { container } = render(
      <App>
        <ComponentPanel onAddBasic={jest.fn()} onAddFunction={jest.fn()} />
      </App>,
    );
    await waitFor(() =>
      expect(container.textContent).toContain('当前 scope（demo/prod）没有函数契约'),
    );
  });

  it('refreshKey 递增触发函数列表重拉（mount 首次跳过）', async () => {
    const view = render(
      <App>
        <ComponentPanel onAddBasic={jest.fn()} onAddFunction={jest.fn()} refreshKey={0} />
      </App>,
    );
    await screen.findByText('player (2)');
    expect(mockedList).toHaveBeenCalledTimes(1);
    // refreshKey 0->1: re-fetch and render the new collection (the old one disappears)
    mockedList.mockResolvedValue([fn('mail.send', 'update', 'mail')]);
    view.rerender(
      <App>
        <ComponentPanel onAddBasic={jest.fn()} onAddFunction={jest.fn()} refreshKey={1} />
      </App>,
    );
    await screen.findByText('mail (1)');
    expect(mockedList).toHaveBeenCalledTimes(2);
    expect(screen.queryByText('player (2)')).not.toBeInTheDocument();
    // refreshKey 1->2: another re-fetch (the third call)
    view.rerender(
      <App>
        <ComponentPanel onAddBasic={jest.fn()} onAddFunction={jest.fn()} refreshKey={2} />
      </App>,
    );
    await waitFor(() => expect(mockedList).toHaveBeenCalledTimes(3));
  });
});

describe('ScopeGuide 空态 scope 引导', () => {
  beforeEach(() => {
    mockedList.mockResolvedValue([]);
    // Probe routes per env: prod2 array / stage envelope / bad failure / junk non-array functions / the rest empty
    mockedRequest.mockImplementation(
      async (url: string, opts?: { headers?: Record<string, string> }) => {
        if (typeof url === 'string' && url.includes('/api/v1/functions/descriptors')) {
          const env = opts?.headers?.['X-Env'];
          if (env === 'prod2') return [{ id: 'a' }, { id: 'b' }];
          if (env === 'stage') return { functions: [{ id: 's' }] };
          if (env === 'bad') throw new Error('boom');
          if (env === 'junk') return { functions: 'nope' };
          return {};
        }
        return {};
      },
    );
  });

  it('其他 scope 有函数：渲染切换链接，点击 setScope + 触发重载', async () => {
    mockedGames.mockResolvedValue({
      games: [
        { gameId: 'demo', envs: ['prod', 'prod2', 'stage', 'bad', 'junk'] },
        // gameId missing (envs present still probe, results filtered out for lack of gameId); envs missing takes the empty round
        { envs: ['ghost'] },
        {},
      ],
    });
    mockedList.mockResolvedValue([]).mockResolvedValueOnce([]).mockResolvedValueOnce(fns);
    renderPanel();
    // prod2 (array shape, count=2) and stage (envelope shape, count=1) are listed;
    // bad (failure) and junk (non-array functions) are filtered at count=0; games without a gameId produce no candidates
    const link2 = await screen.findByText('切换到 demo/prod2（2 函数）', undefined, {
      timeout: 5000,
    });
    expect(screen.getByText('切换到 demo/stage（1 函数）')).toBeInTheDocument();
    fireEvent.click(link2);
    // setScope applied + onReload -> listDescriptors re-fetches (the second call returns fns -> the tree renders)
    await waitFor(() => expect(screen.getByText('player (2)')).toBeInTheDocument(), {
      timeout: 5000,
    });
    expect(mockedList).toHaveBeenCalledTimes(2);
  });

  it('空 scope（无 gameId/env）：空态文案以 ? 占位', async () => {
    // setScope is merge semantics; the key clears only when undefined is passed explicitly
    setScope({ gameId: undefined, env: undefined });
    renderPanel();
    await screen.findByText('当前 scope（?/?）没有函数契约', undefined, { timeout: 5000 });
  });

  it('其他 scope 也无函数：出提示文案（games 缺省兜底空表）', async () => {
    mockedGames.mockResolvedValue({});
    renderPanel();
    await screen.findByText('其他 scope 也没有函数——请先通过 SDK/OpenAPI 注册函数', undefined, {
      timeout: 5000,
    });
  });

  it('getMyGames 失败：回退空表 + 提示文案', async () => {
    mockedGames.mockRejectedValue(new Error('boom'));
    renderPanel();
    await screen.findByText('其他 scope 也没有函数——请先通过 SDK/OpenAPI 注册函数', undefined, {
      timeout: 5000,
    });
  });
});

describe('ComponentPanel 函数树兜底分支', () => {
  it('operation 为空的描述符：叶子标签回退 id 末段', async () => {
    mockedList.mockResolvedValue([fn('player.legacy', '', 'player')]);
    renderPanel();
    // Empty f.operation -> label falls back to f.id.split('.').pop()
    expect(await screen.findByText('legacy')).toBeInTheDocument();
  });
});

/**
 * MenuTree interaction and drag glue coverage:
 * 1. buildDropHandler normalization of antd Tree drop info (missing-pos
 *    tolerance, illegal drop does not invoke the callback);
 * 2. tree node switcher collapse/re-expand (onExpand controlled write-back);
 * 3. the action-area container and the add-submenu button block selection
 *    bubbling from the tree node (stopPropagation);
 * 4. clicking cancel on the delete Popconfirm does not trigger onDelete
 *    (onCancel only stops bubbling);
 * 5. all branches of the mounted page sort comparator (order defaulting to
 *    0 / pageKey tie-break), archived badge, sortOrder=0 renders no sort label.
 *
 * Branch coverage notes (v8 coverage): the `node.key ?? ''` nullish side of
 * `nodeDraggable` at L279 is structurally unreachable -- treeData is built by
 * this component and keys are always String(id) / `page:${pageKey}` strings;
 * no node lacks a key.
 */
import React from 'react';
import { render, screen, fireEvent, waitFor, within, configure } from '@testing-library/react';
import MenuTree, { buildDropHandler, type MenuMountedPage } from '../MenuTree';
import type { MenuItem } from '@/services/api/menu';

/**
 * Collect the ICU placeholder interpolation calls received by formatMessage.
 *
 * Real react-intl throws a MISSING_VALUE parse error (onError fires) when
 * defaultMessage contains `{order}` but values is missing, and renders
 * `{order}` verbatim. This file's earlier mock only returned defaultMessage
 * and dropped values, effectively hiding the missing-values bug for the
 * component -- which stayed on the broken `formatMessage(...).replace('{order}', n)`
 * pattern for a long time (docs/BUGS.md BUG-004). Keeping values and recording
 * the calls lets the regression test actually assert the interpolation path.
 */
const intlCalls: { id: string; defaultMessage: string; values?: Record<string, unknown> }[] = [];

jest.mock('@umijs/max', () => ({
  // localizedText rendering needs a locale; formatMessage semantics match
  // tests/setupTests.jsx ({placeholder} interpolation from values)
  useIntl: () => ({
    locale: 'zh-CN',
    formatMessage: (
      descriptor: { id: string; defaultMessage: string },
      values?: Record<string, unknown>,
    ) => {
      intlCalls.push({ id: descriptor.id, defaultMessage: descriptor.defaultMessage, values });
      return Object.entries(values || {}).reduce(
        (msg, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        descriptor.defaultMessage,
      );
    },
  }),
}));

/** Clear the intl call log before each render. */
function resetIntlCalls(): void {
  intlCalls.length = 0;
}

// Under coverage instrumentation the tree collapse animation (rc-motion deadline) is slower: widen the wait
configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

/** Build a MenuItem (defaults: top level, visible, no children, order 1). */
function makeNode(
  overrides: Partial<MenuItem> & Pick<MenuItem, 'id' | 'menuKey' | 'labels'>,
): MenuItem {
  return { parentId: null, sortOrder: 1, isVisible: true, children: [], ...overrides };
}

const treeItems: MenuItem[] = [
  makeNode({
    id: 1,
    menuKey: 'resource',
    labels: { 'zh-CN': '资源管理' },
    sortOrder: 1,
    children: [
      makeNode({
        id: 2,
        menuKey: 'player',
        labels: { 'zh-CN': '玩家管理' },
        parentId: 1,
        sortOrder: 1,
      }),
    ],
  }),
  makeNode({ id: 3, menuKey: 'secret', labels: { 'zh-CN': '机密' }, sortOrder: 2 }),
];

interface TreeHandlers {
  onEdit: jest.Mock;
  onDelete: jest.Mock;
  onMove: jest.Mock;
}

function renderTree(
  handlers: Partial<TreeHandlers & { pages?: MenuMountedPage[] }> = {},
): TreeHandlers {
  const merged: TreeHandlers = {
    onEdit: jest.fn(),
    onDelete: jest.fn(),
    onMove: jest.fn(),
    ...handlers,
  };
  const { pages, ...treeHandlers } = handlers;
  render(
    <MenuTree
      items={treeItems}
      pages={pages ?? []}
      canManage
      onEdit={merged.onEdit}
      onDelete={merged.onDelete}
      onMove={merged.onMove}
    />,
  );
  return merged;
}

const mountedPages: MenuMountedPage[] = [
  {
    pageKey: 'operation--player.ban',
    type: 'operation',
    menuId: 2,
    title: { 'zh-CN': '封禁玩家' },
    status: 'published',
    order: 3,
  },
  {
    pageKey: 'resource--player',
    type: 'resource',
    menuId: 2,
    title: { 'zh-CN': '玩家列表' },
    status: 'draft',
  },
];

/** Grab the expand switcher of the resource-management row (with controlled expansion, collapsed/expanded state is expressed via class). */
const getResourceSwitcher = (): HTMLElement => {
  const row = screen.getByText('资源管理').closest('.ant-tree-treenode');
  const switcher = row?.querySelector('.ant-tree-switcher');
  expect(switcher).not.toBeNull();
  return switcher as HTMLElement;
};

describe('buildDropHandler 拖拽胶水', () => {
  it('drop info 缺 pos 时容错按顶级定位，inside 放置回调 onMove', () => {
    const onMove = jest.fn();
    const handler = buildDropHandler(treeItems, onMove);

    // pos missing (optional per the TreeDropInfo contract): '' -> [''] -> treated as top-level position 0, relative=0;
    // dropToGap=false -> position='inside': confidential(3) dropped inside resource-mgmt(1)
    handler({ node: { key: 1 }, dragNode: { key: 3 }, dropPosition: 0, dropToGap: false });

    expect(onMove).toHaveBeenCalledTimes(1);
    expect(onMove).toHaveBeenCalledWith([{ id: 3, parentId: 1, sortOrder: 2 }]);
  });

  it('无效 drop（拖到自身）计算不出更新时不回调 onMove', () => {
    const onMove = jest.fn();
    const handler = buildDropHandler(treeItems, onMove);

    handler({ node: { key: 1, pos: '0' }, dragNode: { key: 1 }, dropPosition: 1, dropToGap: true });

    expect(onMove).not.toHaveBeenCalled();
  });
});

describe('MenuTree 节点交互', () => {
  it('点击 switcher 收起子级，再次点击恢复（onExpand 回写受控展开）', async () => {
    renderTree();
    expect(screen.getByText('玩家管理')).toBeInTheDocument();

    // Collapse resource-mgmt: the child player-mgmt unmounts with it
    fireEvent.click(getResourceSwitcher());
    await waitFor(() => expect(getResourceSwitcher()).toHaveClass('ant-tree-switcher_close'));
    await waitFor(() => expect(screen.queryByText('玩家管理')).not.toBeInTheDocument());

    // Click again to restore the expanded state
    fireEvent.click(getResourceSwitcher());
    await waitFor(() => expect(screen.getByText('玩家管理')).toBeInTheDocument());
  });

  it('点击操作区容器空白不选中树节点（Space onClick stopPropagation）', () => {
    renderTree();
    const addChild = screen.getAllByRole('button', { name: /加子菜单/ })[0];
    // The Space(size=0) root that hosts the button (where onClick is bound)
    const spaceRoot = addChild.closest('.ant-space-item')?.parentElement;
    expect(spaceRoot).not.toBeNull();

    fireEvent.click(spaceRoot as HTMLElement);
    // Bubbling blocked: the tree node does not enter the selected state (the selected class sits on the content wrapper)
    expect(document.querySelector('.ant-tree-node-selected')).toBeNull();

    // Control group: clicking the title area directly selects the node
    fireEvent.click(screen.getByText('资源管理'));
    expect(document.querySelector('.ant-tree-node-selected')).not.toBeNull();
  });

  it('加子菜单按钮以 createChild 模式回调 onEdit，且不触发节点选中', () => {
    const handlers = renderTree();
    fireEvent.click(screen.getAllByRole('button', { name: /加子菜单/ })[0]);
    expect(handlers.onEdit).toHaveBeenCalledWith(
      expect.objectContaining({ id: 1, menuKey: 'resource' }),
      'createChild',
    );
    // stopPropagation inside the button onClick: no bubbling into a node selection
    expect(document.querySelector('.ant-tree-treenode.ant-tree-node-selected')).toBeNull();
  });

  it('删除 Popconfirm 点取消不触发删除（onCancel 仅阻断冒泡）', async () => {
    const handlers = renderTree();
    fireEvent.click(screen.getAllByRole('button', { name: /删\s*除/ })[0]);

    const popover = document.querySelector('.ant-popover');
    expect(popover).not.toBeNull();
    const cancel = within(popover as HTMLElement).getByRole('button', { name: /取\s*消|Cancel/ });
    fireEvent.click(cancel);

    expect(handlers.onDelete).not.toHaveBeenCalled();
    // After cancel the Popconfirm closes (during the leave animation the node stays in the DOM with a hidden class; assert no visible popover)
    await waitFor(() =>
      expect(document.querySelector('.ant-popover:not(.ant-popover-hidden)')).toBeNull(),
    );
  });
});

describe('挂载页面叶子展示', () => {
  it('已发布/草稿页面作为只读叶子挂在菜单节点下，带状态徽标与排序值', () => {
    renderTree({ pages: mountedPages });
    expect(screen.getByText('封禁玩家')).toBeInTheDocument();
    expect(screen.getByText('玩家列表')).toBeInTheDocument();
    expect(screen.getByText('已发布')).toBeInTheDocument();
    expect(screen.getByText('草稿')).toBeInTheDocument();
    expect(screen.getByText('发布后才会出现在控制台导航')).toBeInTheDocument();
    expect(screen.getByText('排序 3')).toBeInTheDocument();
  });

  /**
   * BUG-004 regression: the sort label must pass `{order}` through intl values.
   *
   * The component once used `formatMessage({ defaultMessage: '<CJK sort label> {order}' }).replace(...)`:
   * real react-intl throws a MISSING_VALUE parse error over the missing values
   * (console error), then .replace patches up the visible text. Two assertions:
   * (1) the placeholder goes through values; (2) the rendered result comes from
   * intl interpolation and the page no longer replaces it itself.
   */
  it('排序标签的 {order} 经 intl values 传入，不靠组件侧 replace 兜底', () => {
    resetIntlCalls();
    renderTree({ pages: mountedPages });

    const orderCalls = intlCalls.filter((c) => c.id === 'pages.menuManagement.page.order');
    expect(orderCalls.length).toBeGreaterThan(0);
    // Every call containing {order} must carry the order value -- omitting it triggers MISSING_VALUE.
    for (const call of orderCalls) {
      expect(call.defaultMessage).toContain('{order}');
      expect(call.values).toHaveProperty('order');
      expect(typeof call.values?.order).toBe('number');
    }
    // The interpolated visible text is produced by intl
    expect(screen.getByText('排序 3')).toBeInTheDocument();
  });

  it('页面叶子不参与拖拽（nodeDraggable 排除 page: 前缀）', () => {
    renderTree({ pages: mountedPages });
    const pageNode = screen.getByText('封禁玩家').closest('.ant-tree-treenode');
    const draggableEl = pageNode?.querySelector('[draggable="true"]');
    expect(draggableEl).toBeNull();
  });

  it('点击「编辑页面」回调 onEditPage(pageKey)', () => {
    const onEditPage = jest.fn();
    // Render the tree with onEditPage directly
    render(
      <MenuTree
        items={treeItems}
        pages={mountedPages}
        canManage
        onEdit={jest.fn()}
        onDelete={jest.fn()}
        onMove={jest.fn()}
        onEditPage={onEditPage}
      />,
    );
    const banRow = screen.getByText('封禁玩家').closest('.ant-tree-treenode');
    fireEvent.click(within(banRow as HTMLElement).getByText('编辑页面'));
    expect(onEditPage).toHaveBeenCalledWith('operation--player.ban');
  });

  it('同菜单多页排序：order 升序、缺省 order 兜底 0、同序按 pageKey 字典序决胜', () => {
    // Four pages cover every comparator branch: (5,5)/(missing,missing) hit the ||
    // right side localeCompare, (5,missing)/(missing,5) hit both ?? fallbacks and the || left-side short circuit
    renderTree({
      pages: [
        {
          pageKey: 'zz--late',
          type: 'resource',
          menuId: 1,
          title: { 'zh-CN': '丁页' },
          status: 'draft',
        },
        {
          pageKey: 'aa--early',
          type: 'resource',
          menuId: 1,
          title: { 'zh-CN': '甲页' },
          status: 'draft',
        },
        {
          pageKey: 'mm--mid',
          type: 'operation',
          menuId: 1,
          title: { 'zh-CN': '丙页' },
          status: 'draft',
          order: 5,
        },
        {
          pageKey: 'nn--mid',
          type: 'operation',
          menuId: 1,
          title: { 'zh-CN': '乙页' },
          status: 'draft',
          order: 5,
        },
      ],
    });

    // Expected order: aa--early(0) < zz--late(0, pageKey tie-break) < mm--mid(5) < nn--mid(5, tie-break)
    const rowOf = (label: string): HTMLElement => {
      const row = screen.getByText(label).closest('.ant-tree-treenode');
      expect(row).not.toBeNull();
      return row as HTMLElement;
    };
    const [jia, ding, bing, yi] = ['甲页', '丁页', '丙页', '乙页'].map(rowOf);
    const follows = (a: HTMLElement, b: HTMLElement) =>
      (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
    expect(follows(jia, ding)).toBe(true);
    expect(follows(ding, bing)).toBe(true);
    expect(follows(bing, yi)).toBe(true);
  });

  it('archived 状态页面：默认徽标「已下架」，不渲染草稿提示', () => {
    renderTree({
      pages: [
        {
          pageKey: 'legacy--page',
          type: 'resource',
          menuId: 2,
          title: { 'zh-CN': '下架页' },
          status: 'archived',
        },
      ],
    });
    expect(screen.getByText('下架页')).toBeInTheDocument();
    expect(screen.getByText('已下架')).toBeInTheDocument();
    expect(screen.queryByText('发布后才会出现在控制台导航')).not.toBeInTheDocument();
  });

  it('sortOrder 为 0 的菜单节点不渲染排序标签（truthy 判断）', () => {
    render(
      <MenuTree
        items={[
          makeNode({ id: 9, menuKey: 'zero', labels: { 'zh-CN': '零序菜单' }, sortOrder: 0 }),
        ]}
        pages={[]}
        canManage
        onEdit={jest.fn()}
        onDelete={jest.fn()}
        onMove={jest.fn()}
      />,
    );
    expect(screen.getByText('零序菜单')).toBeInTheDocument();
    expect(screen.queryByText('排序 0')).not.toBeInTheDocument();
  });
});

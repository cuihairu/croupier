import type { MenuItem } from '@/services/api/menu';
import { computeDragUpdates } from '../sortUtils';
import { buildDropHandler } from '../MenuTree';

/**
 * Branch-coverage registry (v8 coverage, the 2026-09 round) -- the defense
 * branches below are structurally unreachable by source-invariant reasoning
 * and cannot be reached by added tests (kept as-is under the "tests only, no
 * production-logic changes" constraint):
 * - L45 isDescendant's `!ancestor`: called only at L61 with
 *   ancestorKey=dragKey, already proven present in flat by L57-59;
 *   `flatten().get(...).node` is always truthy;
 * - L70 `!childrenLists.has(null)`: L69's `collect(items, null)` writes the
 *   null key unconditionally;
 * - L75 `childrenLists.get(oldParent) ?? []`: oldParent=drag.parent is either
 *   null or a tree node id; collect has registered keys for both;
 * - L81 `get(targetParent) ?? []`: targetParent is dropKey (inside) or
 *   drop.parent; likewise always registered;
 * - L89 `insertAt < 0`: inside takes targetList.length; for before/after,
 *   targetList is drop.parent's child list and drop is necessarily in it (the
 *   consistency of flatten's parent assignment), so findIndex >= 0;
 * - L94 emit's `get(parent) ?? []`: parent is oldParent or targetParent,
 *   likewise always registered.
 */

function node(id: number, children: MenuItem[] = [], parentId: number | null = null): MenuItem {
  return {
    id,
    parentId,
    menuKey: `key-${id}`,
    labels: { 'zh-CN': `菜单${id}` },
    sortOrder: 0,
    isVisible: true,
    children,
  };
}

function withParent(nodes: MenuItem[], parent: number | null): MenuItem[] {
  return nodes.map((n) => ({ ...n, parentId: parent, children: withParent(n.children, n.id) }));
}

// structure:
// top level: A(1) B(2)
// under A: C(3) D(4)
function buildTree(): MenuItem[] {
  return withParent([node(1, [node(3), node(4)]), node(2)], null);
}

describe('computeDragUpdates', () => {
  it('同级内 before 重排：顺序号整体重写', () => {
    const items = buildTree();
    // drag D(4) before C(3) (same level)
    const updates = computeDragUpdates(items, { dragKey: 4, dropKey: 3, position: 'before' });
    expect(updates).toEqual([
      { id: 4, parentId: 1, sortOrder: 1 },
      { id: 3, parentId: 1, sortOrder: 2 },
    ]);
  });

  it('同级内 after 重排', () => {
    const items = buildTree();
    // drag C(3) after D(4) -> D C
    const updates = computeDragUpdates(items, { dragKey: 3, dropKey: 4, position: 'after' });
    expect(updates).toEqual([
      { id: 4, parentId: 1, sortOrder: 1 },
      { id: 3, parentId: 1, sortOrder: 2 },
    ]);
  });

  it('inside：拖入节点成为其子级（parentId 变化 + 两级顺序重写）', () => {
    const items = buildTree();
    // drag top-level B(2) inside A(1)
    const updates = computeDragUpdates(items, { dragKey: 2, dropKey: 1, position: 'inside' });
    expect(updates).toEqual([
      // the old parent's (top level) remaining nodes reorder
      { id: 1, parentId: null, sortOrder: 1 },
      // the target parent's children reorder + the moved node sorts last
      { id: 3, parentId: 1, sortOrder: 1 },
      { id: 4, parentId: 1, sortOrder: 2 },
      { id: 2, parentId: 1, sortOrder: 3 },
    ]);
    const moved = updates?.find((u) => u.id === 2);
    expect(moved?.parentId).toBe(1);
  });

  it('跨父级 before：新旧父级顺序都重写', () => {
    const items = buildTree();
    // drag C(3) under A before top-level B(2)
    const updates = computeDragUpdates(items, { dragKey: 3, dropKey: 2, position: 'before' });
    expect(updates).toEqual([
      { id: 4, parentId: 1, sortOrder: 1 },
      { id: 1, parentId: null, sortOrder: 1 },
      { id: 3, parentId: null, sortOrder: 2 },
      { id: 2, parentId: null, sortOrder: 3 },
    ]);
  });

  it('拖到自身子孙上返回 null（防环）', () => {
    const items = buildTree();
    expect(computeDragUpdates(items, { dragKey: 1, dropKey: 3, position: 'inside' })).toBeNull();
    expect(computeDragUpdates(items, { dragKey: 1, dropKey: 4, position: 'after' })).toBeNull();
  });

  it('拖到自身返回 null；未知 key 返回 null', () => {
    const items = buildTree();
    expect(computeDragUpdates(items, { dragKey: 1, dropKey: 1, position: 'after' })).toBeNull();
    expect(computeDragUpdates(items, { dragKey: 99, dropKey: 1, position: 'after' })).toBeNull();
    expect(computeDragUpdates(items, { dragKey: 1, dropKey: 99, position: 'inside' })).toBeNull();
  });

  it('不影响未受影响的兄弟分支', () => {
    const items = buildTree();
    // C(3) after D(4) -> a same-level swap; B(2) does not appear in the update
    const updates = computeDragUpdates(items, { dragKey: 3, dropKey: 4, position: 'after' });
    expect(updates?.map((u) => u.id)).not.toContain(2);
  });
});

describe('buildDropHandler（MenuTree onDrop 胶水）', () => {
  it('dropToGap + dropPosition 相对节点 pos 解析 before/after', () => {
    const items = buildTree();
    const onMove = jest.fn();
    const handler = buildDropHandler(items, onMove);

    // node D(4) pos '0-0-1': dropPosition = 1 -> relative = 1-1 = 0 -> after
    handler({
      node: { key: '4', pos: '0-0-1' },
      dragNode: { key: '3' },
      dropPosition: 1,
      dropToGap: true,
    });
    expect(onMove).toHaveBeenCalledWith(
      expect.arrayContaining([
        { id: 4, parentId: 1, sortOrder: 1 },
        { id: 3, parentId: 1, sortOrder: 2 },
      ]),
    );
    onMove.mockClear();

    // dropPosition = 0 → relative = 0-1 = -1 → before
    handler({
      node: { key: '4', pos: '0-0-1' },
      dragNode: { key: '3' },
      dropPosition: 0,
      dropToGap: true,
    });
    expect(onMove).toHaveBeenCalledWith(
      expect.arrayContaining([
        { id: 3, parentId: 1, sortOrder: 1 },
        { id: 4, parentId: 1, sortOrder: 2 },
      ]),
    );
  });

  it('dropToGap=false 归一为 inside；非法拖拽不触发 onMove', () => {
    const items = buildTree();
    const onMove = jest.fn();
    const handler = buildDropHandler(items, onMove);

    // dropping onto own descendants (A onto C) -> rejected
    handler({
      node: { key: '3', pos: '0-0-0' },
      dragNode: { key: '1' },
      dropPosition: 0,
      dropToGap: false,
    });
    expect(onMove).not.toHaveBeenCalled();

    // dropping onto itself -> rejected
    handler({
      node: { key: '1', pos: '0-0' },
      dragNode: { key: '1' },
      dropPosition: 1,
      dropToGap: true,
    });
    expect(onMove).not.toHaveBeenCalled();

    // inside: drag B(2) into A(1)
    handler({
      node: { key: '1', pos: '0-0' },
      dragNode: { key: '2' },
      dropPosition: 0,
      dropToGap: false,
    });
    expect(onMove).toHaveBeenCalledTimes(1);
    const updates = onMove.mock.calls[0][0];
    expect(updates).toEqual(
      expect.arrayContaining([expect.objectContaining({ id: 2, parentId: 1 })]),
    );
  });

  it('无变化（放在原位）不触发 onMove', () => {
    const items = buildTree();
    // the fixtures' sortOrder reset to the real values 1..2 (the filter logic compares the original sortOrder)
    items[0].children[0].sortOrder = 1;
    items[0].children[1].sortOrder = 2;
    const onMove = jest.fn();
    const handler = buildDropHandler(items, onMove);
    // C(3) before D(4) = the original position
    handler({
      node: { key: '4', pos: '0-0-1' },
      dragNode: { key: '3' },
      dropPosition: 0,
      dropToGap: true,
    });
    expect(onMove).not.toHaveBeenCalled();
  });
});

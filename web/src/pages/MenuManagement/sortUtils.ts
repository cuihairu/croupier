import type { MenuItem } from '@/services/api/menu';

/**
 * Pure logic for menu-tree drag sorting: translates antd Tree's onDrop semantics into
 * a list of new (parentId, sortOrder) pairs for the affected nodes, submitted to the API in order.
 * Pure functions with no side effects, easy to unit test.
 */

/** The placement semantics after MenuTree's normalization. */
export type DropPosition = 'before' | 'after' | 'inside';

export interface DragDropPlan {
  dragKey: number;
  dropKey: number;
  position: DropPosition;
}

/** One node's new position (parentId=null means top level). */
export interface SortUpdate {
  id: number;
  parentId: number | null;
  sortOrder: number;
}

interface FlatNode {
  node: MenuItem;
  parent: number | null;
}

function flatten(items: MenuItem[]): Map<number, FlatNode> {
  const out = new Map<number, FlatNode>();
  const walk = (nodes: MenuItem[], parent: number | null) => {
    for (const node of nodes) {
      out.set(node.id, { node, parent });
      walk(node.children, node.id);
    }
  };
  walk(items, null);
  return out;
}

/** Whether dropKey is a descendant of dragKey (dropping into one's own subtree forms a cycle and must be rejected). */
function isDescendant(items: MenuItem[], ancestorKey: number, targetKey: number): boolean {
  const ancestor = flatten(items).get(ancestorKey)?.node;
  if (!ancestor) return false;
  const walk = (nodes: MenuItem[]): boolean =>
    nodes.some((n) => n.id === targetKey || walk(n.children));
  return walk(ancestor.children);
}

/**
 * Computes the position updates after a drag. A null return means illegal or a no-op;
 * a returned list covers all children of the affected parents (order numbers renumbered to 1..n).
 */
export function computeDragUpdates(items: MenuItem[], plan: DragDropPlan): SortUpdate[] | null {
  const flat = flatten(items);
  const drag = flat.get(plan.dragKey);
  const drop = flat.get(plan.dropKey);
  if (!drag || !drop) return null;
  if (plan.dragKey === plan.dropKey) return null;
  if (isDescendant(items, plan.dragKey, plan.dropKey)) return null;

  // Simulates the move over a snapshot of "parent -> ordered child list"
  const childrenLists = new Map<number | null, MenuItem[]>();
  const collect = (nodes: MenuItem[], parent: number | null) => {
    childrenLists.set(parent, [...nodes]);
    for (const node of nodes) collect(node.children, node.id);
  };
  collect(items, null);
  if (!childrenLists.has(null)) childrenLists.set(null, []);

  const oldParent = drag.parent;
  const targetParent = plan.position === 'inside' ? plan.dropKey : drop.parent;

  const oldList = childrenLists.get(oldParent) ?? [];
  childrenLists.set(
    oldParent,
    oldList.filter((n) => n.id !== plan.dragKey),
  );

  const targetList = childrenLists.get(targetParent) ?? [];
  const dropIndex = targetList.findIndex((n) => n.id === plan.dropKey);
  const insertAt =
    plan.position === 'inside'
      ? targetList.length
      : plan.position === 'before'
        ? dropIndex
        : dropIndex + 1;
  targetList.splice(insertAt < 0 ? targetList.length : insertAt, 0, drag.node);
  childrenLists.set(targetParent, targetList);

  const updates: SortUpdate[] = [];
  const emit = (parent: number | null) => {
    const list = childrenLists.get(parent) ?? [];
    list.forEach((node, index) => {
      const next: SortUpdate = { id: node.id, parentId: parent, sortOrder: index + 1 };
      const before = flat.get(node.id);
      // Filters out unchanged nodes: if neither parentId nor sortOrder changed, nothing needs submitting
      if (before && before.parent === next.parentId && before.node.sortOrder === next.sortOrder) {
        return;
      }
      updates.push(next);
    });
  };
  emit(oldParent);
  if (targetParent !== oldParent) emit(targetParent);
  return updates;
}

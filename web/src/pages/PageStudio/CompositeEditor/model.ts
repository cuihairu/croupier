/** Composite page editor V3: the page component tree model (edit view) and pure tree operations. */

export type ComponentType =
  | 'fnTable'
  | 'fnForm'
  | 'fnFields'
  | 'staticForm'
  | 'button'
  | 'modal'
  | 'container'
  | 'tabs'
  | 'text';

/** Event actions: targets are always node ids (openModal -> a modal node; runBinding/refreshNode -> fn* nodes). */
export type ActionSpec =
  | { kind: 'openModal'; target: string }
  | { kind: 'runBinding'; target: string }
  | { kind: 'refreshNode'; target: string };

export type PageNode = {
  id: string;
  type: ComponentType;
  props: Record<string, unknown>;
  /** Only container/tabs/modal have children (V1: container is one level,
   * modal only holds a fnForm, tabs only hold containers=pages). */
  children?: PageNode[];
};

let counter = 0;
/** Stable and readable node ids (test-friendly; no nanoid dependency). */
export function nodeId(prefix = 'n'): string {
  counter += 1;
  return `${prefix}-${Date.now().toString(36)}${counter.toString(36)}`;
}

/** Construct a tabs container node (V2): comes with 2 empty pages
 * (children=container, each page's title=tab label). The click and drag-in
 * entries share this — scaffoldProps only produces props; the page subtree
 * is filled in at the node-construction layer. */
export function scaffoldTabsNode(): PageNode {
  const page = (title: string): PageNode => ({
    id: nodeId('container'),
    type: 'container',
    props: { title, span: 24 },
    children: [],
  });
  return {
    id: nodeId('tabs'),
    type: 'tabs',
    props: { span: 24 },
    children: [page('页签 1'), page('页签 2')],
  };
}

export function findNode(nodes: PageNode[], id: string): PageNode | undefined {
  for (const n of nodes) {
    if (n.id === id) return n;
    if (n.children) {
      const hit = findNode(n.children, id);
      if (hit) return hit;
    }
  }
  return undefined;
}

export function findParent(nodes: PageNode[], id: string): PageNode[] | undefined {
  for (const n of nodes) {
    if (n.id === id) return nodes;
    if (n.children) {
      const hit = findParent(n.children, id);
      if (hit) return hit;
    }
  }
  return undefined;
}

/** Insert at the end of the specified parent's children (root level when parentId is empty). */
export function insertNode(nodes: PageNode[], node: PageNode, parentId?: string): PageNode[] {
  if (!parentId) return [...nodes, node];
  const walk = (list: PageNode[]): PageNode[] =>
    list.map((n) => {
      if (n.id === parentId) return { ...n, children: [...(n.children ?? []), node] };
      if (n.children) return { ...n, children: walk(n.children) };
      return n;
    });
  return walk(nodes);
}

/** Insert after the specified sibling node (whole-tree search). */
export function insertAfter(nodes: PageNode[], node: PageNode, afterId: string): PageNode[] {
  const walk = (list: PageNode[]): PageNode[] => {
    const idx = list.findIndex((n) => n.id === afterId);
    if (idx !== -1) {
      const next = [...list];
      next.splice(idx + 1, 0, node);
      return next;
    }
    return list.map((n) => (n.children ? { ...n, children: walk(n.children) } : n));
  };
  return walk(nodes);
}

/** Delete a node (with its subtree) and prune dangling bindings in the tree
 * that point at the deleted node: an event action's (onClick/onSuccess etc.
 * ActionSpec values) target becoming invalid -> remove that action; invalid
 * steps in the action chain are dropped; a table rowActions targetSection
 * becoming invalid -> remove that row action. Returns [new tree, whether it
 * deleted anything]; a no-op keeps the original reference. */
export function removeNode(nodes: PageNode[], id: string): [PageNode[], boolean] {
  if (!findNode(nodes, id)) return [nodes, false];
  const walk = (list: PageNode[]): PageNode[] =>
    list
      .filter((n) => n.id !== id)
      .map((n) => (n.children ? { ...n, children: walk(n.children) } : n));
  return [pruneDanglingBindings(walk(nodes)), true];
}

/** Prune dangling action bindings in the tree (target id no longer in the tree). */
export function pruneDanglingBindings(nodes: PageNode[]): PageNode[] {
  const alive = new Set<string>();
  const collect = (list: PageNode[]) => {
    for (const n of list) {
      alive.add(n.id);
      if (n.children) collect(n.children);
    }
  };
  collect(nodes);

  const cleanAction = (v: unknown): unknown => {
    if (!v || typeof v !== 'object') return v;
    const a = v as { kind?: unknown; target?: unknown; chain?: unknown };
    // Only recognize action shapes (kind is a known action type; aligned with actions.ts ActionKind)
    if (
      typeof a.kind !== 'string' ||
      !['openModal', 'closeModal', 'runBinding', 'refreshNode', 'navigate', 'showMessage'].includes(
        a.kind,
      )
    )
      return v;
    // Target dangling -> the whole action is void
    if (typeof a.target === 'string' && a.target && !alive.has(a.target)) return undefined;
    // Action chain: drop dangling steps
    if (Array.isArray(a.chain)) {
      const chain = (a.chain as Array<{ target?: unknown }>).filter(
        (s) => typeof s?.target !== 'string' || !s.target || alive.has(s.target),
      );
      if (chain.length !== (a.chain as unknown[]).length) {
        return { ...a, chain: chain.length ? chain : undefined };
      }
    }
    return v;
  };

  const cleanNode = (n: PageNode): PageNode => {
    let props = n.props;
    let changed = false;
    const next: Record<string, unknown> = { ...props };
    for (const [k, v] of Object.entries(props)) {
      if (k === 'rowActions' && Array.isArray(v)) {
        // Row actions: targetSection points at a dialog; when dangling, drop that action item
        const kept = (v as Array<{ targetSection?: string }>).filter(
          (a) => !a?.targetSection || alive.has(a.targetSection),
        );
        if (kept.length !== v.length) {
          next[k] = kept;
          changed = true;
        }
        continue;
      }
      const cleaned = cleanAction(v);
      if (cleaned !== v) {
        if (cleaned === undefined) delete next[k];
        else next[k] = cleaned;
        changed = true;
      }
    }
    if (changed) props = next as PageNode['props'];
    const children = n.children?.map(cleanNode);
    if (!changed && children === n.children) return n;
    return { ...n, props, ...(children ? { children } : {}) };
  };
  return nodes.map(cleanNode);
}

/** Duplicate a node (with its subtree), inserted after the original node; new ids are uniformly regenerated. */
export function duplicateNode(nodes: PageNode[], id: string): PageNode[] {
  const walk = (list: PageNode[]): PageNode[] => {
    const idx = list.findIndex((n) => n.id === id);
    if (idx !== -1) {
      const copy = cloneWithNewIds(list[idx]);
      const next = [...list];
      next.splice(idx + 1, 0, copy);
      return next;
    }
    return list.map((n) => (n.children ? { ...n, children: walk(n.children) } : n));
  };
  return walk(nodes);
}

/** Clone a subtree: deep-copy, then uniformly regenerate ids and remap
 * references **inside the subtree** — on* event action main/step targets,
 * refreshOnNode, inputAssignments.sourceNodeId, and
 * rowActions.targetSection point at copy nodes; references pointing outside
 * the subtree are kept as-is (an idMap miss keeps the original value). The
 * declared sectionKey is not inherited (the caller's assignVarNames
 * renames it); references to variables (expressions/bare references) also
 * keep pointing at the original variables. */
function cloneWithNewIds(n: PageNode): PageNode {
  const copy = structuredCloneCompat(n);
  const idMap = new Map<string, string>();
  const preassign = (node: PageNode) => {
    idMap.set(node.id, nodeId(node.type));
    node.children?.forEach(preassign);
  };
  preassign(copy);
  /** id-reference remapping: inside the subtree -> copy ids; outside the subtree -> keep as-is. */
  const remapId = (v: unknown): unknown => (typeof v === 'string' ? (idMap.get(v) ?? v) : v);
  const remap = (node: PageNode) => {
    // Strip the declared key (copies don't inherit it; it would conflict with the original; the caller renames it)
    const { sectionKey: _dropped, ...rest } = node.props as Record<string, unknown>;
    void _dropped;
    node.props = rest as PageNode['props'];
    node.id = idMap.get(node.id) ?? nodeId(node.type);
    const props = node.props as Record<string, unknown>;
    for (const key of Object.keys(props)) {
      const val = props[key];
      if (!val || typeof val !== 'object' || Array.isArray(val)) continue;
      // on* event actions: main action target + chain step targets
      if (key.startsWith('on')) {
        const act = val as { target?: unknown; chain?: Array<{ target?: unknown }> };
        if (typeof act.target === 'string') act.target = remapId(act.target);
        for (const step of Array.isArray(act.chain) ? act.chain : []) {
          if (typeof step.target === 'string') step.target = remapId(step.target);
        }
      }
    }
    // Array-form references (refreshOnNode / inputAssignments / rowActions)
    if (Array.isArray(props.refreshOnNode)) {
      props.refreshOnNode = (props.refreshOnNode as unknown[]).map(remapId);
    }
    if (Array.isArray(props.inputAssignments)) {
      props.inputAssignments = (props.inputAssignments as Array<Record<string, unknown>>).map(
        (m) => ({ ...m, sourceNodeId: remapId(m.sourceNodeId) }),
      );
    }
    if (Array.isArray(props.rowActions)) {
      props.rowActions = (props.rowActions as Array<Record<string, unknown>>).map((ra) => ({
        ...ra,
        targetSection: remapId(ra.targetSection),
      }));
    }
    node.children?.forEach(remap);
  };
  remap(copy);
  return copy;
}
/** Locate the root of the subtree newly inserted between prev and next (duplicate/external-insert scenarios; the first new node in preorder). */
export function findInsertedSubtree(prev: PageNode[], next: PageNode[]): PageNode | undefined {
  const ids = new Set<string>();
  const collect = (l: PageNode[]) =>
    l.forEach((n) => {
      ids.add(n.id);
      if (n.children) collect(n.children);
    });
  collect(prev);
  let found: PageNode | undefined;
  const walk = (l: PageNode[]): boolean => {
    for (const n of l) {
      if (!ids.has(n.id)) {
        found = n;
        return true;
      }
      if (n.children && walk(n.children)) return true;
    }
    return false;
  };
  walk(next);
  return found;
}

/** Replace a subtree by id (reference-equal means the whole tree is returned). */
export function replaceSubtree(nodes: PageNode[], next: PageNode): PageNode[] {
  const walk = (l: PageNode[]): PageNode[] =>
    l.map((n) => (n.id === next.id ? next : n.children ? { ...n, children: walk(n.children) } : n));
  const out = walk(nodes);
  return out === nodes ? [...out] : out;
}

/** Move among siblings (drag reordering). */
export function moveNode(nodes: PageNode[], id: string, toIndex: number): PageNode[] {
  const walk = (list: PageNode[]): PageNode[] => {
    const idx = list.findIndex((n) => n.id === id);
    if (idx !== -1) {
      if (toIndex < 0 || toIndex >= list.length || idx === toIndex) return list;
      const next = [...list];
      const [item] = next.splice(idx, 1);
      next.splice(toIndex, 0, item);
      return next;
    }
    return list.map((n) => (n.children ? { ...n, children: walk(n.children) } : n));
  };
  return walk(nodes);
}

/** Update node props (shallow merge). When nothing actually changed, return
 * the original reference — setTree short-circuits no-ops on reference
 * equality, avoiding empty patches polluting the undo stack (history
 * snapshots getting crowded out). */
export function updateProps(
  nodes: PageNode[],
  id: string,
  patch: Record<string, unknown>,
): PageNode[] {
  const walk = (list: PageNode[]): PageNode[] => {
    let changed = false;
    const next = list.map((n) => {
      if (n.id === id) {
        let hit = false;
        const props = { ...(n.props as Record<string, unknown>) };
        for (const [k, v] of Object.entries(patch)) {
          if (!Object.is(props[k], v)) {
            props[k] = v;
            hit = true;
          }
        }
        if (!hit) return n;
        changed = true;
        return { ...n, props: props as PageNode['props'] };
      }
      if (n.children) {
        const children = walk(n.children);
        if (children !== n.children) {
          changed = true;
          return { ...n, children };
        }
      }
      return n;
    });
    return changed ? next : list;
  };
  return walk(nodes);
}

export function countNodes(nodes: PageNode[]): number {
  return nodes.reduce((acc, n) => acc + 1 + (n.children ? countNodes(n.children) : 0), 0);
}

/** Structural copy used by duplicateNode (avoids directly relying on structuredClone's compatibility assumptions). */
function structuredCloneCompat<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

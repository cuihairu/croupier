import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type Dispatch,
  type SetStateAction,
} from 'react';
import type { PageNode } from './model';

/** The editor tree history hook: undo/redo (50-step snapshots) + the single entry point for tree changes.
 * - setTree is the only history-aware tree write channel (past/future maintained here); the functional
 *   action is evaluated against treeRef so side effects inside a setState updater do not
 *   push duplicate entries under StrictMode double invocation.
 * - After undo/redo the selection state is cleaned against surviving nodes (guards dangling
 *   selection/multi-select/modal edit state) -- the selection setters are injected by the caller (selection semantics stay with the editor's main page).
 * - Ctrl/Cmd+Z to undo, Ctrl/Cmd+Shift+Z / Ctrl+Y to redo. */
export function useEditorHistory({
  setSelectedId,
  setMultiIds,
  setEditingModalId,
}: {
  setSelectedId: Dispatch<SetStateAction<string | null>>;
  setMultiIds: Dispatch<SetStateAction<Set<string>>>;
  setEditingModalId: Dispatch<SetStateAction<string | null>>;
}) {
  const [tree, setTreeState] = useState<PageNode[]>([]);
  // The undo/redo history (snapshot stack, at most 50 steps)
  const [past, setPast] = useState<PageNode[][]>([]);
  const [future, setFuture] = useState<PageNode[][]>([]);
  const treeRef = useRef(tree);
  treeRef.current = tree;

  /** history-aware setTree: the single entry point for every tree change (the undo/redo safety net).
   * The functional action is evaluated against treeRef (so side effects inside a setState updater
   * do not push duplicates under StrictMode double invocation). The updater is evaluated lazily --
   * capture external mutable refs into local constants first, or the render flush already reads the new tree. */
  const setTree = useCallback((action: SetStateAction<PageNode[]>) => {
    const next =
      typeof action === 'function'
        ? (action as (prev: PageNode[]) => PageNode[])(treeRef.current)
        : action;
    if (next === treeRef.current) return;
    const prevTree = treeRef.current;
    setPast((p) => [...p.slice(-49), prevTree]);
    setFuture(() => []);
    setTreeState(next);
    treeRef.current = next;
  }, []);

  /** After undo/redo the selection state is cleaned against the surviving node set (guards dangling selection/multi-select/modal edit state). */
  const pruneSelection = useCallback(
    (nodes: PageNode[]) => {
      const alive = new Set<string>();
      const walkIds = (list: PageNode[]) => {
        for (const n of list) {
          alive.add(n.id);
          if (n.children) walkIds(n.children);
        }
      };
      walkIds(nodes);
      setSelectedId((cur) => (cur && alive.has(cur) ? cur : null));
      setMultiIds((prev) => {
        const next = new Set([...prev].filter((id) => alive.has(id)));
        return next.size === prev.size ? prev : next;
      });
      setEditingModalId((cur) => (cur && !alive.has(cur) ? null : cur));
    },
    [setEditingModalId, setMultiIds, setSelectedId],
  );

  const undo = useCallback(() => {
    if (past.length === 0) return;
    const prev = past[past.length - 1];
    const cur = treeRef.current;
    setPast((p) => p.slice(0, -1));
    setFuture((f) => [cur, ...f]);
    setTreeState(prev);
    treeRef.current = prev;
    pruneSelection(prev);
  }, [past, pruneSelection]);

  const redo = useCallback(() => {
    if (future.length === 0) return;
    const next = future[0];
    const cur = treeRef.current;
    setFuture((f) => f.slice(1));
    setPast((p) => [...p, cur]);
    setTreeState(next);
    treeRef.current = next;
    pruneSelection(next);
  }, [future, pruneSelection]);

  // Shortcuts: Ctrl/Cmd+Z to undo, Ctrl/Cmd+Shift+Z / Ctrl+Y to redo
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey)) return;
      const k = e.key.toLowerCase();
      if (k === 'y') {
        e.preventDefault();
        redo();
        return;
      }
      if (k !== 'z') return;
      e.preventDefault();
      if (e.shiftKey) redo();
      else undo();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [undo, redo]);

  return { tree, setTree, treeRef, undo, redo, past, future };
}

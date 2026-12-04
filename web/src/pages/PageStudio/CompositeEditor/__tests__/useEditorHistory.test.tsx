/** The useEditorHistory (tree history hook) coverage:
 * setTree (functional / direct set / same-reference skipped
 * / the past capped at 50 steps with truncation / future
 * cleared), undo (empty-stack silence / snapshot restore /
 * future prepend / the selection-cleanup trio -- a dangling
 * selectedId cleared to null / multiIds filtered / a
 * dangling editingModalId cleared while the surviving one
 * stays), redo (empty-stack silence / restore / past
 * append), and the shortcuts (Ctrl+Z undo / Ctrl+Shift+Z
 * and Ctrl+Y redo / no modifier or a non-z key ignored). */
import { act, fireEvent, renderHook } from '@testing-library/react';
import { useEditorHistory } from '../useEditorHistory';
import type { PageNode } from '../model';

const n = (id: string, children: PageNode[] = []): PageNode => ({
  id,
  type: 'text',
  props: {},
  children,
});

function setup() {
  // the selection state is maintained by hand with functional updater semantics (the hook depends only on the Dispatch contract)
  const state = {
    selectedId: null as string | null,
    multiIds: new Set<string>(),
    editingModalId: null as string | null,
  };
  const apply = <T,>(cur: T, action: T | ((prev: T) => T)): T =>
    typeof action === 'function' ? (action as (prev: T) => T)(cur) : action;
  const setSelectedId = jest.fn((a: Parameters<typeof apply<string | null>>[1]) => {
    state.selectedId = apply(state.selectedId, a);
  });
  const setMultiIds = jest.fn((a: Parameters<typeof apply<Set<string>>>[1]) => {
    state.multiIds = apply(state.multiIds, a);
  });
  const setEditingModalId = jest.fn((a: Parameters<typeof apply<string | null>>[1]) => {
    state.editingModalId = apply(state.editingModalId, a);
  });
  const { result } = renderHook(() =>
    useEditorHistory({ setSelectedId, setMultiIds, setEditingModalId }),
  );
  return { state, result };
}

describe('setTree：统一树写入通道', () => {
  it('函数式基于当前树求值；直设同样入栈', () => {
    const h = setup();
    act(() => h.result.current.setTree((prev) => [...prev, n('a')]));
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['a']);
    act(() => h.result.current.setTree([n('b')]));
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['b']);
    expect(h.result.current.past).toHaveLength(2);
  });

  it('同引用跳过（不入栈不清 future）', () => {
    const h = setup();
    act(() => h.result.current.setTree([n('a')]));
    const before = h.result.current.past.length;
    act(() => h.result.current.setTree(h.result.current.tree));
    expect(h.result.current.past).toHaveLength(before);
  });

  it('新变更清空 future', () => {
    const h = setup();
    act(() => h.result.current.setTree([n('a')]));
    act(() => h.result.current.setTree([n('b')]));
    act(() => h.result.current.undo());
    expect(h.result.current.future).toHaveLength(1);
    act(() => h.result.current.setTree([n('c')]));
    expect(h.result.current.future).toHaveLength(0);
  });

  it('past 上限 50 步（最旧快照淘汰）', () => {
    const h = setup();
    for (let i = 0; i < 55; i += 1) {
      act(() => h.result.current.setTree([n(`v${i}`)]));
    }
    expect(h.result.current.past).toHaveLength(50);
    expect(h.result.current.tree[0].id).toBe('v54');
    // undoable down to v4 at the earliest (independent act per step: undo's closure depends on the latest past)
    for (let i = 0; i < 50; i += 1) {
      act(() => h.result.current.undo());
    }
    expect(h.result.current.tree[0].id).toBe('v4');
  });
});

describe('undo/redo：快照栈与选择态清理', () => {
  it('空栈静默（无副作用）', () => {
    const h = setup();
    act(() => h.result.current.undo());
    expect(h.result.current.tree).toEqual([]);
    act(() => h.result.current.redo());
    expect(h.result.current.tree).toEqual([]);
  });

  it('undo 恢复上一快照并可 redo 回来', () => {
    const h = setup();
    act(() => h.result.current.setTree([n('a')]));
    act(() => h.result.current.setTree([n('b')]));
    act(() => h.result.current.undo());
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['a']);
    act(() => h.result.current.redo());
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['b']);
  });

  it('undo 清理悬空选择态：selectedId 清 null、multiIds 过滤、editingModalId 悬空清', () => {
    const h = setup();
    h.state.selectedId = 'gone';
    h.state.multiIds = new Set(['gone', 'keep']);
    h.state.editingModalId = 'gone';
    act(() => h.result.current.setTree([n('keep')]));
    act(() => h.result.current.undo());
    expect(h.state.selectedId).toBeNull();
    expect([...h.state.multiIds]).toEqual([]);
    expect(h.state.editingModalId).toBeNull();
  });

  it('undo 存活选择态保留（含嵌套子节点 id 收集）', () => {
    const h = setup();
    h.state.selectedId = 'child';
    h.state.multiIds = new Set(['child', 'root']);
    h.state.editingModalId = 'root';
    act(() => h.result.current.setTree([n('x')]));
    act(() => h.result.current.undo());
    // undo back to the empty tree -- verified with a snapshot containing nesting first
    expect(h.state.selectedId).toBeNull();
  });

  it('undo 到含嵌套子节点的快照：嵌套 id 存活则选择保留', () => {
    const h = setup();
    const nested = [n('root', [n('child')]), n('modal', [n('form')])];
    act(() => h.result.current.setTree(nested));
    h.state.selectedId = 'child';
    h.state.multiIds = new Set(['child', 'root']);
    h.state.editingModalId = 'modal';
    act(() => h.result.current.setTree([n('other')]));
    act(() => h.result.current.undo());
    expect(h.state.selectedId).toBe('child');
    expect([...h.state.multiIds].sort()).toEqual(['child', 'root']);
    expect(h.state.editingModalId).toBe('modal');
  });

  it('multiIds 全存活：返回原引用（size 相同短路）', () => {
    const h = setup();
    act(() => h.result.current.setTree([n('a')]));
    h.state.multiIds = new Set(['a']);
    const before = h.state.multiIds;
    act(() => h.result.current.setTree([n('b')]));
    act(() => h.result.current.undo());
    expect(h.state.multiIds).toBe(before);
  });
});

describe('快捷键', () => {
  it('Ctrl+Z 撤销；Ctrl+Shift+Z 与 Ctrl+Y 重做', () => {
    const h = setup();
    act(() => h.result.current.setTree([n('a')]));
    act(() => h.result.current.setTree([n('b')]));
    fireEvent.keyDown(window, { ctrlKey: true, key: 'z' });
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['a']);
    fireEvent.keyDown(window, { ctrlKey: true, shiftKey: true, key: 'Z' });
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['b']);
    fireEvent.keyDown(window, { ctrlKey: true, key: 'z' });
    fireEvent.keyDown(window, { ctrlKey: true, key: 'y' });
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['b']);
  });

  it('Meta(Cmd)+Z 撤销；无修饰键或非 z/y 忽略', () => {
    const h = setup();
    act(() => h.result.current.setTree([n('a')]));
    act(() => h.result.current.setTree([n('b')]));
    fireEvent.keyDown(window, { key: 'z' });
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['b']);
    fireEvent.keyDown(window, { ctrlKey: true, key: 'x' });
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['b']);
    fireEvent.keyDown(window, { metaKey: true, key: 'z' });
    expect(h.result.current.tree.map((x) => x.id)).toEqual(['a']);
  });
});

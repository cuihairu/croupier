/**
 * useScopeReload: the unified hook regression for the
 * global scope-switch linkage.
 * Core contract -- mounting does not fire (avoiding a
 * duplicate of the page's first pull), a scope change
 * always fires, and a change fires exactly once
 * (re-setting the same scope does not re-pull).
 */
import { act, renderHook } from '@testing-library/react';
import { useScopeReload, useScopeFreshGuard } from '../useScopeReload';
import { setScope } from '@/stores/scope';

describe('useScopeReload', () => {
  const reload = jest.fn();

  beforeEach(() => {
    jest.clearAllMocks();
    act(() => setScope({ gameId: 'default', env: 'dev' }));
  });

  it('挂载时不触发 reload（页面自身 mount effect 负责首拉）', () => {
    renderHook(() => useScopeReload(reload));
    expect(reload).not.toHaveBeenCalled();
  });

  it('scope 切换触发 reload，并暴露最新 scope/scopeKey', () => {
    const { result } = renderHook(() => useScopeReload(reload));
    act(() => setScope({ gameId: 'game-a', env: 'prod' }));
    expect(reload).toHaveBeenCalledTimes(1);
    expect(result.current.scope).toEqual({ gameId: 'game-a', env: 'prod' });
    expect(result.current.scopeKey).toBe('game-a:prod');
  });

  it('同一 scope 重复 set 不重拉；换回旧 scope 再切换仍重拉', () => {
    renderHook(() => useScopeReload(reload));
    act(() => setScope({ gameId: 'game-a', env: 'prod' }));
    act(() => setScope({ gameId: 'game-a', env: 'prod' }));
    expect(reload).toHaveBeenCalledTimes(1);
    act(() => setScope({ gameId: 'default', env: 'dev' }));
    act(() => setScope({ gameId: 'game-b', env: 'dev' }));
    expect(reload).toHaveBeenCalledTimes(3);
  });

  it('reload 引用每次渲染更换也调用最新版本（ref 透传）', () => {
    const seen: number[] = [];
    const { rerender } = renderHook(({ fn }: { fn: () => void }) => useScopeReload(fn), {
      initialProps: { fn: () => seen.push(1) },
    });
    rerender({ fn: () => seen.push(2) });
    act(() => setScope({ gameId: 'game-c', env: 'dev' }));
    expect(seen).toEqual([2]);
  });
});

/** useScopeFreshGuard (GUX-004): the in-flight result
 * guard primitive for fetch-style loaders. begin captures
 * the current scope generation; once gameId/env actually
 * changes the old request is judged stale. */
describe('useScopeFreshGuard', () => {
  it('begin 捕获当前代次；scope 实际变化后 isStale 为 true，重新 begin 复位', () => {
    const { result } = renderHook(() => useScopeFreshGuard());
    act(() => setScope({ gameId: 'fresh-g1', env: 'dev' }));
    result.current.begin();
    expect(result.current.isStale()).toBe(false);

    act(() => setScope({ gameId: 'fresh-g2', env: 'dev' }));
    expect(result.current.isStale()).toBe(true);

    result.current.begin();
    expect(result.current.isStale()).toBe(false);
  });

  it('同值重复 set 不改代次：在途请求仍视为新鲜', () => {
    const { result } = renderHook(() => useScopeFreshGuard());
    act(() => setScope({ gameId: 'fresh-g3', env: 'dev' }));
    result.current.begin();
    act(() => setScope({ gameId: 'fresh-g3', env: 'dev' }));
    expect(result.current.isStale()).toBe(false);
    // a single-field-only change is likewise judged stale
    act(() => setScope({ env: 'prod' }));
    expect(result.current.isStale()).toBe(true);
  });
});

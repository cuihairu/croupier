/**
 * @jest-environment node
 *
 * Covers scope.ts's SSR branches: under jsdom
 * window.window is [LegacyUnforgeable] and cannot be
 * shadowed to undefined, so the
 * `typeof window === 'undefined'` branches are reachable
 * only in a node environment.
 */
import { getScope, isScopeReady, markScopeReady, setScope, subscribeScope } from './scope';

describe('stores/scope（SSR：无 window 环境）', () => {
  it('模块加载时不读 localStorage、不标记就绪', () => {
    expect(isScopeReady()).toBe(false);
    expect(getScope()).toEqual({});
  });

  it('setScope 跳过持久化与 window 事件派发，但仍通知订阅者', () => {
    const listener = jest.fn();
    const unsub = subscribeScope(listener);

    const next = setScope({ gameId: 'g', env: 'e' });

    expect(next).toEqual({ gameId: 'g', env: 'e' });
    expect(getScope()).toEqual({ gameId: 'g', env: 'e' });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(listener).toHaveBeenCalledWith({ gameId: 'g', env: 'e' });
    unsub();
  });

  it('markScopeReady 无 window 时仍标记就绪并广播', () => {
    const listener = jest.fn();
    const unsub = subscribeScope(listener);

    markScopeReady();

    expect(isScopeReady()).toBe(true);
    expect(listener).toHaveBeenCalledTimes(1);
    unsub();
  });
});

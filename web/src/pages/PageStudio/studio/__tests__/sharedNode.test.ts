/**
 * @jest-environment node
 *
 * The studio/shared SSR-guard branch: with window
 * undefined in a node environment, currentFocusPageKey/
 * currentMountFlag/clearMountParam degrade safely
 * (parameter reads give an empty string/false; clearing
 * params is a no-op). For the jsdom-side behavior see
 * draftColumns.test.tsx.
 */
import { clearMountParam, currentFocusPageKey, currentMountFlag } from '../shared';

describe('studio/shared（SSR：无 window 守卫分支）', () => {
  it('node 环境前置校验：window 未定义', () => {
    expect(typeof window).toBe('undefined');
  });

  it('currentFocusPageKey 返回空串、currentMountFlag 返回 false', () => {
    expect(currentFocusPageKey()).toBe('');
    expect(currentMountFlag()).toBe(false);
  });

  it('clearMountParam 安全 no-op（不抛错）', () => {
    expect(() => clearMountParam()).not.toThrow();
  });
});

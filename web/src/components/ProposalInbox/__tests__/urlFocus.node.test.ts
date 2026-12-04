/**
 * @jest-environment node
 *
 * The urlFocus SSR-guard branch: with window undefined
 * in a node environment, the three URL-reading utilities
 * safely degrade to no-ops (parameter reads return an
 * empty string; clearing params / navigating does not
 * touch the global object). For the jsdom-side behavior
 * see urlFocus.test.ts (jsdom could not redefine window
 * before, so this guard branch was unreachable in
 * browser-environment tests).
 */
import {
  clearProposalKeyParam,
  currentProposalKey,
  currentResourceKey,
  navigateTo,
} from '../urlFocus';

describe('urlFocus（SSR：无 window 守卫分支）', () => {
  it('node 环境前置校验：window 未定义', () => {
    expect(typeof window).toBe('undefined');
  });

  it('currentResourceKey / currentProposalKey 返回空串', () => {
    expect(currentResourceKey()).toBe('');
    expect(currentProposalKey()).toBe('');
  });

  it('clearProposalKeyParam 安全 no-op（不触碰 history）', () => {
    expect(() => clearProposalKeyParam()).not.toThrow();
  });

  it('navigateTo 安全 no-op（不触发导航、不抛错）', () => {
    expect(() => navigateTo('/functions/pages?focus=k')).not.toThrow();
  });
});

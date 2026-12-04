/**
 * The ProposalInbox URL focus tools:
 * currentResourceKey/currentProposalKey read the query params
 * (defaulting to an empty string); clearProposalKeyParam collapses
 * the URL with replaceState only when a proposalKey exists;
 * navigateTo goes through location.assign (a jsdom Location's
 * properties are all unforgeable -- not replaceable/spyable -- so
 * the jsdom navigation layer's Not implemented signal proves
 * assign was called).
 */
import {
  clearProposalKeyParam,
  currentProposalKey,
  currentResourceKey,
  navigateTo,
} from '../urlFocus';

const replaceStateSpy = jest.spyOn(window.history, 'replaceState');

beforeEach(() => {
  window.history.pushState({}, '', '/functions/proposals');
  replaceStateSpy.mockClear();
});

describe('currentResourceKey / currentProposalKey', () => {
  it('无参数时返回空串', () => {
    expect(currentResourceKey()).toBe('');
    expect(currentProposalKey()).toBe('');
  });

  it('读取对应 query 参数', () => {
    window.history.pushState({}, '', '/functions/proposals?resourceKey=players&proposalKey=p-1');
    expect(currentResourceKey()).toBe('players');
    expect(currentProposalKey()).toBe('p-1');
  });
});

describe('clearProposalKeyParam', () => {
  it('URL 无 proposalKey 时不做 rewrite', () => {
    clearProposalKeyParam();
    expect(replaceStateSpy).not.toHaveBeenCalled();
  });

  it('存在 proposalKey 时移除并保留其他参数与 hash', () => {
    window.history.pushState({}, '', '/inbox?resourceKey=players&proposalKey=p-1#anchor');
    clearProposalKeyParam();
    expect(replaceStateSpy).toHaveBeenCalledWith(null, '', '/inbox?resourceKey=players#anchor');
  });
});

describe('navigateTo', () => {
  it('调用 location.assign（到达 jsdom 导航层触发 Not implemented 信号）', () => {
    const errorSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
    navigateTo('/functions/pages?focus=k');
    // jsdom does not implement navigation: Not implemented fires only when assign actually runs
    // (pushState produces no navigation error; that signal's only source is the assign call)
    const logged = errorSpy.mock.calls.map((args) => args.join(' ')).join('\n');
    expect(logged).toContain('Not implemented: navigation');
    errorSpy.mockRestore();
  });
});

// the unreachable-branch note: each function's `typeof window === 'undefined'` true path is an SSR
// defensive guard. In jsdom globalThis.window is non-configurable (redefining throws
// "Cannot redefine property: window"), so a unit test cannot set it to undefined -- unreachable.

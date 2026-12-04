/**
 * The top unread-messages bell unit test (coverage gap round:
 * components/MessagesBell.tsx 46 lines 0% -> closed -- the only
 * consumer app.tsx has no test, and this component previously had
 * zero coverage).
 *
 * Locked contracts:
 * - token gate: no token in localStorage -> unreadCount is never sent
 *   (no blank shots before login);
 * - double fetch on mount: prime poll() + loop() first round each once
 *   (2 calls total while the tab is visible); success runs
 *   setCount(Number(r.count||0)) -> the Badge count lands in the DOM;
 * - the `r.count || 0` right wing: resolve {} -> count=0 -> the antd
 *   Badge showZero default is false, so the count badge does not
 *   render;
 * - reject -> silent catch (the count stays 0, nothing thrown);
 * - 5-minute polling: fake timers advance 5*60*1000 -> the next loop
 *   round re-fetches;
 * - hidden tab skips: document.hidden=true -> the poll sends no
 *   request (background tabs do not blank-shot);
 * - unmount: the timer is cleared (advancing no longer re-fetches) +
 *   the alive guard (a resolve after unmount does not setState);
 * - click -> history.push('/admin/account/messages').
 *
 * Mock conventions: @/services/api mocks only unreadCount; the
 * @umijs/max mock's history (empirical pit R26: jest.fn must be
 * defined inside the factory -- the test side takes the handle from
 * the mocked module's exports; referencing an outer const inside the
 * factory is a TDZ). localStorage is setupTests's jest.fn() empty
 * shell (getItem always undefined, the ExcelConfig pit file) -- this
 * file's Map storage makes it real. The page does not consume
 * App.useApp -- no App wrapper needed.
 */
import React from 'react';
import { act, fireEvent, render, waitFor } from '@testing-library/react';
import MessagesBell from './MessagesBell';
import { unreadCount } from '@/services/api';
import { history } from '@umijs/max';

jest.mock('@/services/api', () => ({
  unreadCount: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  history: { push: jest.fn() },
}));

const mUnread = unreadCount as jest.MockedFunction<typeof unreadCount>;
const mPush = history.push as jest.MockedFunction<typeof history.push>;

/** A Map-backed real localStorage (setupTests's shell has no storage capability) */
const store = new Map<string, string>();

beforeAll(() => {
  Object.defineProperty(window, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
      removeItem: (k: string) => void store.delete(k),
      clear: () => store.clear(),
    },
  });
});

beforeEach(() => {
  jest.clearAllMocks();
  store.clear();
  jest.useRealTimers();
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
});

afterEach(() => {
  jest.useRealTimers();
});

describe('MessagesBell 未读轮询', () => {
  it('无 token：不发请求，无计数徽标', async () => {
    const { container } = render(<MessagesBell />);
    await act(async () => {}); // flush microtasks

    expect(mUnread).not.toHaveBeenCalled();
    expect(container.querySelector('.ant-badge-count')).toBeNull();
  });

  it('有 token：挂载双拉（prime + loop 首轮）+ Badge 计数', async () => {
    store.set('token', 't');
    mUnread.mockResolvedValue({ count: 3 } as never);

    const { container } = render(<MessagesBell />);
    await waitFor(() => expect(mUnread).toHaveBeenCalledTimes(2));

    const badge = container.querySelector('.ant-badge-count');
    expect(badge).not.toBeNull();
    expect(badge?.textContent).toBe('3');
  });

  it('resolve {} → `r.count || 0` 右翼 → count=0 徽标不渲染', async () => {
    store.set('token', 't');
    mUnread.mockResolvedValue({} as never);

    const { container } = render(<MessagesBell />);
    await waitFor(() => expect(mUnread).toHaveBeenCalledTimes(2));
    // the antd Badge showZero default is false: count=0 renders no count
    expect(container.querySelector('.ant-badge-count')).toBeNull();
  });

  it('reject → catch 静默：计数停留 0、不抛', async () => {
    store.set('token', 't');
    mUnread.mockRejectedValue(new Error('net down') as never);

    const { container } = render(<MessagesBell />);
    await waitFor(() => expect(mUnread).toHaveBeenCalledTimes(2));
    expect(container.querySelector('.ant-badge-count')).toBeNull();
  });

  it('点击铃铛 → push 消息页', async () => {
    store.set('token', 't');
    mUnread.mockResolvedValue({ count: 1 } as never);

    const { container } = render(<MessagesBell />);
    await waitFor(() => expect(mUnread).toHaveBeenCalledTimes(2));

    fireEvent.click(container.querySelector('span') as HTMLElement);
    expect(mPush).toHaveBeenCalledWith('/admin/account/messages');
  });
});

describe('MessagesBell 计时器与生命周期', () => {
  it('5 分钟轮询：fake timers 推进 → 下一轮 loop 重拉', async () => {
    jest.useFakeTimers();
    store.set('token', 't');
    mUnread.mockResolvedValue({ count: 1 } as never);

    render(<MessagesBell />);
    await act(async () => {}); // flush the prime + loop first round
    expect(mUnread).toHaveBeenCalledTimes(2);

    await act(async () => {
      await jest.advanceTimersByTimeAsync(5 * 60 * 1000);
    });
    expect(mUnread).toHaveBeenCalledTimes(3);

    await act(async () => {
      await jest.advanceTimersByTimeAsync(5 * 60 * 1000);
    });
    expect(mUnread).toHaveBeenCalledTimes(4);
  });

  it('页签隐藏：轮询到点不发请求（后台页签不空打）', async () => {
    jest.useFakeTimers();
    store.set('token', 't');
    mUnread.mockResolvedValue({ count: 1 } as never);

    render(<MessagesBell />);
    await act(async () => {});
    expect(mUnread).toHaveBeenCalledTimes(2);

    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(5 * 60 * 1000);
    });
    expect(mUnread).toHaveBeenCalledTimes(2); // skips this round

    // visible again -> the next round resumes fetching (the loop is not interrupted by hiding; only the body is skipped)
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(5 * 60 * 1000);
    });
    expect(mUnread).toHaveBeenCalledTimes(3);
  });

  it('卸载：timer 清除（推进不再重拉）+ alive 守卫（卸载后 resolve 不 setState）', async () => {
    jest.useFakeTimers();
    store.set('token', 't');
    mUnread.mockResolvedValue({ count: 1 } as never);

    const { unmount } = render(<MessagesBell />);
    await act(async () => {});
    expect(mUnread).toHaveBeenCalledTimes(2);

    unmount();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(10 * 60 * 1000);
    });
    expect(mUnread).toHaveBeenCalledTimes(2); // the timer is cleared

    // the alive guard: unmount right after mount; the resolve lands nowhere and does not setState (holding if nothing is thrown)
    const second = render(<MessagesBell />);
    second.unmount();
    await act(async () => {});
    expect(mUnread).toHaveBeenCalledTimes(4); // the second render's prime+loop still fires
  });
});

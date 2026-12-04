/**
 * The logged-in menus' global store unit test (the coverage gap
 * round: store/modules/menu.ts 73 lines 0% -> closed -- the sole
 * consumer app.tsx has no test; this module previously had zero
 * coverage).
 *
 * Locked contracts:
 * - the initial state: getCachedAccessibleMenus()=null (the
 *   useSyncExternalStore snapshot null -> the hook loaded=false);
 * - refresh success: listAccessibleMenus -> the cached placement +
 *   emit notifying the subscribers;
 * - a cache hit: non-force with a cached value -> returns the cache
 *   directly, no request sent;
 * - force=true bypasses the cache and re-pulls;
 * - concurrent dedup: the inflight is shared -- two concurrent
 *   refreshes make only 1 API call with the same result;
 * - after settle the inflight clears (finally) -- a later force can
 *   fire again;
 * - reject: the error passes through, cached stays null (no cache
 *   poisoning), the inflight clears so a retry is possible;
 * - resetAccessibleMenus: clears the cache and the inflight + emit
 *   (the logout/identity-invalidation chain);
 * - subscribe/unsubscribe: after unsubscribing an emit no longer
 *   fires (the return value is the delete result);
 * - useAccessibleMenus.refresh always goes force=true (re-pulls
 *   even with a cache).
 *
 * Mock conventions: @/services/api/menu mocks only
 * listAccessibleMenus (type imports erase at compile time).
 * Module-level singleton state -- beforeEach zeroes it via
 * resetAccessibleMenus(), preventing cross-case cache poisoning.
 */
import { act, renderHook, waitFor } from '@testing-library/react';
import {
  subscribeAccessibleMenus,
  getCachedAccessibleMenus,
  refreshAccessibleMenus,
  resetAccessibleMenus,
  useAccessibleMenus,
} from './menu';
import { listAccessibleMenus, type MenuItem } from '@/services/api/menu';

jest.mock('@/services/api/menu', () => ({
  listAccessibleMenus: jest.fn(),
}));

const mList = listAccessibleMenus as jest.MockedFunction<typeof listAccessibleMenus>;

const TREE: MenuItem[] = [
  {
    id: 1,
    parentId: null,
    menuKey: 'player',
    labels: { 'zh-CN': '玩家', 'en-US': 'Player' },
    sortOrder: 10,
    isVisible: true,
    children: [],
  },
  {
    id: 2,
    parentId: null,
    menuKey: 'operation',
    labels: { 'zh-CN': '运营', 'en-US': 'Operation' },
    icon: 'ThunderboltOutlined',
    sortOrder: 20,
    isVisible: true,
    children: [],
  },
];

beforeEach(() => {
  jest.clearAllMocks();
  resetAccessibleMenus(); // zero the singleton state
});

describe('菜单 store 缓存与刷新', () => {
  it('初始态：快照 null；refresh 成功落缓存并 emit', async () => {
    expect(getCachedAccessibleMenus()).toBeNull();

    const seen: (MenuItem[] | null)[] = [];
    const off = subscribeAccessibleMenus(() => seen.push(getCachedAccessibleMenus()));

    mList.mockResolvedValueOnce(TREE);
    const out = await refreshAccessibleMenus();

    expect(mList).toHaveBeenCalledTimes(1);
    expect(out).toBe(TREE);
    expect(getCachedAccessibleMenus()).toBe(TREE);
    expect(seen).toEqual([TREE]); // emit carries the new cache
    off();
  });

  it('缓存命中：非 force 直接回缓存不发请求', async () => {
    mList.mockResolvedValueOnce(TREE);
    await refreshAccessibleMenus();

    const again = await refreshAccessibleMenus();
    expect(again).toBe(TREE);
    expect(mList).toHaveBeenCalledTimes(1); // the second call sent no request
  });

  it('force=true 绕过缓存重拉', async () => {
    mList.mockResolvedValueOnce(TREE);
    await refreshAccessibleMenus();

    const fresh = [...TREE].reverse();
    mList.mockResolvedValueOnce(fresh);
    const out = await refreshAccessibleMenus(true);

    expect(mList).toHaveBeenCalledTimes(2);
    expect(out).toBe(fresh);
    expect(getCachedAccessibleMenus()).toBe(fresh);
  });

  it('并发去重：inflight 共享同一次请求（两次并发仅 1 次调用）', async () => {
    let release!: (v: MenuItem[]) => void;
    mList.mockReturnValueOnce(new Promise((r) => (release = r)) as never);

    const p1 = refreshAccessibleMenus();
    const p2 = refreshAccessibleMenus(true); // a force during the concurrent window also shares the inflight
    expect(mList).toHaveBeenCalledTimes(1);

    release(TREE);
    const [a, b] = await Promise.all([p1, p2]);
    expect(a).toBe(TREE);
    expect(b).toBe(TREE);
    expect(mList).toHaveBeenCalledTimes(1);
  });

  it('settle 后 inflight 清空：后续 force 可再次发请求', async () => {
    mList.mockResolvedValueOnce(TREE);
    await refreshAccessibleMenus(true);
    mList.mockResolvedValueOnce(TREE);
    await refreshAccessibleMenus(true);
    expect(mList).toHaveBeenCalledTimes(2);
  });

  it('reject：错误透传、缓存保持 null、inflight 清空可重试', async () => {
    mList.mockRejectedValueOnce(new Error('boom') as never);
    await expect(refreshAccessibleMenus()).rejects.toThrow('boom');
    expect(getCachedAccessibleMenus()).toBeNull();

    // the finally has cleared the inflight -- the retry fires normally and lands the cache on success
    mList.mockResolvedValueOnce(TREE);
    const out = await refreshAccessibleMenus();
    expect(out).toBe(TREE);
    expect(mList).toHaveBeenCalledTimes(2);
  });

  it('reset：清缓存 + emit（登出链）', async () => {
    mList.mockResolvedValueOnce(TREE);
    await refreshAccessibleMenus();
    expect(getCachedAccessibleMenus()).toBe(TREE);

    let emitted = 0;
    const off = subscribeAccessibleMenus(() => (emitted += 1));
    resetAccessibleMenus();

    expect(getCachedAccessibleMenus()).toBeNull();
    expect(emitted).toBe(1);
    off();
  });

  it('退订后 emit 不再触发', async () => {
    let emitted = 0;
    const off = subscribeAccessibleMenus(() => (emitted += 1));
    expect(off()).toBe(true); // Set.delete → true

    resetAccessibleMenus();
    expect(emitted).toBe(0);
  });
});

describe('useAccessibleMenus hook', () => {
  it('初始 loaded=false；refresh 拉取后 menus/loaded 翻转', async () => {
    const { result } = renderHook(() => useAccessibleMenus());
    expect(result.current.menus).toBeNull();
    expect(result.current.loaded).toBe(false);

    mList.mockResolvedValueOnce(TREE);
    await act(async () => {
      await result.current.refresh();
    });

    expect(mList).toHaveBeenCalledTimes(1);
    expect(result.current.menus).toBe(TREE);
    expect(result.current.loaded).toBe(true);
  });

  it('hook refresh 恒 force：已有缓存仍重拉', async () => {
    mList.mockResolvedValueOnce(TREE);
    await refreshAccessibleMenus(); // pre-seed the cache
    expect(mList).toHaveBeenCalledTimes(1);

    const { result } = renderHook(() => useAccessibleMenus());
    expect(result.current.loaded).toBe(true); // reads the cache directly

    const fresh = TREE.slice(1);
    mList.mockResolvedValueOnce(fresh);
    await act(async () => {
      await result.current.refresh();
    });

    expect(mList).toHaveBeenCalledTimes(2); // force bypasses the cache
    await waitFor(() => expect(result.current.menus).toBe(fresh));
  });
});

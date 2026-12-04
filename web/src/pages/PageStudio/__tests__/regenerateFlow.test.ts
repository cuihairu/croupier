/**
 * The regenerate-draft conflict recovery flow regression
 * (OPEN-ISSUES #31).
 *
 * The backend regenerate's draftRevision optimistic lock is
 * protective (regenerate overwrites the draft), but the
 * revision snapshot comes from page load --
 * accept-and-publish, batched re-publish, and other
 * operator saves all bump the revision server-side, making
 * 409 a routine dead end.
 * The recovery contract: 409 + details.current -> an
 * informed confirm -> one retry with current.
 * (Red before the fix: this module did not exist, and the
 * conflict was swallowed by catch into a generic
 * regenerate-failed toast.)
 */
import { extractConflictCurrentRevision, runRegenerate } from '../regenerateFlow';
import type { RegenerateFlowDeps } from '../regenerateFlow';

function conflictError(current: number, provided: number): unknown {
  return {
    response: {
      status: 409,
      data: {
        error: 'conflict',
        message: '草稿版本冲突：页面已被其他修改更新，请刷新草稿后重试',
        details: { expected: current, current, provided },
      },
    },
  };
}

function makeDeps(overrides: Partial<RegenerateFlowDeps> = {}): {
  deps: RegenerateFlowDeps;
  calls: { revisions: number[]; confirmTitles: string[]; failures: number; successes: unknown[] };
} {
  const calls = {
    revisions: [] as number[],
    confirmTitles: [] as string[],
    failures: 0,
    successes: [] as unknown[],
  };
  // the recorder is always present: overrides.regenerate only decides what to return; the revision recording is not overridden
  const rawRegenerate: RegenerateFlowDeps['regenerate'] =
    overrides.regenerate ??
    (async (_pageKey: string, revision: number) => ({ page: {}, draftRevision: revision + 1 }));
  const deps: RegenerateFlowDeps = {
    confirm: jest.fn((title: string, _content: string, onOk: () => Promise<void>) => {
      calls.confirmTitles.push(title);
      return onOk();
    }),
    onSuccess: jest.fn((result: unknown) => {
      calls.successes.push(result);
    }),
    onFailure: jest.fn(() => {
      calls.failures += 1;
    }),
    formatTitle: (current: number) => `草稿版本已过期（第 ${current} 版）`,
    formatContent: (current: number) => `当前草稿已是第 ${current} 版，重新生成会覆盖草稿内容`,
    ...overrides,
    regenerate: (pageKey: string, revision: number) => {
      calls.revisions.push(revision);
      return rawRegenerate(pageKey, revision);
    },
  };
  return { deps, calls };
}

describe('extractConflictCurrentRevision', () => {
  it('409 + details.current → 服务端权威 revision', () => {
    expect(extractConflictCurrentRevision(conflictError(7, 3))).toBe(7);
  });
  it('非 409 / 无 details / 非法值 → null', () => {
    expect(extractConflictCurrentRevision({ response: { status: 400 } })).toBeNull();
    expect(extractConflictCurrentRevision(new Error('x'))).toBeNull();
    expect(extractConflictCurrentRevision(null)).toBeNull();
    expect(
      extractConflictCurrentRevision({ response: { status: 409, data: { details: {} } } }),
    ).toBeNull();
  });
});

describe('runRegenerate', () => {
  it('首次成功：不弹确认、不重试', async () => {
    const { deps, calls } = makeDeps();
    await runRegenerate('p1', 3, deps);
    expect(calls.revisions).toEqual([3]);
    expect(calls.confirmTitles).toHaveLength(0);
    expect(calls.successes).toHaveLength(1);
    expect(calls.failures).toBe(0);
  });

  it('409（快照过期）→ 知情确认后用 details.current 重试一次并成功', async () => {
    const { deps, calls } = makeDeps({
      regenerate: jest
        .fn()
        .mockRejectedValueOnce(conflictError(7, 3))
        .mockResolvedValueOnce({ page: {}, draftRevision: 8 }),
    });
    await runRegenerate('p1', 3, deps);
    // the confirm dialog shows the server's current revision
    expect(calls.confirmTitles).toEqual(['草稿版本已过期（第 7 版）']);
    // the retry uses the server's revision rather than the local snapshot
    expect(calls.revisions).toEqual([3, 7]);
    expect(calls.successes).toHaveLength(1);
    expect(calls.failures).toBe(0);
  });

  it('409 但 current === 本地快照（冲突另有原因）→ 不自动重试，归口失败', async () => {
    const { deps, calls } = makeDeps({
      regenerate: jest.fn().mockRejectedValue(conflictError(3, 3)),
    });
    await runRegenerate('p1', 3, deps);
    expect(calls.confirmTitles).toHaveLength(0);
    expect(calls.revisions).toEqual([3]);
    expect(calls.failures).toBe(1);
  });

  it('非 409 错误 → 直接失败，不弹确认', async () => {
    const { deps, calls } = makeDeps({
      regenerate: jest.fn().mockRejectedValue(new Error('network')),
    });
    await runRegenerate('p1', 3, deps);
    expect(calls.confirmTitles).toHaveLength(0);
    expect(calls.failures).toBe(1);
  });

  it('重试仍失败 → 归口 onFailure（不把异常抛给调用方）', async () => {
    const { deps, calls } = makeDeps({
      regenerate: jest
        .fn()
        .mockRejectedValueOnce(conflictError(7, 3))
        .mockRejectedValueOnce(conflictError(9, 7)),
    });
    await runRegenerate('p1', 3, deps);
    expect(calls.revisions).toEqual([3, 7]);
    expect(calls.failures).toBe(1);
  });
});

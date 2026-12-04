/**
 * The "regenerate draft" conflict recovery flow (OPEN-ISSUES #31).
 *
 * regenerate overwrites the draft content with the latest Proposal (the backend regenerateDraft rewrites via
 * applyPageSpecToModel); the draftRevision optimistic lock is **protective**: it guards against overwriting
 * someone else's edit you have never seen. But the revision snapshot comes from the page load, and the
 * server-side chain (accept-and-publish / batch republish / other operator saves) can bump the revision
 * at a moment's notice -- the client's list is inevitably stale, and 409 becomes a routine dead end.
 *
 * Recovery policy: the 409 details.current is the server-authoritative revision. regenerate's content comes
 * from the Proposal, not the client, so the local side holds no uncommitted input that would be discarded;
 * "informed confirm + retry once with current" keeps the optimistic lock's protective semantics (the user
 * explicitly agrees to the overwrite) without dead-ending the user on 409.
 */

/** The shape of the Umi request ResponseError that this feature consumes (for narrowing; do not widen it). */
interface RegenerateRequestError {
  response?: {
    status?: number;
    data?: {
      error?: unknown;
      details?: { current?: unknown };
    };
  };
}

/**
 * Extracts the server's current draft revision from a regenerate 409 conflict error.
 * Backend contract (internal/api/page/service.go regenerateDraft):
 * 409 + `{ error: "conflict", details: { expected, current, provided } }`.
 */
export function extractConflictCurrentRevision(error: unknown): number | null {
  if (!error || typeof error !== 'object') return null;
  const e = error as RegenerateRequestError;
  if (e.response?.status !== 409) return null;
  const raw = e.response.data?.details?.current;
  const n = typeof raw === 'number' ? raw : Number(raw);
  return Number.isFinite(n) && n > 0 ? n : null;
}

export interface RegenerateFlowDeps {
  regenerate: (pageKey: string, draftRevision: number) => Promise<unknown>;
  /** The informed-confirm modal: a failed retry inside onOk is routed to onFailure. */
  confirm: (title: string, content: string, onOk: () => Promise<void>) => void;
  onSuccess: (result: unknown) => void | Promise<void>;
  onFailure: () => void;
  formatTitle: (current: number) => string;
  formatContent: (current: number) => string;
}

export async function runRegenerate(
  pageKey: string,
  draftRevision: number,
  deps: RegenerateFlowDeps,
): Promise<void> {
  try {
    const result = await deps.regenerate(pageKey, draftRevision);
    await deps.onSuccess(result);
  } catch (error) {
    const current = extractConflictCurrentRevision(error);
    // A 409 with the same revision means the conflict has another cause; do not retry automatically
    if (current === null || current === draftRevision) {
      deps.onFailure();
      return;
    }
    deps.confirm(deps.formatTitle(current), deps.formatContent(current), async () => {
      try {
        const result = await deps.regenerate(pageKey, current);
        await deps.onSuccess(result);
      } catch {
        deps.onFailure();
      }
    });
  }
}

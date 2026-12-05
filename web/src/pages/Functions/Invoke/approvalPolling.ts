/**
 * The approval polling state machine (A4): polls at intervals while pending, and on reaching a terminal state
 * (approved/rejected/expired) calls back once and stops; after stopping it sends no more requests
 * and calls back no more. A single failed query retries silently.
 *
 * The terminal callback passes through the server-side continuation facts (continuation/resultKind/taskId/result):
 * the server already replayed the original payload automatically at approve time (the approval service's
 * continueApprovedFunction), so the caller must consume that result instead of prompting a re-submission,
 * otherwise a second user click means a second real side effect.
 */
import type { JSONValue } from '@/types/dashboard';

export type ApprovalPollStatus = 'pending' | 'approved' | 'rejected' | 'expired';

export type ApprovalPollUpdate = {
  status: Exclude<ApprovalPollStatus, 'pending'>;
  reason?: string;
  continuation?: boolean;
  resultKind?: 'sync' | 'task';
  taskId?: string;
  result?: JSONValue;
};

export type ApprovalPollFetchResult = {
  status: ApprovalPollStatus;
  reason?: string;
  continuation?: boolean;
  resultKind?: 'sync' | 'task';
  taskId?: string;
  result?: JSONValue;
};

export type ApprovalPollFetcher = (approvalId: string) => Promise<ApprovalPollFetchResult>;

export function startApprovalPolling(
  approvalId: string,
  onUpdate: (update: ApprovalPollUpdate) => void,
  fetcher: ApprovalPollFetcher,
  intervalMs: number,
): () => void {
  let stopped = false;
  let timer: ReturnType<typeof setInterval> | null = null;

  const tick = async () => {
    try {
      const result = await fetcher(approvalId);
      if (stopped) return;
      if (result.status !== 'pending') {
        stopped = true;
        if (timer) clearInterval(timer);
        onUpdate({
          status: result.status,
          reason: result.reason,
          continuation: result.continuation,
          resultKind: result.resultKind,
          taskId: result.taskId,
          result: result.result,
        });
      }
    } catch {
      /* A single failed query retries silently */
    }
  };

  void tick();
  timer = setInterval(tick, intervalMs);

  return () => {
    stopped = true;
    if (timer) clearInterval(timer);
  };
}

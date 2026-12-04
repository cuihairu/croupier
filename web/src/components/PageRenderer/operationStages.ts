/** Multi-stage status feedback for operation pages (D1 status feedback Steps).
 *
 * Read-only derivation: per the current state machine, compresses "submit → approval →
 * execution result" into a scannable stage sequence. Same source and same semantics as the
 * existing Result/Alert feedback (approval pending and task submitted do not count as
 * business execution success). Does not re-render the approval ticket number, task id or
 * failure reason — those are still carried by the Alert/Result inside the result card.
 *
 * The stage bar is an additive display; it changes no submission flow or result judgment,
 * so there are no PageSpec field changes.
 */

/** Stage status; the values match the antd Steps status. */
export type OperationStageStatus = 'wait' | 'process' | 'finish' | 'error';

/** Stage identifier: a stable id; callers look up localized titles by it. */
export type OperationStageKey = 'submit' | 'approval' | 'execute';

/** A single stage: identifier + status. */
export interface OperationStage {
  key: OperationStageKey;
  status: OperationStageStatus;
}

export interface OperationStageInput {
  /** Submit or approval confirmation in flight */
  loading: boolean;
  /** Submit failed (the executor threw or returned an error result body) */
  hasError: boolean;
  /** Execution result kind; null = no result yet */
  resultKind: 'sync' | 'approval' | 'task' | null;
  /** Approval status; null = not queried yet */
  approvalStatus: 'pending' | 'approved' | 'rejected' | 'expired' | null;
  /** Continuation kind after approval passes (meaningful only when approvalStatus.continuation is true) */
  continuationKind: 'sync' | 'task' | null;
  /** Execute stage failure (task failed/cancelled) — submit succeeded, the final state stops at the execute stage as error */
  executeError?: boolean;
  /** Post-query status on the task path: completed lands on the execute stage as finish, failed/cancelled
   *  land on the execute stage as error, and unknown (D3 soft final state: agent session lost, result
   *  unknown) is presented as a pending wait — not completed, not failed, and not in progress either;
   *  the real semantics are carried by the task status tag in the result card (warning "result unknown").
   *  Not queried / in progress stays process. Only meaningful on the task path. */
  taskStatus?: 'pending' | 'running' | 'completed' | 'failed' | 'cancelled' | 'unknown' | null;
}

/** Derives the stage sequence.
 *
 * - In flight: a single process stage; later stages are unknowable;
 * - Failure: the final state stops at the submit stage as error, later stages are not rendered
 *   (the operation never got that far);
 * - Execute stage error (executeError): submit succeeded, the final state stops at the execute
 *   stage as error (cancelled/failed on the task page);
 * - Approval path: the approval stage advances with the approval status, the execute stage stays
 *   wait before approval passes, then lands on finish (synchronous execution) or process (turns
 *   into a task) by continuation kind;
 * - Task path: the task is submitted but still executing, the execute stage stays process.
 */
export function describeOperationStages(input: OperationStageInput): OperationStage[] {
  const submit: OperationStage = {
    key: 'submit',
    status: input.loading ? 'process' : input.hasError ? 'error' : 'finish',
  };

  if (input.loading) return [submit];
  if (input.hasError) return [submit];

  const { resultKind, approvalStatus, continuationKind, executeError } = input;
  if (!resultKind) return [];
  // Execute stage final-state error: submit succeeded, stops at the execute stage as error; the approval stage is not rendered.
  if (executeError) {
    return [submit, { key: 'execute', status: 'error' }];
  }

  if (resultKind === 'approval') {
    return [
      submit,
      {
        key: 'approval',
        status:
          approvalStatus === 'rejected' || approvalStatus === 'expired'
            ? 'error'
            : approvalStatus === 'approved'
              ? 'finish'
              : 'process',
      },
      {
        key: 'execute',
        status:
          approvalStatus === 'approved'
            ? continuationKind === 'task'
              ? 'process'
              : 'finish'
            : 'wait',
      },
    ];
  }

  if (resultKind === 'task') {
    // Task path: not queried or in progress stays process; once a final state is queried it
    // settles by task status (completed lands on the execute stage as finish, failed/cancelled
    // land on the execute stage as error).
    if (input.taskStatus === 'completed') {
      return [submit, { key: 'execute', status: 'finish' }];
    }
    if (input.taskStatus === 'failed' || input.taskStatus === 'cancelled') {
      return [submit, { key: 'execute', status: 'error' }];
    }
    // D3 soft final state unknown (result unknown): not completed, not failed (same "unknown ≠ failed"
    // principle), and not in progress either; presented as a pending wait, with the semantics carried
    // by the task status tag in the result card.
    if (input.taskStatus === 'unknown') {
      return [submit, { key: 'execute', status: 'wait' }];
    }
    return [submit, { key: 'execute', status: 'process' }];
  }
  return [submit, { key: 'execute', status: 'finish' }];
}

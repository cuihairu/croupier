// Package batchops implements the mechanism half of the server-side batch
// object ledger (todo GAME-012, the GAME-003 prerequisite): frozen object
// snapshots, per-object credentials, the dispatch bookkeeping state machine,
// failure thresholds, pause/resume/retry rules, and final reconciliation —
// exactly the rulings docs/design/batch-operations-compensation-design.md
// fixes and docs/design/batch-operations-review.md confirms.
//
// Draft boundary: GAME-011 review §4 gates "batch tables + pages" on the
// owner's approval (D1–D6 unsigned as of 2026-12-05). This package therefore
// stays mechanism-only:
//
//   - The row structs are package-local drafts. They are NOT registered in
//     internal/model, no numbered migration is registered for them, and no
//     production path AutoMigrates or queries them. The table names below are
//     the D2-approved shapes so the approved half can lift them verbatim.
//   - Nothing is wired into console pages, approvals, tasks, or the
//     dispatcher. The Invoker seam is where the high-risk execution contract
//     (functioninvoke + gameops credentials) will attach after sign-off.
//   - Per-object operationIds are real: every frozen item calls
//     gameops.GenerateOperationID, so the ledger already speaks the GAME-010
//     credential format demo-game's durable store deduplicates on.
//
// The load-bearing rule throughout: a business object executes at most once.
// Terminal objects are never replayed; non-terminal objects converge by
// query under the same operationId before any re-dispatch.
package batchops

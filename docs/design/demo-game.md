---
title: Demo Game (Persistent Simulated Integrator)
---

# Demo Game (Persistent Simulated Integrator)

> **This is a simulated integrator, not a real game.** `sdks/go/cmd/demo-game` exists to unblock
> game-side acceptance of the game-operations surface (todo GAME-002/004/005/006, UI-001) without a
> real integration partner. It only imports the public Go SDK (`sdks/go`) — never `internal/` — so
> it dogfoods the same integration path a real game would take. It does **not** close GAME-001
> (real-integrator contract survey) and does not substitute for real-environment acceptance
> records.

## 1. What It Is

A standalone game process that:

- dials the sidecar-agent SDK gateway (default `127.0.0.1:19091`) through the public Go SDK;
- registers the full game-ops contract surface — **34 functions** (`player.*`, `mail_task.*`,
  `ban.*`, `order.*`, `activity.*`, plus the task-mode `report.generate`), identical IDs and
  schemas to `sdks/go/examples/gameops-demo`;
- serves them against a **durable exactly-once store** (postgres or sqlite via DSN, in-memory
  fallback for tests) instead of browser/process memory;
- seeds a deterministic dataset from a fixed PRNG seed and a fixed anchor date.

Predecessors and why they do not satisfy this role:

| Predecessor                       | Gap that demo-game closes                              |
| --------------------------------- | ------------------------------------------------------ |
| `web` browser-memory demo runtime | No process, no provider registration, no persistence   |
| `sdks/go/examples/gameops-demo`   | In-memory / state-file store; no durable replay proof  |
| `sdks/go/examples/gameops-rpg`    | Different 17-function surface; snapshot store, not SQL |

## 2. Contract Surface

34 descriptors are copied verbatim from `examples/gameops-demo/contracts.go`. A three-way drift
lock (`contracts_drift_test.go`) asserts:

```
gameops-demo set == demo-game set == template set (33 binding IDs) + report.generate
```

- `report.generate` is the only `Execution: "task"` contract; everything else is `sync`.
- List contracts return the `{items, total, page, pageSize}` envelope; idempotency markers
  `already_credited` (order.recredit) and `no_failed_targets` (mail_task.retry_failed) are kept.
- The wire-facing JSON keys are lowerCamelCase; the drift test is the review gate for schema edits.

Beyond the locked base, demo-game serves a small extension surface in `contracts_dgr.go`
(demo acceptance machinery, DGR series; templates never bind these IDs; the drift lock parses
`contracts.go` only, extensions are locked by `TestDGRExtensionSurface`):

- `order.refund` (DGR-002): refund a credited order — full by default, partial by `amount`
  (order parks in `partial_refund`, the remainder stays refundable; over/negative amounts are
  rejected). Each execution appends one exactly-once refund credential
  (`refund-<orderNo>-<seq>`), keyed on the `operationId` input — replaying the same
  operationId returns the committed receipt verbatim; a fully refunded order refuses further
  refunds (`order_not_refundable`).
- `order.reconcile` (DGR-002): authoritative read-back — order row, credit receipt
  (`gameCreditRef`/`creditedAt`), refund credential list and a summary
  (orderAmount/refundedTotal/remaining/refundCount/reconciliation/refundable). The GAME-010
  audit chain compares platform credentials against this view.
- `player.balance_history` (DGR-003): paginated read-back of one player's balance ledger rows
  (newest first, optional `currency` filter; filters are optional so a zero-object request scans
  the whole ledger — the DATA-004 reconciliation drill walks every row).
- `mail_task.send` / `mail_task.recipients` (DGR-005): per-recipient mail delivery.
  `send` expands the task's receiver range and delivers to every player without a delivered
  credential — fault drills on this id turn selected candidates into `failed` rows, and
  `mail_task.retry_failed` redelivers exactly those (a delivered row is never rewritten: the
  credential dedup intercept makes double delivery impossible). `recipients` pages the
  credential rows (taskId/status filters) so the GAME-003/012 acceptance compares per-player
  rows against the task's aggregate counters.
- `player.roles_by_account` / `player.resolve_role` (DGR-004): the identity-mapping read
  surface over the seed's GAME-008 dataset. `roles_by_account` lists one account's characters
  across every server; `resolve_role` resolves one role number (optional `serverId` scope) to
  exactly one of `current` / `merged` / `ambiguous` / `not_found` — merged hits return the
  redirect view (original fingerprint, merge version) plus the post-merge player. Live matches
  win over redirects, so a number two servers still host reads ambiguous first. Player rows
  carry the additive `roleId` / `accountId` keys (the base `playerSchema` stays verbatim with
  gameops-demo; the extension schemas document the new keys).
- `oplog.list` / `ops.query` (DGR-006): the operation-log read surface. Every committed write
  execution appends one `demo_oplog` entry keyed by its resolved `operationId` — exactly once,
  like the mutation itself (replays append nothing; a failed commit rolls the entry back with
  the snapshot). `oplog.list` pages entries newest-first (`op` / `operationId` filters);
  `ops.query` assembles one operation's full timeline — the oplog entry, the audit rows patched
  to carry the same `operationId`, and the credential rows (balance ledger, mail recipients,
  refund credentials) — the GAME-010 audit chain's game-side comparison view. Entries carry the
  operation type, input summary (payload minus `operationId`, truncated at 512 chars), target,
  result and time; targets derive from the operation's audit row, falling back to the receipt's
  object id (the `player.*` family pushes no audit rows).

## 3. Exactly-Once Store

Tables (all prefixed `demo_`, gorm AutoMigrate — this is a demo-owned database, not
`internal/model`, so the numbered-migration contract does not apply):

| Table              | Purpose                                                                  |
| ------------------ | ------------------------------------------------------------------------ |
| `demo_idempotency` | `UNIQUE(game_id, env, op, operation_id)` + `fingerprint` + receipt JSON  |
| `demo_players`     | Players                                                                  |
| `demo_mail_tasks`  | Mail / compensation tasks                                                |
| `demo_bans`        | Ban records                                                              |
| `demo_orders`      | Orders with credit states                                                |
| `demo_activities`  | Activities and `demo_activity_versions` (`UNIQUE(activity_id, version)`) |
| `demo_audit_log`   | Append-only operation audit                                              |
| `demo_balance_ledger` | Append-only balance ledger (DGR-003): one row per gold movement       |
| `demo_mail_recipients` | Per-recipient delivery credentials (DGR-005), keyed (task, player)  |
| `demo_identity_redirects` | Server-merge redirects (DGR-004): old (server, role) → new player |
| `demo_oplog`       | Operation log (DGR-006): one entry per committed write execution         |
| `demo_meta`        | Seed marker and report run sequence                                      |

Protocol (every mutation handler, one transaction):

1. `Begin(gameID, env, op, operationId, fingerprint)` arbitrates:
   - committed row exists → **replay the stored receipt verbatim**, no side effects;
   - same `operationId`, different fingerprint → `operation_fingerprint_mismatch` error, client
     must pick a new id;
   - stale `pending` row → released, retry proceeds.
2. Business mutation + audit row are written in the same transaction.
3. `Commit` stores the receipt; `Fail` releases the pending row (crash-before-commit is retryable).

`operationId` is supplied explicitly by the caller. Platform-side issuance/propagation of
operation IDs remains GAME-009/GAME-010; "unknown outcome" convergence beyond Fail-release is also
GAME-010 scope.

Balance ledger (DGR-003): every gold mutation appends one `demo_balance_ledger` row inside the
same write transaction — seed bootstrap (`reason: seed.opening`, one row per seeded player at the
anchor instant) and the two recharge paths (`reason` = the function id). Rows are never mutated;
`change` is signed, so debits record negative amounts. The write chain resolves the operationId
(auto-generated ones included) before the handler runs, so every row references its owning
operation. Invariant: a player's `balanceGold` equals `SUM(change)` over its rows, and each row's
`balanceAfter` equals the running sum up to that row — a top-down replay rebuilds the wallet
exactly (the basis for DATA-004 reconciliation drills, read back via `player.balance_history`).
Databases seeded before this table existed are repaired once at load: opening rows are
synthesized per player (idempotency key `ledger.backfill:seed-<n>`), so the invariant holds
without a reseed.

The store refuses DSNs whose database name is `croupier` — demo tables must never land in a
platform database.

Identity dataset (DGR-004): every seeded player carries `roleId` (the game-side role number,
only unique per server) and `accountId` (one person's cross-server characters; `seq` and
`seq+7` share an account and land on different servers). Two deliberate overrides make the
same role number `30001` live on s2 and s3 as two different people — the ambiguous state.
`demo_identity_redirects` holds the S2→S1 merge waves: `s2:30002 → 20003` (version 1) and
`s2:30005 → 20006` (version 2), each with the original fingerprint (`orig:s2:<role>`) and
`mergedAt` pinned to the destination player's creation time, so fresh seeds and legacy
backfills emit identical rows. Databases seeded before this table existed are repaired once
at load (idempotency key `identity.backfill`): role ids default to the player id, base
fixture players rejoin their account groups, and the merge rows are re-materialized.

Operation log (DGR-006): the write chain appends one `demo_oplog` entry inside the same
transaction as the mutation — replayed executions append nothing and commit failures roll the
entry back with the snapshot, so the log holds exactly the set of committed writes. Audit rows
appended by the same execution are patched to reference the `operationId`, making audit rows
and the oplog entry joinable by that key (`ops.query`).

## 4. Deterministic Seed

- `-seed N` drives `mulberry32(N)`; all timestamps derive from the fixed anchor
  `-anchor` (default `2026-11-01T00:00:00Z`), never wall-clock. Golden counts are recomputable
  for any N.
- Fixture IDs that executors depend on (e.g. `task-mail-1002`, order `2026102308`, `act-4002`)
  are identical for every N; only counts and derived attributes vary.
- Same N re-run is a no-op; a different N is rejected unless `-reseed` wipes and re-seeds.
- Seed 7: 26 players (with the DGR-004 identity dataset), 30 orders, 12 bans, mail/activity
  sets — the E2E and screenshots rely on it.
- Boundary visit samples (DGR-010): `store.BoundaryVisitSamples(anchorMS)` builds a deterministic
  17-row event sample set next to the seed (not part of it — the seeded row counts stay
  drift-locked). Month-boundary and cross-year rows are anchor-relative; DST rows follow the US
  transition rule for the anchor year (fall-back repeats the 1:00 wall hour, spring-forward skips
  it) across Asia/Shanghai (UTC+8), America/New_York (UTC-5) and America/Los_Angeles. Each row
  carries an RFC3339 timestamp with the zone offset actually in force plus the IANA zone label,
  so the DATA-005 retention 口径 can be drilled for month/timezone/DST day-splitting with no
  loss or duplication.

## 5. Running It

Flags: `-agent`, `-game-id` (default `demo-game`), `-env` (default `demo`), `-dsn`
(`postgres://…` or sqlite path; empty = in-memory), `-seed`, `-reseed`, `-http-addr`
(default `127.0.0.1:8090`, serves `/healthz` + `/readyz`), `-register-only`, `-anchor`,
`-insecure`, `-fault-rules` (fault drill rule file, §8).

Local single-process stack (what `scripts/e2e/demo-game.sh` automates):

```bash
./scripts/dev-certs.sh && make build
./bin/croupier-server --config configs/test-sqlite.yaml
./bin/croupier-agent agent --config configs/agent.demo.yaml   # gateway 19091, scope demo-game/demo
go run ./cmd/demo-game -agent 127.0.0.1:19091 -seed 7 -dsn /tmp/demo.db
```

The console switches scope to `demo-game` / `demo` (scope baked into `configs/games.json`). On an
existing database the baked list backfills only when `auth.gamesSeedReconcile: true` is set
(default keeps first-install-only bootstrap semantics), and the games REST API accepts an explicit
`gameId` on create/update — hyphenated ids like `demo-game` are preserved verbatim
(`POST /api/v1/games {"name":"...","gameId":"demo-game"}`, hyphens allowed, rename guarded to
games without env bindings; delivered as GAME-013). Historical note: before GAME-013 the 192.168.5.5
deployment needed a one-time DB insert matching the seed semantics (games row + game_envs binding).
Then it opens the player-manage template page and executes bindings against live functions.

## 6. Deployment (192.168.5.5 demo host)

`docker/docker-compose.demo-game.yml` joins the existing `croupier` compose network:

- `demo-postgres` (postgres:15-alpine, `demo_game` database);
- `demo-agent` (croupier-agent image + `configs/agent.demo.yaml`, dials `croupier-haproxy:19090`);
- `demo-game` (`docker/Dockerfile.demo-game`, CGO off; health `8090` published as
  `${DEMO_GAME_HTTP_PORT:-18090}` — 192.168.5.5 sets `18091` because another project holds 18090);
- demo-internal network isolates db + game from the platform network.

```bash
docker compose -f docker/docker-compose.demo-game.yml up -d
docker restart docker-demo-game-1   # replay-proof drill: balances must not move
# (container name follows the compose project name; docker-demo-game-1 on 192.168.5.5)
```

## 7. E2E

`bash scripts/e2e/demo-game.sh` boots the real three-process stack (server on sqlite, agent,
demo-game) and asserts the chain end to end:

1. provider registration surfaces `player.list` in the scoped registry (34 functions);
2. publish closure for all five gameOps templates (DGR-007): draft (fixture exported from the
   TSX template constants — player-manage 11 bindings, mail-compensation 6, ban-management 6,
   order-review 3, activity-config 7) → publish → published console snapshots serve each page;
   each page's `list` binding then executes against the demo store (player-manage additionally
   runs create/detail with authoritative re-reads);
2a. GAME-002 player workbench over the published player-manage page: the `list` binding
   filter narrows by nickname (a miss yields total=0, a hit contains the created player);
   `update` / `action.recharge` / `action.mail` each execute through the page binding and
   are checked against an authoritative `player.get` re-read (nickname/level/vip match the
   form, the balance grows by exactly the recharge amount, the mail is accepted);
   a missing player never shows as success — `detail` returns null data (no fabricated row)
   and `update` reports success=false;
   each write leaves one `oplog.list` execution-credential row (op, resolved operationId,
   result=success) locatable for the player;
2b. GAME-003 mail & compensation chain over the published mail-compensation page: create via
   the page binding → authoritative re-read; one `mail_task.send` pass with an operationId →
   receipt cross-checked row by row against `mail_task.recipients` (every credential row
   delivered, operationId matches); duplicate sends never re-send — the same operationId
   replays the committed receipt verbatim (exactly-once row) and a fresh operationId is
   rejected with the credential set untouched; an item-level fault rule injects a partial
   failure (`partial_failed`), then `retry_failed` after clearing the rules repairs exactly
   the failed rows (delivered rows keep their row identity: same id/createdAt, the
   operationId switches to the retry's); platform D4 idempotency replays the binding result
   for a repeated `Idempotency-Key` and creates the task only once; the compensation create
   surfaces the game-side approval reference (`pending_approval` + `approvalId`), and
   `action.cancelTask` cancels it through the page binding;
2c. GAME-004 ban management over the published ban-management page: `action.create` bans a
   player (reason, durationHours, serverId) and the `detail` binding re-reads it with the same
   identity/expiry/reason; the `list` filter finds it while active; `action.unban` lifts it
   (authoritative `ban.get` says lifted, the active filter drops it); `action.extend` moves the
   expiry by exactly 12h; a batch selection that is a row array instead of the id list is
   refused before dispatch (the server no longer runs `{"ids":[]}` as a success); the approval-gated
   batch path (`ban.batch_unban` is high risk) runs through a second TOTP-enrolled admin and lifts
   exactly the selected idle ban, leaving the seeded active bans intact; a repeated unban is
   reported as not-success and the status stays lifted;
2d. GAME-005 order review over the published order-review page: the `list` filter narrows by
   reconciliation (missing_credit returns exactly the seed's two undelivered orders, a miss
   returns total=0); `detail` equals the authoritative `order.reconcile` order row; the
   `action.recredit` binding moves a missing-credit order to credited/match with a
   `credit-re-<orderNo>` game credit ref and leaves one `oplog.list` order.recredit credential
   row; repeating it is reported as not-success and keeps the ref and credential unchanged;
   the same `Idempotency-Key` replays the first receipt (`replayed: true`, same requestId) and
   ships once; re-crediting a delivered order is not-success and keeps its credit ref; a
   missing order's `detail` returns null;
2e. GAME-006 activity config over the published activity-config page: the `list` status filter
   returns only published activities; `create` (name/type/timezone) yields a draft at v1 and the
   `detail` binding re-reads the same shape; `action.publish` appends v2 (authoritative
   `activity.get`: published, currentVersion=2, two versions) and the detail's version history
   keeps both; `action.activate` moves it to active; rejected rollbacks never show as success
   and keep the live version — a non-numeric targetVersion is refused before dispatch by the
   input schema, an unknown target returns `target_version_not_found` — and an accepted
   `action.rollback` pins currentVersion to v1 while the v2 row stays in the history
   (rolled_back, v1, two versions); the `oplog.list` rows for the activity hold exactly the
   accepted steps (order create/publish/activate/rollback: create, publish_version, activate,
   rollback);
2f. UI-001 proposal accept-and-publish and manual-draft isolation over the standalone
   `resource:oplog` proposal (`ready`, `oplog.list` binding, isolated from the five template
   pages): a `needs_review` proposal (`task:report.generate`) is refused by the direct-publish
   gate (422 `validation_failed`); the inbox lists `resource:oplog` as publishable and
   `POST /api/v1/proposals/resource:oplog/accept-and-publish` materializes draft v1 + published
   v1 (`pageExists=true`, DB proposal status=1); a manual draft edit bumps `draftRevision` to 2,
   a stale revision is refused (409 `conflict`), and the console keeps serving v1 until publish;
   updating `oplog` semantics + `POST /api/v1/pages/proposals/rebuild` regenerates the proposal
   as pending review (DB status=0, `page_proposal_versions` >= 2) **without overwriting** the
   manual draft, while `GET /api/v1/versioning/pages/:pageKey/chain` (proposal v3 vs draft v2),
   `/diff`, and `/merge` (`dryRun: true`) expose the drift; publishing v2 switches the console
   title to the manual draft, and the page's `list` binding reads back the GAME-002 recharge
   execution credential by `operationId`; read-only SQLite assertions
   (`scripts/e2e/sqlite_query.go`, run via `go run`, no `sqlite3` CLI dependency) verify
   `page_proposals`, `page_specs` (`base_proposal_key`, `published_version=2`), and a single
   active `published_page_specs` row at v2;
3. exactly-once across restart: kill demo-game, restart on the same DSN, replay the same
   recharge payload + operationId → identical receipt, balance unchanged; same operationId with a
   different payload → fingerprint conflict rejected.

CI: `.github/workflows/ci-demo-game.yml` runs the same script on `sdks/go/**`, `internal/**`,
server/agent cmd paths. The pagespec fixtures are drift-locked to the TSX constants by
`web/src/components/PageRenderer/templates/__tests__/playerManagePagespecFixture.test.ts` and
`gameOpsPagespecFixtures.test.ts`; the published specs drive `ResourcePageRenderer` in
`gameOpsPublishFixture.test.tsx` (player-manage) and `gameOpsPagespecRender.test.tsx`
(the four other templates).

Publishing the four templates surfaced two template-vs-contract drifts, fixed on the template
side: the ban createForm types `durationHours` as the contract's `integer`, and the activity
createForm drops `startAt`/`endAt` — the drift-locked `activity.create` contract only accepts
name/type/timezone and the server defaults both times to the creation instant, so unmapped form
fields would be silently ignored.

## 8. Fault Injection Drills (DGR-001)

Demo-game carries a deterministic fault-injection surface so platform-side
retry / idempotency / unknown-outcome convergence (GAME-010, GAME-012) can
be exercised against controlled failure shapes without touching game
behavior. It only imports the public Go SDK (the dogfood red line holds) and
lives in `sdks/go/cmd/demo-game/fault`.

Rules are a JSON list; selection is deterministic (per-rule ordinals drive an
every-N stride or an integer Bresenham ratio accumulator — never wall-clock
random), so the same rule set + call sequence reproduces the same pattern:

```json
{"rules":[
  {"id":"r1","functionId":"player.recharge","mode":"error","errorCode":"simulated_outage","everyN":2},
  {"id":"r2","functionId":"*","mode":"timeout","delayMs":30000},
  {"id":"r3","functionId":"*","mode":"slow","delayMs":800,"ratio":0.5,"fromCall":1,"toCall":10,
   "targetMatch":{"playerId":"20001"}},
  {"id":"r4","functionId":"player.batchrecharge","mode":"partial_success","itemRatio":0.3}
]}
```

Modes:

| mode | handler executed | caller sees |
|---|---|---|
| `error` | no | business error `errorCode` (no state change) |
| `slow` | yes | success after `delayMs` |
| `timeout` | yes | deadline exceeded while the game side committed — the "sent but unconfirmed" unknown-outcome shape |
| `partial_success` | yes | success receipt; individual batch items skipped (see below) |

Selection knobs: `everyN` / `ratio` (deterministic fraction), `fromCall` /
`toCall` (1-based inclusive ordinal window on matching calls),
`targetMatch` (payload field equality, e.g. only calls targeting player
20001), `disabled` (listed but inert). `partial_success` picks its failed
items by `itemEveryN` / `itemRatio` (call positions) or `itemPrefix` (id
prefix — stable across retry calls carrying only the failed subset).
Stats (`matched`/`faulted` counters) ride with every rule listing.

Wiring and control:

- `-fault-rules rules.json` loads the rule set at startup; rules are active
  immediately (default: no rules, zero behavior change).
- `GET/PUT/DELETE /fault/rules` on the admin listener (same port as
  `/healthz`, localhost by default) lists rules with counters, replaces the
  set (400 + platform error shape on invalid rules; the previous set is
  kept), or clears it. Clearing restores full application immediately.
- Call-level modes wrap handlers at SDK registration; `partial_success`
  rules are consulted inside the batch handlers
  (`player.batchrecharge` / `player.batchunban` / `player.batchban` /
  `ban.batch_unban`), so the partial application commits with the
  exactly-once mutation and the receipt reports
  `succeeded` / `failedCount` / `failedIds` alongside the existing keys.
  Duplicate `operationId` replays still return the committed receipt
  verbatim — injection only decides at first execution.

Known limits: `error` never mutates and `timeout` always mutates — real
"may or may not have executed" ambiguity is the caller's model, not a
demo-state one. A true TCP-level disconnect (tearing the provider session)
needs a connection-reset hook the public SDK client does not expose;
`timeout` covers the same caller-visible outcome class.

## 9. Known Boundaries

1. Simulated integrator: GAME-001 stays BLOCKED; real-environment acceptance records are separate.
2. GAME-002/004/005/006 game-side halves are acceptable against demo-game; closing the items still
   waits for the platform halves (GAME-010 durable credentials, GAME-009 sign-off, ARCH-024).
3. GAME-003 additionally waits for GAME-012 (batch ledger); UI-001 is LOCAL VERIFIED on the
   demo-game API/SQLite chain (2f above) — browser click-through of accept-and-publish remains
   covered by Page Studio component tests rather than Playwright in `demo-game.sh`, and real
   integrator credentials remain user-gated.
4. All five gameOps templates have published-page fixtures in the E2E (DGR-007) and every one
   exercises write actions over its published page there (player-manage, ban-management,
   order-review, activity-config write through bindings; mail-compensation through its bindings
   and the invoke chain), with the template component tests and `gameOpsPagespecRender.test.tsx`
   covering the rendered pages. The console binding path does not enforce `requireConfirm`
   server-side (the template-level risk flag drives the UI modal only) and does not stage
   high-risk calls for approval: order re-credit is warning risk and runs directly through its
   binding, and the ban batch approval gate therefore holds only on the invoke/approval path. Ban management's high-risk batch runs through the
   approval-gated invoke chain in the E2E: the console binding path does not stage high-risk calls
   for approval, so the gate holds only for the invoke/approval path.
5. Analytics event emission is real (DGR-008): the login / pay / activity business nodes fire
   signed events in a background goroutine (bounded retry: 3 attempts with linear backoff, then
   the event is dropped silently) and never block or fail the business chain. Disabled without
   `ANALYTICS_INGEST_ENDPOINT`; the server-side verifier for the game-side HMAC ingest contract
   does not exist yet — the platform `/api/v1/analytics/ingest` stays admin-JWT gated. Probe/perf
   hooks are commented placeholders.
6. Seed anchor is fixed at 2026-11-01 by default; changing `-anchor` changes derived timestamps
   but not fixture IDs.
7. The balance ledger covers the two recharge paths and the seed bootstrap. `player.mail` only
   records the operation (no delivery, no crediting), so mail compensation never produces ledger
   rows; there is no independent debit contract — negative `amount` on `player.recharge` is the
   debit path and records negative `change`.
8. Per-recipient mail starts empty: seeded tasks carry the legacy aggregate counters only and get
   credential rows on their first `mail_task.send` (which re-attempts the full target resolution —
   legacy counts carry no per-player identity). The `order` receiver range resolves to nothing
   (demo order rows have no player id), and `send` on a `pending_approval` compensation task is
   allowed: the demo does not model the approval transition, the two-person gate stays
   platform-side.
9. Identity mapping is seed-authored: created players default `roleId` to their player id and
   carry no account, and the redirect table only knows the two seeded S2→S1 waves. There is no
   mutation contract for role/account/merge data — a real game would own that surface itself.
10. games.json bootstrap still skips a non-empty games table by default; setting
   `auth.gamesSeedReconcile: true` backfills missing baked entries idempotently (existing games
   are never modified; a deliberately deleted baked entry is re-created on restart, so keep the
   flag off when that matters). Dashboard manual creation now accepts an explicit hyphenated
   gameId (GAME-013); the name-derived fallback still normalizes `-` to `_`.
11. The operation log (DGR-006) records only writes executed on binaries that carry it — there
   is no backfill of pre-DGR-006 history, so an upgraded database's oplog starts empty and
   grows from the first write. `report.generate` stays off the oplog path: it is the single
   task-mode contract and the platform task layer owns its idempotency. Input summaries are
   truncated at 512 characters; full inputs remain with the caller's request.

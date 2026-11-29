---
title: In-Game Economy Events Contract
---

# In-Game Economy Events Contract

Date: 2026-11-29. Status: **contract proposal (DATA-033 deliverable), design
only**. This page pins the authoritative event contract for in-game economy
accounting: which fields a source/sink/transfer/inventory-snapshot event
carries, how currencies and units are identified, which keys deduplicate and
correct transactions, who is the authoritative source, how income and expense
balance is pinned, and what missing data means. No analytics capability is
implemented or accepted by this page — the economy domain stays
`pending_data_source` (`internal/api/analytics/facade.go:72`,
`PendingDomains`) until DATA-034 lands the computation
(`口径未验收不称已可用`).

## 1. Scope and boundary (owner-set, restated — not reopened)

The product boundary is owner-set (2026-10-29,
[core-and-external](../analytics/core-and-external.md)): croupier ships
reusable **core game-operations metrics**; professional analytics integrates
external systems. Within that boundary
[game-analytics-requirements](game-analytics-requirements.md) §2 scopes the
economy domain as **P1: economy event ingest + currency flow aggregation
(source/sink/inventory level)**, built **only on the existing ingest channel
with new event types** — no new transport, no external-system selection here.

The metric definitions follow the DATA-001 proposal
([builtin-metrics-definitions-review](builtin-metrics-definitions-review.md));
this page inherits D1 (identity), D4 (business day), D7 (dedup grain, integer
minor units, per-currency no-sum), D8 (maturity + versioned restatement) and
D9 (missing ≠ zero) as fixed premises and does not reopen them.

## 2. Current code facts (grounding, 2026-11-29)

| Surface | Shape | Consequence for this contract |
| --- | --- | --- |
| `POST /api/ingest/events` (`cmd/ingest/cmd/root.go:246`) | Batch array of maps; `validateEventPayload` (root.go:707) requires `game_id`/`env`/`ts`/`event` and `X-Game-Id` header match; `json.Decoder.UseNumber` (DATA-018); whole batch validated then published | Economy events are ordinary ingest events — the contract defines `event` names and `props` shape, no new endpoint |
| Transport dedup | Producer UUID `event_id`, or deterministic UUIDv5 fallback over the payload fingerprint (`internal/analytics/worker/worker_insert.go:55`) | Re-delivery lands on the same `event_id` — transport dedup exists but is not business dedup; a business transaction key is still needed |
| Redis stream `analytics:events` → analytics worker → CH `analytics.events` (MergeTree) | Columns: `ts, game_id, env, user_id, session_id, event, channel, platform, country, app_version, event_id, props_json` | Economy payload must live inside `props` (JSON); no economy-typed columns exist today; DATA-034 decides storage shape |
| `POST /api/ingest/payments` → CH `analytics.payments` | Real-money orders: `order_id`, `amount_cents` UInt64, `currency`, `status` (DATA-018 exact integer parse) | Real money and game currency stay **separate domains**; an IAP credit of game currency is an economy event referencing the order, never a payments row |
| `internal/api/analytics/facade.go:72` `PendingDomains` (repo source) | economy reported `pending_data_source`, never synthetic data | Until DATA-034, the dashboard declares the economy domain as not built — this page changes nothing on that surface |
| `sdks/go/examples/gameops-demo/store.go` `gameOpsOrder` | Orders carry `GameCredit` (game currency credited) alongside real-money `Amount`/`Currency` | The IAP → game-currency bridge already has a producer-side shape; the sample ledger §7 is gameops-demo-flavored |

## 3. Event family

Economy events are ingest events whose `event` name is one of four kinds, with
the payload carried in `props`. All four share the ingest envelope
(`game_id`, `env`, `ts`, `event`, `event_id`, `user_id`; optional
`session_id`, `channel`, `platform`). Direction is expressed by the event
kind, **not** by a signed amount.

### 3.1 Common `props` fields (all kinds)

| Field | Type | Req | Rules |
| --- | --- | --- | --- |
| `currency` | string | yes | Currency code per §4; must be registered for `(game_id, env)` |
| `amount` | integer | yes (except snapshot) | Non-negative integer in base units (§4.2); no floats, no exponents, no sign — direction comes from the event kind |
| `txn_id` | string | yes (except snapshot) | Business transaction key per §5.2, unique per `(game_id, env)` |
| `reason` | string | yes (except snapshot) | Machine code, `[a-z][a-z0-9_]{0,63}` — why the movement happened (e.g. `iap_credit`, `quest_reward`, `shop_purchase`, `mail_attachment`, `admin_grant`) |
| `ref` | string | no | Opaque cross-domain reference (e.g. the payments `order_id` behind an `iap_credit`) |
| `source` | string | yes | `server` or `client` per §6 — set by the producer, not inferred |

### 3.2 `economy.source` — currency enters a player balance

Common fields plus `user_id` (the recipient). Examples: IAP crediting, quest
rewards, selling items to system, level completion payouts.

### 3.3 `economy.sink` — currency leaves a player balance

Common fields plus `user_id` (the spender). Examples: shop purchases, crafting
costs, upgrade fees, taxes/fees.

### 3.4 `economy.transfer` — currency moves between two balances

Common fields plus `from_user_id`, `to_user_id` (both non-empty, distinct;
system principals use the `system:*` namespace, e.g. `system:mail`,
`system:auction`). One event covers the double entry — no paired
source/sink events. The `user_id` envelope field is ignored by ledger
aggregation for transfers (the transfer legs are authoritative). System
principals are not players: a transfer changes custody, **not total player
supply** (§5.4).

### 3.5 `economy.inventory_snapshot` — authoritative balance statement

| Field | Type | Req | Rules |
| --- | --- | --- | --- |
| `currency` | string | yes | Per §4 |
| `balance` | integer | yes | Non-negative integer, **full balance** of `(user_id, currency)` at `ts` — not a delta |
| `snapshot_id` | string | yes | Business key per §5.3, unique per `(game_id, env)` |

Snapshots are emitted by the game server per user and currency — a periodic
sweep, a logout checkpoint, or a write-path hook. The snapshot is the balance
truth (§5.4); flows are the explanation between snapshots.

### 3.6 Validation rules (producer contract, v1)

- All amounts/balances: JSON integers via `UseNumber` (DATA-018) — fractional,
  negative, exponent-notation or out-of-UInt64-range values are rejected at
  ingest validation (same dead-letter semantics as payments), not coerced.
- `currency`, `reason`, `source`, `txn_id`, `snapshot_id` are plain strings
  with the formats above; unknown enum-ish values are data-health findings,
  not ingest rejections (except where §4.1/§6 say excluded).
- A transfer with `from_user_id == to_user_id` is invalid (rejected).
- Zero-amount movements are allowed (a zero-amount grant documents an event
  with no economic effect) but snapshots of balance 0 are real statements, not
  absences (§5.5).

## 4. Currency identifiers and units

### 4.1 Currency codes

- Code format: `[a-z][a-z0-9_]{0,31}` — lowercase snake_case (e.g. `gold`,
  `gem`, `guild_coin`). Codes are **declared per `(game_id, env)`** in an
  economy currency registry (code, display name, kind `soft`/`hard`); the
  registry is a declaration the game ships with its integration, stored
  alongside the game's analytics configuration (storage home decided with
  DATA-034).
- Events carrying an unregistered currency are **excluded from canonical
  aggregates** and counted as a data-health finding (`unregistered_currency`),
  never auto-registered and never summed under a guessed code.

### 4.2 Units

- The integer unit is the **base unit** — the smallest in-game denomination of
  that currency (1 = 1 gold, no decimals ever). Game servers convert their
  internal representation to base units at emit time.
- No cross-currency arithmetic: aggregates are per-currency rows; a "total
  across currencies" requires an explicit declared rate snapshot — future
  work, not v1 (inherits D7's no-cross-currency-sum rule).
- Real money is a different domain with a different unit (`amount_cents`,
  ISO-4217 codes in `analytics.payments`); ISO codes and game-currency codes
  live in disjoint namespaces (§4.1's lowercase-snake rule makes collision
  structurally impossible).

## 5. Transaction keys, corrections, and the balance invariant

### 5.1 `event_id` — transport dedup (existing)

Unchanged from the current channel: producer UUID or the deterministic
UUIDv5 fingerprint fallback. It makes re-delivery idempotent at the storage
layer; it says nothing about business meaning.

### 5.2 `txn_id` — business dedup

- Dedup grain: `(game_id, env, txn_id)`, **first record wins** — mirrors the
  D7 order grain. A re-sent source/sink/transfer with the same `txn_id` is
  counted once; the duplicate is visible in data health.
- Recommended shape: `<namespace>:<opaque>` (e.g. `iap:order-1001`,
  `quest:q-9002`, `shop:p-7731`); the namespace groups corrections and
  cross-references but uniqueness is the whole string.
- Producer idempotency contract: the game server generates `txn_id` when the
  economic operation is decided (not when the event is sent), so a retry after
  a send failure reuses the same key.

### 5.3 Corrections — `reversal_of`, append-only

- Wrong movements are corrected by an explicit reversal event of the same kind
  with the opposite economic direction and `reversal_of: <original txn_id>`;
  the reversal itself carries its own `txn_id` (e.g. `shop:r-7731` reversing
  `shop:p-7731`).
- **Both legs remain.** No edits, no deletes — the ledger is append-only; the
  net effect is computed at aggregation. A reversal for an unknown `txn_id` is
  a data-health finding (`orphan_reversal`), still recorded.
- A `txn_id` already used by a reversal target or a reversal itself must not
  be reused for a new movement (duplicate → first-wins keeps the original,
  the impostor surfaces in health).

### 5.4 Balance invariant (snapshot-first)

- **Balance truth** = the latest `inventory_snapshot` per `(user_id,
  currency)`. The ledger's flows explain how truth moved between snapshots.
- Per-user per-currency reconciliation over a window bounded by two mature
  snapshots:

  `balance(prev) + Σ source + Σ transfer_in − Σ sink − Σ transfer_out =
  balance(next)`

  with amounts deduped by `txn_id` (§5.2) and reversals applied as their own
  legs (§5.3).
- **Supply-level invariant**: transfers net zero on total player supply — for
  every transfer, one leg is a player gain and the other a player loss (or a
  leg on `system:*`, which is excluded from player supply entirely); sources
  and sinks are the only supply movers. System principals (`system:*`) are
  not players.
- A violation is a `ledger_discrepancy` data-health finding — never
  auto-corrected, never silently accepted.

### 5.5 Missing-data semantics (D9 alignment)

- No flow events ≠ zero flow: a window with no events reports "no flow data
  recorded", distinct from a genuinely zero-activity window that also had
  snapshots at both ends proving balance unchanged.
- Missing snapshot → balances report **unavailable**; flows may still be
  reported directionally, but the invariant is **unverifiable** — never
  presented as "balanced" and never shown as 0 balance.
- Flow gap between two snapshots whose balances still match: the invariant
  holds numerically but the verdict is **no_flow_data** (§7 user 1002 case) —
  an ingest gap that ate both flows and a compensating snapshot is
  indistinguishable from a quiet day, and the contract refuses to claim which.
- D4: windows are business days per `(game_id, env)` timezone (default UTC).
- D8: economy aggregates recompute until maturity (T+3 business days
  default); after maturity, corrections (reversals, late events) produce
  versioned restatements visible in data health — never silent edits.

## 6. Authoritative source

- The **game server** (or an authoritative server-side service) is the only
  authoritative producer of economy ledger events. Producers declare `source`:
  `server` events enter ledger aggregates; `client` events stay in the raw
  stream for diagnostics but are **excluded from ledger aggregates** and
  counted in data health (`client_source_excluded`) — client-reported balances
  are never trusted for accounting.
- Platform `Player` identity: `user_id` = platform Player ID (account-level),
  per D1; role/server stay dimensions via props extension, never the identity
  key.
- Croupier's economy ledger is a **derived projection, not the system of
  record** — the game server owns balances; croupier makes them observable,
  checkable, and discrepancy-reporting. This is also why the facade stays
  `pending_data_source` until DATA-034 wires real computation.

## 7. Ledger sample (gameops-demo-flavored) — pins 收支平衡 and 缺测语义

One business day (2026-11-28, UTC) in the gameops-demo dev game
(`game_id=demo`, `env=dev`), currency `gold`. All events below are
`source=server`. JSON is the ingest `props` payload (envelope fields elided
where obvious).

| # | ts (UTC) | event | key fields | effect on user 1001 gold |
| --- | --- | --- | --- | --- |
| 0 | 11-27 23:59:00 | `inventory_snapshot` | `snapshot_id=snap-d0`, `balance=120` | opening truth 120 |
| 1 | 11-28 01:05:00 | `economy.source` | `txn_id=iap:order-1001`, `ref=order-1001`, `amount=60`, `reason=iap_credit` | +60 (IAP credited, bridges gameops-demo order `order-1001`) |
| 2 | 11-28 03:10:00 | `economy.source` | `txn_id=quest:q-9002`, `amount=20`, `reason=quest_reward` | +20 |
| 3 | 11-28 05:20:00 | `economy.transfer` | `txn_id=mail:m-4410`, `from_user_id=system:mail`, `to_user_id=1001`, `amount=30`, `reason=mail_attachment` | +30 (custody change, supply unchanged) |
| 4 | 11-28 07:45:00 | `economy.sink` | `txn_id=shop:p-7731`, `amount=45`, `reason=shop_purchase` | −45 |
| 5 | 11-28 10:12:00 | `economy.source` | `txn_id=shop:r-7731`, `reversal_of=shop:p-7731`, `amount=45`, `reason=shop_refund` | +45 (correction; both legs remain) |
| 6 | 11-28 23:59:59 | `inventory_snapshot` | `snapshot_id=snap-d1`, `balance=230` | closing truth 230 |

**Reconciliation (user 1001, gold, 2026-11-28):**

- `120 + (60 + 20) + 30 − 45 + 45 = 230` ✓ matches snapshot `snap-d1`
- With the reversal removed (as if the shop purchase were never disputed),
  the day reconciles to 185 ≠ 230 — the reversal leg is what closes the gap,
  demonstrating corrections must stay in the ledger.
- Supply check: the only transfer is `system:mail → 1001` (+30 custody change
  for the player, but `system:*` is not a player, so **player supply** is
  unaffected by it). Player supply moved only via source (+80) and sink
  (−45, then +45 reversed ⇒ net 0) ⇒ supply delta +80, fully explained by
  sources.
- Replay check: re-delivering event 1 with the same `event_id` (transport
  dedup) **or** a second copy with a new `event_id` but the same
  `txn_id=iap:order-1001` (business dedup) both leave the day at 230.

**缺测语义 (user 1002, gold, same day):** opening snapshot `snap-d0-1002`
balance 50, closing snapshot `snap-d1-1002` balance 50, **zero flow events**.
The invariant `50 + 0 = 50` holds numerically, but the contract's verdict is
**no_flow_data**, not "balanced": an ingest outage that swallowed flows and a
compensating snapshot would look identical. Balance is verified; flow
activity is unproven. If instead `snap-d1-1002` were missing, flows would
report directionally but balances report **unavailable** and the invariant is
**unverifiable** — never "0 balance", never "balanced".

## 8. Aggregation surface (paper — DATA-034, not implemented)

What DATA-034 is expected to build on top of this contract (declared here so
the contract's shapes are testable, nothing more): per-currency flow rollups
(source/sink/transfer in/out per business day), inventory levels and deltas,
source/sink ratios and inflation indicators, the data-health findings
`unregistered_currency`, `orphan_reversal`, `ledger_discrepancy`,
`client_source_excluded`, and duplicate-`txn_id` counts. Until that lands,
the facade reports the economy domain as `pending_data_source` and this page
is the contract of record only.

## 9. Acceptance mapping (contract → verification scenarios for DATA-034)

| # | Scenario | Expected |
| --- | --- | --- |
| E1 | Replay: same `txn_id`, new `event_id` (and same `event_id` re-delivery) | Counted once; flows unchanged; duplicate visible in health |
| E2 | Reversal of a recorded txn | Both legs visible; net corrected; original retained; restatement versioned per D8 after maturity |
| E3 | Transfer `system:*` → player | Custody moves; total player supply unchanged |
| E4 | Flow gap between two matching snapshots | Verdict `no_flow_data`, not "balanced"; balance still reported |
| E5 | Missing closing snapshot | Flows reported directionally; balance `unavailable`; invariant `unverifiable`; never 0 |
| E6 | Event with unregistered currency | Excluded from canonical aggregates; `unregistered_currency` health finding |
| E7 | `source=client` economy events | Present in raw stream; excluded from ledger aggregates; `client_source_excluded` health count |

## 10. Known boundaries

- This page defines the contract only: no storage schema, no worker changes,
  no facade changes. DATA-034 owns storage shape (economy columns vs
  props-only queries), the currency-registry home, and every E1–E7
  implementation.
- The currency registry's storage location and its management UI are
  deliberately undecided here; §4.1 fixes only the declaration semantics.
- The sample ledger §7 is a hand-built contract-conformant fixture
  (gameops-demo-flavored); gameops-demo does not emit economy events today —
  wiring a producer is producer-side work outside DATA-033.
- Rate snapshots for cross-currency totals are future work (§4.2); v1 has
  per-currency rows only.

# Core metrics A1–A10 acceptance evidence (DATA-008)

Date: 2026-12-14. Status: **LOCAL VERIFIED** (executable harness, fixed
sample). Owner: analytics chain (DATA-001 accepted definitions D1–D9).

This page is the recorded evidence for the A1–A10 verification bar accepted in
[builtin-metrics-definitions-review](../../design/builtin-metrics-definitions-review.md)
§4. The executable form is
[`internal/analytics/worker/data008_acceptance_test.go`](../../../internal/analytics/worker/data008_acceptance_test.go);
the numbers below are one run of it, so a reviewer can re-run and diff.

```
go test ./internal/analytics/worker/ -run TestDATA008 -count=1 -v
```

## 1. What the harness actually drives

The production chain, not a parallel implementation:

```
wire payload -> Redis stream -> Worker.processMessage -> touchAgg
  (HLL bucket / first-seen watermark / business day in D4 zone)
-> Worker.flush -> daily_users / daily_revenue / minute_online rows
-> FINAL view (per key, greatest version) -> reconciled numbers
```

| Link            | Production component                         | Test substitution                  |
| --------------- | -------------------------------------------- | ---------------------------------- |
| Redis           | `redis.Client`                               | `miniredis` (real Lua EVAL)        |
| ClickHouse      | `driver.Conn` batch insert                   | recording conn (captures rows)     |
| FINAL semantics | `ReplacingMergeTree(version)` `SELECT FINAL` | per-key `MAX(version)` reducer     |
| Retention (A5)  | `internal/analytics/retention.Compute`       | none — the real function is called |

`Worker.flush` is driven explicitly (`clickBatchSize = 0`) so one business day
produces one version per key; otherwise delivery-time auto-flushes would split
the same day across several versions and make the reconciliation unreadable.

## 2. The fixed sample

Two scopes, two business timezones, one UTC default:

| Scope                | Business timezone | Source of the zone             |
| -------------------- | ----------------- | ------------------------------ |
| `g-alpha` / `prod`   | `Asia/Shanghai`   | `ANALYTICS_BUSINESS_TIMEZONES` |
| `g-beta` / `staging` | `UTC`             | `ANALYTICS_DEFAULT_TIMEZONE`   |

Events (`event`, `user_id`, `server_id`, `ts`):

| id         | ts                     | scope              | user | event            | server | note                            |
| ---------- | ---------------------- | ------------------ | ---- | ---------------- | ------ | ------------------------------- |
| `evt-a1`   | `2026-09-01T23:59:00Z` | `g-alpha`/`prod`   | u1   | `login`          | s1     | delivered twice (same event_id) |
| `evt-a1b`  | `2026-09-01T23:59:00Z` | `g-alpha`/`prod`   | u1   | `heartbeat`      | s1     | distinct event, same user-day   |
| `evt-a2a`  | `2026-09-02T02:00:00Z` | `g-alpha`/`prod`   | u2   | `login`          | s1     | account on server 1             |
| `evt-a2b`  | `2026-09-02T03:00:00Z` | `g-alpha`/`prod`   | u2   | `stage_complete` | s2     | same account, server 2          |
| `evt-a3`   | `2026-09-02T16:30:00Z` | `g-alpha`/`prod`   | u3   | `login`          | s1     | 00:30 next day in +08           |
| `evt-a9`   | `2026-09-05T04:00:00Z` | `g-alpha`/`prod`   | u4   | `register`       | s1     | first event after a silent day  |
| `evt-b1`   | `2026-09-01T23:59:00Z` | `g-beta`/`staging` | u1   | `login`          | s1     | same instant, UTC scope         |
| `evt-anon` | `2026-09-05T05:00:00Z` | `g-alpha`/`prod`   | —    | `login`          | —      | empty `user_id` (data health)   |

Payments (`order_id`, `status`, `amount_cents`, `currency`, `ts`):

| ts                     | order   | status     | amount | currency | note                                                |
| ---------------------- | ------- | ---------- | ------ | -------- | --------------------------------------------------- |
| `2026-09-05T10:00:00Z` | `ord-1` | `paid`     | 100    | USD      | purchase                                            |
| `2026-09-05T10:05:00Z` | `ord-1` | `success`  | 100    | USD      | replay under a fresh stream id, legacy status alias |
| `2026-09-05T11:00:00Z` | `ord-2` | `paid`     | 200    | EUR      | second currency, same day                           |
| `2026-09-08T12:00:00Z` | `ord-1` | `refunded` | 100    | USD      | refund on its own business day                      |
| `2026-09-08T12:05:00Z` | `ord-1` | `refunded` | 100    | USD      | refund replay                                       |
| `2026-09-05T13:00:00Z` | `ord-3` | `paid`     | 25     | USD      | after a worker restart                              |

Restart: the worker is rebuilt over the same Redis (`testWorkerOn`) between the
refund flush and `ord-3`, so the durable cumulative progress — not the process
memory — is what carries the day's total forward.

## 3. Reconciliation

`daily_users` FINAL (business day in the scope's zone):

| key                         | DAU | new | timezone        |
| --------------------------- | --- | --- | --------------- |
| `g-alpha/prod/2026-09-02`   | 2   | 2   | `Asia/Shanghai` |
| `g-alpha/prod/2026-09-03`   | 1   | 1   | `Asia/Shanghai` |
| `g-alpha/prod/2026-09-05`   | 1   | 1   | `Asia/Shanghai` |
| `g-beta/staging/2026-09-01` | 1   | 1   | `UTC`           |

`daily_revenue` FINAL (integer minor units, one row per currency):

| key                           | gross | refunds | failed |
| ----------------------------- | ----- | ------- | ------ |
| `g-alpha/prod/2026-09-05/USD` | 125   | 0       | 0      |
| `g-alpha/prod/2026-09-05/EUR` | 200   | 0       | 0      |
| `g-alpha/prod/2026-09-08/USD` | 0     | 100     | 0      |

| #   | Scenario                                | Expected (accepted)                                  | Actual (this run)                                                                                                                                                                    |
| --- | --------------------------------------- | ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| A1  | Duplicate event replay, same `event_id` | user counted once; ingest records the duplicate      | `2026-09-02` DAU = 2 (u1 replayed twice + a heartbeat, still one user-day)                                                                                                           |
| A2  | Account active on two servers same day  | one DAU; server split only as a dimension            | `2026-09-02` DAU = 2 for u1+u2 with `server_id` s1/s2                                                                                                                                |
| A3  | 23:59 UTC event for a UTC+8 game        | buckets into the next business day                   | `evt-a1` → `2026-09-02`; no `2026-09-01` row for `g-alpha`; `evt-a3` → `2026-09-03`                                                                                                  |
| A4  | First event ever for a user             | counted in `new_users` that business day             | `2026-09-02` new = 2; `2026-09-03` new = 1                                                                                                                                           |
| A5  | D7 cohort 5 days after cohort day       | `immature`; D1 same day a real value                 | cohort `2026-09-02`: D1 `computed` users 2 retained 2 rate 1.0; D7 `immature`; D1 of `2026-09-03` a computed 0                                                                       |
| A6  | Order replay / duplicate `order_id`     | counted once; gross unchanged                        | `2026-09-05/USD` gross = 100 after the replay (before `ord-3`)                                                                                                                       |
| A7  | Refund 3 days after purchase            | purchase-day gross unchanged; refund-day net reduced | `2026-09-05/USD` refunds = 0; `2026-09-08/USD` gross 0 refunds 100 (replay ignored)                                                                                                  |
| A8  | Two currencies same day                 | two per-currency rows; no summed total               | `2026-09-05` USD 125 and EUR 200 as two rows; no combined row/key                                                                                                                    |
| A9  | Ingest down for 2 hours                 | affected day "no data", not zero; health shows lag   | `2026-09-04` has no `daily_users` row at all (read layer → `no_data`); the empty-`user_id` event increments `analytics:health:missing_user_id:g-alpha:prod` and does not inflate DAU |
| A10 | Restatement after maturity              | new version row; old value still visible             | `2026-09-05/USD` total 100 → 125 with a strictly greater version; the superseded 100 row remains in the history                                                                      |

Version/freshness evidence: every assertion above reads the row's own
`version` column and its business day. Versions are wall-clock seeded
(`uint64(time.Now().Unix())`) and Redis-INCR advanced for revenue, so the
concrete numbers differ per run — only the **ordering** is contractual
(`restated version > superseded version`), which is what the test asserts.
Freshness is the business day of the row: `2026-09-08` is the newest day in
this sample for `g-alpha/prod`.

## 4. Boundaries (honest)

- **Not a real ClickHouse run.** The warehouse is a recording `driver.Conn`;
  the harness proves the rows written and the FINAL reduction, not the
  ClickHouse engine's merge behaviour. `scripts/e2e/analytics.sh` covers the
  engine path where a container is available.
- **Ingest-side duplicate accounting (A1 first half)** is not exercised here:
  the `409`/health counter for a replayed `event_id` belongs to `cmd/ingest`
  and has its own tests. What this harness proves is the aggregate half — a
  replay cannot inflate DAU.
- **A9's "health shows lag"** is represented by the missing rollup row (the
  read layer maps absence to `no_data`). The operator-facing lag alert is
  `event_stream_stalled` / `event_volume_drop` (DATA-022), tested in the
  pipeline-monitor suite.
- **Production reconciliation is still user-gated.** This sample is synthetic
  and fixed; the comparison against a real game's desensitized feed needs the
  owner-provided input and remains open.
- **WAU/MAU and LTV** are outside A1–A10; they are tracked as separate items.

---
title: Shared core metrics and external professional analytics
---

# Shared core metrics and external professional analytics

This is the 2026-10-29 review, not a current deployment inventory. The [metric contract](./index.md) supersedes its original data gaps. DATA-010/011 selected Apache Superset on 2026-12-15. The integration contract below is a prerequisite, not an installed adapter.

## Existing assets versus an accepted product

| Reusable asset                                                 | Evidence                                                                           | Current limit                                                                                                                                                                                       |
| -------------------------------------------------------------- | ---------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Event/payment ingest and Redis→worker→ClickHouse               | cmd/ingest/cmd/root.go, internal/analytics/mq, internal/analytics/worker/worker.go | Real pipeline exists; batch durability/ACK gaps remain (ARCH-011/012)                                                                                                                               |
| Relational overview/payments/behavior/retention APIs           | internal/api/analytics and internal/model/analytics_*                              | Overview uses relational models and local Player counts; retention reads cohort rows, with no production UpsertCohort computation call found. These APIs do not automatically read warehouse events |
| Read-only warehouse endpoints                                  | internal/api/analytics/warehouse.go                                                | DAU/new users, minute online and revenue queries exist; absent DSN is disabled. Aggregate tables are versioned snapshots (DATA-003/021); retention cohorts still lack a production writer                                                                               |
| Overview/realtime/retention/payments/warehouse UI              | web/src/pages/Analytics, web/src/services/api/analytics.ts                         | Overview adapter maps DATA-027 retention metrics (`ok`/`pending`/`no_source`, `web/src/services/api/analytics.ts:43-47`) and renders real values or unavailable placeholders, not fabricated zeros; overview and warehouse use different sources. Screens are not end-to-end acceptance                                                                   |
| Extension configuration/install/disable and export foundations | internal/api/extension, internal/core/extension, internal/extensions               | Reusable integration mechanisms, not proof of an integrated professional BI product                                                                                                                 |

Control-plane function telemetry is not player activity. function.call counts are not game DAU, and local Player CRUD rows are not authoritative game registrations.

## Built-in minimum shared scope — target design

| Group                | Proposed built-in metrics                                                   | Required definitions                                                                                                                          |
| -------------------- | --------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| Acquisition/activity | New users, DAU/WAU/MAU, trends                                              | Registration/first-active events, account versus role identity, game/env, business day/timezone, missing versus real zero                     |
| Online               | Near-real-time online, daily peak/trends                                    | Heartbeat/offline window, sampling lag and HLL error; minute activity is not automatically an exact concurrent-connection count               |
| Retention            | D1/D7/D30 cohorts/trends                                                    | Cohort membership, return event, denominator, calendar boundaries, mature observation windows, late data/recomputation                        |
| Payments             | Payers/orders, gross/refunds/net, payer rate, ARPU/ARPPU                    | Unique orders/state transitions, currency/integer minor unit, accounting time, denominators and deduplication; no raw cross-currency addition |
| Shared exploration   | Date/scope and supported-dimension filters, comparisons, controlled exports | Source, window, freshness, unit, approximation/unavailability per metric; do not invent absent region/channel dimensions                      |
| Data health          | Ingest lag, backlog, dead letters, missing samples                          | Reuse pipeline_monitor; silence may mean missing data rather than a real zero                                                                 |

Relational storage and ClickHouse may implement queries at different scales, but one logical metric needs one versioned definition and an explicit source. Do not silently fall back to a semantically different table when a warehouse fails. Core metrics must not require a professional external product.

## Confirmed source gaps

Items 1-3 below were the 2026-10-29 findings; they have since been fixed and are recorded as history. Item 4 remains open.

1. FIXED (DATA-003): the aggregate tables are now `ReplacingMergeTree(version)` with `version` outside `ORDER BY` (`configs/clickhouse/initdb/010_analytics.sql:20,30,41`), so FINAL keeps the max version per (game, env, day/minute). Existing volumes are rebuilt by the one-shot migration `scripts/clickhouse/011_fix_aggregate_tables.sql`.
2. FIXED (DATA-021): `daily_revenue` no longer accumulates per-flush interval deltas from an in-memory `touchRevenue`. A durable cumulative progress lives in Redis (per-message seen markers + strictly monotonic version INCR inside one Lua script, `internal/analytics/worker/worker_revenue_recovery.go:53-107`), so a crash between write and ACK replays without double counting and the snapshot row is a cumulative total (`internal/analytics/worker/worker_agg.go:297-307`). Still open from the original finding: the revKey is `day|game|env` — currency is not part of the key, and revenue-side order dedup relies on payments `order_id` semantics.
3. FIXED (DATA-003): `minute_online` is a versioned snapshot table (`ReplacingMergeTree(version)`, `010_analytics.sql:14-21`), not Summing — each flush rewrites the minute's HLL snapshot and the latest version wins; a late flush replaces rather than adds.
4. OPEN: cohort production computation and a unified metric source remain missing parts of the end-to-end flow; existing models/read APIs do not establish this (DATA-002/005–008).

Items 1/3 above were source-based conclusions checked against upstream engine semantics on 2026-10-29; the fixes (DATA-003/021) landed after that check and no real-ClickHouse result validation of the fixed tables has run yet. Official check date **2026-10-29**: ReplacingMergeTree identifies duplicates by ORDER BY and uses an explicit ver parameter for version selection; SummingMergeTree sums numeric values for matching keys. References: [ReplacingMergeTree](https://clickhouse.com/docs/reference/engines/table-engines/mergetree-family/replacingmergetree), [SummingMergeTree](https://clickhouse.com/docs/reference/engines/table-engines/mergetree-family/summingmergetree). Repository driver: v2.43.0; Compose tag: 23-alpine, floating. Deployed version/migration behavior remain NOT RUN.

## External professional analytics — target design

Complex self-service querying/drill-down, advanced funnels/paths, ad attribution/ROI, predictive LTV, professional segmentation and large-scale modeling belong to external professional analytics. Existing behavior/level pages remain available with honest limitations; this review does not delete them. The October review predates the December Superset decision.

Croupier should reuse its extension foundations for:

- Versioned, sourced metric/event/read-only dataset outputs constrained by authorized gameId/env, time window and supported dimensions.
- Connection testing, configuration, field/metric mapping, controlled export/synchronization and report links scoped to the current context.
- External identity/short-lived credentials, authorization mapping, auditing, revocation/disable and degradation. Enforce scope server-side or through restricted datasets; browser filters are not isolation, and warehouse credentials must not reach browsers.
- Failure isolation: an external analytics outage must not block core operations or built-in metrics. A dashboard result does not authorize a game write.

The Superset reader contract below supersedes the original options. A link alone does not establish integration acceptance.

## Superset reader contract v1 (DATA-012 prerequisite)

The first adapter is a read-only warehouse reader. No event replication, browser SQL, arbitrary URLs, write callbacks or grant of game-operation rights. These are acceptance requirements, not runtime claims.

1. Bind one enabled extension installation to a trusted HTTPS origin, a report ID, a dataset version and an explicit `(gameId, env)` mapping. Resolve the caller and authorized scope on the server for every connection check and report launch. Reject missing or mismatched mappings; never default to a global dataset. Bind Superset identity and row policies independently of URL filters. Disable public sharing; an old deep link must not preserve revoked access.
2. Give the Superset service account SELECT only on approved, scope-restricted views. No direct base-table, player, raw event or credential access. Credentials stay in the protected connection store, never in a link, browser response or audit log. Use an authenticated deep link with Superset's own login, not a bearer token in the URL. Only allow configured report IDs on the bound origin.
3. Mirror the core queries in `internal/api/analytics/core_metrics.go`: read latest snapshots with `FINAL`, filter both `game_id` and `env` before aggregation, and apply a bounded half-open time window. `daily_users` maps `d`, `timezone`, `dau`, `new_users` to business date, zone, DAU and new users. `minute_online` maps `m`, `online` to UTC minute and approximate online users. `daily_revenue` maps `d`, `currency`, `revenue_cents`, `refunds_cents` to date, currency and integer monetary amounts. Keep currencies separate. Never turn missing data into zero. Reject schema mismatches rather than falling back to another source.
4. Audit actor, scope, installation, report, dataset version, time range, outcome and trace ID. Bound connection checks by a timeout; distinguish disabled, denied, unavailable and stale data. Fail only the external entry, never block core queries or execution. Before enabling, verify two scopes, direct report access, identity revocation, disabled extensions, expired credentials, timeout and outage. Repeated reads must not create exports or side effects.

**Known boundaries:** no live Superset instance, restricted views, identity mapping, extension adapter or isolation acceptance is established by this document. Retention remains relational and is not part of this ClickHouse projection.

## Delivery and acceptance

1. Define common metrics and semantics (DATA-001); investigate professional integration in parallel (DATA-010).
2. Repair reliability/aggregation and connect events→computation→query→UI using existing assets (DATA-002–008, ARCH-011/012).
3. Reconcile fixed cross-scope/timezone, duplicate/out-of-order, multicurrency/refund and immature-cohort samples per metric. Record source/freshness; missing real environments remain NOT RUN.
4. Deliver one real external adapter, then validate scope, revocation, timeout and outage isolation (DATA-011–013).

Stable task IDs, dependencies and conditions live in the root todo.md. These are future deliverables, not completed implementations.

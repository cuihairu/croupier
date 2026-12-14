# Quest completion funnel acceptance evidence (DATA-038)

Date: 2026-12-15. Status: **LOCAL VERIFIED** (executable sample + console card).

Executable form:
[`internal/api/analytics/data038_quest_funnel_test.go`](../../../internal/api/analytics/data038_quest_funnel_test.go).
Production code: `internal/api/analytics/behavior.go` (`behaviorFunnel`),
`internal/analytics/contract/contract.go` (`QuestFunnelSteps`).

```
go test ./internal/api/analytics/ -run TestDATA038 -count=1 -v
```

## 1. Lifecycle contract

| Item                    | Value                                                                                                                                              |
| ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| Steps                   | `quest_start` (claim) → `quest_progress` (progress) → `quest_complete` (complete)                                                                  |
| Entity                  | `quest_id` in event props (string or integer); events without `quest_id` are excluded from per-quest chains and counted in `unattributedEvents`    |
| Ordering                | Ordered per `(user, quest_id)` by `occurred_at`; each chain contributes at most one user per step                                                  |
| Conversion window       | Optional `windowMinutes` (default 30 on the console preset); a step after `firstStepAt + window` does not advance the chain                        |
| Missing instrumentation | A requested step with **zero observed events** in the window is `state: "missing"` (listed in `missingSteps`), never "0% conversion / 0% drop-off" |
| Downstream of missing   | Its step-to-step conversion is undefined → `state: "unavailable"`, `conversionRate: null`, `dropOffRate: null`                                     |
| Zero upstream users     | When the previous step has 0 users, the next step's conversion/drop-off are `null` (`no_data`), fixing the legacy `0%` drop-off bug                |
| Endpoint                | `GET` or `POST /api/v1/analytics/behavior/funnel` with `preset=quest` (or explicit `steps` + `entityProp`)                                         |

## 2. Fixed sample and reconciliation

Window: 30 minutes. 120 newer `heartbeat` events push all funnel rows onto
older pages (DATA-024 full-window scan).

| user | quest_id    | events (relative to `base`)                                      | reached step      | why                                                            |
| ---- | ----------- | ---------------------------------------------------------------- | ----------------- | -------------------------------------------------------------- |
| `u1` | `q-main-1`  | start `0m`, duplicate start `1m`, progress `5m`, complete `10m`  | complete (step 2) | duplicate claim counts once                                    |
| `u2` | `q-main-1`  | start `2m`, complete `4m` (no progress)                          | start (step 0)    | ordered funnel does not skip progress                          |
| `u3` | `q-main-1`  | start `3m`, progress `15m`, complete `53m`                       | progress (step 1) | completion is past the 30m window (counts when window is open) |
| `u4` | `q-daily-7` | start `10m`, progress `20m`, complete `25m`                      | complete (step 2) | full chain                                                     |
| `u5` | `q-daily-7` | start `30m`                                                      | start (step 0)    | claimant only                                                  |
| `u6` | _(none)_    | complete `35m`                                                   | unattributed      | `unattributedEvents = 1`                                       |
| `u7` | `9001`      | progress inserted first (`20m`), start (`18m`), complete (`28m`) | complete (step 2) | sorted by timestamp, integer `quest_id`                        |

| check                                                                  | expected                                                                                          | actual                          |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------- | ------------------------------- |
| Aggregate users (`30m` window)                                         | start 5, progress 4, complete 3                                                                   | start 5, progress 4, complete 3 |
| Progress → complete                                                    | 3/4 = 75.00% conversion, 25.00% drop-off                                                          | 75.00% / 25.00%                 |
| Aggregate users (no window)                                            | complete 4 (includes `u3`)                                                                        | complete 4                      |
| `q-main-1`                                                             | started 3, completed 1, overall 33.33%                                                            | identical                       |
| `q-daily-7`                                                            | started 2, completed 1, overall 50.00%                                                            | identical                       |
| `9001`                                                                 | started 1, completed 1, overall 100.00%                                                           | identical                       |
| `u1` with no `quest_progress` emitted anywhere                         | step 1 `missing`, `missingSteps=["quest_progress"]`, rates null; step 2 `unavailable`, rates null | identical                       |
| Upstream step 0 users (`login` 1 → `checkout` 0 → `purchase` 0 events) | step 1 conversion 0% / drop-off 100%; step 2 `missing`, rates null                                | identical                       |

Console surface: the Behavior page's funnel card has a「任务漏斗」preset
button (`preset=quest&windowMinutes=30`, or `gapSec` rounded up to minutes),
renders「事件未埋点」on missing steps, a「按任务拆分」reconciliation table and
the unattributed-event warning.

## 3. Boundaries

- The funnel reads relational pipeline B (`behavior_events`) via the full-window
  scanner (`maxWindowEvents = 50000`); partial scans are disclosed in `sample`.
- `seq` / `sameSession` toggles on the page remain UI-only state (the backend
  funnel is always ordered per chain).
- Retry identity (`attemptId`/`attempt_id`) is a separate contract from
  DATA-058; the funnel deduplicates by `(user, entity)` chain progress, so
  repeated progress events never inflate counts.

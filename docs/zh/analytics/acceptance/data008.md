# 核心指标 A1–A10 验收证据（DATA-008）

日期：2026-12-14。状态：**LOCAL VERIFIED**（可执行验收 + 固定样本）。责任域：数据分析链（DATA-001 已批准口径 D1–D9）。

本页是 [内置指标口径评审](../../design/builtin-metrics-definitions-review.md) §4 中 A1–A10 验收条的存档证据。可执行形态见
[`internal/analytics/worker/data008_acceptance_test.go`](../../../../internal/analytics/worker/data008_acceptance_test.go)；下面的数字是它的**一次运行结果**，评审可复跑并对比。

```
go test ./internal/analytics/worker/ -run TestDATA008 -count=1 -v
```

## 1. 验收驱动的是什么

走的是生产链路本身，不是另写一套实现：

```
线上载荷 -> Redis 流 -> Worker.processMessage -> touchAgg
  （HLL 桶 / 首见水位线 / D4 时区下的业务日）
-> Worker.flush -> daily_users / daily_revenue / minute_online 行
-> FINAL 视图（按 key 取最大 version）-> 对账数字
```

| 环节       | 生产组件                                        | 测试替代                          |
| ---------- | ----------------------------------------------- | --------------------------------- |
| Redis      | `redis.Client`                                  | `miniredis`（真实 EVAL 执行 Lua） |
| ClickHouse | `driver.Conn` 批量写入                          | 记录型 conn（抓取写入行）         |
| FINAL 语义 | `ReplacingMergeTree(version)` 的 `SELECT FINAL` | 按 key 取 `MAX(version)` 的归约   |
| 留存（A5） | `internal/analytics/retention.Compute`          | 无替代——调用真实函数              |

`Worker.flush` 由测试显式驱动（`clickBatchSize = 0`），否则投递时的自动刷盘会把同一个业务日拆成多个版本，对账就不可读了。

## 2. 固定样本

两个作用域、两个业务时区，其中一个走 UTC 缺省：

| 作用域               | 业务时区        | 时区来源                       |
| -------------------- | --------------- | ------------------------------ |
| `g-alpha` / `prod`   | `Asia/Shanghai` | `ANALYTICS_BUSINESS_TIMEZONES` |
| `g-beta` / `staging` | `UTC`           | `ANALYTICS_DEFAULT_TIMEZONE`   |

事件（`event`、`user_id`、`server_id`、`ts`）：

| id         | ts                     | 作用域             | user | event            | server | 说明                      |
| ---------- | ---------------------- | ------------------ | ---- | ---------------- | ------ | ------------------------- |
| `evt-a1`   | `2026-09-01T23:59:00Z` | `g-alpha`/`prod`   | u1   | `login`          | s1     | 投递两次（同 `event_id`） |
| `evt-a1b`  | `2026-09-01T23:59:00Z` | `g-alpha`/`prod`   | u1   | `heartbeat`      | s1     | 不同事件、同用户同日      |
| `evt-a2a`  | `2026-09-02T02:00:00Z` | `g-alpha`/`prod`   | u2   | `login`          | s1     | 账号在服 1                |
| `evt-a2b`  | `2026-09-02T03:00:00Z` | `g-alpha`/`prod`   | u2   | `stage_complete` | s2     | 同账号在服 2              |
| `evt-a3`   | `2026-09-02T16:30:00Z` | `g-alpha`/`prod`   | u3   | `login`          | s1     | +08 下已是次日 00:30      |
| `evt-a9`   | `2026-09-05T04:00:00Z` | `g-alpha`/`prod`   | u4   | `register`       | s1     | 静默日之后的首个事件      |
| `evt-b1`   | `2026-09-01T23:59:00Z` | `g-beta`/`staging` | u1   | `login`          | s1     | 同一瞬间，UTC 作用域      |
| `evt-anon` | `2026-09-05T05:00:00Z` | `g-alpha`/`prod`   | —    | `login`          | —      | 空 `user_id`（数据健康）  |

支付（`order_id`、`status`、`amount_cents`、`currency`、`ts`）：

| ts                     | order   | status     | amount | currency | 说明                          |
| ---------------------- | ------- | ---------- | ------ | -------- | ----------------------------- |
| `2026-09-05T10:00:00Z` | `ord-1` | `paid`     | 100    | USD      | 购买                          |
| `2026-09-05T10:05:00Z` | `ord-1` | `success`  | 100    | USD      | 新流 ID 下的重放 + 旧状态别名 |
| `2026-09-05T11:00:00Z` | `ord-2` | `paid`     | 200    | EUR      | 同日第二种币种                |
| `2026-09-08T12:00:00Z` | `ord-1` | `refunded` | 100    | USD      | 退款落在自己的业务日          |
| `2026-09-08T12:05:00Z` | `ord-1` | `refunded` | 100    | USD      | 退款重放                      |
| `2026-09-05T13:00:00Z` | `ord-3` | `paid`     | 25     | USD      | 工作进程重启之后              |

重启：退款刷盘后，在同一 Redis 上重建 worker（`testWorkerOn`）再投递 `ord-3`，于是当日累计总额由**持久化进度**而非进程内存带过来。

## 3. 对账

`daily_users` FINAL（业务日按作用域时区）：

| key                         | DAU | 新增 | 时区            |
| --------------------------- | --- | ---- | --------------- |
| `g-alpha/prod/2026-09-02`   | 2   | 2    | `Asia/Shanghai` |
| `g-alpha/prod/2026-09-03`   | 1   | 1    | `Asia/Shanghai` |
| `g-alpha/prod/2026-09-05`   | 1   | 1    | `Asia/Shanghai` |
| `g-beta/staging/2026-09-01` | 1   | 1    | `UTC`           |

`daily_revenue` FINAL（整数最小货币单位，每币种一行）：

| key                           | 毛收入 | 退款 | 失败 |
| ----------------------------- | ------ | ---- | ---- |
| `g-alpha/prod/2026-09-05/USD` | 125    | 0    | 0    |
| `g-alpha/prod/2026-09-05/EUR` | 200    | 0    | 0    |
| `g-alpha/prod/2026-09-08/USD` | 0      | 100  | 0    |

| #   | 场景                          | 期望（已批准）                           | 实际（本次运行）                                                                                                                               |
| --- | ----------------------------- | ---------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| A1  | 同 `event_id` 重复回放        | 用户只计一次；接入侧记录重复             | `2026-09-02` DAU = 2（u1 重放两次 + 一次心跳，仍是一个用户日）                                                                                 |
| A2  | 同账号同日在两个服            | 一个 DAU；服维只作为维度                 | `2026-09-02` DAU = 2（u1+u2，`server_id` 为 s1/s2）                                                                                            |
| A3  | UTC+8 游戏在 23:59 UTC 的事件 | 落到下一个业务日                         | `evt-a1` → `2026-09-02`，`g-alpha` 无 `2026-09-01` 行；`evt-a3` → `2026-09-03`                                                                 |
| A4  | 用户首个事件                  | 计入当日 `new_users`                     | `2026-09-02` 新增 2；`2026-09-03` 新增 1                                                                                                       |
| A5  | cohort 日之后第 5 天看 D7     | 报 `immature`；同日 D1 给真实值          | cohort `2026-09-02`：D1 `computed` users 2 retained 2 rate 1.0；D7 `immature`；`2026-09-03` 的 D1 是计算出的 0                                 |
| A6  | 订单重放 / 同 `order_id`      | 只计一次；毛收入不变                     | 重放后 `2026-09-05/USD` 毛收入 = 100（`ord-3` 之前）                                                                                           |
| A7  | 购买 3 天后退款               | 购买日毛收入不变；退款日净额减少         | `2026-09-05/USD` 退款 = 0；`2026-09-08/USD` 毛收入 0、退款 100（重放被忽略）                                                                   |
| A8  | 同日两种币种                  | 每币种一行；无合计                       | `2026-09-05` USD 125 与 EUR 200 两行；不存在合并行或合并 key                                                                                   |
| A9  | 接入停摆 2 小时               | 受影响日「无数据」而非 0；健康面显示滞后 | `2026-09-04` 完全没有 `daily_users` 行（读层即 `no_data`）；空 `user_id` 事件累加 `analytics:health:missing_user_id:g-alpha:prod` 且不抬高 DAU |
| A10 | 成熟后重述                    | 产生新版本行；旧值仍可见                 | `2026-09-05/USD` 由 100 重述为 125，版本严格更大；被取代的 100 行仍在历史中                                                                    |

版本与新鲜度证据：上述每条断言读的都是行自带的 `version` 列与业务日。版本以墙上时钟种子（`uint64(time.Now().Unix())`）并由 Redis INCR 推进，因此**具体数值每次运行不同**——契约只约束**顺序**（重述版本 > 被取代版本），这正是测试断言的内容。新鲜度即行的业务日：本样本对 `g-alpha/prod` 而言最新的一天是 `2026-09-08`。

## 4. 边界（诚实）

- **不是真实 ClickHouse 运行。** 仓库侧是记录型 `driver.Conn`；本验收证明的是「写了哪些行」与 FINAL 归约结果，不是 ClickHouse 引擎的合并行为。容器可用时由 `scripts/e2e/analytics.sh` 覆盖引擎路径。
- **A1 的前半（接入侧重复计数）不在本验收内**：重放 `event_id` 的 `409`/健康计数归 `cmd/ingest`，有独立测试。本验收证明的是聚合半边——重放无法抬高 DAU。
- **A9 的「健康面显示滞后」** 在本验收中以「缺少聚合行」表示（读层把缺失映射为 `no_data`）。面向运维的滞后告警是 `event_stream_stalled` / `event_volume_drop`（DATA-022），由管道监控套件覆盖。
- **生产数据对账仍需用户放行。** 本样本是合成的固定样本；与真实游戏脱敏数据流的比对需要 owner 提供输入，仍为开放项。
- **WAU/MAU 与 LTV** 不在 A1–A10 范围内，按独立条目跟踪。

---
title: 游戏数据分析系统
icon: chart-line
order: 1
category:
  - 分析系统
tag:
  - 分析
---

# 游戏数据分析系统文档

> 2026-10-29 产品边界与现状纠偏：内置共用核心运营指标，专业分析接外部系统；已有页面/模型/管道不代表指标已经形成可核对的完整链路。当前留存生产计算、数据源统一及聚合语义仍有缺口。[范围、代码证据与交付计划](./core-and-external)。以下指标分类是能力目录，不是全部已实现声明。

本节只保留与当前仓库内分析链路实现对应的说明：`cmd/ingest`、`cmd/analytics-worker`、`configs/analytics/*`、Redis、ClickHouse。

## 文档导航

### 核心概念

- [游戏指标全景图](./game-metrics-overview.md)

### 技术实施

### 快速落地

## 数据链路拓扑

三条链路各有分工。浏览器通过 Server 的 Analytics API 查询报表，Server 按端点读取 ClickHouse 或关系模型；浏览器不直连数据库。下图仅展示现有默认 Redis 路径，专业外部分析属于目标方案。

| 链路               | 数据来源                                           | 存储                                                                                     | 查询出口                                      | 适用场景                                   |
| ------------------ | -------------------------------------------------- | ---------------------------------------------------------------------------------------- | --------------------------------------------- | ------------------------------------------ |
| A：ClickHouse 管道 | 客户端/游戏服 → `cmd/ingest`（HMAC 签名上报）      | Redis Streams → `cmd/analytics-worker` → ClickHouse（events/payments 明细 + 3 张聚合表） | 数据仓库页（`/api/v1/analytics/warehouse/*`） | 玩家行为、DAU/在线、收入等大规模明细与聚合 |
| B：Server GORM     | Server 自身业务模型（玩家、支付、关卡等游戏库表）  | 各 game 库（`internal/model`）                                                           | 概览/留存/行为/支付/关卡页                    | 中低数据量、需与业务实体 join 的统计       |
| C：OTel bridge     | Server 进程内遥测事件（OTel 语义命名，点号事件名） | bridge XAdd → `analytics:events` → 同管道 A                                              | 同 A（事件归流后与 A 合并）                   | 服务端自动埋点，无需游戏侧改造             |

<div class="analytics-diagram">

![分析链路实际拓扑：独立 ingest、worker、Server 进程，进程内 bridge 与两类存储](/architecture/analytics-zh.svg)

</div>

[打开完整 SVG 架构图](/architecture/analytics-zh.svg) · [英文 SVG](/architecture/analytics-en.svg)

图中箭头表示写入或查询请求/响应，不是执行时间线。虚线为可选 bridge，交叉线无圆点不相连。Redis 和 ClickHouse 是数据服务，bridge 与 Analytics API 是 Server 进程内模块。仓库查询仍须经过 Server；GORM 与仓库不是同一个数据源。

## 当前链路与代码依据

| 关系                                | 实现依据与边界                                                                                                                                                                                                 |
| ----------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 生产方 → ingest → Redis             | `cmd/ingest/cmd/root.go` 的 `/api/ingest/events`、`/api/ingest/payments` 路由与验签；`internal/analytics/mq/redis_pub.go` 发布 JSON 到 Streams。HTTP 202 不等于 ClickHouse 已落盘。HMAC 密钥应留在受信生产端。 |
| Server bridge → Redis               | `internal/telemetry/analytics_bridge.go` 的进程内缓冲与批次发布，直接写 `analytics:events`，不经过 ingest HTTP。控制面遥测不能直接作为游戏 DAU。                                                               |
| worker ↔ Redis；worker → ClickHouse | `internal/analytics/worker/worker.go` 的消费组读取、pending 回收、重试/死信及明细/聚合批写。ACK 与批次持久化不构成原子事务，ARCH-011/012 仍开放。                                                              |
| 浏览器 → Server → 数据库            | `web/src/services/api/analytics.ts`、`internal/handler/routes.go`、`internal/api/analytics/warehouse.go` 及同目录关系报表实现。仓库端点读 ClickHouse；其他报表按各自实现读关系模型，不自动复用仓库事件。       |

上图不画出未接通的能力：MQ 工厂另有 Kafka/noop 发布选项（`internal/analytics/mq/factory.go`），当前 worker 消费 Redis，不能把 Kafka 画成同一条已接通链路。专业分析集成和核心指标链路参见 [范围与交付计划](./core-and-external)。

### 核心指标口径与事件契约（DATA-001 已批准 / DATA-002）

定义 D1–D9 已于 2026-12-14 经 owner 批准（[评审记录](../design/builtin-metrics-definitions-review.md)）。`internal/analytics/contract` 是 ingest、worker 与查询 API 共享的唯一代码契约源：

- **身份与作用域（D1）**：`user_id` 为账号级 Player ID，强制 `(game_id, env)` 作用域；角色/区服仅作维度。`user_id` 为空的事件不进入 DAU/在线 HLL，并累加 Redis 数据健康计数 `analytics:health:missing_user_id:<game>:<env>`。
- **显式事件映射（D2/D5）**：OTel 点号别名（`user.login` → `login`、`session.start` → `session_start`、`user.register` → `register`）在 ingest 与 worker 双侧归一。DAU 统计显式玩家事件白名单（`login`、`register`、`session_start`、`heartbeat`、`first_active`、`level_up`、`stage_complete`、`quest_start`、`quest_complete`、`item_gain`、`item_consume`、`activity_join`、`activity_reward`、`mail_claim`、`social_interact`）；系统事件（`server_heartbeat`、`config_sync`、`worker_flush` 等）绝不计入。在线统计 `heartbeat` / `session_start`（后溯 90s 心跳窗）。
- **首活跃日新增（D3）**：`new_users` 统计 `(game_id, env)` 内首个玩家事件落在当日的用户，而非 `Player` 行创建。worker 维护持久 Redis 首见水位线集合（`analytics:seen:<game>:<env>`），启动时从 `analytics.events` 引导，HLL 写失败重建时按 ClickHouse `min(event_time)` 同时修复日 HLL 与水位线集合。
- **业务时区（D4）**：日级聚合按业务当地日分桶，存储保持 UTC。通过 `ANALYTICS_BUSINESS_TIMEZONES`（JSON：`{"game/env":"Asia/Shanghai","game/*":"..."}`）与 `ANALYTICS_DEFAULT_TIMEZONE`（缺省 `UTC`）配置；`analytics.daily_users.timezone` 记录分桶时区（升级迁移 `scripts/clickhouse/013_daily_users_timezone.sql`，存量行默认 `'UTC'`）。
- **支付状态闭集（D7）**：`paid`（旧拼写 `success` 在 ingest 归一）、`refunded`、`failed`；未知状态在 ingest 拒绝 `400`。金额为整数最小单位（`amount_cents`）+ 强制币种；退款记入退款事件自身的业务日。
- **GORM 与 ClickHouse 统一读契约（D9）**：两套库**不自动同步**。Server REST 报表读关系镜像（`behavior_events`、`payments`）；仓库端点读 ClickHouse（`analytics.daily_users`、`analytics.minute_online`、`analytics.daily_revenue`）。每个 `OverviewResponse.sources[<group>]` 与 `Warehouse*Response.meta` 均声明 `source`、`authoritativeTable`、`authoritative`、`scope`、`timezone`、`approximation`（`exact`/`hll`）、`state`（`ok`/`no_data`/`unavailable`/`disabled`）与 `freshness`。启用 ClickHouse 时 overview `newUsers` 读权威 `analytics.daily_users`；未启用时回落 `players` CRUD 并显式标注 `authoritative: false` 与说明。空窗口仓库返回 `no_data` 而非伪造零值；跨 scope 查询参数由 `warehouseScope` 拒绝 `403`。

### 统一核心指标查询（DATA-006）

`GET /api/analytics/core-metrics` 以单一信封返回任一核心指标，Web、Mobile 与验收脚本读到同一组字段，不必关心数字来自关系库还是 ClickHouse。支持指标：`dau`、`new_users`（`analytics.daily_users`），`revenue`（`analytics.daily_revenue`，按币种），`online`（`analytics.minute_online`，HLL 近似），`retention`（`retention_cohorts`，逐窗口状态）。

- **信封**：`metric`、`window{from,to,timezone,granularity}`、`dimensions[]`、`denominator{kind,description}`、`source{source,authoritativeTable,authoritative,scope,timezone,approximation,state,freshness,note}`、`state`、`reason`、`points[]`。每个点自带 `state`（留存点为 `computed`/`immature`/`unavailable`）。
- **状态显式、绝不伪造零值**：`ok`（数字可信）、`no_data`（窗口内无聚合行——未采集或尚未刷盘）、`unavailable`（查询失败，`reason` 带错误）、`disabled`（未配置 `CLICKHOUSE_DSN`，查询直接跳过）。任何非 `ok` 状态下点集为空，看板无法把「无数据」误读为 0。这些「数据可得性」状态一律 HTTP 200；只有请求非法（400）与作用域越权（403）是非 2xx。
- **作用域**：目标作用域永远取自已授权请求上下文（`X-Game-ID`/`X-Env`）。请求参数可以重复它，但不一致即 `403`；完全没有作用域则 `400`——绝不降级成全库跨游戏聚合。
- **分母**：`dau`/`new_users` = `distinct_users`（按业务日；新增是首活跃日口径，绝非 `Player` 建档），`online` = 90 秒心跳窗内去重在线用户（HLL 近似，已申报），`retention` = `cohort_users`，`revenue` = `none`（金额合计，不是人均）。
- **币种**：营收点按 `(date, currency)` 取键，`revenue`/`refunds`/`net` 均为整数最小货币单位；多币种窗口按币种分列返回，信封 note 明确声明不做任何汇率折算、也没有跨币种合计。
- **新鲜度**：实际读到的最新桶（日级为业务日，在线为 RFC3339 分钟，留存为 cohort 起始日），管道停摆会表现为数据陈旧，而不是一条看起来健康的平线。

### 控制台披露契约（DATA-007）

Web 控制台的每个分析页共用同一条披露条（`web/src/pages/Analytics/queryContext.tsx` 的 `AnalyticsContextBar`），背后是同一套状态词表（`metricState.ts`：`ok` / `no_data` / `unavailable` / `disabled` / `unknown`）。披露条按固定顺序给出：作用域（范围）、业务日区间、业务时区（D4）、单位、指标状态、数据截至、最近回算、旧版数据标记，以及一个「口径说明」悬浮框，内容为后端 `source` / `table` / `approximation` / `scope` 技术标识。

- **只渲染响应真正披露的字段**：响应没给的字段就不出现——披露条绝不把缺失时区补成 `UTC`、也不把缺失状态补成 `ok`，否则两个口径不同的数字会被看成可比。`provenanceLines` 对 `authoritative: false` 显式输出，而不是悄悄省略这个不利标记。
- **缺测不等于 0**：`hasAuthoritativeNumber` 只对 `ok` 返回真。`no_data` / `unavailable` / `disabled` 一律渲染标签而非数字，仓库页还在图上加一条「该指标当前无可用数据（不是 0）」提示，而不是画一条空轴让人读成「全为 0」。
- **留存列由数据决定**：`retentionModel.buildRetentionTable` 以 `windowStates` 建列，持久化了 D1/D30（没有 D7）就只渲染两列，不会整体错位。单元格分类为 `computed` / `immature` / `unavailable` / `missing`；`computed` 的 0 渲染为 `0.00%` 并导出为 `0`，未成熟窗口导出为空单元格。旧版行（无 `windowStates`）回退到「仅已算窗口」数组并映射到 `[1,7,30]`，同时亮出旧版数据标记。
- **仓库页逐指标披露来源**：每张图各自带 meta（状态 / 时区 / 新鲜度 / 近似），一个指标失败不会把邻近的健康指标标错。
- **支付与留存现在也声明来源**：`PaymentsResponse.sources.payments` 与 `RetentionResponse.sources.retention`（`internal/api/analytics/source_meta.go` 的 `relationalMeta`）输出 `source`、`authoritativeTable`、`authoritative`、`scope`、`timezone`、`approximation`、`state`，于是这两页也能给出时区，并把「窗口为空」（`no_data`）与「真零」区分开。
- **实时大屏把流状态映射到同一词表**：`connected` → `ok`，`stale` → `no_data`（连接仍在但没有新帧），`error` → `unavailable`，`connecting` → 不声明状态；`lastMessageAt` 作为数据截至，服务端的 `windowSeconds` 与逐指标定义串进入口径说明。
- **测试**：`queryContext.test.tsx`、`retentionModel.test.ts`、`metricState.test.ts`、留存/仓库/概览/支付页面套件与 `Realtime/__tests__/contextBar.test.tsx` 锁定标签、顺序与「缺失字段保持缺失」这条规则。

### Cohort 商业化与任务漏斗（DATA-035 / DATA-036 / DATA-038）

三项域指标直接复用 DATA-001–008 链路，不另造口径：

- **按注册 cohort 计算首充转化（DATA-035）**：`GET /api/analytics/payments/first-purchase-cohorts`（`internal/api/analytics/cohort_revenue.go`）把每个用户的首活跃业务日（基于 `analytics.events` 的 D2 白名单，绝非 `Player` 建档）与保留期 `analytics.payments` 内最早的去重后 `paid` 订单（`success` 归一；`failed` 不算）关联。观察窗 `N` 为 `[D 00:00 本地, D+N 00:00 本地)` 共 `N` 个业务日；在 `cohortStart + (N + 3) 天` 本地 00:00 之前为 `immature` 且 rate 为 null；超出事件流覆盖业务日则为 `unavailable`。每个转化用户都列出（`orderId`、`firstPaidAt`、`amountCents`、`currency`、`refunded`），可直接与支付明细对账。
- **按 cohort 与币种提供实际 LTV（DATA-036）**：`GET /api/analytics/payments/ltv-cohorts` 复用同一 cohort 与窗口模型，输出 `grossCents`、`refundsCents`（记在退款日）、有符号 `netCents`（退款大于毛收入时不截断为 0）、`payers`，以及按 cohort 分母计算的 `grossLtvCents` / `refundLtvCents` / `netLtvCents`。每币种一行，不加总，不做预测。
- **任务完成漏斗（DATA-038）**：`POST` / `GET /api/analytics/behavior/funnel` 支持 `preset=quest`（`quest_start` → `quest_progress` → `quest_complete`，按 `(user, quest_id)` 分组）及可选 `entityProp`、`windowMinutes`。窗口内零观测事件的步骤标为 `missing`（列入 `missingSteps[]`），其下游转化率标为 `unavailable` 且比率为 `null`——绝不伪造 0% 转化率或 0% 流失率。缺实体属性的事件计入 `unattributedEvents`，`entities[]` 给出每个任务的领取/完成人数。`quest_progress` 已纳入 D2 玩家事件白名单。
- **控制台**：行为页漏斗卡片新增「任务漏斗」预设，带缺失步骤标记、「按任务拆分」表与未归因告警；支付页新增 `CohortMonetizationCard`，并列展示两张 cohort 表与双 sheet CSV 导出。证据：[DATA-035/036](./acceptance/data035-036.md)、[DATA-038](./acceptance/data038.md)。

### 批次校验与重试语义

- ingest 对整批先校验后发布（DATA-016）：任一条目非法返回 `400` 并携带 `details.index`，全批入队数为 0。
- 发布中途失败返回 `500 queue_write_failed`，`details.enqueued` / `details.failed_index` / `details.total` 显式披露已入队前缀（DATA-017），不再是裸的批次级错误。
- 重试契约：以相同内容整批重发。生产方未携带 `event_id` 的事件由 worker 按载荷指纹派生确定性 UUIDv5（`internal/analytics/worker/worker_insert.go` 的 `deriveEventID`），重复提交与 worker 重投收敛到同一 ClickHouse 自然键，不再产生随机新 id；生产方提供的合法 UUID `event_id` 原样沿用。
- 金额精度（DATA-018）：`amount_cents` 只接受 uint64 值域内的正整数。ingest 以 `UseNumber` 解码并逐位解析——分值小数、负数与超范围值拒绝 `400` 并携带条目位置；worker 同样逐位解析，坏行带原因进死信，不再经 float64 截断。

### 补充指标：

- 重试保留（DATA-019）：失败消息重投回源流时不带任何自有保留上限——源流裁剪（如 `ANALYTICS_REDIS_MAXLEN`）由发布方配置掌控。重试副本不再会在积压超过旧 1000 条上限时驱逐未读条目；重试总量由 `retry_count` 收敛（超过 `maxPendingRetries` 进死信）。
- 聚合恢复（DATA-020）：每个触碰的分钟/日在 Redis 中留有持久化刷新标记（`ANALYTICS_AGG_DIRTY_SET`），因此原始事件 ACK 后、聚合行落库前杀进程，重启后仍有刷新义务。HLL 尽力写入失败时另置重建标记（`ANALYTICS_AGG_REBUILD_SET`），下次刷新从持久化的 `analytics.events` 行重建该 HLL（HLL 并集幂等）。重建失败保留标记且不写入虚假的零；HLL 正常写入不触发重建查询。
- 支付 ACK 后日营收可重算（DATA-021）：每轮支付刷新在一个原子 Lua 脚本内推进 Redis 的持久化累计进度哈希（`ANALYTICS_REV_PROGRESS_SET`，每个 日/game/env 一组 `<revKey>:rev/:ref/:fail` 字段外加 `:ver` 版本），并同时写入每消息 seen 标记（`SET NX`，7 天 TTL）——全部发生在消息 ACK 之前。
  因此在支付 Send+XACK 之后、`daily_revenue` 落库之前杀进程，Redis 中仍留有欠账的累计总值与脏标记（`ANALYTICS_AGG_DIRTY_SET` 的 `r:` 前缀成员）；
  重启后的 worker 在启动时恢复该总值，下一轮刷新写入绝对累计行，版本取严格单调的 Redis INCR（首次推进时以墙钟+1 做种子，压过遗留的墙钟版本行），ReplacingMergeTree FINAL 由此吞掉重放——Send 与标记清除之间崩溃后的重放刷新重写同一总值，绝不在其上再叠加一次增量； 重启后新到的支付并入已恢复的总值。
  推进失败时源消息保持 pending 走回收，seen 标记去重保证已推进的消息不进重试累计。 边界：支付状态闭集与订单去重已落地（见上方 DATA-004）；
  推进失败后的重投会重写支付明细行（`analytics.payments` 内可见的重复由查询/汇总层订单去重吸收）；
  累计总值闲置 180 天过期、seen 标记 7 天过期（刻意远大于 5 分钟回收闲置），因此比标记 TTL 更老的重投理论上可能二次推进——该 TTL 正是 Redis 增长的边界； 进度哈希字段丢失而标记残留的损坏态不按零恢复，保持惰性并告警。
- 订单去重、退款日记账与跨 flush 累计（DATA-004，D7/A6/A7）：`commitRevenueScript` 在推进累计值的同一 Lua 脚本内按 `(game_id, env, order_id, 归一状态)` 原子去重（Redis `analytics:rev:orders:<game>:<env>`，180 天 TTL）——换 nonce 重发或超过 7 天消息标记 TTL 后重投的 `paid` 订单只计一次流水；同一 `order_id` 后续的 `refunded` 记录记入退款事件自身的业务日（v1 不回溯改写购买日 gross，净额 = gross − refunds）。同日跨 flush 支付在持久累计哈希上继续累加且版本严格递增，`ReplacingMergeTree FINAL` 保留 `100 + 25 = 125` 而非最后一批的 `25`。升级迁移 `scripts/clickhouse/014_daily_revenue_order_dedup.sql` 按同一 `(order_id, 归一状态)` 规则从 `analytics.payments` 重建 `daily_revenue`（已接入 `scripts/e2e/analytics.sh`）。关系库 `PaymentsModel` 聚合同时接受规范 `paid` 与旧 `success`（`PaymentTransaction.TransactionID` 保持库级唯一）。
- 币种维度端到端贯通（DATA-004）：不同币种的原始金额绝不互相相加——币种从 wire 载荷到 ClickHouse 行、Redis 进度哈希、API 披露面全程是营收聚合键的一部分。全程不做任何汇率折算：多币种窗口只暴露分币种拆分并扣发合计数，绝不发明一个合并数。
- - 管道 A（worker）：支付行的 `currency` 进入聚合 revKey（`day|game|env|currency`，4 段），`analytics.daily_revenue` 行按 `(d, game_id, env, currency)` 成行（schema 见 `configs/clickhouse/initdb/010_analytics.sql`）；币种列不是字符串的载荷进死信，不会静默落入未申报桶。
- - 升级迁移：`scripts/clickhouse/012_daily_revenue_currency.sql` 从 `analytics.payments` 明细（保留原始币种）按币种重建 `daily_revenue`；明细保留期之外的天会丢失旧合并行（已接受：旧数字本就是跨币种相加，不可用）。执行时须先停 worker。
- - 恢复升级窗口：遗留 3 段 revKey（币种维度之前的累计值，构造上就是跨币种和）在重启时被丢弃——脏标记与进度字段一并删除，而不是恢复一个新行布局无法表示的总值；未 ACK 的支付会重投并在各自币种键下重新推进。
- - 管道 B（关系库）：`PaymentsModel.AggregateRevenue`/`DailyRevenue`/`PayerDays` 按 `currency` 分组；全局付费用户数取窗口级 `COUNT(DISTINCT user_id)`（双币种付费用户只算一人），分币种付费人头在各自币种内去重。
- - API 披露：overview 指标与 `payments/summary` 携带 `currencyState`（`none`/`single`/`mixed`）、`currency`（single 时的币种代码）与 `revenueByCurrency`；`mixed` 时合计营收与人均值（`arpu`/`arppu`）一并扣发（wire 上为 0，UI 显示 `-`），分币种拆分是唯一有效的营收视图；营收趋势点与汇总桶按 `(date, currency)` 成行。
- - Web 控制台：overview 收入 KPI 在 mixed 窗口显示 `-` 并列出分币种明细（sparkline 扣发——混合币种点画成一条线毫无意义），支付页 mixed 标签展示拆分明细、新增币种列、表格按 `(日期, 币种)` 取键且不再把行收入求和成总数，数据仓库收入图按币种分列成多条序列（`type` 拆分，未申报币种显示 `-`）。
- Cohort 留存生产链（DATA-005，D6/D8）：`internal/analytics/retention` 以首活跃业务日计算 cohort，并按 `(game_id, env, server_id, cohort-day)` 落库。
  - - 计算任务：`retention.NewRunner` 由 Server 进程在管道监控旁启动（`cmd/server/retention_runner.go`）——启动跑一次，之后按 `ANALYTICS_RETENTION_INTERVAL`（缺省 `24h`）回算最近 `ANALYTICS_RETENTION_LOOKBACK_DAYS`（缺省 `45` 天，即 D30 加 T+3 成熟期再留余量）。`POST /api/analytics/retention/recompute` 可按需跑同一趟，未配置分析仓库时返回 `503`（不伪造空成功）；部分作用域失败时返回 `{scopes, persisted, failed, error}`，让半途失败可见而非静默。
  - - 样本来源：`internal/api/analytics/retention_source.go` 先枚举窗口内产生过白名单玩家事件的 `(game, env)` 作用域，再只读取同一 D2 白名单内的事件 `(user_id, event_time)`（系统事件绝不产生 cohort），并丢弃空 `user_id` 行。覆盖上界 `CoveredTo` 取实际读到的最后一条事件时间，因此管道停摆之后的观察日返回 `unavailable`，而不是伪造 0%。
  - - 逐窗口状态落库（迁移 `0071`：`retention_cohorts.window_states` / `timezone` / `computed_at`）：每条记录 `window`、`state`（`computed`/`immature`/`unavailable`）、`users`、`retained`，且仅 computed 才带 rate。旧 `retention` `[]float64` 列保留为「仅 computed」投影供旧读者使用；`GET /analytics/retention` 现返回 `windowStates`、`timezone`、`computedAt`，任何客户端都不会把「尚未成熟」渲染成 0%。所有窗口都未成熟的 cohort 暂不落库，等有窗口成熟后再写；部分成熟的 cohort 记录待定窗口且不带 rate。
  - - 业务时区：cohort 日按作用域业务时区切桶，与 ingest worker 共用同一份 `ANALYTICS_BUSINESS_TIMEZONES` / `ANALYTICS_BUSINESS_TIMEZONE` 配置（`contract.ScopeLocation`），保证定时聚合与 cohort 的日界线一致。边界：`analytics.events` 没有 `server_id` 列，生产回算按 `(game, env)` 粒度（机制本身仍支持带区服维度的样本源）。
- - 边界：支付状态语义未变（退款/失败口径归 DATA-004 后续切片）；维度拆解（`byChannel`/`byCountry`/…）与商品趋势属独立 DATA 项，本切片不做币种拆分；`analytics.payments` 明细行保留原始币种代码，除非空字符串外不做校验。
- 管道告警恢复（DATA-022）：`event_stream_stalled` / `event_volume_drop` 告警只在正向证据下关闭——本轮实际读到的该作用域数据行满足恢复规则。作用域从发现窗口消失（完全静默恰是告警中的断流本身）、查询失败或只读到部分结果都按未知处理并保持告警（`events_query_failed` 单独标记未知轮次）。近期速率与基线速率各除以自己的窗口长度，非默认窗口组合不会使比较失真。
- 消费组初始化（DATA-023）：新建组从 `WORKER_GROUP_START` 声明的位点起步——默认 `0`，晚于首批入站启动的 worker 会消费保留积压；`$` 表示只消费新消息。既有组启动时绝不复复位：Redis 原生位点即消费位置，跨重启保持，旧应用 checkpoint 不会回放已 ACK 数据。持久化 checkpoint 只在两类场景生效：组不存在时以其建组（Redis 丢组后的续传恢复），或显式 `WORKER_GROUP_RESET=true` 运维复位。建组失败必须记录日志，不再静默吞掉；与其他 worker 的 `BUSYGROUP` 竞态保持对方游标。
- 行为分析全窗口聚合（DATA-024）：摘要、热图、采用明细、漏斗、路径及关卡/剧集/地图报表通过逐页翻读全部匹配事件覆盖完整查询窗口——以模型返回的权威 `count` 判定单类型何时读完（请求页大小会被 `ListEvents` 重新归一）。超过聚合上限（`maxWindowEvents`，50000 条）的窗口返回有界样本并在响应 `sample` 对象中披露（`totalEvents`/`scannedEvents`/`sampled`/`coverage`），部分读取绝不冒充完整结果；分页事件端点保留自身页大小契约。
- 实时指标来源（DATA-025）：`onlineUsers` 统计 15 分钟实时窗口内出现 `heartbeat`、`session_start` 或 OTel 点号别名 `session.start` 事件的去重用户数；`activeSessions` 统计同窗口内 `session_start`/`session.start` 事件数。业务事件（`login`、`purchase` 等）只计入吞吐（`eventsPerMinute`，全部行为事件 / 15 分钟），不再虚增在线与会话数。`/analytics/realtime` 响应新增 `source` 对象披露每项指标的来源与窗口长度，实时在线曲线使用同一活性事件集合。边界：系统无玩家会话/心跳表，「在线」仅是由分析事件推导的活性代理，并非实时 socket 连接数；窗口内无活性事件的用户按此口径视为不在线，即使连接仍存活。

### 补充指标：

- 实时趋势分桶（DATA-026）：`/analytics/realtime/series` 用一次有界查询（`maxRealtimeBucketRows`，100000）读取整个请求窗口，在 Go 中完成分桶；数据库往返次数与桶数解耦（旧实现每桶两次查询，在最长支持窗口下可达 2880 次）。所有桶都会返回（包括空桶），恰好落在桶边界的事件只计入一个桶。超过行数上限时会通过响应 `sample` 对象披露（`scannedEvents`/`sampled`/`coverage`），绝不把截断读取冒充完整窗口。
- 大盘 WAU 与留存读链（DATA-027）：`/analytics/overview` 返回真实的滚动 `wau`（与 DAU/MAU 同口径的去重用户数、7 天窗口）和 `retentionD1/D7/D30`——由行为事件的去重（日，用户）活跃对计算，因为留存 cohort 表没有任何生产写入方，行为事件是唯一来源。cohort 日只在 day+N 完整落幕后计入（date-only 的 end 覆盖整天；"now" 结束只产出完整落幕的回访日），数值为成熟 cohort 日的池化 留存用户/总体用户。
  每个指标带 `status`（`ok` | `pending` | `no_source`）、`cohorts`（池化的成熟 cohort 日数）、`sampled`（活跃对扫描触及 `maxRetentionPairRows` 行上限被截断）与 `value`（仅 `ok` 时非空；0 是真实零值）。
  Web 端仅对 `ok` 映射数值——真实零值显示 0%，`pending` 显示「待成熟」，`no_source` 保留 `-` 占位； Mobile 经分析门面读取同一份状态载荷。
  边界：留存是活跃对近似口径，DATA-001 指标口径决策前不等同 cohort 表定义。
- 接入观测窗口的在线峰值（DATA-028）：`/analytics/overview` 返回 `peakOnline`——按日取实时屏同一条在线序列的区间最大值（每桶活性事件去重用户数，半开分桶使边界事件恰好落一桶）。
  日期按关系型大盘趋势同款的声明 UTC 日界（`DATE(occurred_at)`）切分，`meta` 对象披露 `timezone`、`granularitySeconds`（1 分钟桶）、`sampled`（行扫描触及 `maxPeakOnlineRows` 被截断）、`totalDays`/`coveredDays` 与 `coveredFrom`/`coveredTo`。
  一天只要有任意事件行即算被观测：有行但无活性事件的日子峰值是真实零值，无行的日子属于缺测——从 `points` 排除并以 `coveredDays < totalDays` 显现，绝不画成 0。
  Web 大盘只绘制真实峰值点（旧映射把日活数据挂在峰值在线标签下），并在曲线卡下方渲染时区/粒度/覆盖行。 边界：尚无业务时区配置，日界为声明 UTC； 边界日的日内部分覆盖不追踪。
- 分析门面查询参数语义（DATA-029）：`/analytics/facade/query` 按域声明其实际消费的参数（`internal/api/analytics/facade.go` 的 `facadeDomainSpecs`），契约之外的入参返回字段级诊断（422，`details` 以出错字段为键）而非静默忽略。
  指标词汇即域响应的顶层键，`metrics` 将载荷裁剪到该子集（缺省/为空返回完整规范形态）；
  域未声明的筛选键（`cohort` 仅 retention、`days` 仅 warehouse）给出诊断；
  `timeRange` 对日期窗域映射为 `startDate`/`endDate`，对 invocations 映射为小时回看（超 30 天封顶到上限，不再静默回落 24h 默认），对固定窗口域拒绝（realtime 自持 15 分钟活性窗口、warehouse 由 `filter.days` 决定窗口）。 Web 与 Mobile 客户端测试覆盖不同窗口产生不同请求/结果。 边界：跨域指标口径统一（窗口、维度、分母、来源新鲜度）仍归 DATA-006。
- 门面摘要分域时间预算（DATA-030）：`/analytics/facade/summary` 给每个域的等待设置独立时间预算（`facadeDomainBudget`，5 秒，从调用方 context 派生）：阻塞超预算的域以可识别的 `timeout` 卡片状态返回并携带预算错误，其余域仍及时返回；调用方取消立即释放所有未完成域的等待（被弃域以 caller-context 错误报告为 unavailable，绝不静默丢失）；同时在飞域摘要由 worker 池封顶（`facadeSummaryConcurrency`，4）。Mobile 大盘显式渲染超时 chip 与错误文本。
- 入站链路验收（DATA-031）：`scripts/e2e/analytics.sh` 以测试 HMAC 凭据经真实 `cmd/ingest` 入口发布固定样本——正常批次、同内容重复提交、非法批次（DATA-016：`400` + `details.index`，零入队）、header 与 `game_id` 不一致、`amount_cents` 分值小数拒绝（DATA-018）、nonce 重放（429）——并核对下游 ClickHouse 形态：原始行收敛到派生 event-id 自然键、支付金额全程无损、`minute_online` 覆盖互异的已落幕分钟、`daily_revenue` 按精确分值聚合。保留直写 Redis XADD 的 worker 测试，用于把 worker 行为与 ingest 隔离验证。
- 会话时长分布（DATA-037）：`/analytics/warehouse/sessions` 返回已落幕会话的时长分布，只读 ClickHouse 管道 A（桥接 `session_end`/`session.end` 事件；关系型 BehaviorEvent 表属另一条管道，不喂本端点）。
  输入契约：结束事件必须同时携带非空 `session_id` 与数值型 `duration_ms` 属性才计入（`JSONHas` 预过滤；字符串/NaN/Inf/负值落入 `invalidDurations`，绝不进分布）。 策略：同一会话以最新结束事件为准（重复投递或重复关闭收敛为一个会话）；
  时长绝不插补——窗口内有开始但无有效结束的会话以 `unresolved` 披露，不假设时长，重复心跳驱动的开始不虚增任何计数。 会话按结束时间归属，跨日会话（前一日开始、窗口内结束）恰好计一次。
  响应物化 11 个固定半开桶（`0-30s` … `12-24h`、`24h+`）、按量排序的结束原因计数与最近秩 `avg`/`p50`/`p95`（毫秒）；
  原始扫描有界（`maxWarehouseSessionRows`，50000），触及上限即把响应标记 `sampled`，绝不把截断读取冒充完整。
  E2E 脚本植入下划线拼写与点号拼写（跨日）各一个结束样本，证明端点的谓词族（`event IN (...)` + `JSONHas`）在真实引擎上可执行。 边界：心跳永不延长会话时长； 查询时点仍未结束的会话保持 unresolved； 跨管道来源统一仍归 DATA-002。
- 发布器工厂快速失败（DATA-043）：`REDIS_URL` 无法解析时 `mq.NewFromEnv` 拒绝构造（`mq.NewRedis` 返回初始化错误，不再静默降级为 noop 发布器），ingest 入口在打开监听前以非零码退出——配置错误的地址不可能一边应答「采集成功」一边丢弃全部事件。空写入模式仅能通过显式 `ANALYTICS_MQ_TYPE=noop` 选择。
- 结果流迭代错误被尊重（DATA-044）：所有逐行读取 ClickHouse 的仓库读端（DAU、在线、营收、会话时长分布）与管道监控的作用域查询在迭代结束后检查驱动 `Err()`——流在首行前或中途断掉即以仓库查询失败上报（经仓库错误映射为 HTTP 500），绝不把截断的点列表冒充成功载荷；完整读取与空读取保持原形态。
- 监听失败终止 ingest 进程（DATA-045）：启动即端口被占或运行中监听器异常退出，都会作为进程退出错误上抛（经 CLI 错误路径非零退出），而非仅记日志后继续「运行」却零服务；可用端口收到 SIGTERM 仍走优雅关闭。
- 事件与支付批次独立推进刷新（DATA-050）：worker 的唯一刷新路径（周期与最终共用）对两条流各自尝试、各自报告失败（`errors.Join`）——事件 Send 失败不再牵连支付。事件持续失败期间，支付照常落仓 ClickHouse、延迟 ref 照常 ACK、营收聚合入账、checkpoint 前进；失败的事件批次被丢弃、消息保留 pending 走回收路径（ARCH-011 语义按流生效）。边界：事件永久失败时事件行仍不落库、消息循环回收重投（由 DATA-047 pending-ack 读数呈现）；返回的是联合错误，单行日志的调用方两条原因都可见。

### 补充指标：

- 重投与重新入队保持稳定去重身份（DATA-051）：无生产方 `event_id` 的事件由 worker 派生的 UUIDv5 只取身份字段指纹（game/env/原始 ts/event/user/session/event id/规范化 props——`internal/analytics/worker/worker_insert.go:54-66`）——重试记账被有意排除在指纹之外。
  重投路径会改写线上载荷（`retry_count` 回写、JSON 按排序键重 marshal），但所有重投形态都收敛到同一事件 ID：原始字节的裸重投（Send 成功而 ACK 失败、或重启后的 PEL 回收）与字节串已不同的重投副本。
  验证方式是驱动真实重投分支——强制 Append 失败令 `processMessage` 走 requeue，测试从流中取回改写后的字节并重新处理（`internal/analytics/worker/data051_stable_dedup_across_requeue_test.go`）。 边界：生产方提供的合法 UUID 原样沿用； 不同逻辑事件仍派生不同 ID（折叠不等于合并）； 支付去重仍是 `order_id` 读取口径（DATA-004/056）。
- 幂等的重投与死信转移（DATA-052）：把消息转移到重投副本或死信流是单个原子 Lua 脚本——XADD 目标流、SET 完成标记、XACK 源消息——目标写入与源 ACK 不可再分裂。脚本运行时错误在 XACK 之前中止，消息保留 pending 由回收干净重试；客户端超时结果未知后的重放、或多 worker 并发转移会看到标记而只补 ACK，绝不复制重投副本或死信（旧实现 XADD 成功而 XACK 失败时，同一源消息被记两条死信、重投消息可能积累重复副本）。标记 TTL（24h）只为约束键增长——标记存在时源消息已被同一脚本 ACK。边界：末尾 XACK 运行在 pcall 下（消费组缺失即无 PEL，没有可丢的东西）；目标写永久失败时源消息循环回收（由 DATA-047 读数呈现）。
- 刷新失败保留重试行而非丢弃（DATA-053）：定时批次 Send 失败时，失败行与其线上载荷一起保留在内存中，不再丢弃批次与延迟 ACK 引用——下一轮刷新从载荷重派生行并重试 Send，短时仓库故障无需绕行回收路径即可恢复，且每次失败都可观察（每轮失败一条 WARN 携带尝试次数），而非消息带着零重试计数静默循环 pending。
  刷新失败满 maxPendingRetries（3）轮的记录经幂等死信转移（DATA-052）隔离，源消息被 ACK、回收循环终止；held 载荷再也解不出行的立即死信隔离（retry_decode_failed，属永久坏记录）；
  经 requeue/死信路径离开管道的消息会丢弃其 held 副本——流上的重投副本取代它，同一记录不会写两次。 即便回收竞态使同一消息的两份 ref 落进同一次 Send，支付的营收增量也只入账一次。
  边界：held 行在内存中——成功 Send 之前崩溃不丢数据，因为消息保持 pending、重启后回收会重投； 取代检查按源消息 id 进行，同一消息的 held 行与重投新行不会双双落库。
- 原始行与聚合使用同一个事件时间契约（DATA-054）：明细写仓（`normalizeTimestamp`）与聚合触桶（`touchAgg`）改走同一个共享解析器（`parseEventTime`），接受带任意时区偏移的 RFC3339（业务时区生产方，归一为 UTC）、ClickHouse datetime 布局与 unix epoch 秒/毫秒。
  此前聚合侧只认 RFC3339 并回退 `time.Now()`，epoch 或旧事件会写出正确历史原始行、同时把 DAU/在线桶甩进处理时刻的日/分钟桶——该桶随每次重放漂移。
  无效时间的显式处置：空或解不出的 `ts` 两条路径都不触达——原始行透传原值（ClickHouse Append 报错、消息重试进死信），聚合跳过该事件，桶成员不可能没有底层原始行（从原始行重建的不变量保持）。
  边界：ClickHouse Go 驱动按客户端 location 解析 Append 的 DateTime 字符串——生产 worker 跑在 TZ=UTC 容器里，存储墙钟即 UTC； 开发者本机带本地时区时，DATA-054 钻机把进程钉到 UTC 以复现生产姿态。
- 关卡完成率对跨窗完成显式归属（DATA-058）：`/analytics/levels` 以稳定尝试标识配对开始与完成——生产方提供 `attemptId`/`attempt_id` 时按整窗尝试集合做顺序无关配对——并对完全相同的重复上报（同事件类型/用户/关卡/时间戳/props，即客户端重试形态）去重，重复上报不再计为第二次尝试。
  窗口无法支撑完成率时显式披露而非旧 `completions / max(attempts, 1)` 分母：`completionRate` 为 `null` 且 `completionRateStatus = "cross_window"`——关卡在窗口内零次尝试（仅有完成：尝试前一天开始或异步到达）时，或计数模式下完成数超过尝试数时； `unmatchedCompletions` 携带显式跨窗归属计数。 完成率不再出现超过 100%。
  边界：生产方未提供尝试标识的关卡回落计数模式语义（完成/尝试，封顶 100% 并跨窗披露）——身份配对只对携带 attempt id 的事件生效；
  原始 `attempts`/`completions` 保持去重后事件计数用于披露。web 关卡页对不可用胜率渲染 `-`，且不进入 CSV/漏斗聚合。
- 付费指标在活跃分母不可用时显式降级（DATA-057）：`/analytics/payments` 区分四种分母状态——`activeSource` 为 `ok`（有可用样本，`activeUsers` 携带样本量）、`no_active`（窗口内零活跃）、`query_failed`（活跃查询出错）或 `source_unconfigured`（未配置行为源）。
  `arpu` 与 `conversionRate`（付费率）在 `activeSource != "ok"` 时为 `null`； `revenue`、`payingUsers`、`arppu` 在任何状态下都可核验。
  此前任何分母缺失都会静默回退为付费人数，把这类窗口伪造出 100% 付费率与 ARPU==ARPPU。
  边界：wire 形态变更——`arpu`/`conversionRate` 现为可空；web 控制台今日不消费该端点（读的是 `/analytics/payments/summary`）；overview 端点在行为查询出错时本就整体报错而非伪造。
- 周/月付费人数按实际窗口去重（DATA-056）：`paymentsSummary` 在 `groupBy=week|month` 时不再把每日 `COUNT(DISTINCT user_id)` 相加——同一玩家在同一 ISO 周/月内多日付费会被重复计数。相同作用域的 `PaymentsModel.PayerDays` 返回去重后的「日+用户」对，`summarizePaymentsWithPayerDays` 按桶键（`YYYY-Www` / `YYYY-MM`）对身份去重，收入与订单数仍由日行累加。日行中没有对应桶的付费对会被跳过，不生成幽灵桶或幽灵付费人数；`day` 分组保持原语义。边界：付费身份即 `user_id`，沿用既有 distinct-user 契约；以不同 id 付费的用户仍算两个付费人。
- 检查点按消费组隔离（DATA-055）：持久化检查点键纳入消费组（`<prefix>:<group>:<stream>`），共享同一 stream 的两个组各自持有独立高水位，不再被较旧进度覆盖（旧行为：慢组的迟到落库回拨共享键，重启后快组从慢组位置恢复）。迁移规则：旧无分组键（`<prefix>:<stream>`）仅作为 adoptCheckpoint 单调地板被只读采纳一次，永不回写——建组与 WORKER_GROUP_RESET 只读新键，升级后新增的第二个组不会继承他组进度而静默跳过自己的积压；新组按声明起点起读。边界：升级前遭遇 Redis 丢失后重建的组回落到声明起点——重放由 ClickHouse 自然键去重契约吸收（event_id / order_id）。
- 调用统计延迟计算公布确定口径与资源上限（DATA-049）：`/analytics/invocations/summary` 经 `latency` 对象公布口径——p95 以整数近秩（`ceil(0.95*n)`，1-based）取自有记录的时长样本，小样本不再偏低（旧 `int(n*0.95)-1` 对 2 条样本会把最小值当 p95）； 无 `duration_ms` 的行计入 `missingDuration`，绝不插补；
  扫描封顶最新 50000 行（`timestamp DESC, id DESC` 确定序），高负载下内存与查询时间恒定——触顶读数以 `sampled`/`coverage` 披露，avg/p95 恒等于被扫描子集。
  趋势端点同样封顶扫描最新 10000 行（旧实现按最旧优先排序，高负载下图表静默冻结在过期前缀），并返回 `sample` 对象（`totalEvents`/`scannedEvents`/`sampled`/`coverage`）。
  边界：触上限时 summary 描述的是最新切片而非全窗口；facade 整结构透传同含披露对象； `hours` 越界仍回落 24h 默认。
- 发布端按消费进度保留 Redis 源流（DATA-048）：Redis 发布器的 XADD 不再携带 `MaxLen`——盲目按头部计数淘汰会连消费组尚未派发的条目一起丢掉。
  发布先入流，仅在流长超过 `ANALYTICS_REDIS_MAXLEN` 上限时以 `XTRIM MINID` 裁到安全边界：所有消费组中最慢组的「仍需要的最老条目」（有 PEL 时为最老已派发未 ACK 条目，无 PEL 时为 last-delivered 之后），因此只有每个组都已派发且已 ACK 的条目会被移除。worker 停机且积压超上限时全部留存，恢复后未派发与未 ACK 的事件均可重放；
  `ANALYTICS_REDIS_MAXLEN_APPROX` 改为选择 MINID 裁剪的近似策略。
  边界：组进度读数失败时不裁剪——积压排空前留存可能持续高于上限（由 DATA-047 读数呈现）；
  越限期间每次发布多付一次 XLEN 与组/PEL 进度读数；worker 重试重投（DATA-019）只入流不裁剪，已消费前缀由下一次发布端发布清理； 死信流保留自身固定上限。
- 主队列积压按消费组进度计算（DATA-047）：ingest 积压采样与管道监控分开报告三项读数——留存物理长度（XLEN）、未派发 lag、已派发未 ACK 数（按 worker 组 `WORKER_GROUP`，默认 `analytics-worker` 的进度）——不再把 XLEN 冒充积压； 同一流全部消费并 ACK 后积压回落为零，即使物理长度不变。
  Redis 无法提供的读数显示为未知（ingest healthz `backlog` 对象与告警 details 中为 `null`），绝不伪造零：Kafka 发布器不再返回固定 0（无 AdminClient 即无读数）； Redis < 7 缺 lag 字段时未派发按未知、已派发未 ACK 仍有效；
  消费组不存在时全部留存按未派发计（worker 首次启动建组从流头开始，DATA-023）； 只有完整健康的进度读数才能解除 `mq_backlog` 告警（DATA-022）。
  边界：healthz 旧字段 `events_pending`/`payments_pending` 语义改为未派发+未 ACK 之和（未知时 null），不再是 XLEN； 裁剪策略（什么可以清）仍归 DATA-048； Kafka 完全没有积压读数。
- 请求体上限先于鉴权读取生效（DATA-046）：ingest 两个采集端点在鉴权层读到任何字节之前应用同一实际上限（`ANALYTICS_INGEST_MAX_BODY_MB`）——声明长度超限的请求不读 body 直接拒绝，无 `Content-Length` 的分块上传经 `http.MaxBytesReader` 在上限处停止读取；过大请求在签名验证之前返回稳定 `413 body_too_large`，不再为验签把整包缓冲进内存。鉴权摘要与业务解码消费同一份有界字节；处理器侧的超限判定改按错误类型（`http.MaxBytesError`）而非消息文本匹配。边界：恰好等于上限的 body 正常通过；metrics 中间件的声明长度预检保留为次级分支；配置上限为 0 时所有 body 在门外被拒。
- 边界：payments 表无去重列，相同支付行重发仍会追加第二条原始行，依赖按 `order_id` 的读取口径对账（DATA-004/051/056 跟踪）。
- 游戏内通货账本可查询（DATA-034）：`/analytics/warehouse/economy` 把 economy 契约（docs/design/economy-events-contract.md，DATA-033）投影到既有管道 A——对 `analytics.events` 的 props-only 查询（`economy.source`/`economy.sink`/`economy.transfer`/`economy.inventory_snapshot`），不新增 economy 专列、不改 worker。
- - 准入管道有序且全程披露：形态违规计入 `invalidRows`（绝不矫正）；`source=client` 行排除（`clientSourceExcluded`）；币种注册表文档（`economy_currencies.json`，解析顺序 registry 键 → schemas 目录 → CWD；空注册表 = 全部未注册）之外的币种排除（`unregisteredCurrency`）；传输重复按 `event_id` 收敛（最早行生效）、业务重复按 `txn_id`/`snapshot_id` 首条生效——每个桶都计入 `health`，各桶之和等于有效行数。
- - 输出：按币种按 UTC 业务日的收支汇总（`sourceTotal`/`sinkTotal`/`transferIn`/`transferOut`/`netFlow`/`supplyDelta`——transfer 只移 custody 不动 supply；`system:*` 不是玩家）附按 reason 明细；每 (用户, 币种) 的权威库存取最新快照（仅在有快照处给 history）；对账结论拒绝猜测：`balanced`（两端快照齐且 opening + net = closing）、`no_flow_data`（余额相同但零活动——绝报成 "balanced"）、`ledger_discrepancy`、`unverifiable`（余额只在有快照处出现，缺测永不为零）。
- - 修正是普通腿（原始腿与反转腿都留存）；指向未知 `txn_id` 的反转计入 `orphanReversals`，同时仍按自身移动计数。
- - 扫描有界（`maxEconomyFlowRows`/`maxEconomySnapshotRows` 各 50000；opening 快照回看 90 天），触顶标记 `sampled`；inventory/reconciliation 列表上限 1000 对，溢出计入 `health`；`gameId`/`env` 来自当前作用域（请求参数只能收窄），`currency`/`userId` 只切展示面、不动 health。
- - 边界：注册表是游戏随接入交付的声明数据——绝不把野外见到的币种自动注册；v1 只有 UTC 业务日（时区配置属后续工作）；economy 事件只在游戏方埋了才存在（demo 栈尚未埋 economy 事件，接入方声明币种并发出事件族之前端点返回空集合）。

## 启动顺序

```bash
docker compose up -d redis clickhouse
make server
make worker
make ingest
./bin/croupier-server --config configs/server.yaml
ANALYTICS_INGEST_SECRET=dev-secret ./bin/ingest --addr :8088 --secret dev-secret
./bin/analytics-worker
```

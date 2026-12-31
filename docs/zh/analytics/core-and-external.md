---
title: 共用核心指标与外部专业分析边界
---

# 共用核心指标与外部专业分析边界

下文保留 2026-10-29 的历史评审，不作为当前部署清单。最新口径与已补齐能力见[指标契约](./index.md)。DATA-010/011 已于 2026-12-15 选定 Apache Superset。文末的接入契约是实现前置条件，不代表适配器已安装或验收。

## 现有代码并非空白，但不能视为已验收产品

| 可复用资产                               | 代码依据                                                                                     | 当前边界                                                                                                                  |
| ---------------------------------------- | -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| 事件/支付接入与 Redis→worker→ClickHouse  | cmd/ingest/cmd/root.go；internal/analytics/mq；internal/analytics/worker/worker.go           | 有实际处理链，仍有 ACK 先于批写持久化等可靠性缺口（ARCH-011/012）                                                         |
| 关系库概览/付费/行为/留存 API            | internal/api/analytics/{overview,payments,behavior,retention}.go；internal/model/analytics_* | 概览读关系模型，新增还使用本地 Player；留存读取 cohort 表，未找到 UpsertCohort 的生产计算调用；不自动消费 ClickHouse 数据 |
| ClickHouse 仓库只读查询                  | internal/api/analytics/warehouse.go                                                          | DAU/新增、分钟在线、日收入的查询入口存在；没配置 DSN 会返回未启用。聚合表已是版本化快照（DATA-003/021）；留存 cohort 仍缺生产写入方                               |
| 前端概览/实时/留存/付费/仓库页           | web/src/pages/Analytics；web/src/services/api/analytics.ts                                   | 概览转换按 DATA-027 留存指标映射（`ok`/`pending`/`no_source`，`web/src/services/api/analytics.ts:43-47`），渲染真实值或不可用占位而非伪造零；概览与仓库来自不同源。有页面不代表已有真实数据闭环                                  |
| 扩展安装/配置/开关、导出与受控 HTTP 机制 | internal/api/extension；internal/core/extension；internal/extensions                         | 可复用接入基础，不代表任何外部专业 BI 已接入                                                                              |

控制面函数遥测和玩家行为是不同事件语义。不能把 function.call 数直接当游戏 DAU，也不能把本地 Player CRUD 的新增行数直接当游戏注册用户。

## 内置的最小共用范围（目标设计）

| 指标组       | 拟内置能力                                          | 必须先确定的口径                                                                       |
| ------------ | --------------------------------------------------- | -------------------------------------------------------------------------------------- |
| 新增/活跃    | 新增用户、DAU/WAU/MAU、趋势                         | 注册/首次活跃事件、账号与角色去重、game/env、业务日和时区；缺数据与真实 0 不混淆       |
| 在线         | 近实时在线、日内峰值/趋势                           | 心跳窗口/离线判定、采样延迟、HLL 近似误差；分钟活跃人数不自动等于精确在线连接数        |
| 留存         | D1/D7/D30 cohort 与趋势                             | cohort 初始日、回访事件、分母、自然日/观察窗成熟、迟到与回算；未成熟显示不可用         |
| 付费         | 付费人数/订单数、流水/退款/净额、付费率、ARPU/ARPPU | 订单唯一键与状态变更、币种/整数最小单位、计入时间、分母与去重；不能混加不同币种        |
| 共用查看能力 | 日期/游戏环境及已接入维度筛选、对比、受控导出       | 每个指标有 source、窗口、freshness、单位、误差/不可用原因；维度缺失不伪造默认区服/渠道 |
| 数据健康     | 接入延迟、积压、死信、缺测                          | 复用现有 pipeline_monitor；无事件可能是缺测，不默认显示运营指标为 0                    |

关系库与 ClickHouse 可按部署规模作为查询实现，但同一逻辑指标必须遵循一个版本化口径、明确数据来源和可核对的结果。不能在仓库失败时静默切换到含义不同的关系表。核心不要求用户先接入某个外部专业产品。

## 已核实的聚合问题与数据缺口

下列 1-3 项是 2026-10-29 的发现，此后已修复，此处留作历史记录；第 4 项仍然成立。

1. 已修复（DATA-003）：聚合表现在是 `ReplacingMergeTree(version)` 且 `version` 不在 `ORDER BY` 内（`configs/clickhouse/initdb/010_analytics.sql:20,30,41`），`FINAL` 按 (game, env, day/minute) 保留最大 version。存量卷由一次性迁移 `scripts/clickhouse/011_fix_aggregate_tables.sql` 重建。
2. 已修复（DATA-021）：`daily_revenue` 不再用内存 `touchRevenue` 累计 flush 间隔增量。Redis 内有持久化累计进度（单 Lua 脚本内完成逐消息 seen 标记 + 严格单调 version INCR，`internal/analytics/worker/worker_revenue_recovery.go:53-107`），写后 ACK 前崩溃可重放且不重复计数，快照行是累计总量（`internal/analytics/worker/worker_agg.go:297-307`）。原发现仍开放的部分：revKey 为 `day|game|env`——key 不含 currency，收入侧订单去重依赖 payments `order_id` 语义。
3. 已修复（DATA-003）：`minute_online` 是版本化快照表（`ReplacingMergeTree(version)`，`010_analytics.sql:14-21`），不是 Summing——每次 flush 重写该分钟的 HLL 快照、最新 version 胜出；迟到 flush 是替换而非相加。
4. 仍开放：留存缺生产计算链，概览与仓库源不统一；已有模型/查询接口不构成计算/回算与页面闭环（DATA-002/005–008）。

上文第 1/3 项是 2026-10-29 结合源码与官方引擎语义的结论；修复（DATA-003/021）在那次核查之后落地，修复后的表尚未跑过真实 ClickHouse 结果验证。官方核查日 **2026-10-29**：ReplacingMergeTree 以 ORDER BY 判定重复，显式 ver 参数才参与版本选择；SummingMergeTree 对同键数值求和。见 [ReplacingMergeTree 官方资料](https://clickhouse.com/docs/reference/engines/table-engines/mergetree-family/replacingmergetree)、[SummingMergeTree 官方资料](https://clickhouse.com/docs/reference/engines/table-engines/mergetree-family/summingmergetree)。仓库驱动 v2.43.0、Compose 模板 23-alpine（浮动标签）；真实服务器版本和迁移行为仍为 NOT RUN。

## 专业能力通过外部系统集成（目标设计）

复杂自助查询、任意维度钻取、复杂漏斗/路径、归因/广告 ROI、长期 LTV 预测、专业分群与大规模建模，纳入外部专业分析范围；现有行为/关卡页面继续保留并诚实标注能力，不在本轮删除。10 月评审时尚未选型，12 月已选定 Superset。

Croupier 负责以下边界，复用现有扩展机制，不新增独立分析控制服务：

- 指标/事件/只读数据集的版本化输出与来源说明，按 gameId/env、时间窗、已接入维度限制范围。
- 配置与连接测试、字段/指标映射、受控导出或同步、当前 scope 的报告深链/受控入口。
- 外部身份/短期凭据和权限映射、审计、禁用/撤权、故障降级。scope 必须在服务端或受限数据集中执行，浏览器筛选不是隔离；仓库凭据不能发给浏览器。
- 外部故障不影响核心运营和内置指标；外部看板结果也不自动成为发奖/封禁的执行授权。

首版以以下 Superset 只读契约为准，不能把链接按钮当成真实集成验收。

## Superset 只读接入契约 v1（DATA-012 前置）

首接方式为只读仓库读取器。不复制事件，不开放浏览器 SQL、任意 URL、写回调或游戏操作授权。下列为验收要求，不是运行现状。

1. 按启用的扩展安装绑定可信 HTTPS 来源、报告 ID、数据集版本及显式 `(gameId, env)` 映射。连接检查、报告打开均由服务端重新确认调用者及授权作用域。缺失或不匹配时拒绝，不回退全局数据集。Superset 独立校验身份和行级策略，不能依赖 URL 筛选。禁用公开分享，撤权后旧深链也不得保留访问权限。
2. Superset 服务账号仅可 SELECT 已批准且限定作用域的视图，不直接授予底表、玩家、原始事件或凭据访问权。凭据仅留在受保护的连接配置中，不进 URL、浏览器响应或审计。首版通过 Superset 自身登录访问深链，不在 URL 传递 Bearer 令牌。仅允许已绑定来源的预配报告 ID。
3. 对齐 `internal/api/analytics/core_metrics.go`：用 `FINAL` 读取最新快照，聚合前同时约束 `game_id` 和 `env`，限制为有界左闭右开时间窗。`daily_users` 的 `d`、`timezone`、`dau`、`new_users` 对应业务日、时区、日活、新增；`minute_online` 的 `m`、`online` 对应 UTC 分钟、近似在线；`daily_revenue` 的 `d`、`currency`、`revenue_cents`、`refunds_cents` 对应日期、币种及整数金额。不同币种不得合计。缺测不补零，字段不兼容不切换数据源。
4. 审计记录操作者、作用域、安装、报告、数据集版本、时间窗、结果及追踪 ID。连接检查必须有超时，区分禁用、拒绝、不可用和过期数据；故障仅影响外部入口，不阻塞内置查询或执行。启用前验证双作用域、直接访问报告、撤权、扩展禁用、凭据过期、超时和故障；重复读取不产生导出副本或其他副作用。

**已知边界**：本文不代表已接通真实实例、受限视图、身份映射、扩展适配器或通过隔离验收。留存仍来自关系库，不在此 ClickHouse 投影范围内。

## 交付顺序与验收

1. DATA-001：确定共用范围与口径；DATA-010 可并行调查专业接入。
2. 复用现有管道修正聚合与可靠性，贯通事件映射/核心指标计算/查询/页面（DATA-002–008、ARCH-011/012）。
3. 用多 game/env、跨日时区、重复乱序、多币种、退款与观察窗样本逐指标对账，记录来源和新鲜度；真实环境缺失记 NOT RUN，不用接口或测试总数代替。
4. 评审并交付一个真实专业平台适配，再验跨 scope/撤权/超时/失联（DATA-011–013）。

完整稳定任务编号、依赖与条件在仓库根 `todo.md`。这些是后续交付，不是本轮已完成实现。

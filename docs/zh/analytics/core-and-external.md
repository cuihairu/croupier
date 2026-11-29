---
title: 共用核心指标与外部专业分析边界
---

# 共用核心指标与外部专业分析边界

日期：2026-10-29。用户确定的产品方向是：**Croupier 内置可跨游戏复用的核心运营指标，专业分析集成外部系统**。下面区分已实现资产、尚缺闭环与目标范围；指标口径仍需 DATA-001 评审。本轮只更新审核/方案与 TODO，未实现这些新能力，也未选择外部供应商。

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

复杂自助查询、任意维度钻取、复杂漏斗/路径、归因/广告 ROI、长期 LTV 预测、专业分群与大规模建模，纳入外部专业分析范围；现有行为/关卡页面继续保留并诚实标注能力，不在本轮删除。具体供应商及其授权规则没有确定，登记 DATA-010 调查后再决定。

Croupier 负责以下边界，复用现有扩展机制，不新增独立分析控制服务：

- 指标/事件/只读数据集的版本化输出与来源说明，按 gameId/env、时间窗、已接入维度限制范围。
- 配置与连接测试、字段/指标映射、受控导出或同步、当前 scope 的报告深链/受控入口。
- 外部身份/短期凭据和权限映射、审计、禁用/撤权、故障降级。scope 必须在服务端或受限数据集中执行，浏览器筛选不是隔离；仓库凭据不能发给浏览器。
- 外部故障不影响核心运营和内置指标；外部看板结果也不自动成为发奖/封禁的执行授权。

具体采用只读数据集、推送导出、API 或受控嵌入，取决于外部产品实际能力，必须官方核查与评审后确定。不能把接口预留或链接按钮当真实集成。

## 交付顺序与验收

1. DATA-001：确定共用范围与口径；DATA-010 可并行调查专业接入。
2. 复用现有管道修正聚合与可靠性，贯通事件映射/核心指标计算/查询/页面（DATA-002–008、ARCH-011/012）。
3. 用多 game/env、跨日时区、重复乱序、多币种、退款与观察窗样本逐指标对账，记录来源和新鲜度；真实环境缺失记 NOT RUN，不用接口或测试总数代替。
4. 评审并交付一个真实专业平台适配，再验跨 scope/撤权/超时/失联（DATA-011–013）。

完整稳定任务编号、依赖与条件在仓库根 `todo.md`。这些是后续交付，不是本轮已完成实现。

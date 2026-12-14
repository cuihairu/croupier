# 任务完成漏斗验收证据（DATA-038）

日期：2026-12-15。状态：**LOCAL VERIFIED**（可执行样本 + 控制台卡片）。

可执行形态：[`internal/api/analytics/data038_quest_funnel_test.go`](../../../../internal/api/analytics/data038_quest_funnel_test.go)。
生产代码：`internal/api/analytics/behavior.go`（`behaviorFunnel`）、
`internal/analytics/contract/contract.go`（`QuestFunnelSteps`）。

```
go test ./internal/api/analytics/ -run TestDATA038 -count=1 -v
```

## 1. 生命周期契约

| 项             | 取值                                                                                                            |
| -------------- | --------------------------------------------------------------------------------------------------------------- |
| 步骤           | `quest_start`（领取）→ `quest_progress`（进度）→ `quest_complete`（完成）                                       |
| 实体           | 事件 `props` 中的 `quest_id`（字符串或整数）；缺 `quest_id` 的事件不计入任何任务链，计入 `unattributedEvents`   |
| 顺序           | 按 `(user, quest_id)` 以 `occurred_at` 排序推进；每条链在每步最多贡献 1 人                                      |
| 转化窗口       | 可选 `windowMinutes`（控制台预设默认 30 分钟）；晚于 `firstStepAt + window` 的步骤不推进链条                    |
| 未埋点步骤     | 窗口内**零观测事件**的请求步骤标为 `state: "missing"`（列入 `missingSteps`），绝不显示「0% 转化率 / 0% 流失率」 |
| 缺失步骤的下游 | 逐步转化率无定义 → `state: "unavailable"`，`conversionRate: null`，`dropOffRate: null`                          |
| 上游零人数     | 上一步人数为 0 时，下一步的转化率/流失率为 `null`（`no_data`），修复旧实现把「全部流失」算成 `0%` 流失率的缺陷  |
| 端点           | `GET` 或 `POST /api/v1/analytics/behavior/funnel`，参数 `preset=quest`（或显式 `steps` + `entityProp`）         |

## 2. 固定样本与对账

转化窗口：30 分钟。120 条更新的 `heartbeat` 事件把漏斗事件全部挤到旧分页
（DATA-024 全窗口扫描仍须读到）。

| 用户 | quest_id    | 事件（相对 `base`）                                         | 到达步骤            | 考察点                              |
| ---- | ----------- | ----------------------------------------------------------- | ------------------- | ----------------------------------- |
| `u1` | `q-main-1`  | start `0m`、重复 start `1m`、progress `5m`、complete `10m`  | complete（第 3 步） | 重复领取只算一条链                  |
| `u2` | `q-main-1`  | start `2m`、complete `4m`（无 progress）                    | start（第 1 步）    | 顺序漏斗不跳步                      |
| `u3` | `q-main-1`  | start `3m`、progress `15m`、complete `53m`                  | progress（第 2 步） | 完成超出 30m 窗口（不设窗口则计入） |
| `u4` | `q-daily-7` | start `10m`、progress `20m`、complete `25m`                 | complete（第 3 步） | 完整链路                            |
| `u5` | `q-daily-7` | start `30m`                                                 | start（第 1 步）    | 仅领取                              |
| `u6` | _（缺失）_  | complete `35m`                                              | 未归因              | `unattributedEvents = 1`            |
| `u7` | `9001`      | progress 先入库（`20m`）、start（`18m`）、complete（`28m`） | complete（第 3 步） | 按时间戳排序，整数 `quest_id`       |

| 核对项                                                    | 期望                                                                                              | 实际                            |
| --------------------------------------------------------- | ------------------------------------------------------------------------------------------------- | ------------------------------- |
| 汇总人数（`30m` 窗口）                                    | start 5，progress 4，complete 3                                                                   | start 5，progress 4，complete 3 |
| progress → complete                                       | 3/4 = 75.00% 转化，25.00% 流失                                                                    | 75.00% / 25.00%                 |
| 汇总人数（不设窗口）                                      | complete 4（含 `u3`）                                                                             | complete 4                      |
| `q-main-1`                                                | 领取 3，完成 1，整体完成率 33.33%                                                                 | 完全一致                        |
| `q-daily-7`                                               | 领取 2，完成 1，整体完成率 50.00%                                                                 | 完全一致                        |
| `9001`                                                    | 领取 1，完成 1，整体完成率 100.00%                                                                | 完全一致                        |
| 全窗口无 `quest_progress` 事件                            | 第 2 步 `missing`，`missingSteps=["quest_progress"]`，比率 null；第 3 步 `unavailable`，比率 null | 完全一致                        |
| 上游 0 人（`login` 1 → `checkout` 0 → `purchase` 0 事件） | 第 2 步转化 0% / 流失 100%；第 3 步 `missing`，比率 null                                          | 完全一致                        |

控制台形态：行为页漏斗卡片新增「任务漏斗」预设按钮
（`preset=quest&windowMinutes=30`，若设了步间秒数则向上取整为分钟），
缺失步骤标「事件未埋点」，并展示「按任务拆分」对账表与未归因事件告警。

## 3. 边界

- 漏斗读取关系管道 B（`behavior_events`）的全窗口扫描器
  （`maxWindowEvents = 50000`）；部分读取通过 `sample` 披露。
- 页面上的 `顺序` / `同会话` 开关仍为纯 UI 状态（后端漏斗始终按链有序推进）。
- 重试身份（`attemptId`/`attempt_id`）属 DATA-058 的另一套契约；漏斗按
  `(user, entity)` 链推进去重，重复的 progress 事件不会虚增人数。

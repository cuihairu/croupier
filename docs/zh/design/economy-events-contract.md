---
title: 游戏内经济事件权威契约
---

# 游戏内经济事件权威契约

日期：2026-11-29。状态：**契约提案（DATA-033 交付物），仅设计**。本页钉死游戏内
经济记账的权威事件契约：产出/消耗/转移/库存快照四类事件各带哪些字段、币种与单位
如何标识、哪些键负责事务去重与更正、权威来源是谁、收支平衡如何钉住、缺测数据意味
着什么。本页不实施、不验收任何分析能力——economy 域在 DATA-034 落地计算之前保持
`pending_data_source`（仓库源码 `internal/api/analytics/facade.go:72` 的
`PendingDomains`）（`口径未验收不称已可用`）。

## 1. 范围与边界（owner 已定，重述——不重开）

产品边界由 owner 划定（2026-10-29，
[core-and-external](../analytics/core-and-external.md)）：croupier 内置可复用的
**核心游戏运营指标**；专业分析走外部系统集成。在该边界内，
[game-analytics-requirements](game-analytics-requirements.md) §2 将 economy 域
定为 **P1：经济事件入站 + 通货流动聚合（产出/消耗/库存水位）**，**只依赖现有
ingest 通道扩展事件类型**——本页不新增传输通道、不选外部系统。

指标定义遵循 DATA-001 提案
（[builtin-metrics-definitions-review](builtin-metrics-definitions-review.md)）；
本页把 D1（身份）、D4（业务日）、D7（去重粒度、整数最小单位、按币种分列不加总）、
D8（成熟期 + 版本化重述）、D9（缺测 ≠ 零）当作固定前提继承，不重开讨论。

## 2. 现状代码事实（grounding，2026-11-29）

| 面 | 形态 | 对本契约的约束 |
| --- | --- | --- |
| `POST /api/ingest/events`（`cmd/ingest/cmd/root.go:246`） | 批量 map 数组；`validateEventPayload`（root.go:707）要求 `game_id`/`env`/`ts`/`event` 且与 `X-Game-Id` 头匹配；`json.Decoder.UseNumber`（DATA-018）；整批先校验后发布 | 经济事件就是普通 ingest 事件——本契约只定义 `event` 名与 `props` 形态，不加端点 |
| 传输层去重 | 生产方 UUID `event_id`，或按载荷指纹的确定性 UUIDv5 兜底（`internal/analytics/worker/worker_insert.go:55`） | 重投递落在同一 `event_id` 上——传输去重已存在但不是业务去重；业务事务键仍需单独定义 |
| Redis stream `analytics:events` → analytics worker → CH `analytics.events`（MergeTree） | 列：`ts, game_id, env, user_id, session_id, event, channel, platform, country, app_version, event_id, props_json` | 经济载荷必须放进 `props`（JSON）；今日无任何经济类型化列；存储形态由 DATA-034 决策 |
| `POST /api/ingest/payments` → CH `analytics.payments` | 真实资金订单：`order_id`、`amount_cents` UInt64、`currency`、`status`（DATA-018 精确整数解析） | 真实资金与游戏通货**分域**；IAP 入账游戏通货是引用订单的经济事件，绝不写 payments 行 |
| `internal/api/analytics/facade.go:72` `PendingDomains`（仓库源码） | economy 域上报 `pending_data_source`，绝不伪造数据 | DATA-034 之前，仪表盘如实声明 economy 域未建——本页不改变该面 |
| `sdks/go/examples/gameops-demo/store.go` `gameOpsOrder` | 订单同时携带 `GameCredit`（入账游戏通货）与真实资金 `Amount`/`Currency` | IAP → 游戏通货的桥在生产侧已有形态；§7 账本样本按 gameops-demo 风格构造 |

## 3. 事件族

经济事件是 `event` 名属于以下四类之一的 ingest 事件，载荷放 `props`。四类共用
ingest 信封（`game_id`、`env`、`ts`、`event`、`event_id`、`user_id`；可选
`session_id`、`channel`、`platform`）。方向由事件类别表达，**不用带符号金额**。

### 3.1 公共 `props` 字段（四类皆有）

| 字段 | 类型 | 必填 | 规则 |
| --- | --- | --- | --- |
| `currency` | string | 是 | 币种代码见 §4；须已在 `(game_id, env)` 注册 |
| `amount` | integer | 快照外必填 | 基准单位下的非负整数（§4.2）；禁浮点、禁指数、无符号——方向来自事件类别 |
| `txn_id` | string | 快照外必填 | 业务事务键见 §5.2，`(game_id, env)` 内唯一 |
| `reason` | string | 是（快照外必填） | 机器码，`[a-z][a-z0-9_]{0,63}`——变动原因（如 `iap_credit`、`quest_reward`、`shop_purchase`、`mail_attachment`、`admin_grant`） |
| `ref` | string | 否 | 不透明的跨域引用（如 `iap_credit` 背后的 payments `order_id`） |
| `source` | string | 是 | `server` 或 `client`，见 §6——由生产方声明，不推断 |

### 3.2 `economy.source` —— 通货进入玩家余额

公共字段加 `user_id`（接收方）。例：IAP 入账、任务奖励、向系统出售、通关派发。

### 3.3 `economy.sink` —— 通货离开玩家余额

公共字段加 `user_id`（支出方）。例：商城购买、合成消耗、升级费用、税收/手续费。

### 3.4 `economy.transfer` —— 通货在两个余额间移动

公共字段加 `from_user_id`、`to_user_id`（均非空且不同；系统主体用 `system:*`
命名空间，如 `system:mail`、`system:auction`）。单事件覆盖复式记账两端——不发成对
的 source/sink。转移的账本聚合以转移两端为准，信封 `user_id` 字段被忽略。系统主体
不是玩家：转移只变更保管权，**不变更玩家总供给**（§5.4）。

### 3.5 `economy.inventory_snapshot` —— 权威余额陈述

| 字段 | 类型 | 必填 | 规则 |
| --- | --- | --- | --- |
| `currency` | string | 是 | 见 §4 |
| `balance` | integer | 是 | `ts` 时刻 `(user_id, currency)` 的**全量余额**非负整数——不是增量 |
| `snapshot_id` | string | 是 | 业务键见 §5.3，`(game_id, env)` 内唯一 |

快照由游戏服务器按用户与币种发出——周期扫查、登出检查点或写路径钩子皆可。快照是
余额真相（§5.4）；流量是两个快照之间的解释。

### 3.6 校验规则（生产方契约，v1）

- 一切金额/余额：经 `UseNumber`（DATA-018）的 JSON 整数——带小数、负数、指数记法
  或超出 UInt64 范围的值在 ingest 校验即拒（与 payments 同族的死信语义），不做
  数值矫正。
- `currency`、`reason`、`source`、`txn_id`、`snapshot_id` 为普通字符串并遵循上述
  格式；未知枚举值是数据健康发现项，不是 ingest 拒收（§4.1/§6 声明的排除项除外）。
- `from_user_id == to_user_id` 的转移无效（拒收）。
- 零额变动允许（零额发放记录了无经济效果的事件），但余额 0 的快照是真实陈述而非
  缺测（§5.5）。

## 4. 币种标识与单位

### 4.1 币种代码

- 代码格式：`[a-z][a-z0-9_]{0,31}`——lowercase snake_case（如 `gold`、`gem`、
  `guild_coin`）。代码**按 `(game_id, env)` 声明**于经济币种注册表（代码、显示名、
  类别 `soft`/`hard`）；注册表是游戏随集成交付的声明，存放于游戏分析配置旁（存储
  归属与 DATA-034 一并决策）。
- 携带未注册币种的事件**排除出规范聚合**并计入数据健康发现项
  （`unregistered_currency`），绝不自动注册、绝不折入猜测的代码下加总。

### 4.2 单位

- 整数单位即**基准单位**——该币种的最小游戏内面额（1 = 1 金币，永远无小数）。游戏
  服务器在发出时把内部表示换算为基准单位。
- 不做跨币种算术：聚合按币种分列；"跨币种合计"需要显式声明的汇率快照——属后续
  工作，v1 不做（继承 D7 的跨币种禁加总规则）。
- 真实资金是另一域、另一单位（`amount_cents`、ISO-4217 代码在
  `analytics.payments`）；ISO 代码与游戏通货代码处于不相交的命名空间（§4.1 的
  lowercase-snake 规则使碰撞在结构上不可能）。

## 5. 事务键、更正与收支平衡不变式

### 5.1 `event_id` —— 传输去重（既有）

与现有通道一致：生产方 UUID 或确定性 UUIDv5 指纹兜底。它让重投递在存储层幂等；
对业务含义不做任何陈述。

### 5.2 `txn_id` —— 业务去重

- 去重粒度：`(game_id, env, txn_id)`，**首条生效**——镜像 D7 订单粒度。同 `txn_id`
  重发的 source/sink/transfer 只计一次；重复项在数据健康可见。
- 推荐形态：`<namespace>:<opaque>`（如 `iap:order-1001`、`quest:q-9002`、
  `shop:p-7731`）；namespace 便于归组更正与交叉引用，唯一性以整串为准。
- 生产方幂等契约：游戏服务器在**经济操作被决定时**生成 `txn_id`（不是发送事件时），
  发送失败重试复用同键。

### 5.3 更正 —— `reversal_of`，只追加

- 错误变动用同类别、经济方向相反、带 `reversal_of: <原 txn_id>` 的显式反转事件
  更正；反转自身带新 `txn_id`（如 `shop:r-7731` 反转 `shop:p-7731`）。
- **两条腿都保留。** 不改、不删——账本只追加；净效果在聚合时计算。指向未知
  `txn_id` 的反转是数据健康发现项（`orphan_reversal`），照常记录。
- 已被用作反转目标或反转本身的 `txn_id` 不得再用于新变动（重复 → 首条生效保住
  原条目，冒名条目进健康面）。

### 5.4 收支平衡不变式（快照优先）

- **余额真相** = `(user_id, currency)` 最新一条 `inventory_snapshot`。账本流量
  解释真相在快照间的移动。
- 每用户每币种、以两个成熟快照为界的窗口内对账：

  `balance(prev) + Σ source + Σ transfer_in − Σ sink − Σ transfer_out =
  balance(next)`

  金额按 `txn_id` 去重（§5.2），反转作为独立腿计入（§5.3）。
- **供给侧不变式**：转移对玩家总供给净零——每一笔转移的两端要么互为玩家一进一出，
  要么一端是 `system:*`（整体不计入玩家供给）；source 与 sink 是仅有的供给移动项。
  系统主体（`system:*`）不是玩家。
- 违反即 `ledger_discrepancy` 数据健康发现项——绝不自动修正，绝不静默接受。

### 5.5 缺测语义（对齐 D9）

- 无流量事件 ≠ 零流量：无事件的窗口报告"未记录到流量数据"，与"两端快照俱全且
  余额未变"的真零活跃窗口相区分。
- 快照缺失 → 余额报 **unavailable**；流量仍可方向性上报，但不变式
  **不可验证**——绝不呈现为"收支平衡"，绝不显示为余额 0。
- 两端快照余额吻合但中间有流量缺口：不变式数值成立，判定仍为 **no_flow_data**
  （§7 user 1002 案例）——"吞掉流量的 ingest 故障"与"安静的一天"不可区分，本契约
  拒绝替数据下断言。
- D4：窗口为 `(game_id, env)` 时区的业务日（默认 UTC）。
- D8：经济聚合在成熟期（默认 T+3 业务日）内重算；成熟后的更正（反转、迟到事件）
  产生版本化重述并在数据健康可见——绝不静默改数。

## 6. 权威来源

- **游戏服务器**（或权威的服务端服务）是经济账本事件的唯一权威生产方。生产方
  声明 `source`：`server` 事件进入账本聚合；`client` 事件留在原始流用于诊断，但
  **排除出账本聚合**并计入数据健康（`client_source_excluded`）——客户端上报的
  余额绝不作为记账依据。
- 平台 `Player` 身份：`user_id` = 平台 Player ID（账号级），同 D1；角色/区服经
  props 扩展作为维度，绝不当身份键。
- croupier 的经济账本是**派生投影，不是记账系统本体**——余额归游戏服务器所有；
  croupier 让它可观测、可校验、可报差异。这也是 facade 在 DATA-034 接上真实计算
  之前保持 `pending_data_source` 的原因。

## 7. 账本样本（gameops-demo 风格）—— 钉住收支平衡与缺测语义

gameops-demo dev 游戏（`game_id=demo`、`env=dev`）、币种 `gold` 的一个业务日
（2026-11-28，UTC）。以下事件均为 `source=server`。JSON 为 ingest 的 `props`
载荷（信封字段显然处省略）。

| # | ts（UTC） | event | 关键字段 | 对 user 1001 gold 的影响 |
| --- | --- | --- | --- | --- |
| 0 | 11-27 23:59:00 | `inventory_snapshot` | `snapshot_id=snap-d0`、`balance=120` | 期初真相 120 |
| 1 | 11-28 01:05:00 | `economy.source` | `txn_id=iap:order-1001`、`ref=order-1001`、`amount=60`、`reason=iap_credit` | +60（IAP 入账，桥接 gameops-demo 订单 `order-1001`） |
| 2 | 11-28 03:10:00 | `economy.source` | `txn_id=quest:q-9002`、`amount=20`、`reason=quest_reward` | +20 |
| 3 | 11-28 05:20:00 | `economy.transfer` | `txn_id=mail:m-4410`、`from_user_id=system:mail`、`to_user_id=1001`、`amount=30`、`reason=mail_attachment` | +30（保管权变更，供给不变） |
| 4 | 11-28 07:45:00 | `economy.sink` | `txn_id=shop:p-7731`、`amount=45`、`reason=shop_purchase` | −45 |
| 5 | 11-28 10:12:00 | `economy.source` | `txn_id=shop:r-7731`、`reversal_of=shop:p-7731`、`amount=45`、`reason=shop_refund` | +45（更正；两条腿都保留） |
| 6 | 11-28 23:59:59 | `inventory_snapshot` | `snapshot_id=snap-d1`、`balance=230` | 期末真相 230 |

**对账（user 1001，gold，2026-11-28）：**

- `120 + (60 + 20) + 30 − 45 + 45 = 230` ✓ 与快照 `snap-d1` 吻合
- 若去掉反转腿（假设商城购买从未被争议），当日对账为 185 ≠ 230——正是反转腿
  补上了缺口，证明更正必须留在账本内。
- 供给核查：唯一次转移为 `system:mail → 1001`（玩家侧 +30 保管权变更，但
  `system:*` 不是玩家，**玩家总供给**不受其影响）。玩家供给只经 source（+80）
  与 sink（−45，随后 +45 反转 ⇒ 净 0）移动 ⇒ 供给变动 +80，完全由 source 解释。
- 重放核查：同 `event_id` 重投事件 1（传输去重），或换新 `event_id` 但同
  `txn_id=iap:order-1001` 再发一份（业务去重），两种路径当日都仍是 230。

**缺测语义（user 1002，gold，同日）：** 期初快照 `snap-d0-1002` 余额 50，期末
快照 `snap-d1-1002` 余额 50，**零流量事件**。不变式 `50 + 0 = 50` 数值成立，但
契约判定为 **no_flow_data** 而非"收支平衡"："吞掉流量的 ingest 故障 + 补偿性
快照"与此无法区分。余额已核验；流量活跃度未被证明。若 `snap-d1-1002` 缺失，
流量可方向性上报，但余额报 **unavailable**、不变式**不可验证**——绝不"余额 0"，
绝不"收支平衡"。

## 8. 聚合面（纸面 —— DATA-034，未实施）

DATA-034 预期在本契约之上构建（此处声明只为让契约形态可测，别无其他）：按币种的
流量日聚合（每业务日的 source/sink/transfer 进出）、库存水位与增量、产出/消耗比
与通胀指标、数据健康发现项 `unregistered_currency`、`orphan_reversal`、
`ledger_discrepancy`、`client_source_excluded`，以及重复 `txn_id` 计数。落地
之前，facade 将 economy 域上报为 `pending_data_source`，本页仅是契约记录。

## 9. 验收映射（契约 → DATA-034 验证场景）

| # | 场景 | 期望 |
| --- | --- | --- |
| E1 | 重放：同 `txn_id` 换新 `event_id`（及同 `event_id` 重投递） | 只计一次；流量不变；重复项在健康面可见 |
| E2 | 对已记录事务的反转 | 两条腿可见；净额已更正；原条目保留；成熟后按 D8 版本化重述 |
| E3 | 转移 `system:*` → 玩家 | 保管权移动；玩家总供给不变 |
| E4 | 两端吻合快照之间的流量缺口 | 判定 `no_flow_data` 而非"收支平衡"；余额照常上报 |
| E5 | 期末快照缺失 | 流量方向性上报；余额 `unavailable`；不变式 `unverifiable`；绝不为 0 |
| E6 | 携带未注册币种的事件 | 排除出规范聚合；`unregistered_currency` 健康发现项 |
| E7 | `source=client` 的经济事件 | 留在原始流；排除出账本聚合；`client_source_excluded` 健康计数 |

## 10. 已知边界

- 本页只定义契约：不改存储 schema、不改 worker、不改 facade。存储形态（经济列
  vs 仅 props 查询）、币种注册表归属与 E1–E7 的全部实现归 DATA-034。
- 币种注册表的存储位置与管理 UI 在此刻意不决；§4.1 只钉声明语义。
- §7 账本样本是手工构造的符合契约的 fixture（gameops-demo 风格）；gameops-demo
  今日并不产出经济事件——接生产方是 DATA-033 之外的生产侧工作。
- 跨币种合计的汇率快照是后续工作（§4.2）；v1 只有按币种分列。

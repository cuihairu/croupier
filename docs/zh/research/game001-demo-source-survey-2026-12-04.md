# GAME-001 demo 真源调查（2026-12-04）

GAME-001 要求向接入方盘点玩家/角色/封禁/订单/邮件/活动的权威读写入口、身份映射、
凭据与测试目标，并对照平台既有 ownership/high-risk 设计交付缺口矩阵。按
2026-12-04 DEMO 验证口径用户令，本文档以 demo 真源替代「接入方契约/样本/测试
账号」；真实游戏方的私有协议与生产凭据仍属 user-gated，不在本调查的结论范围内。

## 1. DEMO 真源

### A. demo-game —— 活体权威面

`sdks/go/cmd/demo-game` 注册 35 个函数契约（`contracts.go`，由
`contracts_drift_test.go` 锁漂移），覆盖六个域。在线上 demo 栈
（192.168.5.5:18780）经鉴权 REST 面（`/api/v1/functions`，demo-game/demo
scope）读取函数清单（2026-12-04），返回 **37 个活体注册 ID**：demo-game 的
35 个 + 第二个 demo 提供方 `sdks/go/examples/demo` 注册的
`inventory.consume` / `inventory.grant`（库存域属该提供方自有 store）。

| 域 | 函数（活体） | 读（safe） | 写/动作风险 |
| --- | --- | --- | --- |
| player | 11 | `player.list`、`player.get` | `player.create`/`update` warning、`player.delete` danger、`player.ban`/`batchban`/`batchunban` high、`player.recharge`/`batchrecharge`/`mail` warning |
| ban | 6 | `ban.list`、`ban.get` | `ban.create`/`unban`/`batch_unban` high、`ban.extend` warning |
| mail_task | 7 | `mail_task.list`、`mail_task.get` | `mail_task.create`/`update`/`retry_failed`/`cancel`/`claim`（补偿任务生命周期） |
| order | 3 | `order.list`、`order.get` | `order.recredit`（幂等，`already_credited` 标记） |
| activity | 7 | `activity.list`、`activity.get` | `activity.create`/`publish_version`/`activate`/`end`/`rollback`（版本发布链） |
| inventory | 2 | — | `inventory.grant`、`inventory.consume` |
| report | 1 | — | `report.generate` |

### B. kode KBEngine demo —— 资产/资料源

`~/workspaces/kode-demo-run` 是 KBEngine 服务端模板资产树
（`scripts/base|cell|client`、`entity_defs`、`entities.xml`、带 mixin 的实体类）。
其 README 明示：玩法脚本使用仅供本地验证的轻量 adapter，**不会启动服务端，
也不替代真实 KBEngine 进程验收**。它对本次调查的价值是结构性的：展示真实引擎
如何建模实体（avatar/monster/奖励/移动语义、`.def` 往返），可作为身份映射讨论
（ADR 0002 的账号/角色/区服映射）的参照模型，但不是活体 GM 目标。

### C. 平台侧既有设计对照

- **高风险操作协议（GAME-009，2026-11-27 用户批准）** 及平台实现（GAME-010，
  已交付）：`operationId` 复合标识、`business_operation_credentials` 持久去重
  （迁移 0069/0070）、`x-durable-idempotency` 能力声明（高危未声明 fail-closed）、
  未知结果收敛（查询 60s×10、重试上限 8）、游戏确认取消、运维端点
  `GET/POST /ops/business-operations/:operationId(/cancel)`。
- **目标引用模型**：ADR 0002（`docs/architecture/adr/0002-…`，Proposed
  2026-11-13）—— TargetRef 解析、歧义拒绝、「平台绝不成为游戏经济真值」边界。
  待用户签核（GAME-007）。
- 既有 demo 验收证据（GAME-002..006 的 2026-11-17 注记）：demo-game 已实证
  exactly-once 充值、封禁权威回读（经 `player.get`）、`already_credited`
  订单幂等、活动版本行保留（`demo_activity_versions` UNIQUE）。

## 2. 每域盘点（读写入口 / 身份映射 / 凭据 / 测试目标）

| 域 | 权威读入口 | 权威写入口 | 身份映射 | 凭据 | 测试目标 |
| --- | --- | --- | --- | --- | --- |
| player | `player.list/get` | `player.create/update/delete` + 动作集 | 平台 `playerId` 字符串；demo 有 `serverId` 字段但无账号/角色/区服分层（TargetRef 未实现——GAME-008 门） | demo：无（本地 store）；协议：`business_operation_credentials`（GAME-010）；真实游戏方：user-gated | 线上 demo 栈（37 函数） |
| ban | `ban.list/get` | `ban.create/unban/extend/batch_unban`；权威回读经 `player.get` | 同 player | high-risk 集 → 适用持久凭据协议 | 线上 demo 栈 |
| 邮件/补偿 | `mail_task.list/get` | `mail_task.create/update/retry_failed/cancel/claim` + 直发 `player.mail` | 收件人按 `playerId`；批量收件人=任务条目清单（GAME-011/012 批次门） | 补偿属高风险族（GAME-009 范围） | 线上 demo 栈 |
| order | `order.list/get` | `order.recredit`（幂等补发） | orderNo 为业务键；player 关联经订单记录 | 补发=携凭据操作 | 线上 demo 栈 |
| activity | `activity.list/get` | `create/publish_version/activate/end/rollback` 版本链 | activityId + version；版本行保留可审计 | 发布=warning 级 | 线上 demo 栈 |
| inventory | — | `inventory.grant/consume`（examples/demo 提供方） | player + templateID 复合条目 id | 发放族 → 补偿设计（GAME-011/012） | 线上 demo 栈 |

## 3. 缺口矩阵（DEMO vs 真实接入方验收）

| 缺口 | DEMO 现状 | 剩余（门） |
| --- | --- | --- |
| 权威读写入口 | 六域在线上 demo 栈齐备 | 真实游戏方协议+端点（user-gated，GAME-001 原始阻塞不变） |
| 身份映射 | 扁平 `playerId`；有 `serverId` 字段；无账号/角色/区服/渠道/合服映射 | ADR 0002 签核（GAME-007）→ TargetRef 实现（GAME-008）+ 接入方映射样本 |
| 执行凭据 | 平台半边已交付（GAME-010：持久凭据/幂等/未知结果收敛）；demo 游戏侧仅内存/state-file store | 游戏侧持久去重存储 + 真实环境端到端验收（GAME-002 边界注记） |
| 测试目标 | 线上 demo 栈实测可达且鉴权门完整（bootstrap admin；凭据运行时经 env 传入，绝不入二进制） | 接入方测试环境/账号（user-gated） |
| 平台页面接线 | 模板齐备；GAME-002..006 将其接权威回读 | GAME-007/008 平台半边（TargetRef）→ 各域页面接线 |
| 补偿/批次族 | mail_task 单任务生命周期活体；批次设计已起草（fec08c27c） | GAME-011 D1–D6 签核、GAME-012 实现 |

## 4. 边界声明

- 本调查**不**宣称真实游戏验收：接入方私有协议、生产凭据与身份映射样本仍
  user-gated（GAME-001 原始阻塞，未变）。
- demo bootstrap 凭据是文档化开发默认值；验证过程中凭据运行时经环境变量传入，
  绝不嵌入二进制。
- KBEngine demo adapter 不能作为活体验收目标（README 明示）；仅贡献实体模型参照。
- 函数清单读取时点：2026-12-04 线上 demo 栈；清单按设计混合 demo-game（35）与
  examples/demo（2）两个提供方——inventory 域是提供方级附加，不在 demo-game
  契约漂移锁内。

---
title: Demo Game（持久化模拟接入方）
---

# Demo Game（持久化模拟接入方）

> **这是模拟接入方，不是真实游戏。** `sdks/go/cmd/demo-game` 的存在目的是：在没有真实接入方
> 的情况下解锁游戏运营面的游戏侧验收（todo GAME-002/004/005/006、UI-001）。它只 import 公共
> Go SDK（`sdks/go`），禁止 import `internal/`，与真实游戏走完全相同的接入路径（dogfood）。
> 它**不**关闭 GAME-001（真实接入方契约调查），也不能替代真实环境的验收记录。

## 1. 定位

一个独立的游戏进程：

- 经公共 Go SDK 拨号 sidecar-agent 的 SDK 网关（默认 `127.0.0.1:19091`）；
- 注册完整游戏运营契约面——**34 个函数**（`player.*`、`mail_task.*`、`ban.*`、`order.*`、
  `activity.*`，外加任务态 `report.generate`），ID 与 schema 与 `sdks/go/examples/gameops-demo`
  完全一致；
- 以**持久化 exactly-once 存储**（经 DSN 切 postgres/sqlite，测试可退内存态）承载这些函数，
  不再是浏览器/进程内存；
- 以固定 PRNG 种子加固定锚点日期生成确定性数据集。

前序形态与 demo-game 补上的缺口：

| 前序                            | demo-game 补上的缺口                   |
| ------------------------------- | -------------------------------------- |
| `web` 浏览器内存 demo 运行时    | 无进程、无 provider 注册、无持久化     |
| `sdks/go/examples/gameops-demo` | 内存 / state-file 存储，无持久重放证明 |
| `sdks/go/examples/gameops-rpg`  | 17 函数不同契约面；快照存储而非 SQL    |

## 2. 契约面

34 个 descriptor 逐字复制自 `examples/gameops-demo/contracts.go`。三方漂移锁
（`contracts_drift_test.go`）断言：

```
gameops-demo 集合 == demo-game 集合 == 模板集合（33 个 binding ID）+ report.generate
```

- `report.generate` 是唯一 `Execution: "task"` 契约；其余全部 `sync`。
- List 契约返回 `{items, total, page, pageSize}` envelope；幂等标记
  `already_credited`（order.recredit）与 `no_failed_targets`（mail_task.retry_failed）保留。
- 对外 JSON 键为 lowerCamelCase；schema 变更的 review 闸门是漂移锁测试。

锁定基面之外，demo-game 还在 `contracts_dgr.go` 提供一小块扩展面（demo 验收机器，DGR 系列；
模板绝不绑定这些 ID；漂移锁只解析 `contracts.go`，扩展面由 `TestDGRExtensionSurface` 锁定）：

- `order.refund`（DGR-002）：对已入账订单退款——默认全额，`amount` 指定部分退款
  （订单落 `partial_refund`，余款仍可退；超额/负数金额拒绝）。每次执行追加一条 exactly-once
  退款凭据（`refund-<orderNo>-<seq>`），键在 `operationId` 输入上——同 operationId 重放原样
  返回已提交回执；全额退完的订单拒绝再退（`order_not_refundable`）。
- `order.reconcile`（DGR-002）：权威回读——订单行、入账凭据（`gameCreditRef`/`creditedAt`）、
  退款凭据列表与汇总（orderAmount/refundedTotal/remaining/refundCount/reconciliation/refundable）。
  GAME-010 审计链以该视图核对平台侧凭据。
- `player.balance_history`（DGR-003）：按玩家分页回读余额流水（最新在前，可选 `currency` 过滤；
  过滤项均可选，零对象请求即全表扫描——DATA-004 对账演练逐行走的就是它）。
- `mail_task.send` / `mail_task.recipients`（DGR-005）：逐收件人邮件发放。`send` 展开任务的
  收件范围，向所有尚无 delivered 凭据的玩家投递——在该 ID 上做故障注入会让选中候选落 `failed` 行，
  `mail_task.retry_failed` 只重发这些行（delivered 行绝不改写：凭据去重拦截使重复投递不可能）。
  `recipients` 分页回读凭据行（taskId/status 过滤），GAME-003/012 验收以逐玩家行核对任务聚合数。
- `player.roles_by_account` / `player.resolve_role`（DGR-004）：种子内 GAME-008 数据集之上的
  身份映射读面。`roles_by_account` 列出同一 account 跨服的角色全集；`resolve_role` 把一个角色号
  （可选 `serverId` 限定）解析为 `current` / `merged` / `ambiguous` / `not_found` 四态之一——
  命中合服时返回重定向视图（original 指纹、merge 版本）与合并后玩家。存活匹配优先于重定向，
  两个服仍共存的号先读出 ambiguous。玩家行携带增量键 `roleId` / `accountId`（基础
  `playerSchema` 与 gameops-demo 保持逐字一致，新键由扩展 schema 记载）。
- `oplog.list` / `ops.query`（DGR-006）：操作日志读面。每个已提交的写执行追加一条以解析后的
  `operationId` 为键的 `demo_oplog` 条目——与变更本身一样 exactly-once（重放不追加；提交失败
  时条目随快照一并回滚）。`oplog.list` 按新到旧分页（`op` / `operationId` 过滤）；`ops.query`
  把一次操作的完整时间线拼起来——oplog 条目、被补写同一 `operationId` 的审计行、凭据行
  （余额流水、邮件收件人、退款凭据）——即 GAME-010 审计链的游戏侧对照视图。条目含操作类型、
  入参摘要（去掉 `operationId` 后的 payload，512 字符截断）、对象、结果与时间；对象取自该操作
  的审计行，无审计行时（`player.*` 族不推审计）回落到回执里的对象 id。

## 3. Exactly-Once 存储

表（全部 `demo_` 前缀，gorm AutoMigrate——这是 demo 自有数据库，不是 `internal/model`，
编号迁移契约不适用）：

| 表                 | 用途                                                                 |
| ------------------ | -------------------------------------------------------------------- |
| `demo_idempotency` | `UNIQUE(game_id, env, op, operation_id)` + `fingerprint` + 回执 JSON |
| `demo_players`     | 玩家                                                                 |
| `demo_mail_tasks`  | 邮件 / 补偿任务                                                      |
| `demo_bans`        | 封禁记录                                                             |
| `demo_orders`      | 订单与发货状态                                                       |
| `demo_activities`  | 活动与 `demo_activity_versions`（`UNIQUE(activity_id, version)`）    |
| `demo_audit_log`   | 只追加的操作审计                                                     |
| `demo_balance_ledger` | 只追加的余额流水（DGR-003）：每笔金币变动一行                     |
| `demo_mail_recipients` | 逐收件人发放凭据（DGR-005），键 (task, player)                  |
| `demo_identity_redirects` | 合服重定向（DGR-004）：老 (服, 角色号) → 新玩家              |
| `demo_oplog`       | 操作日志（DGR-006）：每个已提交写执行一条                                |
| `demo_meta`        | 种子标记与 report 运行序列                                           |

协议（每个变更 handler，单事务）：

1. `Begin(gameID, env, op, operationId, fingerprint)` 仲裁：
   - committed 行存在 → **原样回放存储的回执**，不产生副作用；
   - 同 `operationId` 不同 fingerprint → `operation_fingerprint_mismatch` 错误，客户端必须换新 id；
   - 残留 `pending` 行 → 释放，重试继续。
2. 业务变更与审计行同事务写入。
3. `Commit` 存回执；`Fail` 释放 pending 行（提交前崩溃可重试）。

`operationId` 由调用方显式传入。平台侧 operationId 的签发与传播仍归 GAME-009/GAME-010；
Fail 释放之外的「结果未知」收敛同样归 GAME-010。

余额流水（DGR-003）：每笔金币变动在同一个写事务内追加一行 `demo_balance_ledger`——种子引导
（`reason: seed.opening`，每个种子玩家在锚点时刻各一行）与两条充值路径（`reason` = 函数 ID）。
行绝不改写；`change` 带符号，扣减记负数。写链在 handler 执行前先解析 operationId
（含自动生成的），所以每行都引用其所属操作。不变式：玩家 `balanceGold` 恒等于其流水
`SUM(change)`，每行 `balanceAfter` 等于截至该行的累计和——自上而下重放即可精确重建钱包
（DATA-004 对账演练的基准，经 `player.balance_history` 回读）。在本表之前播种的老库会在加载时
一次性补建：按玩家合成 opening 行（幂等键 `ledger.backfill:seed-<n>`），无需 reseed 即恢复不变式。

存储拒绝库名为 `croupier` 的 DSN——demo 表绝不落平台库。

身份数据集（DGR-004）：每个种子玩家携带 `roleId`（游戏侧角色号，仅在单服内唯一）与
`accountId`（同一人的跨服角色集；`seq` 与 `seq+7` 同账号且落在不同服）。两处刻意覆盖使同一
角色号 `30001` 在 s2 与 s3 上作为两个不同人并存——即 ambiguous 态。`demo_identity_redirects`
持有 S2→S1 两波合服：`s2:30002 → 20003`（版本 1）与 `s2:30005 → 20006`（版本 2），各带
original 指纹（`orig:s2:<role>`），`mergedAt` 钉在目标玩家的创建时刻——新种子与存量库回填
产出完全相同的行。先于本表播种的库在加载时一次性修复（幂等键 `identity.backfill`）：角色号
默认取玩家 id，基础 fixture 玩家重新归入账号组，合服行重新物化。

操作日志（DGR-006）：写链在与变更同一个事务里追加一条 `demo_oplog` 条目——重放的执行不追加、
提交失败时条目随快照回滚，因此日志恰好等于已提交写集合。同一次执行追加的审计行会被补写
`operationId`，审计行与 oplog 条目由此可按该键关联（`ops.query`）。

## 4. 确定性种子

- `-seed N` 驱动 `mulberry32(N)`；全部时间戳派生自固定锚点 `-anchor`
  （默认 `2026-11-01T00:00:00Z`），绝不用挂钟。任一 N 的黄金行数都可复算。
- 执行器依赖的 fixture ID（如 `task-mail-1002`、订单 `2026102308`、`act-4002`）对所有 N 相同；
  只有数量与派生属性随 N 变化。
- 同 N 重跑 no-op；不同 N 被拒绝，除非 `-reseed` 清库重播。
- 种子 7：26 玩家（含 DGR-004 身份数据集）、30 订单、12 封禁、邮件/活动集合——E2E 与截图依赖它。
- 边界访问样本（DGR-010）：`store.BoundaryVisitSamples(anchorMS)` 在种子旁构建一套确定的 17 行
  事件样本（不进种子——种子行数受漂移锁保护）。月界/跨年行随锚点相对偏移；DST 行按锚点年份的
  美国切换规则生成（fall-back 重复 1 点墙钟、spring-forward 跳过它），覆盖 Asia/Shanghai
  （UTC+8）、America/New_York（UTC-5）、America/Los_Angeles。每行携带带实际时区偏移的 RFC3339
  时间戳加 IANA 时区标签，供 DATA-005 留存口径演练月界/时界/DST 切分不丢不重。

## 5. 运行

Flags：`-agent`、`-game-id`（默认 `demo-game`）、`-env`（默认 `demo`）、`-dsn`
（`postgres://…` 或 sqlite 路径；空 = 内存态）、`-seed`、`-reseed`、`-http-addr`
（默认 `127.0.0.1:8090`，提供 `/healthz` + `/readyz`）、`-register-only`、`-anchor`、
`-insecure`、`-fault-rules`（故障演练规则文件，见 §8）。

本地单机三进程栈（`scripts/e2e/demo-game.sh` 自动化的就是它）：

```bash
./scripts/dev-certs.sh && make build
./bin/croupier-server --config configs/test-sqlite.yaml
./bin/croupier-agent agent --config configs/agent.demo.yaml   # 网关 19091，scope demo-game/demo
go run ./cmd/demo-game -agent 127.0.0.1:19091 -seed 7 -dsn /tmp/demo.db
```

控制台切到 `demo-game` / `demo` scope（scope 烘焙在 `configs/games.json`）。存量库上烘焙清单仅在
显式设置 `auth.gamesSeedReconcile: true` 时对账补种（默认保持首装仅跑语义）；games REST API 的
create/update 已支持显式 `gameId`——带连字符的标识如 `demo-game` 原样保留
（`POST /api/v1/games {"name":"...","gameId":"demo-game"}`，连字符可用，改名仅限未绑定环境的
游戏；GAME-013 交付）。历史注记：GAME-013 之前 192.168.5.5 曾按 seed 语义一次性 DB 直插（games 行
与 game_envs 绑定）。随后打开 player-manage 模板页即可对真实函数执行 binding。

## 6. 部署（192.168.5.5 demo 机）

`docker/docker-compose.demo-game.yml` 加入既有 `croupier` compose 网络：

- `demo-postgres`（postgres:15-alpine，`demo_game` 库）；
- `demo-agent`（croupier-agent 镜像 + `configs/agent.demo.yaml`，拨号 `croupier-haproxy:19090`）；
- `demo-game`（`docker/Dockerfile.demo-game`，CGO off；健康口 `8090` 发布为
  `${DEMO_GAME_HTTP_PORT:-18090}`——192.168.5.5 上 18090 被其他项目占用，实际用 `18091`）；
- demo-internal 网络把 db 与 game 和平台网络隔离。

```bash
docker compose -f docker/docker-compose.demo-game.yml up -d
docker restart docker-demo-game-1   # 重放演练：余额必须纹丝不动
# （容器名随 compose 项目名变化；192.168.5.5 上是 docker-demo-game-1）
```

## 7. E2E

`bash scripts/e2e/demo-game.sh` 启动真实三进程栈（sqlite server、agent、demo-game），端到端
断言以下链路：

1. provider 注册使 `player.list` 进入 scope 注册表（34 个函数）；
2. 五个 gameOps 模板的发布闭环（DGR-007）：草稿（fixture 从 TSX 模板常量导出——player-manage
   11 个 binding、mail-compensation 6、ban-management 6、order-review 3、activity-config 7）→
   发布 → 已发布 console 快照逐页可读；每页的 `list` binding 随后对 demo 存储执行
   （player-manage 额外跑 create/detail 权威回读）；
2a. 已发布 player-manage 页上的 GAME-002 玩家工作台：`list` binding 按昵称筛选（未命中
   total=0，命中含新建玩家）；`update` / `action.recharge` / `action.mail` 均经页面 binding
   执行并以 `player.get` 权威回读核对（昵称/等级/VIP 与表单一致、余额恰增充值金额、邮件被受理）；
   不存在的玩家绝不显示成功——`detail` 返回 null 数据（不伪造行），`update` 返回 success=false；
   每次写都在 `oplog.list` 留一行执行凭据（op、解析后的 operationId、result=success），
   可按玩家定位；
2b. 已发布 mail-compensation 页上的 GAME-003 邮件与补偿链：页面 binding create → 权威回读；
   一次带 operationId 的 `mail_task.send` → 回执与 `mail_task.recipients` 逐行对账（每行凭据
   delivered、operationId 一致）；重复操作不重发——同 operationId 原样重放已提交回执
   （exactly-once 行），换新 operationId 则被拒且凭据集不动；item 级故障规则注入部分失败
   （`partial_failed`），清规则后 `retry_failed` 恰好修复失败行（已送达行保行身份：id/createdAt
   不变，operationId 切到重试的）；平台 D4 幂等对重复 `Idempotency-Key` 重放 binding 结果且任务
   只建一次；compensation create 透出游戏侧审批回执（`pending_approval` + `approvalId`），
   `action.cancelTask` 经页面 binding 取消；
2c. 已发布 ban-management 页上的 GAME-004 封禁管理：`action.create` 封禁玩家（原因、时长、
   区服）后 `detail` binding 权威回读身份/期限/原因一致；`list` 筛选中可查到；`action.unban`
   解封（`ban.get` 权威回读为 lifted，活动筛选中消失）；`action.extend` 恰好顺延 12h；批量选中
   若传的是行数组而非 id 列表，在派发前被拒（服务端不再把 `{"ids":[]}` 当成功执行）；高风险
   `ban.batch_unban` 的审批链路由第二个已注册 TOTP 的管理员批准，恰好解除选中的空闲封禁，
   种子活动封禁原样保留；重复解封不报成功且状态保持 lifted；
2d. 已发布 order-review 页上的 GAME-005 订单核查：`list` 按对账结论筛选（missing_credit 恰为种子中两笔
   缺发货订单，未命中 total=0）；`detail` 与 `order.reconcile` 权威订单行一致；`action.recredit`
   把缺发货订单置为 credited/match 并生成 `credit-re-<orderNo>` 游戏发货凭据，`oplog.list` 留一行
   order.recredit 执行凭据；重复补发不报成功且凭据与凭据号不变；同 `Idempotency-Key` 原样重放首张回执
   （`replayed: true`，requestId 相同）且只发一次；对已发货订单补发不报成功且发货凭据号不变；不存在订单的
   `detail` 返回 null；
2e. 已发布 activity-config 页上的 GAME-006 活动配置：`list` 状态筛选只返回 published 活动；`create`
   （name/type/timezone）得到 v1 草稿且 `detail` binding 回读一致；`action.publish` 追加 v2（`activity.get`
   权威：published、currentVersion=2、两版），详情版本历史保留两版；`action.activate` 转为 active；被拒的回滚
   绝不显示成功且活动版本不动——非数字 targetVersion 在派发前被输入 schema 拒绝，未知版本返回
   `target_version_not_found`——被接受的 `action.rollback` 把 currentVersion 钉到 v1 且 v2 版本行仍在历史中
   （rolled_back、v1、两版）；该活动的 `oplog.list` 行恰为被接受的步骤（顺序 create/publish_version/
   activate/rollback：create、publish_version、activate、rollback）；
2f. UI-001 提案接受发布与人工草稿隔离（独立 `resource:oplog` 提案，`ready` 质量、`oplog.list`
   绑定，不触碰五个模板的种子数据）：`needs_review` 提案（`task:report.generate`）被直接发布门禁
   拒绝（422 `validation_failed`）；inbox 将 `resource:oplog` 列为可发布，
   `POST /api/v1/proposals/resource:oplog/accept-and-publish` 一次物化 v1 草稿 + v1 已发布快照
   （`pageExists=true`，库内提案 status=1）；人工编辑草稿升至 `draftRevision=2`，旧版本号写入被拒
   （409 `conflict`），发布前 console 仍服务 v1；修改 `oplog` 语义并 `POST /api/v1/pages/proposals/rebuild`
   后，提案重新生成为待评审（库内 status=0、`page_proposal_versions` >= 2）但**绝不覆盖**人工草稿，
   `GET /api/v1/versioning/pages/:pageKey/chain`（提案 v3 对照草稿 v2）、`/diff`、`/merge`
   （`dryRun: true`）暴露漂移；发布 v2 后 console 标题切换为人工草稿，该页 `list` binding 按
   `operationId` 回读 GAME-002 充值执行凭据；只读 SQLite 断言（`scripts/e2e/sqlite_query.go`，
   经 `go run` 运行，不依赖系统 `sqlite3` CLI）核对 `page_proposals`、`page_specs`
   （`base_proposal_key`、`published_version=2`）及唯一 active 的 v2 `published_page_specs` 行；
3. 跨重启 exactly-once：杀掉 demo-game，同 DSN 重启，重放同充值 payload + operationId →
   回执逐字节一致、余额不变；同 operationId 换 payload → 指纹冲突拒绝。

CI：`.github/workflows/ci-demo-game.yml` 对 `sdks/go/**`、`internal/**`、server/agent cmd
路径跑同一脚本。pagespec fixture 由
`web/src/components/PageRenderer/templates/__tests__/playerManagePagespecFixture.test.ts` 与
`gameOpsPagespecFixtures.test.ts` 跟 TSX 常量漂移锁定；已发布 spec 在
`gameOpsPublishFixture.test.tsx`（player-manage）与 `gameOpsPagespecRender.test.tsx`
（其余四模板）里驱动 `ResourcePageRenderer`。

四个模板的发布过程暴露并修复了两处模板-契约漂移（都在模板侧修）：ban 的 createForm 把
`durationHours` 按契约改成 `integer`；activity 的 createForm 去掉 `startAt`/`endAt`——漂移锁定
的 `activity.create` 契约只收 name/type/timezone，服务端把两个时间默认为创建时刻，留着的表单
字段会被静默忽略。

## 8. 故障注入演练面（DGR-001）

demo-game 内置确定性故障注入面，供平台侧重试 / 幂等 / 未知结果收敛（GAME-010、GAME-012）
对受控故障形态演练，不改动游戏行为本身。只 import 公共 Go SDK（dogfood 红线不动），
实现在 `sdks/go/cmd/demo-game/fault`。

规则是一份 JSON 列表；选择完全确定（按规则序号走 every-N 步进或整数 Bresenham 比例累加，
绝不用挂钟随机），同一规则集 + 同一调用序列稳定复现同一形态：

```json
{"rules":[
  {"id":"r1","functionId":"player.recharge","mode":"error","errorCode":"simulated_outage","everyN":2},
  {"id":"r2","functionId":"*","mode":"timeout","delayMs":30000},
  {"id":"r3","functionId":"*","mode":"slow","delayMs":800,"ratio":0.5,"fromCall":1,"toCall":10,
   "targetMatch":{"playerId":"20001"}},
  {"id":"r4","functionId":"player.batchrecharge","mode":"partial_success","itemRatio":0.3}
]}
```

模式：

| mode | handler 是否执行 | 调用方所见 |
|---|---|---|
| `error` | 否 | 业务错误 `errorCode`（状态零变更） |
| `slow` | 是 | 延迟 `delayMs` 后成功 |
| `timeout` | 是 | 调用方超时，而游戏侧已落库——「已发送但未确认」的未知结果形态 |
| `partial_success` | 是 | 成功回执，但个别批量对象被跳过（见下） |

选择旋钮：`everyN` / `ratio`（确定性比例）、`fromCall` / `toCall`（按匹配调用序号的
1 基含边界窗口）、`targetMatch`（payload 字段相等过滤，如只打玩家 20001 的调用）、
`disabled`（保留但不生效）。`partial_success` 的失败对象按 `itemEveryN` / `itemRatio`
（调用内位置）或 `itemPrefix`（ID 前缀——重试调用只带失败子集时仍稳定命中）选取。
每条规则都带 `matched`/`faulted` 计数。

接线与控制：

- `-fault-rules rules.json` 启动时加载；规则即装即生效（默认无规则、行为零变化）。
- 管理监听上的 `GET/PUT/DELETE /fault/rules`（与 `/healthz` 同端口，默认 localhost）：
  列出规则与计数、整体替换规则集（非法规则 400 + 平台错误形状，原集合保留）、清零。
  清零后立即恢复全额应用。
- 调用级模式在 SDK 注册处包裹 handler；`partial_success` 由批量 handler 内部消费
  （`player.batchrecharge` / `player.batchunban` / `player.batchban` / `ban.batch_unban`），
  部分应用随 exactly-once 变更一并提交，回执在既有键之外追加
  `succeeded` / `failedCount` / `failedIds`。重复 `operationId` 重放仍原样返回已提交回执
  ——注入只在首次执行时决策。

已知限度：`error` 必不落库、`timeout` 必已落库——真实的「可能落了也可能没落」歧义是
调用方侧的模型，不是 demo 状态侧的。真正 TCP 级断连（撕裂 provider 会话）需要公共 SDK
客户端未暴露的连接重置钩子；`timeout` 覆盖同一类调用方可见结果。

## 9. 已知边界

1. 模拟接入方：GAME-001 保持 BLOCKED；真实环境验收记录单独走。
2. GAME-002/004/005/006 的游戏半边可对 demo-game 验收；**项关闭**仍等平台半边
   （GAME-010 持久凭据、GAME-009 用户拍板、ARCH-024）。
3. GAME-003 关闭额外等 GAME-012（批次账本）；UI-001 已在 demo-game API/SQLite 链路上 LOCAL VERIFIED
   （见上 2f）——accept-and-publish 的浏览器点击路径仍由 Page Studio 组件测试覆盖（`demo-game.sh`
   不含 Playwright），真实接入方凭据仍 user-gated。
4. 五个 gameOps 模板在 E2E 里都有已发布页 fixture（DGR-007），且每个模板都在那里经已发布页执行写动作
   （player-manage、ban-management、order-review、activity-config 经 binding 写；mail-compensation 经
   binding 与 invoke 链），渲染层由模板组件测试与 `gameOpsPagespecRender.test.tsx` 覆盖。
5. 分析事件发射已接通（DGR-008）：登录 / 支付 / 活动发布业务节点在后台 goroutine 发签名事件
   （有界重试：3 次线性退避，超限静默丢弃），绝不阻塞或拖垮业务主链。未设
   `ANALYTICS_INGEST_ENDPOINT` 即禁用；服务端对游戏侧 HMAC 摄取契约的校验器尚不存在——平台
   `/api/v1/analytics/ingest` 仍走 admin-JWT。探针/压测钩子为注释占位。
6. 种子锚点默认固定 2026-11-01；改 `-anchor` 只改派生时间戳，不改 fixture ID。
7. 余额流水覆盖两条充值路径与种子引导。`player.mail` 只记录操作（无投递、无入账），
   邮件补偿不产生流水行；也没有独立扣减契约——`player.recharge` 的负数 `amount` 即扣减路径，
   记负 `change`。
8. 逐收件人邮件初始为空：种子任务只带旧式聚合数，首次 `mail_task.send` 才落凭据行
   （会重新尝试完整目标解析——旧聚合数不带逐玩家身份）。`order` 收件范围解析为空
   （demo 订单行没有玩家 ID）；`pending_approval` 补偿任务允许 `send`：demo 不建模审批流转，
   双人闸门留在平台侧。
9. 身份映射是种子写死的：新建玩家默认 `roleId` 取玩家 id 且无账号，重定向表只认识两波种子
   S2→S1 合服。角色/账号/合服数据没有变更契约——真实游戏自己拥有这一面。
10. games.json bootstrap 默认仍跳过非空 games 表；设置 `auth.gamesSeedReconcile: true` 后按启动
   幂等补种缺失的烘焙条目（已存在的游戏绝不修改；被刻意删除的烘焙条目重启会被重建，在意此语义时
   保持开关关闭）。dashboard 手建 scope 已支持显式连字符 gameId（GAME-013）；名称派生的回落路径
   仍把 `-` 归一成 `_`。
11. 操作日志（DGR-006）只记录携带该能力的二进制上执行的写——不回填 DGR-006 之前的历史，升级后
   的库 oplog 从空开始、自首次写入起增长。`report.generate` 不在 oplog 路径上：它是唯一的
   task-mode 契约，幂等归平台任务层管。入参摘要 512 字符截断；完整入参留在调用方的请求里。

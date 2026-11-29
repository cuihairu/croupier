---
title: 数据流
icon: route
order: 4
category:
  - 系统架构
tag:
  - 架构
  - 数据流
  - 调用流程
---

# 数据流

> **2026-10-29 游戏后台再审**：统一 session 不等于所有入口统一治理。`/tasks` 只做部分门禁，调度自动/手动入口直达 Dispatcher；政策查询/输入契约读取失败还存在放行分支。定时任务“派发后写唯一记录”也不保证多实例只执行一次。见根目录 TODO 的 ARCH-023–027；详细证据在 `docs/review/code-todo-alignment-2026-10-29.md`。当前不能宣称真实高危写操作已达到生产稳定性。

> **状态**：主链与目标说明并存；当前边界以 [源码运行核查](./runtime-topology) 为准。旧 Mermaid 是简化说明，不是完整连接或恢复保证。

本文档只描述当前目标架构下的主要调用流，不再使用历史 `gRPC/旧传输 回拨` 模型。

## 1. 页面发布与受控执行（vNext 主路径）

运营页面的执行主路径经过发布快照，而不是直接调用函数目录：

```mermaid
sequenceDiagram
    participant SDK as SDK / OpenAPI Provider
    participant Server as Server
    participant Admin as 管理员（Proposal Inbox / Page Studio）
    participant UI as Console 运行时

    SDK->>Server: 经 sidecar 转发函数描述，Server 物化契约（简化）
    Server->>Server: 聚合 CapabilitySemantics、生成 PageProposal
    Admin->>Server: 预览 / accept-and-publish（冻结 BindingContractSnapshot）
    Server-->>UI: GET /api/v1/console/menu（菜单树 menu_items + 挂载的 active PublishedPageSpec）
    UI->>Server: POST /api/v1/console/pages/:pageKey/bindings/:bindingId/execute
    Server->>Server: binding/snapshot/stale/permission/approval 校验
    Note over Server: 合同变化未重新发布时返回 409 binding_stale
    Server->>Server: 按 selector 组装 payload 并 dispatch（同第 2 节）
    Server-->>UI: PageExecutionResult（sync data / taskId / approvalId）
```

要点：

- 浏览器只提交 `bindingId` 与 selector context（form/row/selection/page state），不传 functionId、target、gameId、env。
- 发布快照冻结函数版本、schema digest、risk、permission、approval 与 renderer 版本；函数重注册只产生新 Proposal 与 stale 诊断，绝不静默改写已发布页面。
- 合同变化后的恢复路径：`GET /api/v1/versioning/pages/:pageKey/diff` → 三方合并（展示字段自动合并、执行字段人工决策）→ 重新发布。
- 函数直调 `POST /api/v1/functions/:id/invoke` 仍存在，但定位是调试/管理面路径，不是运营页面主路径。

## 2. Server 到业务函数（dispatch）

```mermaid
sequenceDiagram
    participant Server as Server
    participant Agent as Agent
    participant App as Game Server / SDK

    Server->>Server: 鉴权 / RBAC / 审批 / 路由
    Server->>Agent: InvokeRequest over agent-server session
    Agent->>App: InvokeRequest over local session
    App-->>Agent: InvokeResponse
    Agent-->>Server: InvokeResponse
```

要点：

- `Server -> Agent` 不再新开一条回拨连接
- `Agent -> App` 由本地 session 边界处理
- 两段链路都遵循相同的 session runtime 思维

### invoke 路由：Provider/Instance 双索引

当一个 Agent 后挂多个游戏服务（service）时，Agent 内部按 **Nacos 风格的双层索引**选择目标实例：

- **注册期**：SDK 的 `ProviderConnectRequest` 携带 `service_id` 与 `Metadata`（proto 字段 `sdk_language`/`sdk_version`/`game_id`/`env` 等）。Agent 以 `functionId → serviceId → []Instance` 双层索引登记，实例带 `LastSeen` 用于健康判断（`internal/platform/agentlocal/store.go`）。
- **调用期**：`pickInstance`（`internal/agent/local_handler_invoke.go:250`）先按 `functionId` 取 service 索引；若 invoke metadata 带 `serviceId` 则精确落到该 service 的实例集合，否则合并该函数下所有 service 的实例；再按 `LastSeen` 过滤健康实例并做负载均衡。
- `Instance.Metadata` 负责透传 SDK 元信息（键为 `sdkLanguage`/`sdkVersion`/`gameId` 等小驼峰），最终经 `AgentProcess → ProviderSession` 暴露到 opsNodes。

## 3. SDK 注册到 Agent

```mermaid
sequenceDiagram
    participant SDK as Embedded SDK
    participant Agent as Agent

    SDK->>Agent: ProviderConnectRequest
    Agent-->>SDK: ProviderConnectResponse(session_id)
    SDK->>Agent: ProviderHeartbeatRequest
    Agent-->>SDK: ProviderHeartbeatResponse
```

## 4. Agent 注册到 Server

```mermaid
sequenceDiagram
    participant Agent as Agent
    participant Server as Server

    Agent->>Server: RegisterRequest（演进命名 AgentConnectRequest）
    Server-->>Agent: AgentConnectResponse / RegisterResponse(session_id)
    Agent->>Server: Heartbeat
    Server-->>Agent: HeartbeatResponse
```

### SDK 滑动版本门槛（函数注册）

`RegisterRequest.processes` 各进程自报 `sdk_language`/`sdk_version`。Server 按 `(game_id, env, sdk_language)` 记录历史最高 SDK 版本（**高水位**，落各 game 库 `sdk_version_highwatermarks` 表，编号迁移 0028），注册时三档判定（`internal/platform/registry/sdkversion`）：

| 判定        | 条件                            | 行为                                                                                              |
| ----------- | ------------------------------- | ------------------------------------------------------------------------------------------------- |
| 放行        | 版本 ≥ 高水位                   | 注册成功后抬升高水位                                                                              |
| 放行 + 警告 | 同 major 且落后 1 个 minor      | 函数照常注册，写 `sdk_version_behind` 注册警告                                                    |
| 拒绝        | 落后 ≥2 个 minor 或 ≥1 个 major | 该进程独占声明的函数不进本次注册（会话函数表/契约均不物化），写 `sdk_version_floor_rejected` 警告 |

细节语义：

- **拒绝粒度是函数不是连接**：被拒进程的 provider 记录仍进会话（进程存在是事实；调度候选第一道门是 `agent.Functions`，不会误路由）。多进程交叉提供同一函数时，只要任一放行进程也声明了该函数就不剔除，拒绝不制造可用性缺口。
- **版本解析失败（`"unknown"`/空/非数字段）一律放行**，且不抬升高水位——门槛只在两端都是可解析的语义化版本时生效。
- 无 `sdk_language`/`sdk_version` 自报的进程（自定义游戏服直连）不参与门槛。
- 拒绝与落后警告同时随 `RegisterResponse.warnings` 返回，agent 侧日志可见；连接保持不断开。

#### 配置最低版本（绝对下限）

除自动高水位外，还可按语言配置**最低可注册版本**（`registry.sdkVersionMinimums`）：

```yaml
registry:
  sdkVersionMinimums:
    go: "0.3.0"
    python: "0.2.0"
```

自报版本低于配置值的 provider 其独占声明函数**不注册**（写 `sdk_version_below_minimum` 注册警告并随 `RegisterResponse.warnings` 返回，连接保持）。语义要点：

- 配置门槛是**绝对下限，优先于滑动高水位判定**——即使尚无高水位观测（首次注册）也生效；
- 未配置的语言仅走高水位门槛；语言键大小写不敏感；
- 与高水位门槛同样保守：自报版本或配置值解析失败时不触发；
- 交叉提供保护一致：任一放行进程也声明的函数不被剔除。

#### 函数级最低版本（UI 按函数配置）

除语言级 yaml 外，还可对**单个函数**设置最低可注册**函数版本**（比函数描述符自身的 `version`，与 SDK 版本无关）：函数详情页「变更历史」tab 顶部的「版本门槛」卡片，或函数目录勾选后「批量设置门槛」（`GET/PUT/DELETE /api/v1/functions/:id/version-floor` + 批量端点，写需 `functions:manage`），落 game 库 `function_version_floors` 表（编号迁移 0030）。

- **防契约回退**：滚动升级窗口里旧 game server 的重注册会把物化契约刷回旧版（契约振荡 → 页面 stale 的主要触发源）；低于配置值的旧版函数声明不物化，写 `function_version_below_minimum` 注册警告（随 `RegisterResponse.warnings` 返回），契约永不回退。
- **判定粒度是函数**：逐描述符判定（`req.Functions` 的 `version`），同请求里其他达标函数照常注册；不依赖进程自报（无 processes 的纯游戏服直连也生效）。
- **与 SDK 版本门槛正交**：SDK 门槛（高水位/语言级 yaml）管车队升级，函数版本门槛管契约不回退；语义化版本比较复用同一 `sdkversion` 包。
- 与注册物化解耦存独立表：函数行随重注册 upsert，平台设置不会被描述符回写冲掉；清空即物理删行（唯一索引不被软删残留占住）。
- 平台上函数版本恒为可解析 semver：上游注册校验已按 `invalid_version` 拒绝空/非法版本（根本到不了门槛）；配置值入库前服务端同样校验可解析（`sdkversion.Parseable`）。
- **已知边界**：唯一 provider 的版本低于门槛时函数不可用（警告可见），这是「低于配置值不注册」语义的直接结果。

**批量入口（函数目录页）**：典型场景是 SDK 全量升级后把一批函数的门槛统一收口，逐个进详情页不可接受。函数目录页表格支持勾选多函数后浮出批量操作条（「批量设置门槛」/「批量清除」），并新增「最低函数版本」列回显当前门槛：

- 批量读：`GET /api/v1/functions/version-floors` → `{"floors": {functionId: minVersion}}`（当前 game/env 全量门槛）。
- 批量写：`POST /api/v1/functions/version-floor/batch`，body `{functionIds, minVersion}`；minVersion 非空时统一 upsert（服务端先整包校验可解析，非法 400 零写入），空串等价对每个函数执行 DELETE（物理删行）。写权限同单函数（`functions:manage`）。
- **部分成功语义**：逐函数循环 Set/Delete（均幂等，重试安全），响应 `{updated, failed, minVersion}`；failed 列出失败 functionId，前端 warning 提示明细。无事务包裹。
- 目录列拉取失败降级为不显示门槛（`.catch(() => ({}))`），不阻塞函数列表。

**已知边界**：

- 高水位是单调观测值：高版本 SDK 永久下线后，低版本会持续被拒，重置需手动 `DELETE FROM sdk_version_highwatermarks WHERE ...`。
- 内存 registry（无 DB）退化为进程内 map，重启丢失，重新从首次注册版本开始累积。
- 落后警告（`sdk_version_behind`）在 SDK 追赶后不自动清除（多语言 provider 共用 agent+code 维度无法精确按语言清理），人工删除兜底。
- 抬升高水位发生在 `UpsertAgent` 成功之后：注册链中途失败不会留下「未注册但已抬升」的状态；反之注册成功后进程崩溃在抬升之前，高水位少记一次，下次注册补记，无正确性影响。

#### 函数摘除宽限（注册面 Removed）

此前注册面函数消失（game server 下线/重启窗口/闪断/门槛误配）会**立即真删**契约并级联清理提案，重注册后再 created+物化回来——瞬态摘除制造 removed+created 版本噪音与页面 stale 抖动。现在改为**摘除宽限**两段式（列 `function_contracts.removal_pending_at`，编号迁移 0031）：

- **打标（注册事务内）**：`UpsertAgent` 的 diff 发现函数 Removed 且无幸存 provider 时，只把契约行标 `removal_pending_at = now`（重复摘除刷新时间戳），不真删。运行时可用性立即生效——内存 registry 的 `agent.Functions` 已不含该函数，调用路由即刻 503，目录实例数归零。
- **清除（宽限内重注册）**：函数重新出现在注册面时，契约物化后自动清 `removal_pending_at`。全程零版本噪音、页面不抖。
- **清扫（宽限过期）**：后台循环（`StartBackgroundTasks`，与指标修剪/会话清理同 5 分钟间隔）调 `SweepExpiredContractRemovals`，对 `removal_pending_at` 早于宽限（默认 **10 分钟**，包级常量）的行做**条件删除原子认领**（`DELETE ... WHERE removal_pending_at IS NOT NULL`，HA 多实例只有一个实例命中，removed 历史不双写；宽限内已重注册的行条件删除落空，不误删）。真删后补 removed 版本历史（B2 变更历史可见终态）、清理 standalone 提案、资源无存活契约时摘除资源能力/语义/资源页提案（与即时移除路径同净效果）。
- **跨 scope**：database-per-game 模式下 pending 行散布在各 game 库，清扫按 `game_envs` 绑定逐 scope 收口（单 scope 失败记日志继续，下轮重试）；单库模式一次清扫覆盖全部 scope。

**已知边界**：

- 宽限期内（默认 10 分钟）契约行与提案仍在：运行时不可用（调用 503）以内存 registry 为准，但契约目录/函数详情在宽限期内仍能看到该函数的契约内容（实例 0）；这是宽限语义的直接结果，不是目录 bug。
- 宽限时长是包级常量（`contractRemovalGracePeriod`），暂不暴露配置项；清扫间隔复用后台循环 5 分钟，实际最迟删除时点 ≈ 摘除时刻 + 宽限 + 清扫间隔。
- `RemoveFunctionContract` 即时路径仅剩 OpenAPI 服务内部使用（被取代的 unbound 契约清理、SDK 回退 reconcile），注册面不再触发。

## 5. 作业流

```mermaid
sequenceDiagram
    participant UI as Dashboard
    participant Server as Server
    participant Agent as Agent
    participant App as Game Server / SDK

    UI->>Server: POST /api/v1/tasks
    Server-->>UI: task_id
    Server->>Agent: StartTaskRequest
    Agent->>App: StartTaskRequest
    App-->>Agent: TaskEvent / StartTaskResponse
    Agent-->>Server: TaskEvent / StartTaskResponse
    Server-->>UI: SSE / WebSocket / Polling
```

运营侧的 TaskPage 也走第 1 节的 binding execute：`task_status/task_events/task_result/task_cancel` 各自对应一个 binding，页面模型见 [Dashboard Resource/Page 模型](./dashboard-page-model.md)。

任务重试与恢复语义——重复 Start、事件 ACK/重放、以及 Agent 会话丢失后的 `unknown` / `timed_out` 状态——见[异步任务重试与终态恢复协议](../design/task-retry-recovery-protocol.md)。

## 6. 受管程序与探测数据流（2026-10-14 三份外部评审反哺，随 R2-R4 上线）

探测/受管程序的结论已并入评审定稿 Agent 健康监控与恢复评审（权威出处），本节只登记数据流层面的口径。

### 6.1 探测体系三层与执行位置

- **层 1 共用内核**：`core/healthprobe`（Checker 契约/阈值/两态机/故障窗口/时间线）——一份实现，三 agent 与 server 共同 import。
- **层 2 协议探测器**：http/tcp/process 已有，db 收敛自 dbmon（R4），游戏协议=声明式骨架（`ProtocolChecker`）+ 每游戏适配器（详见简档 §5.5）。
- **层 3 执行位置**：按视角决定——**谁的视角有意义就由谁探**（探测点与消费点同位；agent 提供业务网络视角，server 保留自身依赖与手动诊断）。完整分工表唯一权威出处=简档 §4.2。

**实现层 ≠ 实例层**：代码一份（core）≠ 只由一处发起 ≠ 探测相同目标；每目标声明视角，上行事件携带 agentID（执行位置）。

### 6.2 受管程序期望状态协调（Reconciler——核验结论：**既有机制补全，不新增组件**）

来源：agent-lifecycle 外部评审（2026-10-14）建议的调用链 `Server → Desired → Task → Agent → Reconciler → {Scheduler, Supervisor, Updater, Config, Health}`。评审自述「Reconciler 是建议新增组件，不代表当前已实现」；本仓核验判定（2026-10-15）=**不新增组件**：supervisor 恢复环本就是运行状态面的事件驱动协调器（进程退出事件 → 退避/熔断 → 重新拉起，`ops_server.go` monitorProcess/superviseExit），dispatch 是命令路由面——「Reconciler」在本仓的对应物即这两者加上各能力面自己的期望状态来源，逐能力落地而非建集中组件。

四类状态必须分清（评审主张，已采纳）：**运行状态 / 管理状态 / 调度状态 / 更新状态**——混同会导致「更新中」被当成「已停止」之类误判；定义详见 [Agent Supervisor 设计](../design/agent-supervisor-design.md) §10.3。**管理状态首块已实现**（2026-10-15）：运维手动 start/stop 的期望落盘 supervisor 日志目录 `desired_state.json`，开机自启先查期望（运维主动停过的进程跨 agent 重启不再被误启；缺记录=fail-open 沿既有 AutoRestart 语义零漂移）——运行/管理两类状态已分开记录，调度/更新两类随各自能力面落地。

### 6.3 探测结果上行（不对称口径，已定）

- 正常态：聚合/采样走既有 MetricsReport 批量面（probe 采样器折叠先例 `internal/app/agent/upstream.go:788-800`，配合 `core/metrics/collector.go:68`）。
- 异常态：失败明细与窗口事件即时走 SendAlertEvent 事件面（`probe.window`/`probe.detail` 两 kind）；降频策略不影响失败路径。

## 7. 分析摄入可靠性（ARCH-011）

分析 worker 通过消费组（含 pending-entries list / PEL）消费两条 Redis Stream（`analytics:events`、`analytics:payments`），每批行写入 ClickHouse。摄入契约为 **at-least-once**：消息可能被处理多次，但绝不静默丢失。

### 7.1 延迟 XACK（批次持久化顺序）

行先追加到内存 ClickHouse 批次，源消息在批次 `Send()` 成功之前**不确认**。顺序为：

```
XReadGroup（认领 → PEL）→ append 行到批次 → 批次 Send() → XACK → checkpoint
```

- **Send 成功**：批次的延迟 ACK refs 被 XACK，per-stream checkpoint 前移。
- **Send 失败**：批次与其 ACK refs 一并**丢弃**（不原地重试）。行从未持久化，消息留在 PEL 的 PENDING 中由 reclaim 重投；触发 flush 的那条消息走 `processMessage` 重试路径（`retry_count` 递增 / 超限进死信）。这避免了把属于 Send 失败批次的行二次写入。
- **重入队 XAdd 失败**（行级插入错误后）：消息**不** ACK，返回错误，留在 PENDING 供 reclaim。
- **死信 XAdd 失败**：同样不 ACK，消息留在 PENDING。

### 7.2 允许的重复与去重键

因为 ACK 发生在 `Send` 之后，`Send` 与 `XACK` 之间的崩溃（或 PEL 条目丢失）会重投一条行已在 ClickHouse 的消息——**重复是预期的** at-least-once 行为，不是 bug。raw `analytics.events` / `analytics.payments` 表是普通 `MergeTree`，**无服务端去重**，去重策略在消费端、以自然键进行：

- events → `event_id`（UUID；未分配的 producer 在插入时仍获得一个去重键级标识）
- payments → `order_id`

下游聚合/查询必须按该键去重（如 `GROUP BY event_id` / `ORDER BY order_id` 语义，或 `argMax`/`uniq` 式折叠），不能假定一条源消息恰有一行。

### 7.3 单调 checkpoint

per-stream checkpoint 是流 ID（`<ms>-<seq>`）上的高水位。较晚消息可能被立即 ACK（死信/重入队）而较早消息仍在未发送批次中；因此水位只前进（经 `streamIDLess` 比较），checkpoint 永不回退，避免重启后重读已解析消息。

### 7.4 启动期 MQ 组合预检（ARCH-013）

内置 `analytics-worker` 只消费 Redis Streams（§7）。但 ingest 发布端可通过 `ANALYTICS_MQ_TYPE=kafka` 指向 Kafka——该组合没有内置消费者：事件会发布进无人读取的队列。因此 ingest 启动时运行预检（`validateMQCombination`）：当设置 `ANALYTICS_MQ_TYPE=kafka` 且未显式确认 `ANALYTICS_MQ_KAFKA_EXTERNAL_CONSUMER=true`（确认外部消费者接管该 topic）时，**拒绝启动**。默认 Redis 链不受影响（预检只对 kafka 生效）；不为内置 worker 增设 Kafka consumer。

## 8. 核心原则

当前数据流遵循以下原则：

1. 控制面和调用面统一收敛到 session 复用，不再拆成“注册链路 + 回拨链路”。
2. `Agent` 本地监听只面向本地接入方。
3. `Server` 通过 session ownership 路由到对应 `Agent`，而不是直接拨 `Agent`。
4. 业务 payload 保持 JSON，平台控制字段保持 protobuf。

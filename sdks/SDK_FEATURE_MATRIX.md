# Croupier SDK 功能矩阵

本文件是各语言 SDK 的**单一事实来源**，定义"必备 / 可选 / 语言扩展"三层能力。
新增 SDK 或新能力时，先更新本表，再落到具体语言实现与 README。

参考协议基线：`docs/architecture/sdk-wire-protocol.md`。

> **与对齐矩阵的关系**：本表定义 L1–L4 分层与各 SDK 的实现状态（"做了什么"）；
> [`docs/sdks/sdk-parity-matrix.md`](../docs/sdks/sdk-parity-matrix.md) 定义跨语言统一基线
> （Required / Optional / Forbidden，"该做什么、禁止做什么"）。两者互补，本表为实现状态主表。
> Provider 主链路以 `tcp session` 为准；L3 Invoker 主链路以 Server HTTP 为准，不能以历史 Provider TCP 调用符号替代。

---

## 一、能力分层原则

| 层级                 | 含义                               | 跨语言一致性要求                      |
| -------------------- | ---------------------------------- | ------------------------------------- |
| **L1 Core Provider** | SDK 作为被调用方接入平台的最小集合 | **必须**，所有 SDK 一致实现           |
| **L2 Provider 扩展** | 增强注册/治理的可选项              | 可选，但若实现需遵循统一字段语义      |
| **L3 Invoker**       | SDK 作为调用方的独立能力           | 独立模块、独立配置、独立示例          |
| **L4 语言/引擎扩展** | 与语言生态深度耦合的能力           | 不要求跨语言对齐，仅在所属 SDK 文档化 |

---

## 二、实现状态总览（✓/✗ 速查）

> 本节是**全功能 × 全 SDK** 的实现状态网格，2026-09 由 `scripts/check-sdk-matrix.sh` 回归
> 加逐项源码核对生成。能力定义见后续章节；"该做什么"的规范见
> [`docs/sdks/sdk-parity-matrix.md`](../docs/sdks/sdk-parity-matrix.md)。

### L1 Core Provider

| 能力                                                | Go  | Python | Java                              | JS/TS | C++                    | C#                     |
| --------------------------------------------------- | --- | ------ | --------------------------------- | ----- | ---------------------- | ---------------------- |
| 构造 / 注册 / 会话 / 服务循环 / 停止（L1 API 表面） | ✅  | ✅     | ✅                                | ✅    | ✅                     | ✅                     |
| 多路复用（RequestID 配对）                          | ✅  | ✅     | ✅                                | ✅    | ✅                     | ✅                     |
| 心跳（默认 60s，可配置）                            | ✅  | ✅     | ✅                                | ✅    | ✅                     | ✅                     |
| 自动重连（指数退避 + jitter）                       | ✅  | ✅     | ✅                                | ✅    | ✅                     | ✅                     |
| TLS（`insecure=false`，ca/cert/key）                | ✅  | ✅     | ✅ TlsSocketFactory + SAN/CN 校验 | ✅    | ❌ 显式拒绝（AUD-014） | ❌ 显式拒绝（AUD-014） |
| 鉴权（`auth_token` → 握手 metadata `authToken` 键） | ✅  | ✅     | ✅                                | ✅    | ✅                     | ✅                     |
| 平台 drain 处理（`ProviderDrainRequest`）           | ✅  | ✅     | ✅                                | ✅    | ✅                     | ✅                     |

> 鉴权行：六语言均在 ProviderConnect 握手 metadata 注入 `authToken` 键（CR-FIX-11 平台保留键：agent 校验后丢弃，绝不入会话元数据；未配置/空白 token 时不携带该键），各有回归覆盖——Go `tcp_manager_auth_test.go`、Python `tests/test_client.py`、Java `ProviderConnectMetadataTest`、JS `register_instance_metadata.test.ts`、C++ `tests/test_client_provider.cpp`、C# `CroupierClientLifecycleTests`。注入实现：Go `connectMetadata()`（`sdks/go/pkg/croupier/tcp_manager.go`）、Python `get_provider_connect_request`、Java `buildProviderConnectRequest`、C++ `croupier_client.cpp`、C# `CroupierClient.cs`。注意 L3 Invoker 的 Bearer（`Authorization: Bearer` 头）是独立的 Server HTTP API 鉴权面，与本行的握手 metadata 注入不是同一机制，勿混读。

### L2 Provider 扩展

| 能力                                                                   | Go              | Python                | Java            | JS/TS               | C++                | C#                       |
| ---------------------------------------------------------------------- | --------------- | --------------------- | --------------- | ------------------- | ------------------ | ------------------------ |
| Descriptor v2 字段（builder/构造器）                                   | ✅              | ✅                    | ✅              | ✅                  | ✅                 | ✅                       |
| 呈现 hints 便捷层（`SetFieldHint`/`SetFieldWidget` 等价，x-ui-* 契约） | ✅ builder 方法 | ✅ `set_field_hint()` | ✅ `FieldHints` | ✅ `setFieldHint()` | ✅ `field_hints.h` | ✅ `FieldHints`          |
| OpenAPI 注册 helper（`RegisterFromOpenAPI` 等价）                      | ✅              | ✅                    | ✅              | ✅                  | ✅                 | ✅                       |
| JSON Schema 入站 payload 校验（provider 侧，`validateInputPayloads`）  | ✅              | ✅                    | ✅              | ✅                  | ✅                 | ✅ `JsonSchemaValidator` |
| 控制面 manifest 上传（`control_addr` → `RegisterCapabilitiesRequest`） | ✅              | ✅                    | ✅              | ✅                  | ✅                 | ✅                       |
| 文件下发接收（`enableFileTransfer`，暂存区落盘，hotpatch P1 传输层）   | ✅              | ✅                    | ✅              | ✅                  | ✅                 | ⚠️ 待对齐                |

### L3 Invoker（invoke / startTask / getTaskStatus / streamTask / cancelTask）

| SDK                                        | Go  | Python | Java | JS/TS | C++ | C#  |
| ------------------------------------------ | --- | ------ | ---- | ----- | --- | --- |
| 独立 Invoker（Server HTTP，`task` 系命名） | ✅  | ✅     | ✅   | ✅    | ✅  | ✅  |

### L4 语言/引擎扩展

各 SDK 的 L4 扩展均为 **✅ 已实现**（VirtualObject / Component / 动态插件 / Lua / Skynet /
C# DI / Unity / Java Spring Boot starter），明细见下文第五章；此层不要求跨语言对齐。

### 已知缺口（按优先级）

1. **manifest 上传（L2）**：六语言均已实现（注册后独立短连接
   `control_addr` → `RegisterCapabilitiesRequest`，best-effort 不阻断注册），
   均带测试（含 C++ 端到端帧回路）。
2. **文件下发接收（L2）**：Go/Python/JS 已实现（`MsgProviderFilePushRequest
0x050109`，protobuf 兼容 wire 手写编解码；校验链：开关/大小/ basename/
   sha256/ 暂存区原子落盘，**不自动应用**——应用由 hotpatch runner 单独
   编排）；C# 待对齐（Java/C++ 已实现：开关/大小/basename/sha256/暂存区原子落盘）。

---

## 三、L1 Core Provider（必备）

所有 SDK **必须**实现以下 API 与语义：

### 2.1 生命周期 API

| 能力                                    | 说明                                                |
| --------------------------------------- | --------------------------------------------------- |
| `Client(config)`                        | 构造客户端，注入配置                                |
| `registerFunction(descriptor, handler)` | 注册函数及其描述符                                  |
| `connect()`                             | TCP 拨号 + 发送 `ProviderConnectRequest` + 启动心跳 |
| `serve()` / `serveAsync()`              | 持续接受入站调用直到 `stop`                         |
| `stop()` / `close()`                    | 优雅关闭：完成在途请求 → 发送 drain → 关闭连接      |

### 2.2 传输与会话

- 单条 TCP 长连接到 Agent（不监听本地端口）
- 4-byte FrameLength + 8-byte Header + protobuf body
- 首帧必须是 `ProviderConnectRequest`，回应 `ProviderConnectResponse`
- 多路复用请求/响应（按 `RequestID` 配对）
- 默认心跳（60s，可配置）
- 默认自动重连（指数退避 + jitter）

### 2.3 FunctionDescriptor（核心字段，所有 SDK 必须支持）

| 字段      | 类型   | 必填 | 说明                       |
| --------- | ------ | ---- | -------------------------- |
| `id`      | string | 是   | 函数 ID，例如 `player.ban` |
| `version` | string | 是   | 语义化版本                 |

扩展字段（见 L2）：`tags` `summary` `description` `operation_id` `input_schema` `output_schema` `resource` `operation` `capability` `execution` `risk` `enabled` `permission`。

SDK 描述符不承载 UI、菜单、页面分类、多语言标题、页面 schema、组件树、页面 mapping 或布局 DSL。最终页面只在 PageProposal / PageSpec / Page Studio 中确定。

### 2.4 Handler 签名

`handler(context_metadata, payload) -> result`

- `context_metadata`：JSON 字符串（包含 trace、game_id、env、metadata 等平台控制字段）
- `payload`：UTF-8 JSON 字节序列
- `result`：UTF-8 JSON 字符串或字节序列

各语言本地化形态：

| 语言   | handler 签名                                                                       |
| ------ | ---------------------------------------------------------------------------------- |
| Go     | `func(ctx context.Context, payload []byte) ([]byte, error)`                        |
| Python | `Callable[[str, bytes], str \| bytes]`                                             |
| Java   | `FunctionHandler.handle(context: String, payload: String) -> String`               |
| JS/TS  | `(context: string, payload: string) => Promise<string> \| string`                  |
| C++    | `std::function<std::string(const std::string&, const std::string&)>`               |
| C#     | `FunctionHandlerDelegate(FunctionContext context, string payload)`（含同步等价物） |

### 2.5 ClientConfig（核心字段）

| 字段（canonical snake_case） | 必填 | 说明                                     |
| ---------------------------- | ---- | ---------------------------------------- |
| `agent_addr`                 | 是   | Agent TCP 地址                           |
| `service_id`                 | 是   | Provider / 进程标识                      |
| `service_version`            | 否   | Provider 版本，默认 `1.0.0`              |
| `game_id`                    | 否   | 游戏作用域标识（game scope）             |
| `env`                        | 否   | `development` / `staging` / `production` |
| `insecure`                   | 否   | 是否跳过 TLS，默认 `true`（开发友好）    |
| `auto_reconnect`             | 否   | 默认 `true`                              |
| `heartbeat_interval_seconds` | 否   | 默认 60                                  |

> 字段在 Go/C# 用 PascalCase 导出字段、在 Java/JS 用 camelCase、在 Python/C++ 用 snake_case，这是**语言本地规范**，不是命名漂移。

---

## 四、L2 Provider 扩展（可选但语义统一）

| 能力                 | 触发条件                                     | 统一字段/语义                                                                                                                                                                                                                                                  |
| -------------------- | -------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| JSON Schema 校验     | 描述符含 `input_schema` / `output_schema`    | 默认 JSON Schema 格式，校验失败返回标准错误                                                                                                                                                                                                                    |
| Dashboard 能力契约   | 需要让 Server 归一化 Resource/Operation 候选 | 只使用 `resource` / `operation` / `capability` / `execution` / `risk` / `enabled` / `permission`；`summary` / `description` 只用于目录搜索和说明，不作为菜单或页面标题事实源                                                                                   |
| OpenAPI 注册 helper  | 从 OpenAPI 文档批量注册 Provider 函数        | 只解析标准 `operationId/tags/summary/description/requestBody/responses` 和 `x-resource` / `x-operation` / `x-capability` / `x-execution` / `x-risk` / `x-enabled` / `x-permission`；遇到页面 schema、菜单、路由、页面分类、显示文案、组件树或布局 DSL 必须报错 |
| 平台 drain 处理      | Agent 发送 `ProviderDrainRequest`            | 停止接收新请求 → 完成在途 → 返回 `ProviderDrainResponse`                                                                                                                                                                                                       |
| 控制面 manifest 上传 | 配置 `control_addr`                          | 通过 `RegisterCapabilitiesRequest` 推送压缩 manifest                                                                                                                                                                                                           |
| TLS                  | `insecure=false`                             | `ca_file` / `cert_file` / `key_file` / `server_name`                                                                                                                                                                                                           |
| 鉴权                 | 配置 `auth_token`                            | Bearer token，附加到握手 metadata                                                                                                                                                                                                                              |
| 文件传输             | `enable_file_transfer=true`                  | 受白名单（`allowed_extensions` / `allowed_mime_types`）与上限（`max_file_size`）约束                                                                                                                                                                           |

当前 Descriptor v2 / OpenAPI helper 实现状态：

| SDK    | Descriptor v2 字段                        | `RegisterFromOpenAPI` 等价 helper          | 备注                                                      |
| ------ | ----------------------------------------- | ------------------------------------------ | --------------------------------------------------------- |
| Go     | ✅ builder + OpenAPI helper 全字段        | ✅ `function.Registry.RegisterFromOpenAPI` | 基准实现；helper 解析 x-capability/x-execution/x-approval |
| JS/TS  | ✅ 示例已用 capability/execution/approval | ✅ `registerFromOpenAPI`                   | jest 全绿；helper 支持 v2 词表 + continueOnError          |
| Python | ✅ 示例 19 个 descriptor 已用 v2 字段     | ✅ `register_from_openapi`                 | pytest 全绿；risk 别名 medium/low 已收敛为 canonical 词表 |
| Java   | ✅ 示例 19 个 descriptor 已用 v2 字段     | ✅ `OpenAPIImporter`                       | gradle test 全绿；ImportOptions builder                   |
| C++    | ✅ 示例 18 个 descriptor 已用 v2 字段     | ✅ `RegisterFromOpenAPI` 重载              | ctest 全绿；nlohmann_json 解析，无新增依赖                |
| C#     | ✅ 示例 19 个 descriptor 已用 v2 字段     | ✅ `OpenAPIImporter.RegisterFromOpenAPI`   | dotnet test 全绿；System.Text.Json，禁 dynamic            |

六语言 helper 均为**纯本地解析**（不连 server）：operation → descriptor，扩展键 `x-resource`/`x-operation`/`x-permission`/`x-capability`/`x-execution`/`x-risk`/`x-approval`，`ImportOptions{resourcePrefix, tagPrefix, defaultTimeoutMs, continueOnError}` 语义一致（`defaultTimeoutMs` 仅 Go 真正写入 timeout 字段；C++ 声明了 `default_timeout_ms` 但 provider wire 契约无 timeout 字段、不落 descriptor（`sdks/cpp/include/croupier/sdk/openapi_importer.h:24-26`），其余语言为对齐保留位，见各语言文档）。Server 侧 OpenAPI Source 上传是控制台能力，与 SDK 本地 helper 互补。

---

## 五、L3 Invoker（独立调用方能力）

当 SDK 同时提供调用方时，**必须**独立成模块，禁止与 Provider Client 共享配置入口。

统一最小 API：

| 能力                                       | 说明                                                        |
| ------------------------------------------ | ----------------------------------------------------------- |
| `Invoker(config)`                          | 独立构造，使用 HTTP/gRPC 调 Server，不再走 Provider session |
| `invoke(function_id, payload, options)`    | 同步调用，返回 payload 或错误                               |
| `startTask(function_id, payload, options)` | 异步作业，返回 `task_id`                                    |
| `streamTask(task_id)`                      | 流式订阅 `TaskEvent`                                        |
| `cancelTask(task_id)`                      | 取消运行中作业                                              |

当前实现状态：

| SDK    | Invoker 实现                                           |
| ------ | ------------------------------------------------------ |
| Go     | ✅ `NewInvoker` / `NewHTTPInvoker`（Server HTTP API）  |
| Python | ✅ `Invoker` / `SyncInvoker`（Server HTTP API）        |
| Java   | ✅ `CroupierSDK.createInvoker` → `ServerHttpInvoker`   |
| JS     | ✅ `src/invoker.ts`（Server HTTP API）                 |
| C++    | ✅ `CroupierInvoker`（Server HTTP API；拒绝 `tcp://`） |
| C#     | ✅ `CroupierInvoker`（Server HTTP API）                |

写重试门控与结果未知标记（AUD-068）已跨六语言对齐：

| 能力                                          | Go                      | Python                  | Java                          | JS                              | C++                     | C#                                                                         |
| --------------------------------------------- | ----------------------- | ----------------------- | ----------------------------- | ------------------------------- | ----------------------- | -------------------------------------------------------------------------- |
| `RetryConfig.retryWrites`（默认 `false`）     | ✅                      | ✅                      | ✅                            | ✅                              | ✅                      | ✅                                                                         |
| 写请求默认单发（非 GET）                      | ✅                      | ✅                      | ✅                            | ✅                              | ✅                      | ✅                                                                         |
| 读请求保持退避重试                            | ✅                      | ✅                      | ✅                            | ✅                              | ✅                      | ⚠️ 读走裸 `SendAsync`，本就不重试（既有行为，本次未改变）                  |
| 结果未知错误（含状态码/可 `IsResultUnknown`） | ✅ `UnknownResultError` | ✅ `UnknownResultError` | ✅ `ErrorCode.RESULT_UNKNOWN` | ✅ `InvokerError.resultUnknown` | ✅ `ResultUnknownError` | ✅ `ResultUnknownException` / `InvokeResult.ErrorCode == "RESULT_UNKNOWN"` |

待审批响应保留（AUD-069）：HTTP 200 的 `approvalId` + `approvalRequired`/`status=approval_required`
必须被识别为「已提交审批、未派发任务」，不能误判为 `no_task_id` / `no_result`，
也不得标记为 result-unknown。

| 能力                     | Go                         | Python                    | Java                             | JS                                         | C++                        | C#                                 |
| ------------------------ | -------------------------- | ------------------------- | -------------------------------- | ------------------------------------------ | -------------------------- | ---------------------------------- |
| invoke 保留审批凭据      | ✅ `ApprovalRequiredError` | ✅ `PendingApprovalError` | ✅ `ErrorCode.APPROVAL_REQUIRED` | ✅ `InvokeResult.approvalId`               | ✅ `ApprovalRequiredError` | ✅ `InvokeResult.ApprovalRequired` |
| startTask 保留审批状态   | ✅ `Status` 字段           | ✅ `status` 字段          | ✅ `getApprovalStatus()`         | ✅ `InvokerError` code `approval_required` | ✅ `status()`              | ✅ `ApprovalRequiredException`     |
| 缺审批 ID 不凭空合成审批 | ✅                         | ✅                        | ✅                               | ✅                                         | ✅                         | ✅                                 |

---

## 六、L4 语言/引擎扩展（不要求跨语言对齐）

仅在所属 SDK 内文档化，不进入跨语言一致性矩阵：

| SDK  | 扩展能力            | 入口                                                                   |
| ---- | ------------------- | ---------------------------------------------------------------------- |
| C++  | VirtualObject 注册  | 未实现（规划项；本仓无 `RegisterVirtualObject`）                       |
| C++  | Component 注册      | 未实现（规划项；本仓无 `RegisterComponent` / `LoadComponentFromFile`） |
| C++  | 动态插件            | 已实现：`include/croupier/sdk/plugin/dynamic_loader.h` + `src/plugin/dynamic_loader.cpp`（`CMakeLists.txt:314,327`）                    |
| C++  | Lua / Sol2 绑定     | 已实现（条件编译）：`include/croupier/sdk/bindings/lua_binding_sol2.h` + `src/bindings/lua_binding_sol2.cpp`（`CMakeLists.txt:332-333`） |
| C++  | Skynet 集成         | `skynet/`                                                              |
| C#   | DI 集成             | `Extensions/ServiceCollectionExtensions`                               |
| C#   | Unity 适配          | `Unity/CroupierUnityBehaviour`                                         |
| Java | Spring Boot starter | `spring-boot-starter/`                                                 |

---

## 七、README 描述规范

所有 SDK 的 README **必须**：

1. 描述传输层时使用"`sdk-agent subprotocol` 单条 TCP session 客户端"措辞，**不再**写"两层注册系统"、"LocalControlService"、"control.proto"。
2. "核心特性"段落按 L1 能力清单展开，扩展能力单列"可选能力"或"语言扩展"。
3. 涉及 Invoker 必须显式标注是"独立调用方能力"，禁止与 Provider 主流程混在同一个 quick start 里。
4. 字段示例保持本地语言命名规范（Go/C# PascalCase、Java/JS camelCase、Python/C++ snake_case），但**语义**对应本表 `ClientConfig` 字段。
5. 链接到本文件作为功能对照单一事实来源。

---

## 八、各语言 L1 API 表面映射

> 命名风格遵循各语言本地规范；矩阵校验只要求**符号存在**，不要求命名一致。

| L1 能力  | Go                 | Python              | Java                       | JS/TS                  | C++                   | C#                    |
| -------- | ------------------ | ------------------- | -------------------------- | ---------------------- | --------------------- | --------------------- |
| 构造     | `NewClient`        | `CroupierClient`    | `CroupierSDK.createClient` | `createClient`         | `CroupierClient` ctor | `CroupierClient` ctor |
| 注册     | `RegisterFunction` | `register_function` | `registerFunction`         | `registerFunction`     | `RegisterFunction`    | `RegisterFunction`    |
| 建立会话 | `Connect`          | `connect`           | `connect`                  | `connect`              | `Connect`             | `ConnectAsync`        |
| 服务循环 | `Serve`            | `connect` 内联      | `serve` / `serveAsync`     | `serve` / `serveAsync` | `Serve`               | `ServeAsync`          |
| 停止     | `Stop`             | `disconnect`        | `stop`                     | `disconnect`           | `Stop`                | `Stop`                |
| 关闭     | `Close`            | `disconnect`        | `close`                    | `disconnect`           | `Close`               | `Close`               |

### L1 配置字段映射

| 字段（canonical snake_case）                                                                             | Go                  | Python               | Java                | JS                         | C++                  | C#                         |
| -------------------------------------------------------------------------------------------------------- | ------------------- | -------------------- | ------------------- | -------------------------- | -------------------- | -------------------------- |
| `agent_addr`                                                                                             | `AgentAddr`         | `agent_addr`         | `agentAddr`         | `agentAddr`                | `agent_addr`         | `AgentAddr`                |
| `service_id`                                                                                             | `ServiceID`         | `service_id`         | `serviceId`         | `serviceId`                | `service_id`         | `ServiceId`                |
| `service_version`                                                                                        | `ServiceVersion`    | `service_version`    | `serviceVersion`    | `serviceVersion`           | `service_version`    | `ServiceVersion`           |
| `game_id`                                                                                                | `GameID`            | `game_id`            | `gameId`            | `gameId`                   | `game_id`            | `GameId`                   |
| `env`                                                                                                    | `Env`               | `env`                | `env`               | `env`                      | `env`                | `Env`                      |
| `insecure`                                                                                               | `Insecure`          | `insecure`           | `insecure`          | `insecure`                 | `insecure`           | `Insecure`                 |
| `auto_reconnect`                                                                                         | `Reconnect.Enabled` | `auto_reconnect`     | `reconnect`         | `autoReconnect`            | `auto_reconnect`     | `AutoReconnect`            |
| `heartbeat_interval_seconds`                                                                             | `HeartbeatInterval` | `heartbeat_interval` | `heartbeatInterval` | `heartbeatIntervalSeconds` | `heartbeat_interval` | `HeartbeatIntervalSeconds` |
| `instance_metadata`（用户自定义实例 KV，随 `ProviderConnectRequest.metadata` 上报；保留键由 agent 剥离） | `InstanceMetadata`  | ❌                   | ❌                  | `instanceMetadata`         | ❌                   | ❌                         |

### L3 Invoker 能力映射

> 命名统一为 `task` 系列（`startTask` / `streamTask` / `cancelTask`），与 `proto/croupier/sdk/v1/invocation.proto` 对齐。
> 本阶段不保留过期命名：发现后直接删除，不保留别名。

| SDK    | 入口文件                         | 同步调用         | 异步任务         | 任务状态             | 流式事件          | 取消              |
| ------ | -------------------------------- | ---------------- | ---------------- | -------------------- | ----------------- | ----------------- |
| Go     | `pkg/croupier/http_invoker.go`   | `Invoker.Invoke` | `StartTask`      | `GetTaskStatus`      | `StreamTask`      | `CancelTask`      |
| Python | `croupier/invoker.py`            | `Invoker.invoke` | `start_task`     | `get_task_status`    | `stream_task`     | `cancel_task`     |
| Java   | `invoker/ServerHttpInvoker.java` | `invoke`         | `startTask`      | `getTaskStatus`      | `streamTask`      | `cancelTask`      |
| JS     | `src/invoker.ts`                 | `invoke`         | `startTask`      | `getTaskStatus`      | `streamTask`      | `cancelTask`      |
| C++    | `CroupierInvoker`                | `Invoke`         | `StartTask`      | `GetTaskStatus`      | `StreamTask`      | `CancelTask`      |
| C#     | `CroupierInvoker`                | `InvokeAsync`    | `StartTaskAsync` | `GetTaskStatusAsync` | `StreamTaskAsync` | `CancelTaskAsync` |

**命名规则**：

- 所有 SDK 必须使用 `Task` 系列，禁止保留 `Job` 系列入口。
- `scripts/check-sdk-matrix.sh` 的 wire 检查将过期命名视为失败。

---

## 九、版本与变更管理

- 协议层变更：先改 `proto/croupier/sdk/v1/*.proto` + `docs/architecture/sdk-wire-protocol.md`，再更新本表。
- 能力新增：先在本表登记所属层级，再落地到 SDK 实现与 README。
- 跨 SDK 一致性回归：CI 中按本表自动校验各 SDK 是否暴露对应 API（脚本：`scripts/check-sdk-matrix.sh`）。

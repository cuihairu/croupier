# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 交付完成定义（Delivery Definition of Done）— 强制

用户审核前，交付必须同时满足以下全部条件，缺任何一项视为未完成、禁止宣称"已完成"：

1. **编译**：`pnpm --dir web run tsc` 0 错误；涉及 Go 时 `go build ./...` 通过
2. **测试**：`pnpm --dir web test` 与 `go test ./internal/...` 全绿（新功能必须带新用例）
3. **Guard**：`bash scripts/dashboard_vnext_guard.sh`（必须从仓库根执行）PASSED
4. **发布链闭环**：功能若涉及 PageSpec/渲染，创建提案→accept-and-publish 线上验证 spec 字段落库（禁止只验证编辑器/预览侧）
5. **文档同步**：功能/字段变更同步 `docs/architecture/dashboard-page-model.md`（模型）、`docs/architecture/pagespec-protocol.md`（wire）、`docs/dashboard/composite-editor-v3.md`（使用）三层；`cd docs && pnpm build` 通过
6. **部署**：Docker 构建成功 + deploy-self-hosted 完成 + CI Core 全绿后才可宣称上线
7. **边界诚实**：未实现/仅预览可用的行为必须在交付说明与文档「已知边界」中列出，禁止静默丢弃

## Essential Development Commands

**Build System (Makefile-driven):**

```bash
make proto        # Generate protobuf code (make dev 不存在)
make build        # Build all binaries (server, agent) to /bin
make proto        # Generate protobuf code via local protoc (scripts/gen-proto.sh)
make pack         # Generate pack artifacts via protoc-gen-croupier
make test         # Run unit tests with race detection
make clean        # Remove build artifacts and generated code
```

**Local Development Setup:**

```bash
git clone --recursive https://github.com/cuihairu/croupier.git
go mod download
./scripts/dev-certs.sh    # Generate self-signed TLS certs
buf lint proto && make proto  # Lint via buf, generate via local protoc
make build               # Build binaries
```

**Testing:**

```bash
make test                 # All tests with race detection
go test ./internal/...    # Subset testing
./bin/croupier-server --config configs/server.yaml validate      # Config validation
```

**Code Style:**

```bash
gofmt -w .                # Format all Go files
gofmt -l .                # List files that need formatting
```

**TypeScript Type Safety (Mandatory):**

**Localized Text Contract (Mandatory):**

后端唯一契约为 `spec.LocalizedText = map[BCP47-locale]string`，即 key 必须是 `"zh-CN"` / `"en-US"`。

- 前端 `web/src/types/dashboard.ts` 的 `LocalizedText` 是唯一类型定义；禁止任何模块再声明自有本地化类型或自造短 key（`zh` / `en` / `zh_cn`）。
- Service 边界必须经 `normalizeLocalizedText`（`web/src/services/api/functions-enhanced.ts`）归一：任何输入形态（BCP47、遗留短 key、裸字符串）统一输出 `{ "zh-CN", "en-US" }`。
- 渲染必须走 `web/src/utils/localizedText.ts` 的 `localizedText(value, locale, fallback)`，禁止在组件内内联 `value['zh-CN'] || ...` 之类的取值链。
- 新增 API/DTO 的本地化字段 review 时按上述三条检查；出现第二份 LocalizedText 定义或组件内取值链视为 review failure。

**NEVER use `any` type in TypeScript/React code.** This is strictly prohibited.

Instead:

- Use proper interface/type definitions from API services
- Use `unknown` for truly unknown types, then narrow with type guards
- Use generics like `Record<string, JSONValue>` for dynamic objects
- Import specific types from libraries: `import type { UploadProps } from 'antd'`
- Use `as` type assertions only when you know the exact type
- Define proper interfaces for component props and state

Examples:

```typescript
// ❌ WRONG - never do this
const handleUpload = async (options: any) => { ... }
const data: any = response;

// ✅ CORRECT - use proper types
const handleUpload: UploadProps['customRequest'] = async (options) => { ... }
const data: Record<string, JSONValue> = response;
```

If you encounter a type error, fix it by:

1. Checking the actual type from the library/API
2. Defining a proper interface if one doesn't exist
3. Using type narrowing or assertions with known types

**SDK Conformance:**

```bash
./scripts/check-sdk-matrix.sh   # Verify each SDK exposes L1 APIs from sdks/SDK_FEATURE_MATRIX.md
```

**IMPORTANT: Before committing any changes, ALWAYS run `gofmt -w .` to ensure all Go files are properly formatted.**

## Architecture Overview

Source status reviewed 2026-10-29: [runtime evidence](docs/architecture/runtime-topology.md) distinguishes implemented wiring from targets. High-risk production readiness is not established: task/schedule governance, policy-failure handling and schedule pre-dispatch claims remain open (ARCH-023–027). See docs/review/code-todo-alignment-2026-10-29.md.

These are logical concerns, not three deployed services:

1. **Permission Control Layer** - RBAC/ABAC system independent of game logic
2. **Game Control Layer** - Function registration-driven game operations
3. **Observable Display Layer** - Descriptor-driven UI generation

### Core Components

**Server** (`internal/server/`)

- One modular Server with HTTP REST (18780) and Agent control TCP (19090). SDK Providers dial sidecar (19091). These links use custom TCP/protobuf; plugin children separately use local go-plugin gRPC.
- ControlService handles registration; internal/platform/functioninvoke and dispatch govern/route execution inside Server. Approvals use SQLStore with CAS state transitions; cluster interconnect uses mTLS when `cluster.interconnectTls` is configured (peer-certificate identity), falling back to plaintext TCP otherwise.
- Features: load balancing, RBAC, audit chain, approval workflows, multi-game scoping, HA multi-instance (cluster member table + owner forwarding)

**Agents** (`agents/`, `internal/app/agent`, `cmd/*-agent`)

- Distributed proxy in game networks, outbound TCP connection (self-built transport/tcp, length-prefix framing + protobuf) to Server
- sidecar-only local TCP listener (19091) for game server function registration
- Bidirectional tunnel support for request/response multiplexing
- sidecar task execution/cancellation exists; durable duplicate-Start protection and event replay are incomplete. ProviderDrain logs/ACKs without draining. capture/synthetics/devops are separate roles; devops console relay remains incomplete.

### Data Flow Pattern

```
Web UI → optional nginx L7 → Server HTTP
Agent → optional HAProxy L4 → Server control (Agent dials)
Game process + SDK → sidecar provider (SDK dials)
Server → Agent → SDK requests reuse these bidirectional sessions
```

## Key Development Patterns

**Protocol-First Development:**

- Session messages are defined in proto/; REST handlers/contracts are implemented in internal/api/
- Custom protoc plugin (`protoc-gen-croupier`) generates pack artifacts
- Go protobuf output is committed under pkg/pb/; use scripts/gen-proto.sh

**CRITICAL: Protobuf Code Generation**

- **ALWAYS** use `make proto` (scripts/gen-proto.sh) to generate protobuf code
- Generation is fully **local**: protoc 34.x + protoc-gen-go v1.36.11 (no buf registry / remote plugins)
- Buf is used only for `buf lint proto` (built-in WKT, no network)
- protoc-gen-go version is pinned to match the protobuf 4.25.x API used by pkg/pb

**Descriptor-Driven Architecture:**

- Functions defined via protobuf + JSON Schema descriptors
- UI auto-generates forms, validation, and permission checks from single source
- Function packs (`.tgz`) bundle descriptors, schemas, and UI plugins

**Configuration Management:**

- Multi-layer: YAML → includes → profiles → env vars → CLI flags
- Environment prefixes: `CROUPIER_SERVER_*`, `CROUPIER_AGENT_*`
- Config validation: `./croupier config test`

**Idempotency & Task Model:**

- Page execution has DB idempotency records; this does not guarantee exactly-once game side effects or durable task replay. Game-side receipts/deduplication need a separate contract.
- Async tasks with event streaming (progress/logs/done/error)
- Task cancellation via `CancelTask` RPC

**Build Tags for Features:**

- `no_go_plugin` trims local plugin hosting. SQLStore existence does not mean approvals are wired to durable storage; inspect ServiceContext and actual build constraints.

## Project Structure Essentials

```
cmd/                      # Binary entry points (server, agent, unified CLI)
proto/                    # Protobuf definitions (Buf workspace)
internal/server/          # Server business logic (control, function, http, registry)
internal/agent/           # Agent logic (tunnel, local server, jobs)
internal/security/          # RBAC, JWT, TOTP, identity providers (local/LDAP/OIDC)
internal/api/               # REST API handlers (auth, admin, role, permission, approval, audit, ...)
core/                     # Shared packages, explicitly composed by roles
agents/sidecar/           # Provider sessions and task execution
internal/platform/dispatch/ # Scoped selection, task routing and owner forwarding
sdks/                     # Multi-language SDKs (go, python, java, js, cpp, csharp)
                          # Feature matrix: sdks/SDK_FEATURE_MATRIX.md (single source of truth)
                          # Wire protocol: docs/architecture/sdk-wire-protocol.md
web/ and mobile/          # Operator clients (Umi/React and Flutter)
configs/                  # Configuration templates and examples
examples/                 # Demo game servers and invokers
```

## Important Implementation Details

**Security Architecture:**

- TLS for inter-service communication (self-built TCP transport, TLS optional per config; prod should enable)
- Field-level masking for sensitive data in audit logs
- Two-person rule enforcement for high-risk operations
- Audit chain with hash-based integrity

**Single-Company Scope Model:**

- Croupier is not a SaaS multi-tenant platform; it assumes one game company with multiple games
- All operations are scoped by `game_id`/`env` for game/environment isolation
- Routing validates gameId + env and candidate sessions; DB snapshots do not replace live connections
- HTTP headers `X-Game-ID`/`X-Env` propagated through call chain

**Database-per-Game Architecture:**

- When `database.multiGame: true` is set, each `(game_id, env)` pair gets its own physical database (e.g. `game_demo_prod`)
- The configured `database.dataSource` is the **meta database** (`croupier_meta`) holding users, roles, games registry, `game_envs` bindings, audit, extensions, etc.
- `internal/db/router.Router` lazily opens and caches per-game `*gorm.DB` connections, auto-creating and migrating each game database on first use
- `internal/db/dbctx` carries the per-request DB override via `context.Context`; game-scoped models call `dbctx.Resolve(ctx, m.db)` to pick the right connection
- `svc.GameDBMiddleware` resolves the game DB from `X-Game-ID`/`X-Env` headers and injects it into the request context
- Game-scoped models (Player, Function, Ticket, Analytics, Task, ConfigVersion, etc.) live in per-game databases; meta models (Admin, Game, Role, Audit, Extension) stay in the meta DB
- The game_envs binding and calculated physical DB name currently have separate sources; legacy/custom mappings require verification (ARCH-006)
- When `multiGame: false` (default for dev/CI), all tables coexist in a single database with `game_id` columns for row-level isolation

**Load Balancing Abstraction:**

- Strategy interface with multiple implementations
- Health checking integrated with agent selection
- Supports routing modes: lb, broadcast, targeted, hash

## Testing Approach

Unit tests focus on:

- RBAC policy grant/deny logic (`internal/security/rbac/`)
- Task states and cancellation (`agents/sidecar/task_runner.go`)
- Sensitive field masking (`internal/api/` response helpers)
- Pack import/export workflows
- Registry agent session management

Integration examples in `examples/` demonstrate end-to-end flows from function registration through UI invocation.

## API Response Contract (Mandatory)

All HTTP APIs must follow one response contract. Do not mix envelope and non-envelope styles.

### 1) Success Response

- Use standard HTTP status code (`200/201/204`).
- Return business payload directly as JSON object/array.
- Do **not** wrap success payload in `{ "code": ..., "message": ..., "data": ... }`.

Examples:

- `200 OK` + `{ "id": 1, "name": "admin" }`
- `200 OK` + `{ "items": [...], "total": 10 }`
- `204 No Content` with empty body

### 2) Error Response

- Use standard HTTP error status (`400/401/403/404/409/422/500`).
- Body uses unified error object:
  - `error`: stable machine-readable code (snake_case)
  - `message`: human-readable message
  - `details` (optional): structured validation/business detail

Example:

- `401 Unauthorized` + `{ "error": "unauthorized", "message": "未授权" }`

### 3) Frontend Error Handling Contract

HTTP status and response body have different responsibilities. Do not duplicate them.

- HTTP status expresses the error class:
  - `400`: invalid request / validation error
  - `401`: unauthenticated / token invalid
  - `403`: authenticated but forbidden
  - `404`: resource not found
  - `409`: conflict
  - `422`: semantically invalid but well-formed request
  - `500`: internal server error
- Response body expresses the readable and structured error detail:
  - `error`: stable code for frontend branching
  - `message`: user-facing error text
  - `details`: optional structured payload for form fields or extra diagnostics

Recommended examples:

- `400 Bad Request`

```json
{
  "error": "validation_failed",
  "message": "请求参数无效",
  "details": {
    "gameId": "不能为空"
  }
}
```

- `401 Unauthorized`

```json
{
  "error": "unauthorized",
  "message": "未授权"
}
```

- `409 Conflict`

```json
{
  "error": "conflict",
  "message": "资源状态冲突"
}
```

Frontend rules:

- Route and global handling should primarily branch on HTTP status.
- UI text should come from `message`.
- Stable client logic should branch on `error`, not on localized `message`.
- Form-level rendering should read `details` when present.
- Do not require frontend to read a business `code` field when HTTP status already exists.

### 4) Explicit Exceptions

- SSE endpoints must return `text/event-stream` (not JSON envelope).
- Health/readiness probes may return minimal payload (for example `{ "status": "ok" }`).
- File/binary download endpoints follow content-type requirements instead of JSON.

### 5) Implementation Rules

- Prefer `internal/common/response` for API handlers.
- Do not introduce new handlers based on `internal/pkg2/response` envelope style.
- Middleware auth failures must keep the same JSON error shape as above.
- New APIs must keep response shape consistent with existing REST handlers in `internal/api`.

### 6) CI/Review Checklist

Before merge, scan for direct ad-hoc response writes:

```bash
rg -n "\bc\.(JSON|IndentedJSON|String|Data|PureJSON|XML|YAML|ProtoBuf)\(" internal --glob "!**/*_test.go"
```

Any new direct write must be justified as an exception (SSE/health/binary), otherwise refactor to unified response helpers.

## Configuration Contract (Mandatory)

Configuration naming must be standardized. Do not invent new casing per file or per module.

This repository previously drifted into mixed styles such as `Server` vs `storage`, `Driver` vs `driver`, `Dir` vs `dir`, `Enabled` vs `enabled`. That is invalid going forward.

### 1) Canonical Naming Rules

- YAML keys: `lowerCamelCase`
- JSON keys: `lowerCamelCase`
- Go struct fields: `PascalCase`
- Environment variables: `UPPER_SNAKE_CASE`
- CLI flags: `kebab-case`

Examples:

```yaml
server:
  host: 0.0.0.0
  port: 18780
  timeout: 600000
  mode: dev

database:
  driver: mysql
  dataSource: xxx

storage:
  driver: file
  baseDir: data/uploads

cache:
  enabled: true
  type: redis
```

### 2) Implementation Rules

- New config structs must use `yaml:"lowerCamelCase"` and `json:"lowerCamelCase"`.
- Do not add new config tags using `Server`, `Driver`, `Dir`, `Enabled`, `BaseDir` style keys.
- Do not mix uppercase and lowercase siblings in the same config object.
- Config examples under `configs/*.yaml` must use canonical keys only.
- If old configs already exist, backward compatibility must be handled in code, not by continuing to write new examples in legacy style.

### 3) Backward Compatibility Rules

- Legacy config keys may be tolerated only in compatibility parsing code.
- Compatibility exists only to avoid breaking old deployments.
- Compatibility code must not become the new documentation standard.
- All docs, examples, generated templates, and new tests must use canonical `lowerCamelCase`.

### 4) Review Checklist

Before merge, check for mixed or legacy config naming:

```bash
rg -n 'yaml:"[A-Z]' internal/config
rg -n '^\s+[A-Z][A-Za-z0-9]*:' configs/*.yaml configs/**/*.yaml
```

If a change introduces new uppercase YAML keys, it is a review failure unless the file is explicitly a legacy compatibility fixture.

## Contract Field Naming (Mandatory)

FunctionContract 及所有对外暴露的 JSON/SDK 契约字段名必须统一 `lowerCamelCase`。此仓库此前因 proto 字段名（snake_case）被直接透传为 SDK/JSON 键名而产生漂移（如 `input_schema`），该做法已废弃。

规范来源：`docs/architecture/openapi-sdk-descriptor-v2.md` 的「命名约定」小节。

### 1) Canonical Rules

- 契约字段（`inputSchema`、`outputSchema`、`approvalRequired`、`policyKey` 等）在所有文档、示例、REST payload、SDK 表层一律 `lowerCamelCase`。
- proto 字段名的 snake_case 仅允许出现在 `.proto` 文件内部（protobuf 官方风格）；其生成 `json_name` 必须为 `lowerCamelCase`，文档引用时禁止把 proto 字段名当作契约键名（允许显式的「对应 proto 字段名 X」对照注释）。
- 序列化边界必须输出 lowerCamelCase 契约键：REST payload、SDK 产出的 JSON/manifest、proto `json_name`。语言原生标识符遵循各自惯例（Go 导出字段 PascalCase 配 lowerCamelCase json tag；Python dataclass/kwargs 按 PEP8 snake_case；C++ 成员 snake_case；TS/JS 与 Java/C# 属性即契约键本身，用 lowerCamelCase），不得把语言的内部命名直接透传为契约键。
- 业务 payload 内部（JSON Schema properties、游戏业务数据）不属于平台契约，命名由游戏方自行决定。
- 枚举字符串值（如 `input_schema_stale`）是机器标识符，不属于本规则范围。

### 2) Implementation Rules

- 新增 REST DTO、SDK descriptor 字段时禁止 `json:"snake_case"` 形式的契约键。
- **禁止兼容旧键**：发现漂移时直接改名为 canonical 键，并在同一变更内更新全部调用方（含 web 子模块、SDK 示例与测试）；不得为旧键保留兼容解析、双读或别名映射。兼容层只会让错误命名永久化。
- 更新 SDK 字段名时，同 PR 内必须同步更新对应 `docs/sdks/<lang>/` 指南，保持文档与代码一致。

### 3) Review Checklist

Before merge, scan for snake_case contract keys leaking to JSON/SDK surfaces or docs:

```bash
rg -n 'json:"[a-z]+_[a-zA-Z]+"' internal sdks --glob '!**/*_test.go' --glob '!**/generated/**' --glob '!**/_pb2*' --glob '!gen/**' --glob '!**/pkg/pb/**'
rg -n '`input_schema`|`output_schema`|`approval_required`|`approval_policy_key`' docs --glob '!docs/archive/**' --glob '!docs/sdks/**'
```

New occurrences are review failures unless they are explicit legacy compatibility code or annotated proto-name references.

## Database Schema Migration Contract (Mandatory)

模型（`internal/model/`）加字段或加新表 **不等于迁移完成**。存量库过 0001 baseline 后不再跑 gorm AutoMigrate——线上 postgres 的表结构演进只认 `internal/svc/migrations.go` 注册的 goose 编号迁移。四起同族线上事故（0021 prev_schema / 0022 display / 0023 params,digest / 0027 menu_items+menu_id）的共同根因都是「模型改了、迁移漏配」。

### 1) Canonical Rules

- 模型加列 → 必须新增编号迁移，逐列 `Migrator().HasColumn` + `AddColumn` 补列（0015/0016/0021/0025/0027 模式）。**禁止对整模型 AutoMigrate**：存量表唯一约束名与模型 `uniqueIndex` 默认名漂移，AutoMigrate 的索引对齐在 postgres 直接 panic（0023 事故：部署即双实例 crashloop ~15 分钟）。
- 模型加新表 → 编号迁移内 `HasTable` 检查后 `CreateTable`（0019 announcements 先例；新建表无存量约束名漂移问题）。
- 迁移必须幂等（列/表已存在时跳过）、缺表跳过（fanout 重放到无该表的库不报错、不建空壳）。
- 新增迁移同 PR 内必须三处同步：
  1. `internal/svc/migrations.go`：迁移函数 + `registerSvcMigrations` 注册 + 文件头版本清单注释
  2. `internal/db/migrate/migrate.go`：`MinimumRequiredVersion` bump 到新编号
  3. `internal/db/migrate/migrate_test.go`：合成迁移清单（mapFS probe 条目）与版本断言同步
- 回归用例必须复刻存量形态：DropColumn/DropTable 模拟过 baseline 的老库（`TestGoMigrations_MenuItemTablesCatchUp`），或手工 CREATE TABLE 带老式约束名（`TestComponentTemplateColumnsMigration_LegacyTableShape`）——AutoMigrate 建出的新表测不出存量库行为。
- 运维要点：迁移失败不记 goose 版本（库停旧版），修复版部署时同版本号会干净重跑，无需 bump。

### 2) Why CI Cannot Catch This

sqlite/dev/CI 环境建库走 `model.AutoMigrateGame`（全表全列，模型即真值），只有线上 postgres 走 goose 链——**迁移漏配时本地全绿、上线即断**，且炸点是最早触达该列/该表的写路径（0027 实证：menus API 全部 500、页面保存/发布链 SQLSTATE 42703 整体中断，发布链 smoke 才暴露）。

### 3) Review Checklist

模型文件出现变更时，review 第一问：**编号迁移在哪**。

```bash
CHANGED=$(git diff --name-only origin/main...HEAD)
echo "$CHANGED" | grep -E 'internal/model/'      # 有输出 → 下一条必须有输出，否则 review failure
echo "$CHANGED" | grep -E 'internal/(svc/migrations\.go|db/migrate/migrate\.go)'
```

`internal/model/` 与迁移文件必须同 PR 出现（纯索引/tag 调整也不例外）。

本节同样约束 `gorm:"index/uniqueIndex"` 变更、`TableName()` 改名、以及任何 column tag 调整——它们都改变存量库所期望的 schema。

## Package Import Boundaries (Mandatory)

`internal/platform/registry` 包**任何文件都不得 import `internal/model`**：`model/agent_session_model.go` 反向 import registry（既成事实，非可顺手拆除），Go 不允许环。两个坑一次说清：

### 1) 业务代码：匿名 struct + `Table()` 直达表

registry 内需要读写 model 定义的表时，定义包内匿名 row struct + `Table("表名")` 直达（先例：`store.go` 的 `writeToDB` 用 `Table("agent_sessions")` + `clause.OnConflict`；`store_sdkfloor.go` 的 `sdkVersionHwmRow`）。匿名 struct 的**列集必须与 model 定义两侧手动同步**（列 drift 是静默的），并在注释标明「mirrors model.Xxx（列集变更需两侧同步）」。

`internal/svc/migrations.go` import model 无环，不受本节限制。

### 2) 测试代码：必须外部测试包

`package registry` 的同包 `_test.go` import model 照样报 `import cycle not allowed in test`——测试须写成外部测试包 `package registry_test`（先例：`store_transaction_integration_test.go`、`store_sdkfloor_test.go`）。外部包访问不了包私有成员（如 `s.db`），断言用构造时保留的句柄或行为面验证。

### 3) Review Checklist

registry 包新增持久化访问时检查：无 `internal/model` import；匿名 row struct 有 mirrors 注释；测试文件是 `package registry_test`。

## Local Player Write Freeze (GAME-007 Phase A, ADR 0002 Proposed)

ADR 0002 尚未 Accepted，不改表结构、不改迁移、不改运行时行为，但本地经济/封禁写路径已冻结新增依赖：

- `PlayerModel.UpdateBalance / BanPlayer / SuspendPlayer / ActivatePlayer`（以及 `PlayerModel.Update` 写 `balance`/`status`）仅属本地演示/辅助态，**绝不**代表游戏货币或游戏封禁；真实发放/封禁必须走游戏函数与平台调用链。
- 存量唯一调用方白名单为 `internal/api/player/service.go`；新增生产调用一律 review failure，由 `bash scripts/check_local_player_writes.sh` 拦截（自测 `scripts/check_local_player_writes_test.sh`，已挂 CI）。

## Operational Notes（CI 与线上速记）

- **CI - Dashboard 失败先判形态**：jest 全量在慢机上是「15 分钟 step 超时」不是用例失败——日志尾部 `##[error]...has timed out after 15 minutes`、无失败用例名、每文件 10-17s。属环境性慢，`gh run rerun <id> --failed` 即过，勿当回归 bisect。真失败先 grep `✕|FAIL|Tests:`。
- **线上 postgres 是单库模式**：库名就是 `croupier`（所有表同库，非 multiGame 的 `croupier_meta` + `game_demo_*` 分库）。排查 SQL 别猜库名：`ssh runner-docker "docker exec croupier-postgres psql -U croupier -d croupier -c '...'"`。编号迁移（goose）在 server 启动时自动跑。
- **`docker compose --profile sdk-examples up -d` 是隐式全栈更新**：pull 拉到最新 main 镜像后会级联 recreate server/agent/dashboard——效果等同一次部署（新功能 + 迁移直接上线）。只想重建 demo 容器时，pull/up 显式限定六个 demo 服务名；接受级联则验证新迁移落表即可。

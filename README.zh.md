<p align="center">
  <img src="docs/public/logo.png" alt="Croupier Logo" width="64"/>
</p>

<h1 align="center">Croupier</h1>

<p align="center">
<img src="https://github.com/cuihairu/croupier/actions/workflows/ci.yml/badge.svg" alt="CI"/> <img src="https://github.com/cuihairu/croupier/actions/workflows/nightly.yml/badge.svg" alt="Nightly Build"/> <img src="https://github.com/cuihairu/croupier/actions/workflows/docs-pages.yml/badge.svg" alt="Docs"/> <img src="https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?t=1789350127" alt="codecov"/> <img src="https://img.shields.io/badge/license-Apache%202.0-blue.svg" alt="License"/> <img src="https://img.shields.io/badge/go-1.27.4+-green.svg" alt="Go Version"/> <img src="https://img.shields.io/badge/SDK-Go-00ADD8?logo=go&logoColor=white" alt="SDK Go"/> <img src="https://img.shields.io/badge/SDK-C%23-239120?logo=csharp&logoColor=white" alt="SDK C#"/> <img src="https://img.shields.io/badge/SDK-C%2B%2B-00599C?logo=cplusplus&logoColor=white" alt="SDK C++"/> <img src="https://img.shields.io/badge/SDK-Java-b07219?logo=openjdk&logoColor=white" alt="SDK Java"/> <img src="https://img.shields.io/badge/SDK-JavaScript-F7DF1E?logo=javascript&logoColor=black" alt="SDK JavaScript"/> <img src="https://img.shields.io/badge/SDK-Python-3776AB?logo=python&logoColor=white" alt="SDK Python"/> <a href="https://cuihairu.github.io/croupier/zh/"><img src="https://img.shields.io/badge/%E6%96%87%E6%A1%A3-blue" alt="文档"></a>
</p>

<p align="center"><a href="README.md">English</a> | <a href="README.zh.md">中文</a></p>

Croupier 是面向游戏运营与控制场景的 Server / Agent / SDK 平台，默认服务于单一游戏公司内部的多个游戏与多个环境。当前架构已经收敛到“统一 session 传输”方向：

- `Agent <-> Server`：默认采用 `TCP session`；`TLS` 为可选开启——agent 以 `server` 块的 TLS 字段（`insecure`/`serverName`/`insecureSkipVerify`）拨向 Server 的 `control.cert/key/ca`；Server→Agent 派发复用同一条加密会话（`agentDispatch.toAgentTLS` 已解析但当前不生效），随附开发模板默认为明文
- `SDK <-> Agent`：默认采用 `TCP session`，默认不启用 `TLS`，按需开启
- 两条链路共享同一套 session 传输基座，只在首条握手消息和业务语义上区分子协议

## 在线演示

地址：https://croupier.cuihairu.site/

| 账号    | 密码       |
| ------- | ---------- |
| `admin` | `admin123` |

> [演示环境，全部为假数据，会不定期重置。请勿填写任何真实信息。]

## Highlights

- 单公司、多游戏、多环境作用域模型：标准业务边界是 `gameId + env`
- 业务作用域与运行目标分离：`scope` 表达归属，`target` 表达部署与执行位置
- 统一的函数注册、调度、调用与作业模型
- 轻量 session 传输：单连接、双向请求、可重连、可背压、可摘流
- JSON payload + protobuf 信封，兼顾跨语言一致性与接入成本
- JSON Schema 能力契约 + Ant Design Pro/ProComponents 驱动的生成式控制台 UI

## 支持的数据库

| 数据库     | 驱动                       | 适用场景             |
| ---------- | -------------------------- | -------------------- |
| SQLite     | `glebarez/sqlite`          | 开发、测试、小型部署 |
| MySQL      | `gorm.io/driver/mysql`     | 生产环境（推荐）     |
| PostgreSQL | `gorm.io/driver/postgres`  | 生产环境             |
| SQL Server | `gorm.io/driver/sqlserver` | 企业环境             |

各库 DSN 配置示例见[服务端配置说明](docs/zh/operations/config-server.md)。

## Agent 职能与下载

| 类型       | 职能                                      | 当前交付                                                                          |
| ---------- | ----------------------------------------- | --------------------------------------------------------------------------------- |
| sidecar    | 游戏函数注册/调用、任务转发与游戏旁挂观测 | `croupier-agent`，监管接线/调度与更新生命周期/函数插件已交付                      |
| devops     | 内网白名单远程会话与审计                  | `devops-agent`，SSH 会话与回放存档已交付；RDP/VNC 待接                            |
| capture    | 数据库 CDC、过滤/规则与告警               | `capture-agent`，MySQL/Mongo/PG 连接器与位点/告警可靠性已交付；源 schema 历史待做 |
| synthetics | 游戏及第三方外部探测、多语言插件宿主      | `synthetics-agent`，HTTP/ICMP 探测与 Python/JS 插件宿主、凭证边界已交付（TCP 目标与 Go 插件宿主未实现） |

各实例显式配置 `gameId/env`。角色选型、部署与 nightly 独立包见 [Agent 指南](docs/zh/operations/agent-comparison.md)，公共能力和源码归位见 [目录边界](docs/zh/development/agent-runtime-layout.md)。新增独立包需发布工作流成功运行后可下载；ARMv7 只提供 sidecar/devops。

## SDK 生态

所有官方 SDK 已整合到 monorepo 的 `sdks/` 目录下统一维护。

### 官方 SDK

| 语言   | 目录           | Build                                                                                                                                                                    | Coverage                                                                                                                                    | Docs                            |
| ------ | -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------- |
| Go     | `sdks/go/`     | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-go.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-go.yml)         | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=go-sdk)](https://codecov.io/gh/cuihairu/croupier)     | [README](sdks/go/README.md)     |
| C#     | `sdks/csharp/` | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-csharp.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-csharp.yml) | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=csharp-sdk)](https://codecov.io/gh/cuihairu/croupier) | [README](sdks/csharp/README.md) |
| Java   | `sdks/java/`   | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-java.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-java.yml)     | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=java-sdk)](https://codecov.io/gh/cuihairu/croupier)   | [README](sdks/java/README.md)   |
| C++    | `sdks/cpp/`    | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-cpp.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-cpp.yml)       | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=cpp-sdk)](https://codecov.io/gh/cuihairu/croupier)    | [README](sdks/cpp/README.md)    |
| Python | `sdks/python/` | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-python.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-python.yml) | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=python-sdk)](https://codecov.io/gh/cuihairu/croupier) | [README](sdks/python/README.md) |
| JS/TS  | `sdks/js/`     | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-js.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-sdk-js.yml)         | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=js-sdk)](https://codecov.io/gh/cuihairu/croupier)     | [README](sdks/js/README.md)     |

### Web 控制台（Dashboard）

| 模块      | 目录   | Build                                                                                                                                                                  | Coverage                                                                                                                                       |
| --------- | ------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| Dashboard | `web/` | [![Build](https://github.com/cuihairu/croupier/actions/workflows/ci-dashboard.yml/badge.svg)](https://github.com/cuihairu/croupier/actions/workflows/ci-dashboard.yml) | [![Coverage](https://codecov.io/gh/cuihairu/croupier/branch/main/graph/badge.svg?flag=web-dashboard)](https://codecov.io/gh/cuihairu/croupier) |

### MCP Server（AI Agent 工具）

`croupier-server mcp` 经 Model Context Protocol（stdio）把控制面开放给 AI agent：只读 `list_sessions` / `query_jobs` 加同步 `invoke_function`，scope 钉死单游戏、操作者身份下全程审计。游戏侧写工具（封禁/补偿/订单）等 GAME-009/010 凭据协议落地前有意缺位。见 [MCP server 指南](docs/zh/guide/integrations/mcp-server.md)。

## 架构

> 游戏后台当前成熟度：真实高风险写操作尚未达到可批准的生产稳定性。[代码与 TODO 复审](docs/review/code-todo-alignment-2026-10-29.md)记录多入口治理、策略故障、重复调度及游戏执行凭据缺口。

![Croupier zh architecture](docs/public/architecture/system-zh.svg)

[Full SVG / 完整 SVG](docs/public/architecture/system-zh.svg) · [Runtime evidence / 运行依据](docs/zh/architecture/runtime-topology.md)

主执行链：控制台（Web）→ Server（控制面，可多实例 HA）→ Agent（游戏 VPC 代理）→ Game Server / SDK。
入口按受众分离：Web 控制台走 L7（HTTP API / SSE），Agent 走内网 L4（TCP 长连接）。

详见 [系统架构总览](docs/zh/architecture/index.md)与[负载均衡选型](docs/zh/operations/load-balancing.md)。

## 底座来源

Croupier 不是 fork，是一层控制面业务系统，底层全部站在开源组件上（版本以 `go.mod` / `web/package.json` 为准）：

- 服务端：Go 1.27，HTTP 用 [Gin](https://github.com/gin-gonic/gin)，ORM 用 [GORM](https://gorm.io)（MySQL / PostgreSQL / SQL Server / glebarez SQLite 四驱动），权限判定用 [Casbin](https://casbin.org)，编号迁移用 goose
- 传输：Agent↔Server、SDK↔Agent 的 TCP session 基于Go 标准库 `net` + `crypto/tls` 实现（长度前缀分帧、protobuf 信封），这两条链路未引入 gRPC；插件子进程另用本地 go-plugin gRPC。传输选型决策记录见 [adr/0001-transport.md](docs/zh/architecture/adr/0001-transport.md)
- 可观测：[OpenTelemetry](https://opentelemetry.io) Go SDK + OTLP HTTP exporter 上报
- 控制台：基于 [Umi Max](https://umijs.org) 与 [Ant Design](https://ant.design) / ProComponents 构建，JSON Schema 表单由 [RJSF](https://rjsf.github.io/react-jsonschema-form/) 驱动，编辑器用 [Monaco](https://microsoft.github.io/monaco-editor/)
- 协议与工具链：[protobuf](https://protobuf.dev)（protoc 全本地生成）+ [buf](https://buf.build) lint

## Session 模型

Croupier 当前的核心传输抽象是轻量的应用层 session，不采用`历史消息模式`：

- 一条可靠长连接
- 首条消息完成身份与能力协商
- 同一连接上双向发起新请求
- 多个并发 in-flight 请求复用
- heartbeat / reconnect / drain / backpressure

这也是为什么当前文档中会出现两个术语：

- `shared session runtime`
  - 指共享的传输基座：`tcp/tls + framing + mux + reconnect + heartbeat + drain`
- `subprotocol`
  - 指运行在该基座上的不同子协议
  - 例如：
    - `sdk-agent subprotocol`
    - `agent-server subprotocol`

`subprotocol` 是应用层协议变体：与前者共享同一套 session 运行时，只有握手消息、注册内容和路由语义不同。

## Scope 模型

Croupier 不采用 SaaS 多租户抽象。标准业务作用域为：

- `gameId`：游戏标识。分层形态：REST/SDK 契约键 `gameId`，HTTP 头 `X-Game-ID`，proto 字段与 DB 列 `game_id`
- `env`：逻辑环境标识，如 `dev`、`staging`、`prod`

这里的 `env` 表达的是生命周期阶段，不直接等于具体数据库、集群或节点。物理部署与运行位置应通过单独的 `target`、`node`、`agent` 等抽象表达，而不是混入 `env`。

## 文档入口

- 架构总览：[docs/zh/architecture/index.md](docs/zh/architecture/index.md)
- 统一 SDK 文档：[docs/zh/sdks/index.md](docs/zh/sdks/index.md)
- SDK 能力矩阵：[docs/zh/sdks/sdk-parity-matrix.md](docs/zh/sdks/sdk-parity-matrix.md)
- SDK 代码入口：[sdks/README.md](sdks/README.md)

## 发布约定

- Server / Agent 发布标签使用 `v*`，例如 `v0.2.0`
- SDK 发布标签使用带语言前缀的格式：
  - `sdk-js-v0.1.0`
  - `sdk-python-v0.1.0`
  - `sdk-go-v0.1.0`
  - `sdk-java-v0.1.0`
  - `sdk-cpp-v0.1.0`
- 这样可以避免 monorepo 中一个标签误触发所有发布 workflow

## 仓库导航

| 组件             | 位置                  | 说明                                            |
| ---------------- | --------------------- | ----------------------------------------------- |
| Server / Agent   | `cmd/`, `internal/`   | 控制面、代理、调度、审计、注册与作业            |
| Proto            | `proto/`              | protobuf 定义与生成入口（单源）                 |
| SDKs             | `sdks/`               | 多语言 SDK（go, js, python, java, csharp, cpp） |
| Dashboard        | `web/`                | Web 控制台（React + Ant Design）                |
| Examples / Tools | `examples/`, `tools/` | 示例和辅助工具                                  |
| Mobile           | `mobile/`             | Flutter 移动端（Android/iOS）                   |
| Docs             | `docs/`               | 架构、指南、API 与 SDK 文档                     |

## 一键安装 Agent

在游戏服务器上一条命令安装 croupier-agent（自动识别系统与 CPU 架构，产物匿名直下，重跑即升级）：

Linux（x86_64 / ARM64 / ARMv7）：

```bash
curl -fsSL https://raw.githubusercontent.com/cuihairu/croupier/main/scripts/install.sh | bash -s --
```

macOS（Intel / Apple Silicon）：

```bash
curl -fsSL https://raw.githubusercontent.com/cuihairu/croupier/main/scripts/install.sh | bash -s --
```

Windows（PowerShell 5.1+，x64）：

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/cuihairu/croupier/main/scripts/install.ps1)))
```

默认装最新稳定版；`--version nightly` 装每日构建、`--with-service` 注册开机自启（systemd / launchd / Windows 服务）、`--uninstall` 卸载。完整用法见 [Agent 一键安装](docs/zh/operations/agent-install.md)。

## Docker Compose 部署

预构建镜像一条命令起最小栈（server + agent + dashboard + postgres/redis，无需本地构建）：

```bash
cd docker
docker compose -f docker-compose.quickstart.yml up -d
```

常用操作：

```bash
docker compose -f docker-compose.quickstart.yml logs -f server   # 看日志
docker compose -f docker-compose.quickstart.yml down             # 停止
docker compose -f docker-compose.quickstart.yml pull && \
docker compose -f docker-compose.quickstart.yml up -d            # 升级
docker compose -f docker-compose.quickstart.yml down -v          # ⚠️ 清数据（连卷删）
```

可选组件（SDK 六语言示例 / 分析管道）用 `--profile` 拉起，不混进默认栈；secret、
端口、多游戏/单库切换与「`--profile` pull 级联重建全栈」的坑见
[docker-compose.quickstart.yml](docker/docker-compose.quickstart.yml) 文件头注释
与 Docker 部署指南。

## 快速开始

1. 拉取代码

```bash
git clone https://github.com/cuihairu/croupier.git
cd croupier
```

2. 安装工具链

- Go 1.27.4+
- Node.js 24+ / pnpm
- `buf`
- `protoc`

3. 安装 pre-commit hook（推荐）

```bash
cp scripts/pre-commit .git/hooks/pre-commit && chmod +x .git/hooks/pre-commit
```

4. 构建

```bash
make proto && make build
```

5. 启动

```bash
./bin/croupier-server --config configs/server.yaml
./bin/croupier-agent --config configs/agent.yaml
```

6. 查看 Dashboard

```bash
cd web
pnpm install
pnpm dev
```

## 说明

当前仓库中仍有部分历史文档引用 `gRPC`、`历史 REQ/REP`、`LocalControl`、`rpc_addr` 或 SDK 本地监听模型。
这些内容正在按“统一 TCP session + subprotocol”设计逐步清理，不应再作为新的实现依据。

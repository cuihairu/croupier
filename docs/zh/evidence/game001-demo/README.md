# GAME-001 demo 数据源调查证据（2026-12-04）

按 2026-12-04 DEMO 验证口径：盘点权威游戏面时，以 Croupier 线上 demo 栈
（192.168.5.5:18780）替代接入方提供的契约/样本/测试账号组合。真实游戏方私有协议与
凭据仍为 user-gated，本证据不做主张。

## 文件

- `live-function-inventory.json` — 37 个活体注册函数 ID，经鉴权 REST 面读出
  （`GET /api/v1/functions`，demo-game/demo scope，2026-12-04）：demo-game 的 35 个
  drift 锁内契约（`sdks/go/cmd/demo-game/contracts.go`）+ 第二 demo 提供方的
  `inventory.consume` / `inventory.grant`（`sdks/go/examples/demo`）。行内仅携带
  version/risk/enabled 元数据。
- `live-read-backs.txt` — 分域权威读回，经 `POST /api/v1/functions/:id/invoke`
  （sync 模式，严格入参 schema 校验）：`player.list`（total 26，`serverId` s2/s3 字段在）、
  `player.get`（id 20001 往返）、`ban.list`（total 12）、`mail_task.list`（total 4）、
  `order.list`（total 30）、`activity.list`（total 8）。全部成功——所盘点的每个域在
  部署栈上都有活体权威读入口。

## 本证据证明什么

- 调查文档：`docs/research/game001-demo-source-survey-2026-12-04.md`（zh 镜像
  `docs/zh/research/game001-demo-source-survey-2026-12-04.md`）——分域入口/身份/
  凭据/测试目标、平台设计对照（GAME-009/010 已交付协议形态、ADR 0002 TargetRef
  Proposed）、缺口矩阵（DEMO 满足 vs user-gated 剩余）。
- 缺口矩阵的「权威读写入口」一行已活体验证：六个域在部署栈上全部应答。
- 边界：bootstrap 凭据运行时经环境变量传入，未嵌入任何二进制或证据文件。

---
title: 开发周期与发布说明
---

# 开发周期与发布说明

本文盘点本仓开发周期的四个面向（分支模型、发布节奏、版本策略、测试与发布门禁），逐项给出 file:line 证据；仓库内没有对应机制的条目如实标注为缺失。口径核对日期 2026-10-20，行号以后续演进可能漂移，以核对日为准。

## 分支模型

- **单 main 主干开发**：全部工作流触发面只指向 main —— `ci.yml:5`/`:14`（push 与 pull_request 均 `branches: [main]`），`ci-analytics.yml:4`/`:13`、`ci-mobile.yml:12`/`:17`、六个 `ci-sdk-*.yml` 同口径；仓库内无 develop/release 分支。
- **PR 为辅、直推为主**：`git log --merges` 实测 main 共 88 个 merge，其中仅 4 个 PR merge（`#72`–`#76`，含 dependabot），其余为 worktree 临时分支的 merge；当前日常形态是直接 push main（CI 在 push 时全量把关）。
- **合并纪律**：PR 需说明改了什么、为什么、如何验证，合并前 `make test` 通过 —— `docs/zh/development/repository-guidelines.md:93-96`。
- **归属与分支保护**：`CODEOWNERS` 已存在（`.github/CODEOWNERS:1-3`，`* @cuihairu`）；分支保护本身仍是 GitHub 仓库设置，仓库文件内无可引用证据，如实标注为「仓库内无机制」。

## 发布节奏

- **nightly 每日构建**：`schedule` 触发 `cron: "0 2 * * *"`（每日 02:00 UTC，`.github/workflows/nightly.yml:5`），支持 `workflow_dispatch` 手动触发（`:6`）；`concurrency.group: nightly-release` 且不取消在途（`:14-16`）。`resolve-commit` 钉定全链共用的唯一 SHA（`:33-35`）：滚动 `nightly` tag 已存在且 release 已发布 → 前进到当前 main HEAD（每日滚动）；release 缺失或仍是草稿 → 复用旧 pin（重跑恢复）；无 tag → 钉 HEAD（首次）。`quality-gate` job（`:63-101`）对同一 SHA 串跑全量测试 + e2e + 契约守卫；release job 先把产物落在独立候选 tag `nightly-build-<短 SHA>`（`:1020-1043`），计算 `SHA256SUMS`、cosign keyless 签名并把签名上传到该候选 release（`:1044-1057`）。只有签名文件落地后才由 AUD-099 晋级步骤（`:1059-1109`）把旧滚动 release 改名为带时间戳的备份 tag、把候选 release 晋级为公开的 `nightly` prerelease、强移滚动 tag 到本次 SHA，最后删除备份 release；任何一步失败由 `ERR` trap 还原旧 release 与 tag，公开 `nightly` 入口始终对应完整签名产物；重跑沿用同一候选 tag 补齐未完成构建。2026-11-17 复核：resolve 修复前 tag 永钉首次提交，门禁跑的是陈旧代码、找不到后来才引入的守卫脚本（2026-11-15/16/17 连续三天红）。
- **缺失项（变更检测）**：nightly 是无条件每日构建，仓库内没有「48 小时有更新才发」之类的变更检测逻辑（`nightly.yml` 全文与全历史 grep 均无命中）；该口径属流程约定。
- **稳定版发布**：唯一有效入口是人工 push `v*` tag —— `release.yml:4-6`（`push: tags: ["v*"]`）；`workflow_dispatch` 亦存在（`:7`）。构建/发布 job（`build-go`:77、`build-sdk-sources`:201、`release`:241、`sdk-matrix`:306、`publish-release`:318）均带 `if: startsWith(github.ref, 'refs/tags/v')`，手动 dispatch 只会跑无门禁的 `quality-gate`（`:20`）——对发布而言等于空跑。`docker.yml:4-6` 同样响应 `v*` tag（另加 push main）。
- **SDK 发布**：每语言一个独立 workflow，同时接受 `workflow_dispatch` 与 `workflow_call`（`release-sdk-go.yml:14,29`；`release-sdk-go.yml:5-11` 的 `version` 输入留空则取最新 release tag，逻辑在 `:24-34`）。`release-sdk-matrix.yml` 扇出到六语言，正式 `v*` 发布链会自动调用它（`release.yml:306-310`）——SDK 发布已不是 dispatch-only。
- **安全扫描节奏**：CodeQL 每周一 03:00 UTC（`codeql.yml:24`）。

## 版本策略

- **根 `VERSION` 文件是唯一版本真源**（当前内容 `0.1.6`）：`Makefile:2` `VERSION := $(shell cat VERSION ...)`；`:10` 组装 `LDFLAGS := -X main.Version=$(FULL_VERSION) ...`。
- **注入点**：server 走 `cmd/server/root.go:34` 的 `Version` 变量与 `internal/svc/version.go:6` 的 `ServerVersion`（`Makefile:89` 完整导入路径注入）；devops/capture/synthetics 注入 `agents/*/runner.Version`（`Makefile:117`/`:122`/`:128`）。
- **单一版本源、不再重注**：`git describe` 重注已移除——`VERSION` 是唯一版本源，`verify-version` 在 `VERSION != release tag != SDK manifest` 时拒绝发布（`release.yml:59-79`、`scripts/check-version-sync.sh`；移除依据记录在 `release.yml:115-118`，源自 v0.1.5 事故）。nightly 面三平台统一重注为 `nightly-YYYYMMDD`（Linux/macOS `nightly.yml:262`、Windows `:307`；`--version` 断言在 `:371`，要求含 `nightly-` 前缀）。2026-11-17 统一——此前 Linux/macOS 打裸 `nightly` 永远无法满足该断言（G2 审计，见 `docs/审计-文档一致性.md`）。
- **SDK 版本同步**：根 VERSION bump 后运行 `make version-sync`（`scripts/sync-sdk-versions.sh:2-16`）。
- **版本漂移现场（如实记录）**：2026-10-20 盘点时为根 `VERSION`（0.1.6）> 最新 tag（`v0.1.5`）> SDK 清单（均 0.1.4）三层并存。2026-11-10 复核：SDK 清单层已在 `check-version-sync.sh` 门禁下重新对齐（六处清单现均 0.1.6），现状为 `VERSION（0.1.6）= SDK 清单（0.1.6）> 最新 tag（v0.1.5）`——守卫语义中两次发版之间的正常状态。依赖升级与 override 策略：见[版本与依赖策略](./versioning)。
- **tag 命名**：Server/Agent 用 `v*`，SDK 用子模块 tag（`docs/operations/sdk-release.md:96`：`sdks/go/vX.Y.Z`；`release-sdk-go.yml:40-46` 实际执行）。`repository-guidelines.md:104-110` 的 `sdk-go-v*` 旧口径与现行实现已漂移，以子模块 tag 为准。
- **约定边界（非机制）**：「版本号只由用户给定并手动触发」目前是流程约定——机制上成立（发版唯一入口是人工 push `v*` tag），但仓库内没有任何工作流或代码强制校验该约定，任何有 push 权限者理论上可直接打 tag 触发发布。如实标注为约定而非仓库内强制机制。

## 测试与发布门禁

### CI - Core（`ci.yml`）

- 七个 job：`version-guard`（`:27`）、`lint`（`:40`）、`security`（`:185`）、`test`（`:227`）并行；`e2e`（`:309`）、`migrate-matrix`（`:405`）、`capture-matrix`（`:502`）`needs: [test]`（`:316`/`:415`/`:516`）。
- **lint 守卫链**（步骤 `ci.yml:51-101`）：CJK 注释门禁 `:60`、架构守卫 `:63`、contracts `:66`、API 响应契约 `:69`、dashboard vnext 守卫及自测 `:72`/`:75`、SDK 矩阵 `:78`、demo 契约基线 `:81`、依赖边界 `:84`/`:87`、分层依赖 `:90`/`:93`、context/panic 卫生 `:96`/`:99`；随后在 job 后段跑 `buf lint proto`、gofmt、`go vet` 与传输依赖边界（`transport-no-grpc` 守卫）。
- **security**：govulncheck（豁免清单包装，`ci.yml:159`）。
- **test**：全量 `go test ./internal/... ./core/... ./agents/...` 无 `-race`（`ci.yml:208`）+ 定向 `-race`（`:212`，register/devops/capture/sidecar）+ Codecov 上传（`:214-223`）。
- **e2e**：SQLite 起服跑 happy-path 与 task 生命周期脚本（`:311-312`，SQLite 配置见 `:282`）。
- **migrate-matrix**：MySQL 8.4 / Postgres 16 / MSSQL 2022 容器跑迁移矩阵（`:332-367`）+ `atlas migrate validate`（`:416`）。
- **capture-matrix**：MySQL/MariaDB/Postgres/MongoDB 四源容器集成测试（`:460-528`）。

### CI - Dashboard（`ci-dashboard.yml`）

- 四 job 并行：质量门禁（`:41`，含 dashboard 守卫 `:94`、本地化文本守卫 `:99`、`tsc --noEmit` `:122`、jest 分片 `:136`）、mock E2E（`:223`）、真实 E2E（`:245`）、Docker 镜像与 nginx smoke（`:355`，`:402-417`）。
- **注意**：`:16-18` 使 v* tag 推送时 dashboard 全套质量门禁自动运行，但它与 `release.yml` 并行、不构成发版阻塞。

### 其余

- Analytics E2E（`ci-analytics.yml:39`）、Mobile（`ci-mobile.yml:24`，release APK 仅手动 dispatch `:92`；AUD-085 签名分离——默认 dispatch 产出 debug 签名演练包 `croupier-mobile-rehearsal-debugsigned-apk`，非演练需受管 keystore secrets 产出 `croupier-mobile-release-apk`；本地无 keystore 且未标演练的 release 构建在 `mobile/android/app/build.gradle.kts` 快速失败）、文档检查（`docs-check.yml:49`/`:53` 链接与术语守卫；`:60` 架构资产与 todo DAG 守卫，ARCH-020）。
- **本地门禁**：pre-commit 钩子做 BOM 与 gofmt 检查（`scripts/git-hooks/pre-commit:29-43`，BOM 循环与 gofmt 各一段）；`make test-changed` 是本地选择性测试工具，CI 门禁保持全量（`repository-guidelines.md:71`）。

### 缺失项（发布前置门禁）

- **2026-11-06（CR-FIX-04）起已强制**：`release.yml` 与 `nightly.yml` 各加 `quality-gate` job（`scripts/release-quality-gate.sh`）串跑 `go test ./...` + 契约守卫 + e2e 再打包发布；`release`/`release` job 声明 `needs: [.., quality-gate]`，CI 红即不出包。六个 SDK 发布 workflow 仍无测试直接发布——如实标注。

## 已知缺失汇总

| 面向             | 状态           | 说明                                                                                   |
| ---------------- | -------------- | -------------------------------------------------------------------------------------- |
| 分支保护         | 仓库内无       | 属 GitHub 仓库设置，文件内无可引用证据                                                 |
| nightly 变更检测 | 无             | 无条件每日构建，「有更新才发」是流程约定                                               |
| 发布前置门禁     | 已强制（核心） | release/nightly 经 `quality-gate` job 门禁；SDK workflow 仍直接发布                    |
| 版本号人工给定   | 约定非机制     | 机制上唯一入口是人工打 `v*` tag；无仓库内强制校验                                      |
| SDK tag 口径     | 漂移           | 现行子模块 tag（`sdks/go/vX.Y.Z`），`repository-guidelines.md` 的 `sdk-go-v*` 为旧口径 |

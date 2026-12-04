# DEPLOY-002 恢复演练证据（2026-12-04）

DEMO 口径执行 `docs/design/backup-restore-unblock-review.md`（D3）推荐的 OPS-008
Stage C runbook 形态：一次性 postgres:15 容器 + 既有 dump/verify 机制 + psql 恢复到
scratch 库 + RPO/RTO 记录。零新代码；演练验证「备份可恢复」的恢复腿，而 server 镜像内
的 dump 产出腿仍受 D1 镜像基底决策门控。

## 数据源

- 线上 croupier demo 栈数据库（部署机 192.168.5.5，`croupier-postgres` 容器）：
  PostgreSQL 15.20、46 MB、`public` schema 下 113 张表。
- 源端 `backups` 表 0 行——该栈从未产出过备份，印证 DEPLOY-001 的结构性发现，
  也使本次演练工件成为首个经恢复验证的快照。

## 各腿

1. **Dump**（`drill-timeline.txt`）：`pg_dump -U croupier --format=plain
   --no-owner --no-privileges croupier`——与 `internal/platform/backupexec`
   `dumpPostgres` 逐参一致，从 postgres 容器内执行（该容器带 pg_dump；server 镜像不带，
   即 D1 缺口）。EXIT=0，0.900 s，24,255,688 字节。
2. **传输 + 校验和**（`drill-timeline.txt`）：scp 到隔离演练机 0.267 s；两侧重算
   sha256 一致（`a2240c37…43d7`）——等价于 `backupexec.VerifyChecksum` 对存储对象的
   读回。
3. **恢复**（`drill-timeline.txt`、`verification-notes.txt`）：一次性 `postgres:15`
   容器仅绑定 127.0.0.1，`CREATE DATABASE drill_scratch`，`psql -v
   ON_ERROR_STOP=1` 回放——EXIT=0，零 SQL 错误。干净恢复 RTO（建 scratch 库 + 全量回放
   至可查询）：24 MB 用 **2.947 s**。
4. **内容核对**（`restored-and-source-row-counts.txt`）：全表行数源/恢复对比退出 0——
   113/113 张表一致，零漂移。
5. **业务凭据核对**（`verification-notes.txt`）：恢复后 `admins` = 4 行，每个
   `password_hash` 均为 bcrypt 串（`$2a$`/`$2y$` 前缀），零空哈希，`otp_enabled=0`
   全覆盖；roles=41、games=5、audit_records=248、approvals=64。值全程不打印，只验形态。

## RPO / RTO

- **工件 RPO**：dump 时点为 0（2026-12-04T04:41:18Z，快照恰为 dump 瞬间）。
- **持续 RPO**：在有备份调度前未定义——该栈 `backups` 表 0 行且未配置调度项，数据丢失
  窗口当前无界（结构性，受 D2/D4 签核门控；如实记录，不做粉饰）。
- **RTO**：演练机 scratch 库恢复 24 MB 全量 dump 实测 2.947 s；端到端灾备 RTO 另含
  dump（0.9 s）+ 传输（0.27 s）+ 准备替换 postgres + 把 server 指向它（未演练——本次
  验证数据可恢复性，不是基础设施切换）。

## 未覆盖的内存态（不可恢复）

数据库恢复只找回已持久化的行。按验收要求如实记录未覆盖项：在飞 agent 控制会话及其
双向隧道；运行时缓存（分游戏 DB 连接池、registry 快照、SDK floor HWM）；执行中的定时
任务与审批（其持久行会回来，但执行进程态不会）；未刷入 `config_versions` 的热更探针
策略；活体指标缓冲（`agent_metrics_hourly` 已持久化，窗口内内存聚合未持久化）。真实
恢复后这些必须经重新注册/重同步自然重建，恢复后的会话/配置表允许这一路径——该重建路径
本次未演练（scratch 全程未接活服务）。

## 副作用不重复执行

恢复后的 `approvals` 逐字保留 state（approved=32 / pending=16 / rejected=16）。16 条
pending 若在恢复副本上接到活服务，是真实的重复执行风险；因此演练把 scratch 库全程断连
（任何时候都未让 server 指向它），演练后销毁容器。恢复副本只可挂载用于检查或作为一次
有意识迁移的基底，绝不能挂给运行中的 agent。

## 卫生

scratch 容器已删除；dump 副本在部署机与演练机两侧均已删除；本证据目录不保留任何真实
数据库内容（只留计数、校验和、形态与时延）。

## 剩余闸门（不变，user-gated）

- D1：server 镜像带 pg_dump（backupexec 镜像内 dump 腿仍无法对部署栈执行——本次 dump
  由 postgres 容器侧产出）。
- D2/D4：首份备份范围与凭据轮换范围签核；持续 RPO 有意义之前必须有调度。
- 周期/自动演练：未设计；本次为推荐 runbook 形态的一次性手工执行。

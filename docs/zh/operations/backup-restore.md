---
title: 备份与恢复
icon: box
order: 30
category:
  - 运维手册
tag:
  - 备份
  - 恢复
---

# 备份与恢复

## 平台内置备份（Dashboard/API）

「运营中心 → 数据备份」页面与 `/api/v1/backups` 提供**数据库逻辑备份**：

- 支持驱动：`mysql`（`mysqldump`）、`postgres`（`pg_dump`）、`sqlite`（文件拷贝）
- 备份由 Server 执行。`docker/Dockerfile.server` 使用 Debian 12 distroless base，复制 PostgreSQL 15 的 `pg_dump` 及动态库。Compose 仅对 Server 使用 `SERVER_RUNTIME_IMAGE`，不复用静态 `RUNTIME_IMAGE`。构建时以 nonroot 身份检查 `pg_dump --version`。
- **已知边界**：版本检查不能替代数据库连接或恢复演练。该客户端不能导出更高主版本的 PostgreSQL；未内置 `mysqldump`。裸机部署须自行将对应工具加入 `PATH`。

```bash
# Trigger a full backup
curl -X POST https://<server>:18780/api/v1/backups \
  -H "Authorization: Bearer ***" \
  -d '{"name":"weekly-meta","type":"full"}'

# List / download / delete
curl -H "Authorization: Bearer ***" https://<server>:18780/api/v1/backups
curl -O -H "Authorization: Bearer ***" https://<server>:18780/api/v1/backups/{id}/download
curl -X DELETE -H "Authorization: Bearer ***" https://<server>:18780/api/v1/backups/{id}
```

调度：可用 crontab 直接调 API，或启用内置数据面调度器（`backupexec.Scheduler`，枚举已注册的
启用数据源并跳过在途重复备份）。该调度**默认关闭**，须在 `server.yaml` 显式开启：

```yaml
backup:
  schedule:
    enabled: true
    interval: "6h" # 可选；留空或非法值时默认 6h
```

带 scope 的运维备份会记录 `gameId` / `env` / `sourceId` / `checksum`；未配置对象存储或数据源
未注册时会立即失败（`500` / `404`），不会悬挂在 `pending`。

创建幂等（AUD-053）：重试/双击不会叠加重备份——请求携带 `idempotencyKey`
（或 `Idempotency-Key` 头）时，同键的 `pending`/`succeeded` 备份直接复用
（`failed` 备份会让位该键，重试会创建新备份）；不带键时同名同类型在
10 分钟窗口内同样去重。并发重复由唯一索引兜底。

## 备份范围清单

| 对象                                                         | 方式                | 备注                                                     |
| ------------------------------------------------------------ | ------------------- | -------------------------------------------------------- |
| **meta 库**（用户/角色/审计/成员表/游戏注册表）              | 内置备份或外部 dump | 升级/回滚的生命线                                        |
| **游戏库**（`multiGame: true` 时每 `(game_id, env)` 一个库） | 逐库 dump           | 内置备份只覆盖 Server 所连的库；多库环境建议外部遍历脚本 |
| `data/` 目录                                                 | 文件备份            | assignments、上传文件（配置版本工件等）                  |
| 配置文件                                                     | Git 管理            | `server.yaml` 等纳管版本，不要依赖备份                   |
| Redis                                                        | 通常不需要          | 缓存/成员表都是可重建的运行时状态                        |

## 恢复步骤

**MySQL**：

```bash
mysql -h <host> -u root -p croupier_meta < weekly-meta.sql
```

**PostgreSQL**：

```bash
psql -h <host> -U postgres -d croupier_meta -f weekly-meta.sql
```

**SQLite**：停 Server → 替换 `data/croupier.db`（或对应 dataSource 路径）→ 启动。

恢复后首次启动的注意事项：

- 丢失恢复点之后新建的审计/任务记录属预期；Agent 会重新注册，成员表租约自动收敛

## 建议节奏

| 对象         | 频率              | 保留           |
| ------------ | ----------------- | -------------- |
| meta 库      | 每天 + 升级前手动 | 30 天          |
| 游戏库       | 每天              | 按游戏合规要求 |
| `data/` 目录 | 每天 rsync/快照   | 14 天          |

## 验证备份可用（隔离恢复演练 Runbook）

没验证过的备份等于没有备份——每月跑一次恢复演练。以下步骤即
[DEPLOY-002](../evidence/deploy002-restore-drill/README.md) 实证的 Stage C 演练形态
（PostgreSQL 15，113 张表 / 24 MB dump：净恢复 RTO 2.947s，113/113 表行数零漂移，零新增平台代码）。

> **安全红线——绝不把演练副本接入在线 Server 或 Agent。** 恢复出的 dump 会原样保留 `approvals`
> 和 `tasks` 的状态（例如 `pending` 审批）。若直接把 Server 指向副本并连上 Agent，这些待执行
> 副作用可能被重放。演练库必须仅绑定回环地址且**不接任何 Server**；除非你在做有意识、已摘流的切换。

1. **导出并校验 checksum**（参数与 `backupexec.dumpPostgres` 完全一致；若 Server 镜像未内置
   `pg_dump`，用同 major 版本的 `postgres:<major>` 客户端/容器执行）：

   ```bash
   pg_dump -h <source-host> -U croupier --format=plain --no-owner --no-privileges croupier > drill.sql
   sha256sum drill.sql   # 与备份记录中的 checksum 对照（backupexec.VerifyChecksum）
   ```

2. **启动一次性隔离目标库**（与源库 PostgreSQL major 版本一致，仅绑定回环地址）：

   ```bash
   docker run -d --name croupier-drill-pg --rm \
     -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=drill postgres:15
   # 待就绪后建演练库：
   docker exec croupier-drill-pg psql -U postgres -c 'CREATE DATABASE drill_scratch'
   ```

3. **遇错即停回放并计时净恢复 RTO**：

   ```bash
   time psql -h 127.0.0.1 -p 55432 -U postgres -d drill_scratch -v ON_ERROR_STOP=1 -f drill.sql
   ```

4. **核对内容与凭据形态**（绝不打印密钥/哈希原文）：
   - 逐表比对源库与 `drill_scratch` 的行数（预期全部表零漂移）；
   - 检查 `admins`（`password_hash` 以 `$2a$`/`$2y$` 开头、零 NULL 哈希），记录 `roles`、
     `games`、`audit_records` 行数及 `approvals` 按 `state` 分列计数。
5. **记录 RPO / RTO 与未覆盖状态**：
   - *工件 RPO*：dump 时点为 0；*持续 RPO* 在未实际开启 `backup.schedule`（或外部 cron）前无定义；
   - *净恢复 RTO*：建演练库 + `psql` 回放耗时（端到端灾难 RTO 还包含替换实例供给与 Server 切换）；
   - *DB dump 不覆盖的内存态*：在飞 Agent 会话/隧道、运行时 DB/注册表缓存、执行中任务进程态、
     未落盘的热更策略、内存聚合指标窗口。
6. **清理**：销毁演练容器（`docker rm -f croupier-drill-pg`），删除源机与演练机**两侧**的
   `drill.sql`；演练记录中只保留时延、行数与校验和。

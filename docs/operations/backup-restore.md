---
title: Backup and Restore
icon: box
order: 30
category:
  - Operations Manual
tag:
  - Backup
  - Restore
---

# Backup and Restore

## Built-in Platform Backup (Dashboard/API)

The "Ops Center → Data Backup" page and `/api/v1/backups` provide **logical database backups**:

- Supported drivers: `mysql` (`mysqldump`), `postgres` (`pg_dump`), `sqlite` (file copy)
- The Server runs the dump. `docker/Dockerfile.server` uses Debian 12 distroless base and copies the PostgreSQL 15 `pg_dump` client with its shared libraries. Compose uses `SERVER_RUNTIME_IMAGE` for this service, not the static `RUNTIME_IMAGE`. The image build checks `pg_dump --version` as nonroot.
- **Known boundaries:** the version check does not exercise database access or restore. The client cannot dump newer PostgreSQL majors. `mysqldump` is not bundled; bare-metal installations must supply the matching tool on `PATH`.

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

Scheduling: either call the API from crontab, or enable the built-in data-plane scheduler
(`backupexec.Scheduler`, which enumerates registered enabled data sources and skips in-flight
duplicates). It is **off by default** and must be enabled explicitly in `server.yaml`:

```yaml
backup:
  schedule:
    enabled: true
    interval: "6h" # optional; defaults to 6h when empty or invalid
```

Scoped ops backups record `gameId` / `env` / `sourceId` / `checksum` on each row; when object
storage is not configured or the data source is unregistered, creation fails fast (`500` / `404`)
instead of hanging in `pending`.

Creation idempotency (AUD-053): retries/double-clicks do not stack heavy backups —
a request carrying an `idempotencyKey` (or an `Idempotency-Key` header) reuses the
existing `pending`/`succeeded` backup with the same key (a `failed` backup frees the
key so a retry creates a new one); without a key, same `name`+`type` within a 10-minute
window dedupes the same way. Concurrent duplicates are fenced by a unique index.

## Backup Scope Checklist

| Object                                                               | Method                           | Notes                                                                                                                                       |
| -------------------------------------------------------------------- | -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| **meta database** (users/roles/audit/member tables/game registry)    | Built-in backup or external dump | The lifeline for upgrades/rollbacks                                                                                                         |
| **game databases** (one per `(game_id, env)` when `multiGame: true`) | Per-database dump                | Built-in backup only covers the database the Server connects to; in multi-database environments an external traversal script is recommended |
| `data/` directory                                                    | File backup                      | assignments, uploaded files (config version artifacts, etc.)                                                                                |
| Configuration files                                                  | Git-managed                      | Keep `server.yaml` etc. under version control; do not rely on backups                                                                       |
| Redis                                                                | Usually not needed               | Cache/member tables are all rebuildable runtime state                                                                                       |

## Restore Steps

**MySQL**:

```bash
mysql -h <host> -u root -p croupier_meta < weekly-meta.sql
```

**PostgreSQL**:

```bash
psql -h <host> -U postgres -d croupier_meta -f weekly-meta.sql
```

**SQLite**: stop the Server → replace `data/croupier.db` (or the corresponding dataSource path) → start it.

Notes for the first startup after a restore:

- Losing audit/task records created after the restore point is expected; Agents re-register and member-table leases converge automatically

## Recommended Cadence

| Object            | Frequency                      | Retention                        |
| ----------------- | ------------------------------ | -------------------------------- |
| meta database     | Daily + manual before upgrades | 30 days                          |
| game databases    | Daily                          | Per game compliance requirements |
| `data/` directory | Daily rsync/snapshot           | 14 days                          |

## Verify Backup Usability (Isolated Restore Drill Runbook)

An unverified backup is no backup at all — run a restore drill once a month. The steps below
are the Stage C runbook shape validated in
[DEPLOY-002](../evidence/deploy002-restore-drill/README.md) (PostgreSQL 15, 113 tables / 24 MB
dump: clean restore RTO 2.947 s, 113/113 table row counts identical, zero new platform code).

> **Safety red line — never attach a drill copy to a live Server or agents.** A restored dump
> preserves `approvals` and `tasks` in their exact prior states (e.g. `pending` approvals).
> Starting a Server against the copy with agents connected can re-execute those pending side
> effects. Keep the scratch instance bound to loopback with **no Server pointed at it**, unless
> you are performing a conscious, drained cutover.

1. **Dump and verify checksum** (same flags as `backupexec.dumpPostgres`; if the Server image
   lacks `pg_dump`, run it from a matching `postgres:<major>` client/container):

   ```bash
   pg_dump -h <source-host> -U croupier --format=plain --no-owner --no-privileges croupier > drill.sql
   sha256sum drill.sql   # compare with the stored backup checksum (backupexec.VerifyChecksum)
   ```

2. **Start a throwaway target** matching the source PostgreSQL major version, loopback-only:

   ```bash
   docker run -d --name croupier-drill-pg --rm \
     -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=drill postgres:15
   # wait for ready, then:
   docker exec croupier-drill-pg psql -U postgres -c 'CREATE DATABASE drill_scratch'
   ```

3. **Replay with fail-fast SQL errors** and measure clean-restore RTO:

   ```bash
   time psql -h 127.0.0.1 -p 55432 -U postgres -d drill_scratch -v ON_ERROR_STOP=1 -f drill.sql
   ```

4. **Verify content and credential shape** (never print secret values):
   - Diff per-table row counts between source and `drill_scratch` (expect zero drift across all tables).
   - Check `admins` (`password_hash` starts with `$2a$`/`$2y$`, zero NULL hashes) and record counts
     of `roles`, `games`, `audit_records`, and `approvals` grouped by `state`.
5. **Record RPO / RTO and uncovered state**:
   - *Artifact RPO*: 0 at the dump instant; *ongoing RPO* is undefined until `backup.schedule`
     (or an external cron) is actually enabled.
   - *Clean-restore RTO*: scratch DB create + `psql` replay (end-to-end disaster RTO also includes
     provisioning a replacement instance and repointing the Server).
   - *Not restored by a DB dump*: in-flight agent sessions/tunnels, runtime DB/registry caches,
     executing task process state, unflushed hot-reload policies, and in-memory metric windows.
6. **Hygiene**: remove the scratch container (`docker rm -f croupier-drill-pg`) and delete
   `drill.sql` on **both** the source and drill hosts; retain only timings, counts, and checksums
   in the drill record.

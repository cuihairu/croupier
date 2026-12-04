# DEPLOY-002 recovery drill evidence (2026-12-04)

DEMO-scope execution of the OPS-008 Stage C runbook shape recommended in
`docs/design/backup-restore-unblock-review.md` (D3): one-off postgres:15
container + the existing dump/verify mechanics + psql restore into a scratch
database + RPO/RTO record. Zero new code; the drill validates the restore
leg of "备份可恢复" while the dump-producer leg inside the server image
remains gated on the D1 image-base decision.

## Source

- Live croupier demo stack database (deploy host 192.168.5.5,
  `croupier-postgres` container): PostgreSQL 15.20, 46 MB, 113 tables in
  schema `public`.
- `backups` table on the source has 0 rows — no backup has ever been
  produced by the stack, confirming the DEPLOY-001 structural finding and
  making the drill's artifact the first restore-verified snapshot.

## Legs

1. **Dump** (`drill-timeline.txt`): `pg_dump -U croupier --format=plain
   --no-owner --no-privileges croupier` — byte-identical argument set to
   `internal/platform/backupexec` `dumpPostgres`, run from inside the
   postgres container (which carries pg_dump; the server image does not —
   the D1 gap). EXIT=0, 0.900 s, 24,255,688 bytes.
2. **Transfer + checksum** (`drill-timeline.txt`): scp to the isolated
   drill host, 0.267 s; sha256 recomputed on both sides matches
   (`a2240c37…43d7`) — the read-back equivalent of
   `backupexec.VerifyChecksum` for a stored object.
3. **Restore** (`drill-timeline.txt`, `verification-notes.txt`): one-off
   `postgres:15` container bound to 127.0.0.1 only, `CREATE DATABASE
   drill_scratch`, `psql -v ON_ERROR_STOP=1` replay — EXIT=0 with zero SQL
   errors. Clean-restore RTO (scratch db create + full replay until
   queryable): **2.947 s** for 24 MB.
4. **Content verification** (`restored-and-source-row-counts.txt`):
   all-table row-count diff source vs restored exits 0 — 113/113 tables
   identical, zero drift.
5. **Business credentials check** (`verification-notes.txt`): restored
   `admins` = 4 rows, every `password_hash` a bcrypt string (`$2a$`/`$2y$`
   prefixes), zero null hashes, `otp_enabled=0` everywhere; roles=41,
   games=5, audit_records=248, approvals=64. Values never printed — format
   only.

## RPO / RTO

- **Artifact RPO**: 0 at the dump point-in-time (2026-12-04T04:41:18Z, the
  snapshot is exactly the dump instant).
- **Ongoing RPO**: undefined until a backup schedule exists — the stack's
  `backups` table is 0 rows and no scheduler entry is configured, so data
  loss window is currently unbounded (structural, gated on D2/D4 sign-off;
  recorded honestly rather than papered over).
- **RTO**: 2.947 s measured for scratch-db restore of the full 24 MB dump
  on the drill host; end-to-end disaster RTO additionally includes dump
  (0.9 s) + transfer (0.27 s) + provisioning a replacement postgres +
  pointing the server at it (not exercised — the drill validates data
  recoverability, not infra failover).

## Uncovered in-memory state (not restorable)

A database restore recovers only persisted rows. Not covered, and recorded
here as the acceptance line requires: in-flight agent control sessions and
their bidirectional tunnels; runtime caches (per-game DB connection pool,
registry snapshots, SDK floor HWM); scheduled tasks and approvals in
mid-flight execution (their durable rows come back, but the executing
process state does not); hot-reloaded probe policies not yet flushed to
`config_versions`; live metrics buffers (agent_metrics_hourly is persisted,
in-window in-memory aggregates are not). After a real recovery these must
re-establish naturally through re-registration/re-sync, which the restored
session/config tables permit — this re-establishment path was not exercised
in the drill (scratch stayed disconnected).

## Side-effect non-duplication

Restored `approvals` preserve state verbatim (approved=32 / pending=16 /
rejected=16). Sixteen pending approvals in a restored copy are a real
re-execution hazard if the copy were wired to a live server; the drill
therefore ran the scratch database fully disconnected (no server was
pointed at it at any time) and destroyed the container afterwards. Restored
copies must only ever be mounted for inspection or as the base of a
conscious migration — never attached to running agents.

## Hygiene

Scratch container removed; dump copies deleted on both the deploy host and
the drill host; no real database content is retained in this evidence
directory (counts, checksums, formats, and timings only).

## Remaining gates (unchanged, user-gated)

- D1: server image carrying pg_dump (the in-image dump leg of backupexec
  still cannot run against the deployed stack — the drill produced the
  dump from the postgres container instead).
- D2/D4: first-backup scope and credential-rotation scope sign-off; a
  schedule must exist before ongoing RPO is meaningful.
- Periodic/automated drills: not designed; this was a one-off manual run of
  the recommended runbook shape.

# GAME-001 demo-source survey (2026-12-04)

GAME-001 asks for an inventory of the integrating studio's authoritative
data and execution surfaces (player/character/ban/order/mail/activity read
and write entries, identity mapping, credentials, test targets) and a gap
matrix against the platform's existing ownership/high-risk design. Under
the 2026-12-04 DEMO verification direction, the demo sources documented
here stand in for the studio-provided contract/sample/account set; a real
studio's private protocol and production credentials remain user-gated and
outside this survey's claims.

## 1. Demo sources

### A. demo-game — the live authoritative surface

`sdks/go/cmd/demo-game` registers 35 function contracts
(`contracts.go`, drift-locked by `contracts_drift_test.go`) across six
domains. On the deployed demo stack (192.168.5.5:18780) the function
inventory returns **37 live-registered IDs** for the demo scope: demo-game's
35 plus `inventory.consume` / `inventory.grant` from the second demo
provider `sdks/go/examples/demo` (its own store registers the inventory
domain). The live inventory was read through the authenticated REST
surface (`/api/v1/functions`, demo-game/demo scope) on 2026-12-04.

| domain | functions (live) | read (safe) | write / action risks |
| --- | --- | --- | --- |
| player | 11 | `player.list`, `player.get` | `player.create`/`update` warning, `player.delete` danger, `player.ban`/`batchban`/`batchunban` high, `player.recharge`/`batchrecharge`/`mail` warning |
| ban | 6 | `ban.list`, `ban.get` | `ban.create`/`unban`/`batch_unban` high, `ban.extend` warning |
| mail_task | 7 | `mail_task.list`, `mail_task.get` | `mail_task.create`/`update`/`retry_failed`/`cancel`/`claim` (compensation task lifecycle) |
| order | 3 | `order.list`, `order.get` | `order.recredit` (idempotent, `already_credited` marker) |
| activity | 7 | `activity.list`, `activity.get` | `activity.create`/`publish_version`/`activate`/`end`/`rollback` (versioned publish chain) |
| inventory | 2 | — | `inventory.grant`, `inventory.consume` |
| report | 1 | — | `report.generate` |

### B. kode KBEngine demo — the asset/资料 source

`~/workspaces/kode-demo-run` is a KBEngine server-template asset tree
(`scripts/base|cell|client`, `entity_defs`, `entities.xml`, entity classes
with mixins). Per its README it validates plugin navigation and Python
runtime behavior through a local lightweight adapter that **does not start
a server and does not replace real KBEngine process acceptance**. Its
survey value is structural: it shows how a real engine shapes entities
(avatar/monster/reward/movement semantics, `.def` round-trips), which is
the reference model for identity mapping discussions (ADR 0002's
account/role/server mapping), not a live GM target.

### C. What the platform already provides against these surfaces

- **High-risk operation protocol (GAME-009, user-approved 2026-11-27)** and
  its platform implementation (GAME-010, delivered): `operationId`
  composite identity, `business_operation_credentials` durable dedup
  (migrations 0069/0070), `x-durable-idempotency` capability declaration
  with fail-closed on high-risk undeclared, unknown-result convergence
  (query 60s×10, retry cap 8), game-confirmed cancellation, ops endpoints
  `GET/POST /ops/business-operations/:operationId(/cancel)`.
- **Target reference model**: ADR 0002 (`docs/architecture/adr/0002-…`,
  Proposed 2026-11-13) — TargetRef resolution, ambiguity rejection, the
  "platform never becomes game-economy truth" boundary. Awaiting user
  signature (GAME-007).
- Existing demo acceptance evidence (2026-11-17 notes on GAME-002..006):
  demo-game already demonstrates exactly-once recharge, ban authoritative
  read-back via `player.get`, `already_credited` order idempotency, and
  activity version retention (`demo_activity_versions` UNIQUE rows).

## 2. Per-domain survey (entries / identity / credentials / test targets)

| domain | authoritative read entry | authoritative write entry | identity mapping | credentials | test target |
| --- | --- | --- | --- | --- | --- |
| player | `player.list/get` | `player.create/update/delete` + action set | platform `playerId` string; demo has a `serverId` field but no account/role/server split (TargetRef not implemented — GAME-008 gate) | demo: none (local store); protocol: `business_operation_credentials` per GAME-010; real studio: user-gated | live demo stack (37 functions) |
| ban | `ban.list/get` | `ban.create/unban/extend/batch_unban`; authoritative read-back via `player.get` | same as player | high-risk set → durable-credential protocol applies | live demo stack |
| mail/compensation | `mail_task.list/get` | `mail_task.create/update/retry_failed/cancel/claim` + direct `player.mail` | recipient by `playerId`; batch recipients = task item list (GAME-011/012 batch gates) | compensation = high-risk family (GAME-009 scope) | live demo stack |
| order | `order.list/get` | `order.recredit` (idempotent re-credit) | orderNo as the business key; player link via order record | re-credit = credential-carrying operation | live demo stack |
| activity | `activity.list/get` | `create/publish_version/activate/end/rollback` version chain | activityId + version; version rows retained for audit | publish = warning-class | live demo stack |
| inventory | — | `inventory.grant/consume` (examples/demo provider) | player + templateID composite item id | grant family → compensation design (GAME-011/012) | live demo stack |

## 3. Gap matrix (DEMO vs real-studio acceptance)

| gap | DEMO status | what remains (gate) |
| --- | --- | --- |
| authoritative read/write entries | present for all six domains on the live demo stack | real studio protocol+endpoints (user-gated, the original GAME-001 blocker) |
| identity mapping | flat `playerId`; `serverId` field exists; no account/role/server/channel/merge mapping | ADR 0002 signature (GAME-007) then TargetRef implementation (GAME-008) + studio mapping samples |
| execution credentials | platform half delivered (GAME-010: durable credentials, idempotency, unknown-result convergence); demo game side keeps in-memory/state-file store only | game-side durable dedup store + end-to-end acceptance in a real environment (GAME-002 boundary note) |
| test targets | live demo stack verified reachable and auth-gated (admin bootstrap; credentials via env at runtime, never in binaries) | studio-provided test environment/accounts (user-gated) |
| platform page wiring | templates exist; GAME-002..006 wire them to authoritative reads | GAME-007/008 platform half (TargetRef) then per-domain page work |
| compensation/batch family | mail_task single-task lifecycle live; batch operations design drafted (fec08c27c) | GAME-011 D1–D6 signature, GAME-012 implementation |

## 4. Boundary statements

- This survey does **not** claim real-game acceptance: the studio's private
  protocol, production credentials, and identity mapping samples remain
  user-gated (the original GAME-001 blocker, unchanged).
- Demo bootstrap credentials are documented dev defaults; they were
  delivered via environment variables at run time during verification and
  never embedded in binaries.
- The KBEngine demo adapter cannot serve as a live acceptance target (its
  README says so explicitly); it contributes the entity-model reference
  only.
- Function inventory read: 2026-12-04, deployed demo stack; the inventory
  mixes demo-game (35) and examples/demo (2) providers by design — the
  inventory domain is a provider-level add-on, not part of the demo-game
  contract drift lock.

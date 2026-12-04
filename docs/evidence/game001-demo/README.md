# GAME-001 demo-source survey evidence (2026-12-04)

Per the 2026-12-04 DEMO verification direction: the live Croupier demo
stack (192.168.5.5:18780) stands in for the studio-provided
contract/sample/account set when surveying authoritative game surfaces.
A real studio's protocol/credentials remain user-gated and are not claimed.

## Files

- `live-function-inventory.json` — the 37 live-registered function IDs read
  through the authenticated REST surface (`GET /api/v1/functions`,
  demo-game/demo scope, 2026-12-04): demo-game's 35 drift-locked contracts
  (`sdks/go/cmd/demo-game/contracts.go`) plus `inventory.consume` /
  `inventory.grant` from the second demo provider
  (`sdks/go/examples/demo`). Rows carry version/risk/enabled metadata only.
- `live-read-backs.txt` — authoritative read-back per domain through
  `POST /api/v1/functions/:id/invoke` (sync mode, strict input-schema
  validation): `player.list` (total 26, `serverId` s2/s3 fields present),
  `player.get` (id 20001 round-trip), `ban.list` (total 12),
  `mail_task.list` (total 4), `order.list` (total 30), `activity.list`
  (total 8). All succeeded — every surveyed domain has a live authoritative
  read entry on the deployed stack.

## What this evidences

- Survey doc: `docs/research/game001-demo-source-survey-2026-12-04.md`
  (zh mirror `docs/zh/research/…`) — per-domain entries / identity /
  credentials / test targets, the platform-design cross-check
  (GAME-009/010 delivered protocol, ADR 0002 TargetRef Proposed), and the
  gap matrix (DEMO satisfied vs user-gated remainder).
- The gap matrix's "authoritative read/write entries" row is verified live:
  all six domains answer on the deployed stack.
- Boundary: bootstrap credentials were supplied via environment variables
  at run time and never embedded in binaries or evidence files.

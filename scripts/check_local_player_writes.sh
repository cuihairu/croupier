#!/usr/bin/env bash
# Local player write freeze guard (GAME-007 Phase A prerequisite / ADR 0002 D2).
#
# ADR 0002 is still Proposed: this guard changes zero runtime behavior and no
# schema. It freezes NEW production callers of the legacy local economy/ban
# write paths on model.PlayerModel (UpdateBalance / BanPlayer / SuspendPlayer /
# ActivatePlayer / PlayerModel.Update). Only the grandfathered legacy handler
# internal/api/player/service.go may call them until GAME-007 is signed off
# and the five-phase closure replaces local writes with game-authority calls.
#
# Scan anchors must exist: a missing anchor fails loudly instead of silently
# passing on a renamed/moved tree. Regression self-test:
# scripts/check_local_player_writes_test.sh
set -uo pipefail
cd "$(dirname "$0")/.."

fail=0
ANCHORS=(
  "internal/model/player.go"
  "internal/model/player_model.go"
  "internal/api/player/service.go"
)
SCAN_ROOTS=("internal" "cmd" "agents" "core" "pkg")
ALLOWED_CALLER="internal/api/player/service.go"

for p in "${ANCHORS[@]}" "${SCAN_ROOTS[@]}"; do
  if [[ ! -e "$p" ]]; then
    echo "FAIL: guard anchor missing: $p (guard list is stale; refusing a silent no-op)"
    fail=1
  fi
done
[[ "$fail" -eq 0 ]] || exit 1

hits=$(grep -rnE '\.(UpdateBalance|BanPlayer|SuspendPlayer|ActivatePlayer)[[:space:]]*\(|PlayerModel\.Update[[:space:]]*\(' \
  --include='*.go' --exclude='*_test.go' \
  "${SCAN_ROOTS[@]}" 2>/dev/null \
  | grep -v '^internal/model/player_model.go:' \
  | grep -v "^${ALLOWED_CALLER}:" || true)

if [[ -n "$hits" ]]; then
  echo "FAIL: new production caller of legacy local Player write path (ADR 0002 D2):"
  echo "$hits"
  echo "Use game-authority functions via the platform invocation chain instead."
  fail=1
fi

if [[ "$fail" -eq 0 ]]; then
  echo "PASSED: local player write freeze guard passed (only $ALLOWED_CALLER)"
fi
exit "$fail"

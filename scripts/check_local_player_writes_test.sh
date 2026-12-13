#!/usr/bin/env bash
# Regression self-test for check_local_player_writes.sh: the clean tree must
# pass, synthetic new callers (including a new file inside internal/api/player)
# must be rejected, and *_test.go files must stay exempt.
set -euo pipefail
cd "$(dirname "$0")/.."

fixture_paths=(
  "internal/platform/zzz_local_player_fixture.go"
  "internal/api/player/zzz_local_player_fixture.go"
  "internal/api/player/zzz_local_player_fixture_test.go"
)
created_fixtures=()

cleanup() {
  if [[ ${#created_fixtures[@]} -gt 0 ]]; then
    rm -f -- "${created_fixtures[@]}"
  fi
}
trap cleanup EXIT

for fixture_path in "${fixture_paths[@]}"; do
  if [[ -e "${fixture_path}" ]]; then
    echo "guard fixture path already exists: ${fixture_path}" >&2
    exit 1
  fi
done

bash "scripts/check_local_player_writes.sh"

expect_rejection() {
  local name="$1"
  local fixture_path="$2"
  local content="$3"

  printf '%s\n' "${content}" > "${fixture_path}"
  created_fixtures+=("${fixture_path}")
  if bash "scripts/check_local_player_writes.sh" > /dev/null 2>&1; then
    echo "local player write guard accepted forbidden ${name}" >&2
    exit 1
  fi
  rm -f -- "${fixture_path}"
}

expect_rejection "new package UpdateBalance call" \
  "internal/platform/zzz_local_player_fixture.go" \
  $'package platform\n\nfunc f(m interface{ UpdateBalance() }) { m.UpdateBalance() }'
expect_rejection "new file in legacy package BanPlayer call" \
  "internal/api/player/zzz_local_player_fixture.go" \
  $'package player\n\nfunc f(m interface{ BanPlayer() }) { m.BanPlayer() }'
expect_rejection "PlayerModel.Update map call" \
  "internal/core/zzz_local_player_fixture.go" \
  $'package core\n\nfunc f(svcCtx struct{ PlayerModel interface{ Update() } }) { svcCtx.PlayerModel.Update() }'

# Test files are intentionally exempt so legacy model tests keep building.
printf '%s\n' $'package player\n\nfunc f(m interface{ UpdateBalance() }) { m.UpdateBalance() }' \
  > "internal/api/player/zzz_local_player_fixture_test.go"
created_fixtures+=("internal/api/player/zzz_local_player_fixture_test.go")
bash "scripts/check_local_player_writes.sh" > /dev/null
rm -f -- "internal/api/player/zzz_local_player_fixture_test.go"

echo "PASSED: local player write freeze guard rejects synthetic violations"

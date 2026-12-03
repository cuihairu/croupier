#!/usr/bin/env bash
set -euo pipefail

fixture_paths=(
  "web/src/dashboard-vnext-guard-fixture.ts"
  "internal/agent/dashboard_vnext_guard_fixture.go"
  "internal/drivers/openapi/dashboard_vnext_guard_fixture.go"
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

bash "scripts/dashboard_vnext_guard.sh"

expect_rejection() {
  local name="$1"
  local fixture_path="$2"
  local content="$3"

  printf '%s\n' "${content}" > "${fixture_path}"
  created_fixtures+=("${fixture_path}")
  if bash "scripts/dashboard_vnext_guard.sh"; then
    echo "Dashboard vNext guard accepted forbidden ${name}" >&2
    exit 1
  fi
  rm -f -- "${fixture_path}"
}

expect_acceptance() {
  local name="$1"
  local fixture_path="$2"
  local content="$3"

  printf '%s\n' "${content}" > "${fixture_path}"
  created_fixtures+=("${fixture_path}")
  if ! bash "scripts/dashboard_vnext_guard.sh"; then
    echo "Dashboard vNext guard rejected allowed ${name}" >&2
    exit 1
  fi
  rm -f -- "${fixture_path}"
}

# any-type scan: type positions are forbidden; the English word "any" in
# comments or identifiers is not (i18n batch 45 translated comments to English
# and the bare-word scan false-positived on prose like "any non-empty value").
# Fixtures live under a scanned path (web/src/components/PageRenderer).
expect_rejection "any type annotation" "web/src/components/PageRenderer/dashboard_vnext_guard_any_fixture.tsx" $'const v: any = null;\nexport default v;'
expect_rejection "any type assertion" "web/src/components/PageRenderer/dashboard_vnext_guard_any_fixture.tsx" $'const w = {} as any;\nexport default w;'
expect_rejection "any generic argument" "web/src/components/PageRenderer/dashboard_vnext_guard_any_fixture.tsx" $'const z: Record<string, any> = {};\nexport default z;'
expect_rejection "any array type" "web/src/components/PageRenderer/dashboard_vnext_guard_any_fixture.tsx" $'const a: any[] = [];\nexport default a;'
expect_acceptance "English word any in comments" "web/src/components/PageRenderer/dashboard_vnext_guard_any_fixture.tsx" $'// fall back to any non-empty value\n/* nodes at any level (including any deeper level) */\nconst prose = "bouncing back any new page";\nexport default prose;'

expect_rejection "Formily runtime import" "web/src/dashboard-vnext-guard-fixture.ts" "import '@formily/core';"
expect_rejection "form-render runtime import" "web/src/dashboard-vnext-guard-fixture.ts" "import 'form-render';"
expect_rejection "legacy Function Form reference" "web/src/dashboard-vnext-guard-fixture.ts" "const legacy = 'FunctionFormManager';"
expect_rejection "legacy page runtime reference" "web/src/dashboard-vnext-guard-fixture.ts" "const legacy = 'WorkspaceRenderer';"
expect_rejection "registration-side UI field" "internal/agent/dashboard_vnext_guard_fixture.go" $'package agent\n\nconst dashboardVNextGuardFixture = "category_display"'

# The openapi driver moved internal/platform/openapi -> internal/drivers/openapi
# (#66 P1-a). Before the scan list followed, rg exited 2 on the stale path and this
# negative check passed silently.
expect_rejection "registration-side UI field in moved driver tree" "internal/drivers/openapi/dashboard_vnext_guard_fixture.go" $'package openapi\n\nconst dashboardVNextGuardFixture = "category_display"'

echo "Dashboard vNext guard rejection test passed."

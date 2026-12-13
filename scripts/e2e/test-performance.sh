#!/usr/bin/env bash
# scripts/e2e/test-performance.sh
# Concurrent API load check against a running Croupier server (CR-FIX-24).
#
# Replaces the legacy serial curl + bc script (which probed a non-existent
# player.ban endpoint and never failed on latency). Uses tools/loadcheck:
#   - concurrent workers with P50/P95/P99/max per endpoint;
#   - real demo-game player.list invoke instead of player.ban;
#   - transport/HTTP errors always fail (even in advisory mode);
#   - MAX_P95 is optional and unset by default (owner-signed capacity targets
#     are still pending under PERF-001..003; without MAX_P95 this is advisory).
#
# Env:
#   SERVER_URL (default http://localhost:18780)
#   ADMIN_USERNAME / ADMIN_PASSWORD (default admin / admin123)
#   GAME_ID / GAME_ENV (default demo-game / demo)
#   CONCURRENCY (default 8), REQUESTS per endpoint (default 100)
#   MAX_P95 (optional Go duration, e.g. 500ms; empty = advisory report only)
#   MAX_ERROR_RATE (default 0)
#   JSON_OUT / BENCHSTAT_OUT (optional artifact paths)
#   EXTRA_ARGS (optional extra flags passed to loadcheck)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
cd "$REPO_ROOT"

args=(
  -base-url "${SERVER_URL:-http://localhost:18780}"
  -username "${ADMIN_USERNAME:-admin}"
  -password "${ADMIN_PASSWORD:-admin123}"
  -game-id "${GAME_ID:-demo-game}"
  -env "${GAME_ENV:-demo}"
  -concurrency "${CONCURRENCY:-8}"
  -requests "${REQUESTS:-100}"
  -max-error-rate "${MAX_ERROR_RATE:-0}"
)
if [[ -n "${MAX_P95:-}" ]]; then
  args+=(-max-p95 "$MAX_P95")
fi
if [[ -n "${JSON_OUT:-}" ]]; then
  args+=(-json "$JSON_OUT")
fi
if [[ -n "${BENCHSTAT_OUT:-}" ]]; then
  args+=(-benchstat "$BENCHSTAT_OUT")
fi

if [[ -x "./bin/loadcheck" ]]; then
  exec ./bin/loadcheck "${args[@]}" ${EXTRA_ARGS:-}
fi
exec go run ./tools/loadcheck "${args[@]}" ${EXTRA_ARGS:-}

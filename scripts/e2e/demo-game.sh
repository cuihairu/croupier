#!/bin/bash
# scripts/e2e/demo-game.sh
# Demo-game E2E: real three-process stack (server + agent + demo-game) proving
# the PageSpec publish closure and the exactly-once store across restart.
#
# Chain under test (sdks/go/cmd/demo-game is a simulated integrator — it only
# imports the public Go SDK):
#   1. Boot server (sqlite) + agent (demo-game scope) + demo-game (seed 7).
#   2. Provider registration: demo-game's function surface (34 base + DGR
#      extensions) lands in the scoped registry via agent → server.
#   3. Publish closure: PUT draft (fixtures exported from the five gameOps
#      TSX templates, DGR-007) → publish → published snapshots serve the
#      console; each page's list binding executes against the demo store.
#   4. Binding execution over the published page: list / create / detail
#      against the demo store with authoritative re-reads; the player
#      workbench adds the GAME-002 chain (list filter → update → recharge →
#      mail, each re-read via player.get, missing player never shown as
#      success); the
#      mail-compensation page adds the GAME-003 chain (send → per-recipient
#      credential read-back → partial failure → retry → duplicate no-resend →
#      idempotent replay → approval receipt → cancel).
#   5. Exactly-once across restart: kill demo-game, restart on the same DSN,
#      replay the SAME recharge payload + operationId → identical receipt,
#      balance unchanged; same operationId with a different payload →
#      fingerprint conflict rejected.
#
# Prerequisites: Go toolchain, jq, curl. No docker needed.
# CI: .github/workflows/ci-demo-game.yml runs this same script.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
cd "$REPO_ROOT"

SERVER_URL="${SERVER_URL:-http://localhost:18780}"
GAME_ID="${GAME_ID:-demo-game}"
GAME_ENV="${GAME_ENV:-demo}"
FIXTURE="$SCRIPT_DIR/fixtures/demo-game/player-manage.pagespec.json"
AGENT_CONFIG_SRC="$SCRIPT_DIR/fixtures/demo-game/agent.e2e.yaml"
PAGE_KEY="template--player-manage"
SEED="${SEED:-7}"
# Local stacks often share the machine with the deployed demo stack (its
# agent gateway holds 19091 and demo-game health 18090), so the E2E picks
# non-default local ports and rewrites the canonical fixture per run — the
# agent binary has no env override layer for config keys.
AGENT_PORT="${AGENT_PORT:-19093}"
DEMO_HTTP_PORT="${DEMO_HTTP_PORT:-18093}"

RED='\033[0;31m'; GREEN='\033[0;32m'; NC='\033[0m'
PASS=0; FAIL=0
ok()   { echo -e "${GREEN}PASS${NC} — $1"; PASS=$((PASS+1)); }
fail() { echo -e "${RED}FAIL${NC} — $1"; FAIL=$((FAIL+1)); }
assert_eq() { # name expected actual
  if [ "$2" = "$3" ]; then ok "$1 ($3)"; else fail "$1 (expected $2, got $3)"; fi
}

SERVER_PID=""; AGENT_PID=""; GAME_PID=""
WORK="$(mktemp -d /tmp/croupier-demo-game-e2e.XXXXXX)"
cleanup() {
  [ -n "$GAME_PID" ]   && kill "$GAME_PID"   2>/dev/null
  [ -n "$AGENT_PID" ]  && kill "$AGENT_PID"  2>/dev/null
  [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null
  wait 2>/dev/null
}
trap cleanup EXIT

start_demo_game() { # $1 = log suffix
  ./bin/demo-game \
    -agent "127.0.0.1:$AGENT_PORT" \
    -game-id "$GAME_ID" -env "$GAME_ENV" \
    -dsn "$WORK/demo.db" -seed "$SEED" \
    -http-addr "127.0.0.1:$DEMO_HTTP_PORT" \
    >> "$WORK/demo-game-$1.log" 2>&1 &
  GAME_PID=$!
}

wait_readyz() { # $1 = name, $2 = max seconds
  for _ in $(seq 1 "${2:-30}"); do
    if curl -sf "http://127.0.0.1:$DEMO_HTTP_PORT/readyz" > /dev/null 2>&1; then return 0; fi
    sleep 1
  done
  echo "::demo-game $1 not ready; last log:"; tail -20 "$WORK"/demo-game-*.log
  return 1
}

echo "==> Demo-game E2E (workdir $WORK)"

# --- 1. Build the three processes ---
export GOTMPDIR="${GOTMPDIR:-/tmp}"
mkdir -p bin "$GOTMPDIR"
echo "Building server / agent / demo-game..."
go build -o bin/croupier-server ./cmd/server || { fail "build server"; exit 1; }
go build -o bin/croupier-agent ./cmd/sidecar-agent || { fail "build agent"; exit 1; }
( cd sdks/go && go build -o "$REPO_ROOT/bin/demo-game" ./cmd/demo-game ) || { fail "build demo-game"; exit 1; }
ok "binaries built"

# --- 2. Boot server (sqlite, default ports) ---
: > "$WORK/server.log"
DB_DRIVER=sqlite \
DATABASE_URL="$WORK/croupier.db" \
STORAGE_DRIVER=file \
STORAGE_BASE_DIR="$WORK/uploads" \
./bin/croupier-server --config configs/test-sqlite.yaml >> "$WORK/server.log" 2>&1 &
SERVER_PID=$!
for i in $(seq 1 60); do
  curl -sf "$SERVER_URL/healthz" > /dev/null 2>&1 && break
  kill -0 "$SERVER_PID" 2>/dev/null || { fail "server exited early"; tail -30 "$WORK/server.log"; exit 1; }
  sleep 1
done
curl -sf "$SERVER_URL/healthz" > /dev/null 2>&1 && ok "server ready" || { fail "server not ready"; tail -30 "$WORK/server.log"; exit 1; }

# --- 3. Login ---
TOKEN=$(curl -s -X POST "$SERVER_URL/api/v1/auth/login" \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"admin123"}' | jq -r '.token // empty')
[ -n "$TOKEN" ] && ok "auth login" || { fail "auth login"; exit 1; }
AUTH=(-H "Authorization: Bearer $TOKEN" -H "X-Game-ID: $GAME_ID" -H "X-Env: $GAME_ENV")

# --- 4. Boot agent (demo-game scope) + demo-game ---
sed -e "s/19091/$AGENT_PORT/g" "$AGENT_CONFIG_SRC" > "$WORK/agent.e2e.yaml"
: > "$WORK/agent.log"
./bin/croupier-agent agent --config "$WORK/agent.e2e.yaml" >> "$WORK/agent.log" 2>&1 &
AGENT_PID=$!

start_demo_game "1"
wait_readyz "first boot" 30 && ok "demo-game ready (seed $SEED)" || { fail "demo-game not ready"; tail -30 "$WORK"/demo-game-*.log; exit 1; }

# --- 5. Provider registration surfaces in the scoped registry ---
registered=""
for i in $(seq 1 45); do
  if curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/functions" | jq -e '.items[]? | select(.id == "player.list")' > /dev/null 2>&1; then
    registered=1; break
  fi
  sleep 2
done
if [ -n "$registered" ]; then ok "provider registration (player.list in scoped registry)"; else
  fail "player.list not registered"; tail -20 "$WORK/agent.log"; tail -20 "$WORK"/demo-game-1.log; exit 1
fi
count=$(curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/functions" | jq '.items | length')
echo "    registered functions in scope: $count"

# --- 6. Proposals rebuild covers the players resource ---
code=$(curl -s -o "$WORK/rebuild.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/proposals/rebuild" -H "Content-Type: application/json" -d '{}')
assert_eq "POST /pages/proposals/rebuild" 200 "$code"

# --- 7. Publish closure: draft → publish → console snapshot ---
# New page: optimistic lock starts at revision 0 (response bumps to 1).
jq -c '. + {draftRevision: 0}' "$FIXTURE" > "$WORK/save-body.json"
code=$(curl -s -o "$WORK/save.json" -w "%{http_code}" -X PUT "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/$PAGE_KEY" -H "Content-Type: application/json" \
  --data-binary "@$WORK/save-body.json")
assert_eq "PUT draft (fixture pagespec)" 200 "$code"
REV=$(jq -r '.draftRevision // empty' "$WORK/save.json")
[ -n "$REV" ] && ok "draft saved (revision $REV)" || { fail "no draftRevision in save response"; cat "$WORK/save.json"; exit 1; }

code=$(curl -s -o "$WORK/publish.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/$PAGE_KEY/publish" -H "Content-Type: application/json" \
  -d "{\"draftRevision\": $REV}")
assert_eq "POST publish" 200 "$code"
jq -e '.published == true' "$WORK/publish.json" > /dev/null \
  && ok "page published" || { fail "publish did not report published=true"; cat "$WORK/publish.json"; }

# Published snapshot serves the console (spec fields really landed in DB).
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$PAGE_KEY" > "$WORK/console-page.json"
jq -e '.page.pageKey == "template--player-manage"' "$WORK/console-page.json" > /dev/null \
  && ok "console snapshot pageKey" || { fail "console snapshot pageKey"; cat "$WORK/console-page.json"; }
BINDINGS=$(jq '.page.bindings | length' "$WORK/console-page.json")
assert_eq "console snapshot bindings" 11 "$BINDINGS"
jq -e '.page.title["zh-CN"] == "玩家管理"' "$WORK/console-page.json" > /dev/null \
  && ok "console snapshot localized title" || fail "console snapshot localized title"

# --- 7b. Publish closure for the four remaining template fixtures (DGR-007) ---
# Same chain per template: PUT draft (fixture exported from the TSX template,
# drift-locked by web/src/components/PageRenderer/templates/__tests__/
# gameOpsPagespecFixtures.test.ts) -> publish -> console snapshot serves it.
publish_fixture() { # $1 = fixture name, $2 = pageKey, $3 = zh title
  local name="$1" key="$2" zh="$3"
  jq -c '. + {draftRevision: 0}' "$SCRIPT_DIR/fixtures/demo-game/$name.pagespec.json" \
    > "$WORK/save-$name.json"
  local code
  code=$(curl -s -o "$WORK/saved-$name.json" -w "%{http_code}" -X PUT "${AUTH[@]}" \
    "$SERVER_URL/api/v1/pages/$key" -H "Content-Type: application/json" \
    --data-binary "@$WORK/save-$name.json")
  assert_eq "PUT draft ($name)" 200 "$code"
  local rev
  rev=$(jq -r '.draftRevision // empty' "$WORK/saved-$name.json")
  [ -n "$rev" ] || { fail "no draftRevision in save response ($name)"; cat "$WORK/saved-$name.json"; return; }
  code=$(curl -s -o "$WORK/publish-$name.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
    "$SERVER_URL/api/v1/pages/$key/publish" -H "Content-Type: application/json" \
    -d "{\"draftRevision\": $rev}")
  assert_eq "POST publish ($name)" 200 "$code"
  jq -e '.published == true' "$WORK/publish-$name.json" > /dev/null \
    || { fail "publish did not report published=true ($name)"; cat "$WORK/publish-$name.json"; }
  # Published snapshot serves the console with the fixture's own shape.
  curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$key" > "$WORK/console-$name.json"
  jq -e --arg k "$key" '.page.pageKey == $k' "$WORK/console-$name.json" > /dev/null \
    || { fail "console snapshot pageKey ($name)"; cat "$WORK/console-$name.json"; }
  local want got
  want=$(jq '.bindings | length' "$SCRIPT_DIR/fixtures/demo-game/$name.pagespec.json")
  got=$(jq '.page.bindings | length' "$WORK/console-$name.json")
  assert_eq "console snapshot bindings ($name)" "$want" "$got"
  jq -e --arg t "$zh" '.page.title["zh-CN"] == $t' "$WORK/console-$name.json" > /dev/null \
    || { fail "console snapshot localized title ($name)"; cat "$WORK/console-$name.json"; }
}
publish_fixture "mail-compensation" "template--mail-compensation" "邮件与补偿"
publish_fixture "ban-management" "template--ban-management" "封禁管理"
publish_fixture "order-review" "template--order-review" "订单核查"
publish_fixture "activity-config" "template--activity-config" "活动配置"

# --- 7c. List binding executes over each published page (read-back) ---
execute_list_binding() { # $1 = pageKey, $2 = name
  local key="$1" name="$2"
  curl -s -X POST "${AUTH[@]}" \
    "$SERVER_URL/api/v1/console/pages/$key/bindings/list/execute" \
    -H "Content-Type: application/json" -d '{"context":{}}' > "$WORK/exe-list-$name.json"
  jq -e '.result.data.items | length > 0' "$WORK/exe-list-$name.json" > /dev/null \
    && ok "binding list.execute ($name)" \
    || { fail "binding list.execute ($name)"; cat "$WORK/exe-list-$name.json"; }
}
execute_list_binding "template--mail-compensation" "mail"
execute_list_binding "template--ban-management" "ban"
execute_list_binding "template--order-review" "order"
execute_list_binding "template--activity-config" "activity"

# --- 8. Binding execution over the published page ---
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$PAGE_KEY/bindings/list/execute" \
  -H "Content-Type: application/json" -d '{"context":{}}' > "$WORK/exe-list.json"
LIST_TOTAL=$(jq '.result.data.total // 0' "$WORK/exe-list.json")
[ "$LIST_TOTAL" -ge 1 ] 2>/dev/null && ok "binding list.execute (total=$LIST_TOTAL)" \
  || { fail "binding list.execute"; cat "$WORK/exe-list.json"; }

curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$PAGE_KEY/bindings/create/execute" \
  -H "Content-Type: application/json" \
  -d '{"context":{"form":{"nickname":"e2e-binding-player","level":10,"vip":1}}}' > "$WORK/exe-create.json"
jq -e '.result.data.id | length > 0' "$WORK/exe-create.json" > /dev/null \
  && ok "binding create.execute" || { fail "binding create.execute"; cat "$WORK/exe-create.json"; }

# Authoritative re-read: the created player exists via direct invoke.
NEW_ID=$(curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/player.list/invoke" \
  -H "Content-Type: application/json" \
  -d '{"params":{"nickname":"e2e-binding-player"},"mode":"sync"}' \
  | jq -r '.result.items[0].id // empty')
[ -n "$NEW_ID" ] && ok "created player visible via invoke ($NEW_ID)" || { fail "created player not found"; }

curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$PAGE_KEY/bindings/detail/execute" \
  -H "Content-Type: application/json" \
  -d "{\"context\":{\"row\":{\"id\":\"$NEW_ID\"}}}" > "$WORK/exe-detail.json"
jq -e '.result.data.nickname == "e2e-binding-player"' "$WORK/exe-detail.json" > /dev/null \
  && ok "binding detail.execute (authoritative re-read)" || { fail "binding detail.execute"; cat "$WORK/exe-detail.json"; }

# --- 8a. GAME-002 player workbench (demo-game acceptance) ---
# List/detail/actions over the published template--player-manage page; every
# write is checked against an authoritative player.get re-read, and failures
# must not surface as success.
execute_binding() { # $1 = binding id, $2 = context json, $3 = out file
  curl -s -X POST "${AUTH[@]}" \
    "$SERVER_URL/api/v1/console/pages/$PAGE_KEY/bindings/$1/execute" \
    -H "Content-Type: application/json" -d "{\"context\":$2}" > "$3"
}
player_get() { # $1 = player id
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/player.get/invoke" \
    -H "Content-Type: application/json" -d "{\"params\":{\"id\":\"$1\"},\"mode\":\"sync\"}"
}

# List filter: a nickname that cannot exist returns total=0 (not the full list).
execute_binding list '{"form":{"current":1,"pageSize":20,"nickname":"no-such-player-g002"}}' "$WORK/exe-g002-list-miss.json"
G002_MISS_TOTAL=$(jq -r '.result.data.total // -1' "$WORK/exe-g002-list-miss.json")
if [ "$G002_MISS_TOTAL" = "0" ] && jq -e '.result.data.items | length == 0' "$WORK/exe-g002-list-miss.json" > /dev/null; then
  ok "GAME-002 list filter (nickname miss → total=0)"
else
  fail "GAME-002 list filter (total=$G002_MISS_TOTAL)"; cat "$WORK/exe-g002-list-miss.json"
fi
execute_binding list '{"form":{"current":1,"pageSize":20,"nickname":"e2e-binding-player"}}' "$WORK/exe-g002-list-hit.json"
if jq -e --arg id "$NEW_ID" '.result.data.items | map(.id) | index($id) != null' "$WORK/exe-g002-list-hit.json" > /dev/null; then
  ok "GAME-002 list filter (nickname hit contains $NEW_ID)"
else
  fail "GAME-002 list filter (nickname hit)"; cat "$WORK/exe-g002-list-hit.json"
fi

# Update: binding args land in the store — authoritative re-read matches form.
execute_binding update "{\"row\":{\"id\":\"$NEW_ID\"},\"form\":{\"nickname\":\"WB renamed\",\"level\":9,\"vip\":3}}" "$WORK/exe-g002-update.json"
G002_UPD=$(player_get "$NEW_ID" | jq -c '.result | {nickname, level, vip}')
assert_eq "GAME-002 update applied (authoritative re-read)" '{"nickname":"WB renamed","level":9,"vip":3}' "$G002_UPD"

# Recharge: binding action credits exactly the amount; authoritative balance.
G002_BAL0=$(player_get "$NEW_ID" | jq -r '.result.balanceGold')
execute_binding action.recharge "{\"row\":{\"id\":\"$NEW_ID\"},\"form\":{\"amount\":120,\"channel\":\"e2e\"}}" "$WORK/exe-g002-recharge.json"
G002_BAL1=$(player_get "$NEW_ID" | jq -r '.result.balanceGold')
if jq -e '.result.data.success == true' "$WORK/exe-g002-recharge.json" > /dev/null; then
  assert_eq "GAME-002 recharge credited via binding" "$((G002_BAL0 + 120))" "$G002_BAL1"
else
  fail "GAME-002 recharge binding"; cat "$WORK/exe-g002-recharge.json"
fi

# Mail: binding action reaches the game store.
execute_binding action.mail "{\"row\":{\"id\":\"$NEW_ID\"},\"form\":{\"title\":\"e2e g002 mail\",\"content\":\"GAME-002 mail\"}}" "$WORK/exe-g002-mail.json"
jq -e '.result.data.success == true' "$WORK/exe-g002-mail.json" > /dev/null \
  && ok "GAME-002 mail sent via binding" || { fail "GAME-002 mail binding"; cat "$WORK/exe-g002-mail.json"; }

# Missing player: detail returns null data (no fabricated row) and update
# reports success=false — neither is a success.
execute_binding detail '{"row":{"id":"g002-missing-player"}}' "$WORK/exe-g002-detail-miss.json"
jq -e '.result.kind == "sync" and .result.data == null' "$WORK/exe-g002-detail-miss.json" > /dev/null \
  && ok "GAME-002 missing player detail is empty, not a fake row" \
  || { fail "GAME-002 missing player detail"; cat "$WORK/exe-g002-detail-miss.json"; }
execute_binding update '{"row":{"id":"g002-missing-player"},"form":{"nickname":"ghost","level":1,"vip":0}}' "$WORK/exe-g002-update-miss.json"
if jq -e '.result.data != null and .result.data.success != true' "$WORK/exe-g002-update-miss.json" > /dev/null; then
  ok "GAME-002 missing player update not reported as success"
else
  fail "GAME-002 missing player update shown as success"; cat "$WORK/exe-g002-update-miss.json"
fi

# --- 8b. GAME-003 mail & compensation chain (demo-game acceptance) ---
# Template/approval/task reuse, per-recipient credential verification,
# partial-failure retry and duplicate-no-resend, all through the published
# mail-compensation page bindings and the platform invoke chain.
MAIL_KEY="template--mail-compensation"
invoke_fn() { # $1 = function id, $2 = params JSON
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/$1/invoke" \
    -H "Content-Type: application/json" \
    -d "{\"params\":$2,\"mode\":\"sync\"}"
}

# Template reuse: create a mail task through the published page binding.
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$MAIL_KEY/bindings/create/execute" \
  -H "Content-Type: application/json" \
  -d '{"context":{"form":{"type":"mail","title":"e2e mail chain","detail":"GAME-003 full chain","receiverRange":"all"}}}' > "$WORK/mail-create.json"
MAIL_TASK=$(jq -r '.result.data.id // empty' "$WORK/mail-create.json")
[ -n "$MAIL_TASK" ] && ok "GAME-003 mail task via published binding ($MAIL_TASK)" \
  || { fail "GAME-003 mail task via published binding"; cat "$WORK/mail-create.json"; }

# Authoritative re-read: the task exists game-side with the created shape.
STATUS1=$(invoke_fn mail_task.get "{\"id\":\"$MAIL_TASK\"}" | jq -r '.result.status // empty')
[ "$STATUS1" = "sent" ] && ok "GAME-003 mail task re-read (status=$STATUS1)" \
  || fail "GAME-003 mail task re-read (got '$STATUS1')"

# Per-recipient credential verification: one send pass, then read back every
# credential row and match it against the receipt (GAME-010 operationId).
MAIL_OP="e2e-mail-op-1"
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/mail_task.send/invoke" \
  -H "Content-Type: application/json" \
  -d "{\"params\":{\"id\":\"$MAIL_TASK\",\"operationId\":\"$MAIL_OP\"},\"mode\":\"sync\"}" > "$WORK/mail-send.json"
ATTEMPTED=$(jq -r '.result.attempted // 0' "$WORK/mail-send.json")
DELIVERED=$(jq -r '.result.delivered // 0' "$WORK/mail-send.json")
FAILED=$(jq -r '.result.failed // 0' "$WORK/mail-send.json")
if [ "$ATTEMPTED" -gt 0 ] && [ "$DELIVERED" -eq "$ATTEMPTED" ] && [ "$FAILED" -eq 0 ]; then
  ok "GAME-003 mail send receipt (attempted=$ATTEMPTED delivered=$DELIVERED)"
else
  fail "GAME-003 mail send receipt"; cat "$WORK/mail-send.json"
fi

invoke_fn mail_task.recipients "{\"taskId\":\"$MAIL_TASK\",\"pageSize\":200}" > "$WORK/mail-recipients.json"
REC_TOTAL=$(jq -r '.result.total // 0' "$WORK/mail-recipients.json")
REC_BAD=$(jq --arg op "$MAIL_OP" '[.result.items[] | select(.status != "delivered" or .operationId != $op)] | length' "$WORK/mail-recipients.json")
if [ "$REC_TOTAL" -eq "$ATTEMPTED" ] && [ "$REC_BAD" -eq 0 ]; then
  ok "GAME-003 per-recipient credentials verified ($REC_TOTAL rows delivered, operationId matches)"
else
  fail "GAME-003 per-recipient credentials (total=$REC_TOTAL mismatched=$REC_BAD)"; cat "$WORK/mail-recipients.json"
fi

# Duplicate operations never re-send, two shapes:
#   a) same operationId + same payload → the exactly-once row replays the
#      committed receipt verbatim (no second delivery pass runs);
#   b) a fresh operationId finds no undelivered recipient → rejected, and
#      the credential set is untouched by both.
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/mail_task.send/invoke" \
  -H "Content-Type: application/json" \
  -d "{\"params\":{\"id\":\"$MAIL_TASK\",\"operationId\":\"$MAIL_OP\"},\"mode\":\"sync\"}" > "$WORK/mail-send-replay.json"
REC_TOTAL_AFTER=$(invoke_fn mail_task.recipients "{\"taskId\":\"$MAIL_TASK\",\"pageSize\":200}" | jq -r '.result.total // 0')
if [ "$(jq -cS '.result' "$WORK/mail-send-replay.json")" = "$(jq -cS '.result' "$WORK/mail-send.json")" ] \
   && [ "$REC_TOTAL_AFTER" -eq "$REC_TOTAL" ]; then
  ok "GAME-003 same-operation send replays the committed receipt verbatim ($REC_TOTAL_AFTER rows unchanged)"
else
  fail "GAME-003 same-operation send diverged from the committed receipt"; cat "$WORK/mail-send-replay.json"
fi

curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/mail_task.send/invoke" \
  -H "Content-Type: application/json" \
  -d "{\"params\":{\"id\":\"$MAIL_TASK\",\"operationId\":\"${MAIL_OP}-fresh\"},\"mode\":\"sync\"}" > "$WORK/mail-send-fresh.json"
REC_TOTAL_FRESH=$(invoke_fn mail_task.recipients "{\"taskId\":\"$MAIL_TASK\",\"pageSize\":200}" | jq -r '.result.total // 0')
if [ "$(jq -r '.result.success // "false"' "$WORK/mail-send-fresh.json")" != "true" ] \
   && [ "$REC_TOTAL_FRESH" -eq "$REC_TOTAL" ]; then
  ok "GAME-003 fresh-operation send rejected, credentials untouched ($REC_TOTAL_FRESH rows)"
else
  fail "GAME-003 fresh-operation send re-sent or succeeded"; cat "$WORK/mail-send-fresh.json"
fi

# Partial failure then retry: an item-level fault rule fails every 2nd
# recipient of a second task; retry after clearing the rules touches only
# the failed rows — delivered rows are never re-sent and keep their row
# identity (same id/createdAt, operationId switches to the retry's).
curl -s -X PUT "http://127.0.0.1:$DEMO_HTTP_PORT/fault/rules" \
  -H "Content-Type: application/json" \
  -d '{"rules":[{"id":"e2e-mail-partial","functionId":"mail_task.send","mode":"partial_success","itemEveryN":2,"errorCode":"e2e_injected"}]}' > /dev/null
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$MAIL_KEY/bindings/create/execute" \
  -H "Content-Type: application/json" \
  -d '{"context":{"form":{"type":"mail","title":"e2e mail partial","detail":"GAME-003 partial","receiverRange":"all"}}}' > "$WORK/mail-create2.json"
MAIL_TASK2=$(jq -r '.result.data.id // empty' "$WORK/mail-create2.json")
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/mail_task.send/invoke" \
  -H "Content-Type: application/json" \
  -d "{\"params\":{\"id\":\"$MAIL_TASK2\",\"operationId\":\"e2e-mail-op-2\"},\"mode\":\"sync\"}" > "$WORK/mail-send2.json"
ATTEMPTED2=$(jq -r '.result.attempted // 0' "$WORK/mail-send2.json")
DELIVERED2=$(jq -r '.result.delivered // 0' "$WORK/mail-send2.json")
FAILED2=$(jq -r '.result.failed // 0' "$WORK/mail-send2.json")
STATUS2=$(invoke_fn mail_task.get "{\"id\":\"$MAIL_TASK2\"}" | jq -r '.result.status // empty')
invoke_fn mail_task.recipients "{\"taskId\":\"$MAIL_TASK2\",\"status\":\"failed\",\"pageSize\":200}" > "$WORK/mail2-failed.json"
FAILED_ROWS=$(jq -c '[.result.items[] | {id, createdAt}]' "$WORK/mail2-failed.json")
if [ "$FAILED2" -gt 0 ] && [ "$((FAILED2 + DELIVERED2))" -eq "$ATTEMPTED2" ] && [ "$STATUS2" = "partial_failed" ] \
   && [ "$(jq '.result.items | length' "$WORK/mail2-failed.json")" -eq "$FAILED2" ]; then
  ok "GAME-003 partial failure injected (failed=$FAILED2 of $ATTEMPTED2, status=$STATUS2)"
else
  fail "GAME-003 partial failure injection"; cat "$WORK/mail-send2.json"
fi

curl -s -X DELETE "http://127.0.0.1:$DEMO_HTTP_PORT/fault/rules" > /dev/null
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/mail_task.retry_failed/invoke" \
  -H "Content-Type: application/json" \
  -d "{\"params\":{\"id\":\"$MAIL_TASK2\",\"operationId\":\"e2e-mail-op-retry\"},\"mode\":\"sync\"}" > "$WORK/mail-retry.json"
RETRIED=$(jq -r '.result.retried // 0' "$WORK/mail-retry.json")
invoke_fn mail_task.recipients "{\"taskId\":\"$MAIL_TASK2\",\"pageSize\":200}" > "$WORK/mail2-after.json"
AFTER_TOTAL=$(jq -r '.result.total // 0' "$WORK/mail2-after.json")
AFTER_FAILED=$(jq '[.result.items[] | select(.status != "delivered")] | length' "$WORK/mail2-after.json")
REPAIRED=$(jq --argjson before "$FAILED_ROWS" '
  [ $before[] as $b | ([.result.items[] | select(.id == $b.id)] | first) as $r
    | select($r != null and $r.status == "delivered" and $r.createdAt == $b.createdAt) | $b.id ] | length
' "$WORK/mail2-after.json")
if [ "$RETRIED" -eq "$FAILED2" ] && [ "$AFTER_TOTAL" -eq "$ATTEMPTED2" ] && [ "$AFTER_FAILED" -eq 0 ] \
   && [ "$REPAIRED" -eq "$FAILED2" ]; then
  ok "GAME-003 retry repairs exactly the failed rows (retried=$RETRIED, rows=$AFTER_TOTAL, identity preserved)"
else
  fail "GAME-003 retry mismatch (retried=$RETRIED total=$AFTER_TOTAL failed=$AFTER_FAILED repaired=$REPAIRED want=$FAILED2)"
  cat "$WORK/mail-retry.json"
fi

# Platform-side idempotency (D4): the same Idempotency-Key on the page
# binding replays the stored result and creates the task only once.
IDEM_BODY='{"context":{"form":{"type":"mail","title":"e2e idem mail","detail":"GAME-003 idem","receiverRange":"all"}}}'
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$MAIL_KEY/bindings/create/execute" \
  -H "Content-Type: application/json" -H "Idempotency-Key: e2e-mail-idem-1" \
  -d "$IDEM_BODY" > "$WORK/mail-idem-1.json"
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$MAIL_KEY/bindings/create/execute" \
  -H "Content-Type: application/json" -H "Idempotency-Key: e2e-mail-idem-1" \
  -d "$IDEM_BODY" > "$WORK/mail-idem-2.json"
IDEM_TASKS=$(invoke_fn mail_task.list "{\"type\":\"mail\",\"pageSize\":200}" \
  | jq '[.result.items[] | select(.title == "e2e idem mail")] | length')
if [ "$(jq -r '.replayed // false' "$WORK/mail-idem-2.json")" = "true" ] && [ "$IDEM_TASKS" -eq 1 ]; then
  ok "GAME-003 binding idempotent replay (replayed=true, tasks=$IDEM_TASKS)"
else
  fail "GAME-003 binding idempotency (replayed=$(jq -r '.replayed // false' "$WORK/mail-idem-2.json") tasks=$IDEM_TASKS)"
fi

# Approval receipt: compensation tasks surface the game-side approval
# reference through the same published binding (approval reuse).
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$MAIL_KEY/bindings/create/execute" \
  -H "Content-Type: application/json" \
  -d '{"context":{"form":{"type":"compensation","title":"e2e comp approval","detail":"GAME-003 approval","perAmount":100}}}' > "$WORK/mail-comp.json"
COMP_TASK=$(jq -r '.result.data.id // empty' "$WORK/mail-comp.json")
COMP_APPROVAL=$(jq -r '.result.data.approvalId // empty' "$WORK/mail-comp.json")
COMP_STATUS=$(invoke_fn mail_task.get "{\"id\":\"$COMP_TASK\"}" | jq -r '.result.status // empty')
if [ -n "$COMP_APPROVAL" ] && [ "$COMP_STATUS" = "pending_approval" ]; then
  ok "GAME-003 compensation approval receipt ($COMP_TASK / $COMP_APPROVAL pending_approval)"
else
  fail "GAME-003 compensation approval receipt"; cat "$WORK/mail-comp.json"
fi

# Cancel through the page binding while the compensation task is pending.
curl -s -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/console/pages/$MAIL_KEY/bindings/action.cancelTask/execute" \
  -H "Content-Type: application/json" \
  -d "{\"context\":{\"row\":{\"id\":\"$COMP_TASK\"}}}" > "$WORK/mail-cancel.json"
CANCEL_STATUS=$(invoke_fn mail_task.get "{\"id\":\"$COMP_TASK\"}" | jq -r '.result.status // empty')
if [ "$(jq -r '.result.data.success // .result.success // "false"' "$WORK/mail-cancel.json")" = "true" ] \
   && [ "$CANCEL_STATUS" = "cancelled" ]; then
  ok "GAME-003 cancel binding (status=$CANCEL_STATUS)"
else
  fail "GAME-003 cancel binding"; cat "$WORK/mail-cancel.json"
fi

# --- 9. Exactly-once across restart (same DSN, replayed operationId) ---
OP_ID="e2e-replay-op-1"
recharge() { # $1 = amount
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/player.recharge/invoke" \
    -H "Content-Type: application/json" \
    -d "{\"params\":{\"playerId\":\"$NEW_ID\",\"amount\":$1,\"channel\":\"e2e\",\"operationId\":\"$OP_ID\"},\"mode\":\"sync\"}"
}
balance() {
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/player.get/invoke" \
    -H "Content-Type: application/json" \
    -d "{\"params\":{\"id\":\"$NEW_ID\"},\"mode\":\"sync\"}" | jq -r '.result.balanceGold'
}

BAL0=$(balance)
recharge 648 > "$WORK/recharge-1.json"
R1=$(jq -c '.result | {success, amount}' "$WORK/recharge-1.json")
BAL1=$(balance)
assert_eq "balance after recharge" "$((BAL0 + 648))" "$BAL1"

kill "$GAME_PID"; wait "$GAME_PID" 2>/dev/null; GAME_PID=""
ok "demo-game stopped (restart replay phase)"
start_demo_game "2"
wait_readyz "second boot" 30 && ok "demo-game restarted on same DSN" || { fail "demo-game restart"; tail -30 "$WORK"/demo-game-2.log; exit 1; }
for i in $(seq 1 30); do
  R=$(recharge 648 | jq -r '.result.success // empty' 2>/dev/null)
  [ "$R" = "true" ] && break
  sleep 2
done
recharge 648 > "$WORK/recharge-2.json"
R2=$(jq -c '.result | {success, amount}' "$WORK/recharge-2.json")
[ -n "$R1" ] && [ "$R1" = "$R2" ] && ok "replay after restart returns identical receipt ($R2)" \
  || { fail "replay receipt mismatch ($R1 vs $R2)"; cat "$WORK/recharge-2.json"; }
BAL2=$(balance)
assert_eq "balance unchanged after replay" "$BAL1" "$BAL2"

# Same operationId + different payload → fingerprint conflict.
recharge 999 > "$WORK/recharge-conflict.json"
if jq -e '.result' "$WORK/recharge-conflict.json" > /dev/null 2>&1 \
   && [ "$(jq -r '.result.success // empty' "$WORK/recharge-conflict.json")" != "true" ]; then
  ok "same operationId with different payload rejected"
else
  fail "fingerprint conflict not rejected"; cat "$WORK/recharge-conflict.json"
fi

# --- 10. GAME-002 execution credentials (operation log) ---
# Every page-bound write appends exactly one demo_oplog row (DGR-006) keyed by
# its resolved operationId — the game-side execution credential that the
# authoritative player.get re-reads above are joined against. player.update
# receipts carry no object id, so its row is located by the id in its input
# summary; the log's operator is the demo's own audit column ("admin") since
# the platform user is not forwarded across the SDK boundary.
oplog_rows() { # $1 = op, $2 = out file
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/oplog.list/invoke" \
    -H "Content-Type: application/json" \
    -d "{\"params\":{\"op\":\"$1\",\"current\":1,\"pageSize\":100},\"mode\":\"sync\"}" > "$2"
}
check_credential() { # $1 = op, $2 = out file
  oplog_rows "$1" "$2"
  G002_CRED=$(jq --arg id "$NEW_ID" -c \
    '[.result.items[] | select(.target == $id or (.inputSummary | contains($id)))
      | {entryId: .id, operationId, operator, target, inputSummary, result}] | last // empty' "$2")
  if [ -n "$G002_CRED" ] && jq -e '.result != "failed" and (.operationId | length > 0)' <<< "$G002_CRED" > /dev/null; then
    ok "GAME-002 $1 execution credential ($G002_CRED)"
  else
    fail "GAME-002 $1 execution credential missing"; cat "$2"
  fi
}
check_credential player.update "$WORK/g002-oplog-update.json"
check_credential player.recharge "$WORK/g002-oplog-recharge.json"
check_credential player.mail "$WORK/g002-oplog-mail.json"

# --- Summary ---
echo ""
echo "==> Demo-game E2E result: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] || exit 1
exit 0

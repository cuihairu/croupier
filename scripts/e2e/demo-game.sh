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
#      UI-001 adds the proposal accept-and-publish chain on resource:oplog
#      (quality gate, manual draft isolation across semantic changes,
#      optimistic locking, diff/merge preview, re-publish, binding read-back,
#      and read-only SQLite snapshot assertions).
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
# Prerequisites: Go toolchain, jq, curl, python3 (or python). No docker needed.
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
PYTHON_BIN="$(command -v python3 || command -v python || true)"
db_query() { # $1 = read-only SQL against the E2E platform sqlite DB
  go run "$SCRIPT_DIR/sqlite_query.go" "$WORK/croupier.db" "$1"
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
execute_binding() { # $1 = page key, $2 = binding id, $3 = context json, $4 = out file
  curl -s -X POST "${AUTH[@]}" \
    "$SERVER_URL/api/v1/console/pages/$1/bindings/$2/execute" \
    -H "Content-Type: application/json" -d "{\"context\":$3}" > "$4"
}
player_get() { # $1 = player id
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/player.get/invoke" \
    -H "Content-Type: application/json" -d "{\"params\":{\"id\":\"$1\"},\"mode\":\"sync\"}"
}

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

# --- 7d. UI-001 proposal accept-and-publish + manual draft isolation ---
# Uses the standalone resource:oplog proposal (ready quality, oplog.list
# binding) so no five-template fixture or seed count is perturbed.
UI_PROPOSAL="resource:oplog"
UI_PAGE="resource--oplog"

# Quality gate: a needs_review proposal cannot be direct-published.
code=$(curl -s -o "$WORK/ui001-review-gate.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/proposals/task:report.generate/accept-and-publish" \
  -H "Content-Type: application/json" -d '{}')
REVIEW_ERR=$(jq -r '.error // empty' "$WORK/ui001-review-gate.json")
if [ "$code" = "422" ] && [ "$REVIEW_ERR" = "validation_failed" ]; then
  ok "UI-001 needs_review proposal refused by direct-publish gate (422 validation_failed)"
else
  fail "UI-001 needs_review proposal gate (status=$code error=$REVIEW_ERR)"; cat "$WORK/ui001-review-gate.json"
fi

# Inbox lists resource:oplog as publishable; accept-and-publish materializes
# draft v1 and immutable published snapshot v1 in one call.
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/proposals/inbox" > "$WORK/ui001-inbox.json"
jq -e --arg k "$UI_PROPOSAL" \
  '.publishable[] | select(.proposalKey == $k and .quality == "ready" and .status == "pending")' \
  "$WORK/ui001-inbox.json" > /dev/null \
  && ok "UI-001 inbox lists resource:oplog as publishable (ready/pending)" \
  || { fail "UI-001 inbox publishable entry"; cat "$WORK/ui001-inbox.json"; }

code=$(curl -s -o "$WORK/ui001-accept.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/proposals/$UI_PROPOSAL/accept-and-publish" \
  -H "Content-Type: application/json" -d '{}')
assert_eq "UI-001 accept-and-publish HTTP status" "200" "$code"
if jq -e --arg p "$UI_PAGE" \
  '.pageKey == $p and .draftRevision == 1 and .publishedVersion == 1' \
  "$WORK/ui001-accept.json" > /dev/null; then
  ok "UI-001 accept-and-publish materialized draft v1 + published v1"
else
  fail "UI-001 accept-and-publish payload"; cat "$WORK/ui001-accept.json"
fi
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/proposals/$UI_PROPOSAL" > "$WORK/ui001-proposal.json"
jq -e '.status == "accepted"' "$WORK/ui001-proposal.json" > /dev/null \
  && ok "UI-001 proposal marked accepted after accept-and-publish" \
  || { fail "UI-001 proposal state after accept"; cat "$WORK/ui001-proposal.json"; }
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/proposals?status=accepted&resourceKey=oplog" > "$WORK/ui001-proposal-list.json"
jq -e --arg k "$UI_PROPOSAL" '.[] | select(.proposalKey == $k and .pageExists == true)' \
  "$WORK/ui001-proposal-list.json" > /dev/null \
  && ok "UI-001 accepted proposal list reports pageExists=true" \
  || { fail "UI-001 accepted proposal list pageExists"; cat "$WORK/ui001-proposal-list.json"; }
db_query "SELECT status FROM page_proposals WHERE game_id='$GAME_ID' AND env='$GAME_ENV' AND proposal_key='$UI_PROPOSAL'" \
  > "$WORK/ui001-db-proposal-accepted.json"
assert_eq "UI-001 DB proposal accepted before drift (1=accepted)" "1" "$(jq -r '.[0].status // empty' "$WORK/ui001-db-proposal-accepted.json")"

curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$UI_PAGE" > "$WORK/ui001-console-v1.json"
jq -e --arg p "$UI_PAGE" \
  '.page.pageKey == $p and ([.page.bindings[].id] | index("list") != null)' \
  "$WORK/ui001-console-v1.json" > /dev/null \
  && ok "UI-001 console serves proposal-published snapshot (binding list)" \
  || { fail "UI-001 console snapshot after accept"; cat "$WORK/ui001-console-v1.json"; }

# Manual edit lands on draft v2 (optimistic lock); console still serves v1.
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/pages/$UI_PAGE" > "$WORK/ui001-draft-v1.json"
jq '. + {draftRevision: 1, title: ((.title // {}) + {"zh-CN": "UI-001 人工草稿"})}' \
  "$WORK/ui001-draft-v1.json" > "$WORK/ui001-save-v2.json"
code=$(curl -s -o "$WORK/ui001-saved-v2.json" -w "%{http_code}" -X PUT "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/$UI_PAGE" -H "Content-Type: application/json" \
  --data-binary "@$WORK/ui001-save-v2.json")
assert_eq "UI-001 manual draft save HTTP status" "200" "$code"
assert_eq "UI-001 manual draft revision bumped" "2" "$(jq -r '.draftRevision // empty' "$WORK/ui001-saved-v2.json")"

code=$(curl -s -o "$WORK/ui001-stale.json" -w "%{http_code}" -X PUT "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/$UI_PAGE" -H "Content-Type: application/json" \
  --data-binary "@$WORK/ui001-save-v2.json")
STALE_ERR=$(jq -r '.error // empty' "$WORK/ui001-stale.json")
if [ "$code" = "409" ] && [ "$STALE_ERR" = "conflict" ]; then
  ok "UI-001 stale draftRevision refused (409 conflict)"
else
  fail "UI-001 optimistic lock (status=$code error=$STALE_ERR)"; cat "$WORK/ui001-stale.json"
fi
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$UI_PAGE" > "$WORK/ui001-console-still-v1.json"
UNPUB_TITLE=$(jq -r '.page.title["zh-CN"] // empty' "$WORK/ui001-console-still-v1.json")
if [ "$UNPUB_TITLE" != "UI-001 人工草稿" ]; then
  ok "UI-001 unpublished manual draft isolated from console ($UNPUB_TITLE)"
else
  fail "UI-001 unpublished draft leaked into console"
fi

# Semantic change rebuilds the proposal to a newer version; the manual draft
# keeps its own content/revision and is only surfaced via chain/diff/merge.
code=$(curl -s -o "$WORK/ui001-semantics.json" -w "%{http_code}" -X PUT "${AUTH[@]}" \
  "$SERVER_URL/api/v1/resource-catalog/oplog/semantics" -H "Content-Type: application/json" \
  -d '{"identityField":"id","identityFieldType":"string","identityPath":"/id.ui001","collectionQueryId":22}')
assert_eq "UI-001 oplog semantics update HTTP status" "200" "$code"
code=$(curl -s -o "$WORK/ui001-rebuild.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/proposals/rebuild" -H "Content-Type: application/json" -d '{}')
assert_eq "UI-001 proposals rebuild after semantic change" "200" "$code"

curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/pages/$UI_PAGE" > "$WORK/ui001-draft-after-rebuild.json"
if jq -e '.title["zh-CN"] == "UI-001 人工草稿" and .draftRevision == 2' \
  "$WORK/ui001-draft-after-rebuild.json" > /dev/null; then
  ok "UI-001 semantic rebuild did not overwrite manual draft (rev=2)"
else
  fail "UI-001 manual draft clobbered by proposal rebuild"; cat "$WORK/ui001-draft-after-rebuild.json"
fi
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/versioning/pages/$UI_PAGE/chain" > "$WORK/ui001-chain.json"
if jq -e '.current.draftRevision == 2 and .current.publishedVersion == 1 and (.current.proposalVersion // 0) >= 2' \
  "$WORK/ui001-chain.json" > /dev/null; then
  ok "UI-001 change chain tracks proposal v$(jq -r '.current.proposalVersion' "$WORK/ui001-chain.json") alongside manual draft v2"
else
  fail "UI-001 change chain versions"; cat "$WORK/ui001-chain.json"
fi
code=$(curl -s -o "$WORK/ui001-diff.json" -w "%{http_code}" "${AUTH[@]}" \
  "$SERVER_URL/api/v1/versioning/pages/$UI_PAGE/diff")
if [ "$code" = "200" ] && jq -e '.changes | type == "array"' "$WORK/ui001-diff.json" > /dev/null; then
  ok "UI-001 three-way diff available ($(jq -r '.summary' "$WORK/ui001-diff.json"))"
else
  fail "UI-001 diff (status=$code)"; cat "$WORK/ui001-diff.json"
fi
code=$(curl -s -o "$WORK/ui001-merge.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/versioning/pages/$UI_PAGE/merge" -H "Content-Type: application/json" \
  -d '{"strategy":"auto","dryRun":true}')
if [ "$code" = "200" ] && jq -e 'has("merged") and has("conflicts")' "$WORK/ui001-merge.json" > /dev/null; then
  ok "UI-001 dry-run merge preview (merged=$(jq -r '.merged' "$WORK/ui001-merge.json") conflicts=$(jq -r '.conflicts' "$WORK/ui001-merge.json"))"
else
  fail "UI-001 merge dry-run (status=$code)"; cat "$WORK/ui001-merge.json"
fi

# Publish manual draft v2: console refreshes to the manual title, and the
# published page's list binding still executes against the live demo store.
code=$(curl -s -o "$WORK/ui001-publish-v2.json" -w "%{http_code}" -X POST "${AUTH[@]}" \
  "$SERVER_URL/api/v1/pages/$UI_PAGE/publish" -H "Content-Type: application/json" \
  -d '{"draftRevision": 2}')
assert_eq "UI-001 publish manual draft v2 HTTP status" "200" "$code"
curl -s "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$UI_PAGE" > "$WORK/ui001-console-v2.json"
jq -e '.page.title["zh-CN"] == "UI-001 人工草稿"' "$WORK/ui001-console-v2.json" > /dev/null \
  && ok "UI-001 console serves manual draft after publish (v2)" \
  || { fail "UI-001 console snapshot after v2 publish"; cat "$WORK/ui001-console-v2.json"; }
# The oplog store has no write entries yet at this point in the run; the
# binding must return the real empty collection envelope (re-checked against
# live GAME-002 credentials in section 10 below).
execute_binding "$UI_PAGE" list '{"form":{"current":1,"pageSize":5}}' "$WORK/ui001-exec-list.json"
jq -e '.result.kind == "sync" and (.result.data | has("items") and .total == 0)' \
  "$WORK/ui001-exec-list.json" > /dev/null \
  && ok "UI-001 proposal-published list binding executes against empty demo store (total=0)" \
  || { fail "UI-001 list binding execution"; cat "$WORK/ui001-exec-list.json"; }

# Persisted snapshot read-back (read-only SQLite): manual draft lineage
# preserved, single active published snapshot at v2, and both proposal
# snapshots retained. After the semantic drift + rebuild the regenerated
# proposal is pending review again (0), while the published page stays v2.
db_query "SELECT status FROM page_proposals WHERE game_id='$GAME_ID' AND env='$GAME_ENV' AND proposal_key='$UI_PROPOSAL'" \
  > "$WORK/ui001-db-proposal.json"
assert_eq "UI-001 DB regenerated proposal pending review after drift (0=pending)" "0" "$(jq -r '.[0].status // empty' "$WORK/ui001-db-proposal.json")"
db_query "SELECT status FROM page_proposals WHERE game_id='$GAME_ID' AND env='$GAME_ENV' AND proposal_key='task:report.generate'" \
  > "$WORK/ui001-db-review.json"
assert_eq "UI-001 DB needs_review proposal untouched (0=pending)" "0" "$(jq -r '.[0].status // empty' "$WORK/ui001-db-review.json")"
db_query "SELECT base_proposal_key, status, draft_revision, published_version, title_json FROM page_specs WHERE game_id='$GAME_ID' AND env='$GAME_ENV' AND page_key='$UI_PAGE'" \
  > "$WORK/ui001-db-page.json"
if jq -e --arg k "$UI_PROPOSAL" \
  '.[0].base_proposal_key == $k and .[0].status == "published" and .[0].draft_revision == 2 and .[0].published_version == 2 and (.[0].title_json | contains("UI-001 人工草稿"))' \
  "$WORK/ui001-db-page.json" > /dev/null; then
  ok "UI-001 DB page_specs snapshot (published v2, proposal lineage intact)"
else
  fail "UI-001 DB page_specs snapshot"; cat "$WORK/ui001-db-page.json"
fi
db_query "SELECT version, base_proposal_key FROM published_page_specs WHERE game_id='$GAME_ID' AND env='$GAME_ENV' AND page_key='$UI_PAGE' AND active=1" \
  > "$WORK/ui001-db-published.json"
if jq -e --arg k "$UI_PROPOSAL" 'length == 1 and .[0].version == 2 and .[0].base_proposal_key == $k' \
  "$WORK/ui001-db-published.json" > /dev/null; then
  ok "UI-001 DB single active published snapshot at v2"
else
  fail "UI-001 DB published_page_specs snapshot"; cat "$WORK/ui001-db-published.json"
fi
db_query "SELECT COUNT(*) AS n FROM page_proposal_versions pv JOIN page_proposals p ON p.id = pv.proposal_id WHERE p.game_id='$GAME_ID' AND p.env='$GAME_ENV' AND p.proposal_key='$UI_PROPOSAL'" \
  > "$WORK/ui001-db-pversions.json"
PVER_COUNT=$(jq -r '.[0].n // 0' "$WORK/ui001-db-pversions.json")
if [ "$PVER_COUNT" -ge 2 ]; then
  ok "UI-001 DB proposal version snapshots retained ($PVER_COUNT >= 2)"
else
  fail "UI-001 DB proposal snapshots missing ($PVER_COUNT)"; cat "$WORK/ui001-db-pversions.json"
fi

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
# List filter: a nickname that cannot exist returns total=0 (not the full list).
execute_binding "$PAGE_KEY" list '{"form":{"current":1,"pageSize":20,"nickname":"no-such-player-g002"}}' "$WORK/exe-g002-list-miss.json"
G002_MISS_TOTAL=$(jq -r '.result.data.total // -1' "$WORK/exe-g002-list-miss.json")
if [ "$G002_MISS_TOTAL" = "0" ] && jq -e '.result.data.items | length == 0' "$WORK/exe-g002-list-miss.json" > /dev/null; then
  ok "GAME-002 list filter (nickname miss → total=0)"
else
  fail "GAME-002 list filter (total=$G002_MISS_TOTAL)"; cat "$WORK/exe-g002-list-miss.json"
fi
execute_binding "$PAGE_KEY" list '{"form":{"current":1,"pageSize":20,"nickname":"e2e-binding-player"}}' "$WORK/exe-g002-list-hit.json"
if jq -e --arg id "$NEW_ID" '.result.data.items | map(.id) | index($id) != null' "$WORK/exe-g002-list-hit.json" > /dev/null; then
  ok "GAME-002 list filter (nickname hit contains $NEW_ID)"
else
  fail "GAME-002 list filter (nickname hit)"; cat "$WORK/exe-g002-list-hit.json"
fi

# Update: binding args land in the store — authoritative re-read matches form.
execute_binding "$PAGE_KEY" update "{\"row\":{\"id\":\"$NEW_ID\"},\"form\":{\"nickname\":\"WB renamed\",\"level\":9,\"vip\":3}}" "$WORK/exe-g002-update.json"
G002_UPD=$(player_get "$NEW_ID" | jq -c '.result | {nickname, level, vip}')
assert_eq "GAME-002 update applied (authoritative re-read)" '{"nickname":"WB renamed","level":9,"vip":3}' "$G002_UPD"

# Recharge: binding action credits exactly the amount; authoritative balance.
G002_BAL0=$(player_get "$NEW_ID" | jq -r '.result.balanceGold')
execute_binding "$PAGE_KEY" action.recharge "{\"row\":{\"id\":\"$NEW_ID\"},\"form\":{\"amount\":120,\"channel\":\"e2e\"}}" "$WORK/exe-g002-recharge.json"
G002_BAL1=$(player_get "$NEW_ID" | jq -r '.result.balanceGold')
if jq -e '.result.data.success == true' "$WORK/exe-g002-recharge.json" > /dev/null; then
  assert_eq "GAME-002 recharge credited via binding" "$((G002_BAL0 + 120))" "$G002_BAL1"
else
  fail "GAME-002 recharge binding"; cat "$WORK/exe-g002-recharge.json"
fi

# Mail: binding action reaches the game store.
execute_binding "$PAGE_KEY" action.mail "{\"row\":{\"id\":\"$NEW_ID\"},\"form\":{\"title\":\"e2e g002 mail\",\"content\":\"GAME-002 mail\"}}" "$WORK/exe-g002-mail.json"
jq -e '.result.data.success == true' "$WORK/exe-g002-mail.json" > /dev/null \
  && ok "GAME-002 mail sent via binding" || { fail "GAME-002 mail binding"; cat "$WORK/exe-g002-mail.json"; }

# Missing player: detail returns null data (no fabricated row) and update
# reports success=false — neither is a success.
execute_binding "$PAGE_KEY" detail '{"row":{"id":"g002-missing-player"}}' "$WORK/exe-g002-detail-miss.json"
jq -e '.result.kind == "sync" and .result.data == null' "$WORK/exe-g002-detail-miss.json" > /dev/null \
  && ok "GAME-002 missing player detail is empty, not a fake row" \
  || { fail "GAME-002 missing player detail"; cat "$WORK/exe-g002-detail-miss.json"; }
execute_binding "$PAGE_KEY" update '{"row":{"id":"g002-missing-player"},"form":{"nickname":"ghost","level":1,"vip":0}}' "$WORK/exe-g002-update-miss.json"
if jq -e '.result.data != null and .result.data.success != true' "$WORK/exe-g002-update-miss.json" > /dev/null; then
  ok "GAME-002 missing player update not reported as success"
else
  fail "GAME-002 missing player update shown as success"; cat "$WORK/exe-g002-update-miss.json"
fi

# --- 8c. GAME-004 ban management chain (demo-game acceptance) ---
# Ban/unban through the published ban-management page; identity, duration and
# reason are re-read from ban.get, and a repeat unban is not a success.
BAN_KEY="template--ban-management"
ban_get() { # $1 = ban id
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/ban.get/invoke" \
    -H "Content-Type: application/json" -d "{\"params\":{\"id\":\"$1\"},\"mode\":\"sync\"}"
}
BAN_SERVER=$(player_get "$NEW_ID" | jq -r '.result.serverId // empty')
execute_binding "$BAN_KEY" create \
  "{\"form\":{\"playerId\":\"$NEW_ID\",\"serverId\":\"$BAN_SERVER\",\"reason\":\"e2e-g004-cheat\",\"durationHours\":48}}" \
  "$WORK/exe-g004-create.json"
BAN_ID=$(jq -r '.result.data.id // empty' "$WORK/exe-g004-create.json")
[ -n "$BAN_ID" ] && ok "GAME-004 ban created via binding ($BAN_ID)" \
  || { fail "GAME-004 ban create binding"; cat "$WORK/exe-g004-create.json"; }
# Selected rows are the ban.list rows the table hands the batch binding.
ban_selection_capture() { # snapshot the selected rows from the list binding; selected rows = the test player's active bans plus the idle ban
  execute_binding "$BAN_KEY" list '{"form":{"current":1,"pageSize":50}}' "$WORK/exe-g004-list-all.json" \
    && jq -c --arg active "$NEW_ID" --arg idle "$BAN_IDLE_ID" \
      '[.result.data.items[] | select(.status == "active" and ((.playerId | tostring) == $active or .id == $idle)) | {id, nickname, playerId, status}]' \
      "$WORK/exe-g004-list-all.json"
}
# A second, untouched ban makes the batch steps deterministic (it lifts every
# active selected row, so the first ban must not be part of those selections).
execute_binding "$BAN_KEY" create \
  "{\"form\":{\"playerId\":\"g004-idle-player\",\"serverId\":\"s1\",\"reason\":\"e2e-g004-idle\",\"durationHours\":6}}" \
  "$WORK/exe-g004-create-idle.json"
BAN_IDLE_ID=$(jq -r '.result.data.id // empty' "$WORK/exe-g004-create-idle.json")
# Snapshot the selection while both bans are active; the re-capture before
# the batch below replaces it, since the single unban lifts the test ban first.
BAN_SELECTION=$(ban_selection_capture)
BAN_SNAPSHOT=$(ban_get "$BAN_ID" | jq -c '[.result | .playerId, .serverId, .reason, .durationHours, .status]')
BAN2="$BAN_IDLE_ID"
assert_eq "GAME-004 ban snapshot matches the form (authoritative ban.get)" \
  "[\"$NEW_ID\",\"$BAN_SERVER\",\"e2e-g004-cheat\",48,\"active\"]" "$BAN_SNAPSHOT"
execute_binding "$BAN_KEY" detail "{\"row\":{\"id\":\"$BAN_ID\"}}" "$WORK/exe-g004-detail.json"
jq -e --arg id "$BAN_ID" --arg rid "$NEW_ID" \
  '.result.data.id == $id and .result.data.playerId == $rid and .result.data.status == "active"' \
  "$WORK/exe-g004-detail.json" > /dev/null \
  && ok "GAME-004 detail binding re-read (status=active)" \
  || { fail "GAME-004 detail binding"; cat "$WORK/exe-g004-detail.json"; }
execute_binding "$BAN_KEY" list "{\"form\":{\"current\":1,\"pageSize\":20,\"nickname\":\"WB renamed\",\"status\":\"active\"}}" \
  "$WORK/exe-g004-list.json"
jq -e --arg id "$BAN_ID" '.result.data.items | map(.id) | index($id) != null' "$WORK/exe-g004-list.json" > /dev/null \
  && ok "GAME-004 list filter finds the active ban" || { fail "GAME-004 list filter"; cat "$WORK/exe-g004-list.json"; }

execute_binding "$BAN_KEY" action.unban "{\"row\":{\"id\":\"$BAN_ID\"},\"form\":{\"reason\":\"e2e-g004-appeal\"}}" \
  "$WORK/exe-g004-unban.json"
BAN_AFTER=$(ban_get "$BAN_ID" | jq -r '.result.status // empty')
assert_eq "GAME-004 unban via binding (authoritative ban.get)" "lifted" "$BAN_AFTER"
execute_binding "$BAN_KEY" list "{\"form\":{\"current\":1,\"pageSize\":20,\"status\":\"active\"}}" "$WORK/exe-g004-list-after.json"
jq -e --arg id "$BAN_ID" '.result.data.items | map(.id) | index($id) == null' "$WORK/exe-g004-list-after.json" > /dev/null \
  && ok "GAME-004 lifted ban leaves the active filter" || { fail "GAME-004 active filter after unban"; cat "$WORK/exe-g004-list-after.json"; }

# Extend: the end time moves by exactly the extended hours (authoritative re-read).
BAN2="$BAN_IDLE_ID"
BAN2_END0=$(ban_get "$BAN2" | jq -r '.result.expiresAt // empty')
execute_binding "$BAN_KEY" action.extend "{\"row\":{\"id\":\"$BAN2\"},\"form\":{\"extraHours\":12}}" "$WORK/exe-g004-extend.json"
BAN2_END1=$(ban_get "$BAN2" | jq -r '.result.expiresAt // empty')
if [ -n "$BAN2" ] && [ -n "$BAN2_END0" ] && "$PYTHON_BIN" - "$BAN2_END0" "$BAN2_END1" <<'PY'
import sys
from datetime import datetime
a, b = (datetime.fromisoformat(x.replace("Z", "+00:00")) for x in sys.argv[1:3])
sys.exit(0 if (b - a).total_seconds() == 12 * 3600 else 1)
PY
then
  ok "GAME-004 extend moves expiry by exactly 12h ($BAN2)"
else
  fail "GAME-004 extend expiry ($BAN2: $BAN2_END0 → $BAN2_END1)"; cat "$WORK/exe-g004-extend.json"
fi
# Before the selection reaches the approvals queue, the server must refuse an
# execution context it cannot resolve. The binding's pick transform needs a
# row array; a bare pointer (the pre-fix published shape) used to be dropped and
# the function then ran with {"ids":[]} and reported success.
BAN_POINTERS=$(jq -c '[.[].id]' <<< "$BAN_SELECTION")
execute_binding "$BAN_KEY" action.batchUnban "{\"selection\":$BAN_POINTERS}" "$WORK/exe-g004-batch-unresolved.json"
BAN2_STATUS=$(ban_get "$BAN2" | jq -r '.result.status // empty')
[ "$BAN2_STATUS" = "active" ] && jq -e 'has("error") and (.result? == null)' "$WORK/exe-g004-batch-unresolved.json" > /dev/null \
  && ok "GAME-004 unresolved selection refused before dispatch (status still active)" \
  || { fail "GAME-004 unresolved selection dispatched (authoritative status=$BAN2_STATUS)"; cat "$WORK/exe-g004-batch-unresolved.json"; }

# The batch path goes through the published binding (selection -> pick ->
# /ids), so the call carries exactly the ids the page selected. The single
# unban above lifted the test ban, so the selection is re-read and now holds
# only the idle ban. ban.batch_unban is high risk and lands in the approval
# gate like any high-risk call, so it runs through the gated invoke chain
# that returns approvalId; the binding execute below then shows the page
# payload path reaches the game with the same ids.
BAN_SELECTION=$(ban_selection_capture)
[[ "$BAN_SELECTION" == *"\"$BAN_IDLE_ID\""* ]] \
  || { fail "GAME-004 selection lacks the idle ban before the batch"; exit 1; }
BAN_IDS=$(jq -c '[.[].id]' <<< "$BAN_SELECTION")
BATCH_RECEIPT=$(curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/ban.batch_unban/invoke" \
  -H "Content-Type: application/json" \
  -d "{\"params\":{\"ids\":$BAN_IDS},\"mode\":\"sync\"}")
# ban.batch_unban is high risk: the call lands in the platform approval gate
# first. Admins cannot approve their own requests (two-person rule), so a
# second admin decides; approving it runs the game call.
BAN_APPROVAL=$(jq -r '.approvalId // empty' <<< "$BATCH_RECEIPT")
[ -n "$BAN_APPROVAL" ] && ok "GAME-004 batch unban routed through the approval gate ($BAN_APPROVAL)" \
  || { fail "GAME-004 batch unban approval gate"; echo "$BATCH_RECEIPT"; }
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/admin" -H "Content-Type: application/json" \
  -d '{"username":"e2e-approver","password":"E2e-approver-2026!","nickname":"E2E approver","roles":["admin"],"mustChangePassword":false}' \
  > "$WORK/exe-g004-approver.json"
APPROVER_TOKEN=$(curl -s -X POST "$SERVER_URL/api/v1/auth/login" -H "Content-Type: application/json" \
  -d '{"username":"e2e-approver","password":"E2e-approver-2026!"}' | jq -r '.token // empty')
# High-risk approvals demand TOTP step-up, so enroll the approver first: fetch
# the setup secret, derive the current RFC 6238 code from it, confirm, then
# log in again (the approver's MFA is now enabled) and approve with a code.
otp_code() { # $1 = base32 TOTP secret
  "$PYTHON_BIN" - "$1" <<'PY'
import base64, hashlib, hmac, struct, sys, time
key = base64.b32decode(sys.argv[1] + "=" * (-len(sys.argv[1]) % 8))
mac = hmac.new(key, struct.pack(">Q", int(time.time()) // 30), hashlib.sha1).digest()
o = mac[-1] & 0x0f
print("%06d" % ((struct.unpack(">I", mac[o:o + 4])[0] & 0x7fffffff) % 1000000))
PY
}
MFA_SECRET=$(curl -s -X POST -H "Authorization: Bearer $APPROVER_TOKEN" "$SERVER_URL/api/v1/auth/mfa/setup" \
  | jq -r '.secret // empty')
curl -s -X POST -H "Authorization: Bearer $APPROVER_TOKEN" "$SERVER_URL/api/v1/auth/mfa/confirm" \
  -H "Content-Type: application/json" -d "{\"code\":\"$(otp_code "$MFA_SECRET")\"}" > "$WORK/exe-g004-mfa-confirm.json"
APPROVER_TOKEN=$(curl -s -X POST "$SERVER_URL/api/v1/auth/login" -H "Content-Type: application/json" \
  -d "{\"username\":\"e2e-approver\",\"password\":\"E2e-approver-2026!\",\"totpCode\":\"$(otp_code "$MFA_SECRET")\"}" \
  | jq -r '.token // empty')
curl -s -X POST -H "Authorization: Bearer $APPROVER_TOKEN" -H "X-Game-ID: $GAME_ID" -H "X-Env: $GAME_ENV" \
  "$SERVER_URL/api/v1/approvals/$BAN_APPROVAL/approve" -H "Content-Type: application/json" \
  -d "{\"otp\":\"$(otp_code "$MFA_SECRET")\"}" \
  > "$WORK/exe-g004-batch-approve.json"
# The idle ban must be lifted by the approved batch; the seed active bans
# stay untouched, proving the call acted on ids, not on the whole set.
BAN2_STATUS=$(ban_get "$BAN2" | jq -r '.result.status // empty')
APPROVE_OUT=$(cat "$WORK/exe-g004-batch-approve.json")
if [ "$BAN2_STATUS" = "lifted" ]; then
  ok "GAME-004 batch unban via approval gate (authoritative idle=$BAN2_STATUS, ids=$BAN_IDS)"
else
  fail "GAME-004 batch unban (authoritative idle=$BAN2_STATUS, ids=$BAN_IDS)"
  echo "$APPROVE_OUT"
fi
# Repeat unban: the game rejects a non-active ban; the failure must not read
# as success and the record keeps its lifted status.
execute_binding "$BAN_KEY" action.unban "{\"row\":{\"id\":\"$BAN_ID\"},\"form\":{\"reason\":\"e2e-g004-again\"}}" \
  "$WORK/exe-g004-unban-again.json"
jq -e '(.result.data == null) or (.result.data.success != true)' "$WORK/exe-g004-unban-again.json" > /dev/null \
  && ok "GAME-004 repeat unban not reported as success" \
  || { fail "GAME-004 repeat unban shown as success"; cat "$WORK/exe-g004-unban-again.json"; }
BAN_AFTER2=$(ban_get "$BAN_ID" | jq -r '.result.status // empty')
assert_eq "GAME-004 repeated unban leaves status unchanged" "lifted" "$BAN_AFTER2"

# --- 8a3. GAME-005 order review chain (demo-game acceptance) ---
# Order list/detail and re-credit over the published order-review page; the
# authoritative order.reconcile read-back decides every assertion, and a
# repeated re-credit must not ship twice.
ORDER_KEY="template--order-review"
order_reconcile() { # $1 = order number
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/order.reconcile/invoke" \
    -H "Content-Type: application/json" -d "{\"params\":{\"orderNo\":\"$1\"},\"mode\":\"sync\"}"
}
order_recredit_credential() { # $1 = order number; prints the recredit credential row or empty
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/oplog.list/invoke" \
    -H "Content-Type: application/json" \
    -d "{\"params\":{\"op\":\"order.recredit\",\"current\":1,\"pageSize\":100},\"mode\":\"sync\"}" \
    | jq -c --arg o "$1" '[.result.items[] | select(.target == $o)] | last // empty'
}
# Seed shape: 2026102308/2026102317 miss the game credit (missing_credit),
# 2026102303 is delivered (match).
ORDER_MISS=2026102308
ORDER_MISS2=2026102317
ORDER_OK=2026102303

execute_binding "$ORDER_KEY" list '{"form":{"current":1,"pageSize":100,"reconciliation":"missing_credit"}}' \
  "$WORK/exe-g005-list-miss.json"
G005_MISS_IDS=$(jq -c '[.result.data.items[].orderNo] | sort' "$WORK/exe-g005-list-miss.json")
if [ "$G005_MISS_IDS" = "[\"$ORDER_MISS\",\"$ORDER_MISS2\"]" ] \
   && [ "$(jq -r '.result.data.total' "$WORK/exe-g005-list-miss.json")" = "2" ]; then
  ok "GAME-005 reconciliation filter lists exactly the missing-credit orders ($G005_MISS_IDS)"
else
  fail "GAME-005 reconciliation filter (total=$(jq -r '.result.data.total // -1' "$WORK/exe-g005-list-miss.json"))"
fi
execute_binding "$ORDER_KEY" list '{"form":{"current":1,"pageSize":100,"nickname":"no-such-order-g005"}}' \
  "$WORK/exe-g005-list-none.json"
[ "$(jq -r '.result.data.total // -1' "$WORK/exe-g005-list-none.json")" = "0" ] \
  && ok "GAME-005 list filter miss yields total=0" \
  || fail "GAME-005 list filter miss (total=$(jq -r '.result.data.total // -1' "$WORK/exe-g005-list-none.json"))"
execute_binding "$ORDER_KEY" detail "{\"row\":{\"orderNo\":\"$ORDER_MISS\"}}" "$WORK/exe-g005-detail.json"
G005_DETAIL_ROW=$(order_reconcile "$ORDER_MISS" | jq -c '.result.order | [.orderNo, .gameCredit, .reconciliation, (.amount | tostring)]')
G005_BINDING_ROW=$(jq -c '.result.data | [.orderNo, .gameCredit, .reconciliation, (.amount | tostring)]' "$WORK/exe-g005-detail.json")
assert_eq "GAME-005 detail binding equals the authoritative order row" "$G005_DETAIL_ROW" "$G005_BINDING_ROW"

# Re-credit through the page binding: the order moves to credited/match with a
# game credit ref, and the execution leaves one oplog credential row.
execute_binding "$ORDER_KEY" action.recredit \
  "{\"row\":{\"orderNo\":\"$ORDER_MISS\"},\"form\":{\"reason\":\"e2e g005 missing credit\"}}" \
  "$WORK/exe-g005-recredit.json"
RECR1=$(order_reconcile "$ORDER_MISS")
RECR1_ROW=$(jq -c '[.result.order.gameCredit, .result.order.status, .result.order.reconciliation, (.result.order.gameCreditRef | startswith("credit-re-")), (.result.order.creditedAt != null)]' <<< "$RECR1")
if jq -e '.result.data.success == true' "$WORK/exe-g005-recredit.json" > /dev/null \
   && [ "$RECR1_ROW" = '["credited","credited","match",true,true]' ]; then
  ok "GAME-005 recredit binding (authoritative gameCredit=credited, reconciliation=match, ref=$(jq -r '.result.order.gameCreditRef' <<< "$RECR1"))"
else
  fail "GAME-005 recredit binding (row=$RECR1_ROW)"; cat "$WORK/exe-g005-recredit.json"
fi
ORDER_CRED=$(order_recredit_credential "$ORDER_MISS")
if [ -n "$ORDER_CRED" ] && jq -e '.result == "success" and (.operationId | length > 0)' <<< "$ORDER_CRED" > /dev/null; then
  ok "GAME-005 recredit execution credential ($ORDER_CRED)"
else
  fail "GAME-005 recredit credential missing"
fi

# Repeat: the re-credit must not ship twice — not-success and no new ref.
REF1=$(jq -r '.result.order.gameCreditRef' <<< "$RECR1")
execute_binding "$ORDER_KEY" action.recredit \
  "{\"row\":{\"orderNo\":\"$ORDER_MISS\"},\"form\":{\"reason\":\"e2e g005 again\"}}" \
  "$WORK/exe-g005-recredit-again.json"
jq -e '(.result.data == null) or (.result.data.success != true)' "$WORK/exe-g005-recredit-again.json" > /dev/null \
  && ok "GAME-005 repeat recredit not reported as success" \
  || { fail "GAME-005 repeat recredit shown as success"; cat "$WORK/exe-g005-recredit-again.json"; }
REF2=$(order_reconcile "$ORDER_MISS" | jq -r '.result.order.gameCreditRef')
assert_eq "GAME-005 repeat recredit keeps the credit credential" "$REF1" "$REF2"
ORDER_CRED2=$(order_recredit_credential "$ORDER_MISS")
assert_eq "GAME-005 repeat recredit leaves the credential unchanged" "$(jq -c '.operationId' <<< "$ORDER_CRED")" "$(jq -c '.operationId' <<< "$ORDER_CRED2")"

# Platform idempotency (D4): the same Idempotency-Key replays the binding result
# and ships only once; a fresh key on a delivered order is refused.
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$ORDER_KEY/bindings/action.recredit/execute" \
  -H "Content-Type: application/json" -H "Idempotency-Key: e2e-g005-idem-1" \
  -d "{\"context\":{\"row\":{\"orderNo\":\"$ORDER_MISS2\"},\"form\":{\"reason\":\"e2e g005 idem\"}}}" \
  > "$WORK/exe-g005-idem-1.json"
curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/console/pages/$ORDER_KEY/bindings/action.recredit/execute" \
  -H "Content-Type: application/json" -H "Idempotency-Key: e2e-g005-idem-1" \
  -d "{\"context\":{\"row\":{\"orderNo\":\"$ORDER_MISS2\"},\"form\":{\"reason\":\"e2e g005 idem\"}}}" \
  > "$WORK/exe-g005-idem-2.json"
REF3=$(order_reconcile "$ORDER_MISS2" | jq -r '.result.order.gameCreditRef')
ORDER_CRED3=$(order_recredit_credential "$ORDER_MISS2")
if [ "$REF3" = "credit-re-$ORDER_MISS2" ] && [ "$(jq -r '.operationId' <<< "$ORDER_CRED3")" != "" ]; then
  ok "GAME-005 idempotency key replay ships once ($REF3, credentials=1)"
else
  fail "GAME-005 idempotency key replay (ref=$REF3, credential=$ORDER_CRED3)"
fi
execute_binding "$ORDER_KEY" action.recredit \
  "{\"row\":{\"orderNo\":\"$ORDER_OK\"},\"form\":{\"reason\":\"e2e g005 fresh\"}}" \
  "$WORK/exe-g005-recredit-delivered.json"
jq -e '(.result.data == null) or (.result.data.success != true)' "$WORK/exe-g005-recredit-delivered.json" > /dev/null \
  && ok "GAME-005 recredit on a delivered order not reported as success" \
  || { fail "GAME-005 recredit on a delivered order shown as success"; cat "$WORK/exe-g005-recredit-delivered.json"; }
G005_OK_REF=$(order_reconcile "$ORDER_OK" | jq -r '.result.order.gameCreditRef')
[ "$G005_OK_REF" = "credit-$(printf '%d' $((10#$ORDER_OK - 2026102300 + 7000)))" ] \
  && ok "GAME-005 delivered order keeps its game credit ref ($G005_OK_REF)" \
  || fail "GAME-005 delivered order credit ref changed ($G005_OK_REF)"
execute_binding "$ORDER_KEY" detail "{\"row\":{\"orderNo\":\"g005-no-such-order\"}}" "$WORK/exe-g005-detail-miss.json"
jq -e '.result.kind == "sync" and .result.data == null' "$WORK/exe-g005-detail-miss.json" > /dev/null \
  && ok "GAME-005 missing order detail returns null (no fabricated row)" \
  || { fail "GAME-005 missing order detail"; cat "$WORK/exe-g005-detail-miss.json"; }

# --- 8b. GAME-003 mail & compensation chain (demo-game acceptance) ---
# Template/approval/task reuse, per-recipient credential verification,
# partial-failure retry and duplicate-no-resend, all through the published
# mail-compensation page bindings and the platform invoke chain.
# --- 8a4. GAME-006 activity config chain (demo-game acceptance) ---
# Create/publish/rollback over the published activity-config page: every step
# is checked against the authoritative activity.get read-back (current
# version + version history), a failed transition keeps the old state and
# leaves an audit row.
ACT_KEY="template--activity-config"
activity_get() { # $1 = activity id
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/activity.get/invoke" \
    -H "Content-Type: application/json" -d "{\"params\":{\"id\":\"$1\"},\"mode\":\"sync\"}"
}
activity_state() { # $1 = activity id -> [status, currentVersion, versions]
  activity_get "$1" | jq -c '.result | [.status, .currentVersion, (.versions | length)]'
}
activity_oplog() { # $1 = activity id -> [[action, result], ...]
  curl -s -X POST "${AUTH[@]}" "$SERVER_URL/api/v1/functions/oplog.list/invoke" \
    -H "Content-Type: application/json" \
    -d "{\"params\":{\"current\":1,\"pageSize\":500},\"mode\":\"sync\"}" \
    | jq -c --arg id "$1" '[.result.items[] | select(.target == $id) | [.op, .result]]'
}

execute_binding "$ACT_KEY" list '{"form":{"current":1,"pageSize":100,"status":"published"}}' "$WORK/exe-g006-list.json"
G006_LIST_OK=$(jq -e '[.result.data.items[] | select(.status != "published")] | length == 0' "$WORK/exe-g006-list.json" > /dev/null \
  && [ "$(jq -r '.result.data.total' "$WORK/exe-g006-list.json")" -gt 0 ] && echo yes || echo no)
if [ "$G006_LIST_OK" = "yes" ]; then
  ok "GAME-006 status filter lists only published activities ($(jq -r '.result.data.total' "$WORK/exe-g006-list.json"))"
else
  fail "GAME-006 status filter"; cat "$WORK/exe-g006-list.json"
fi

execute_binding "$ACT_KEY" create '{"form":{"name":"e2e g006 activity","type":"rank_reward","timezone":"UTC"}}' \
  "$WORK/exe-g006-create.json"
ACT_ID=$(jq -r '.result.data.id // empty' "$WORK/exe-g006-create.json")
[ -n "$ACT_ID" ] && ok "GAME-006 activity created via binding ($ACT_ID)" \
  || { fail "GAME-006 activity create"; cat "$WORK/exe-g006-create.json"; }
execute_binding "$ACT_KEY" detail "{\"row\":{\"id\":\"$ACT_ID\"}}" "$WORK/exe-g006-detail.json"
assert_eq "GAME-006 detail matches the create form" \
  '["e2e g006 activity","rank_reward","UTC","draft",1,1]' \
  "$(jq -c '.result.data | [.name, .type, .timezone, .status, .currentVersion, (.versions | length)]' "$WORK/exe-g006-detail.json")"

# Publishing appends a version and flips to published; the detail binding
# re-reads the same version and history.
execute_binding "$ACT_KEY" action.publish "{\"row\":{\"id\":\"$ACT_ID\"},\"form\":{\"note\":\"e2e g006 v2\"}}" \
  "$WORK/exe-g006-publish.json"
assert_eq "GAME-006 publish returns the new version" "2" "$(jq -r '.result.data.version // -1' "$WORK/exe-g006-publish.json")"
assert_eq "GAME-006 authoritative state after publish" '["published",2,2]' "$(activity_state "$ACT_ID")"
execute_binding "$ACT_KEY" detail "{\"row\":{\"id\":\"$ACT_ID\"}}" "$WORK/exe-g006-detail2.json"
G006_HIST=$(jq -r '.result.data.versionHistory // ""' "$WORK/exe-g006-detail2.json")
[[ "$G006_HIST" == v2\ e2e\ g006\ v2* && "$G006_HIST" == *"v1 初版配置"* ]] \
  && ok "GAME-006 detail version history keeps both versions" \
  || fail "GAME-006 detail version history ($G006_HIST)"

# Activate after publish goes live.
execute_binding "$ACT_KEY" action.activate "{\"row\":{\"id\":\"$ACT_ID\"}}" "$WORK/exe-g006-activate.json"
assert_eq "GAME-006 activate after publish" '["active",2,2]' "$(activity_state "$ACT_ID")"

# Rejected rollbacks (unknown target, non-numeric target) and the accepted
# rollback: status rolled_back, version pinned to v1, history still holds v2.
execute_binding "$ACT_KEY" action.rollback "{\"row\":{\"id\":\"$ACT_ID\"},\"form\":{\"targetVersion\":9}}" \
  "$WORK/exe-g006-rollback-unknown.json"
execute_binding "$ACT_KEY" action.rollback "{\"row\":{\"id\":\"$ACT_ID\"},\"form\":{\"targetVersion\":\"v1\"}}" \
  "$WORK/exe-g006-rollback-bad.json"
for f in unknown bad; do
  jq -e '(.result.data == null) or (.result.data.success != true)' "$WORK/exe-g006-rollback-$f.json" > /dev/null \
    && ok "GAME-006 rejected rollback ($f) not reported as success" \
    || fail "GAME-006 rejected rollback ($f) shown as success"
done
assert_eq "GAME-006 rejected rollbacks keep the live version" '["active",2,2]' "$(activity_state "$ACT_ID")"
execute_binding "$ACT_KEY" action.rollback "{\"row\":{\"id\":\"$ACT_ID\"},\"form\":{\"targetVersion\":1}}" \
  "$WORK/exe-g006-rollback.json"
assert_eq "GAME-006 rollback pins v1 and keeps history" '["rolled_back",1,2]' "$(activity_state "$ACT_ID")"
G006_ROLLBACK_NOTE=$(activity_get "$ACT_ID" | jq -r '[.result.versions[] | select(.version == 2)][0].note // ""')
assert_eq "GAME-006 rolled-back v2 row is preserved" "e2e g006 v2" "$G006_ROLLBACK_NOTE"

# Audit: every accepted step left its credential, rejected ones left none.
G006_OPS=$(activity_oplog "$ACT_ID")
if [ "$(jq -r -c 'map(select(.[1] == "success") | .[0]) | sort' <<< "$G006_OPS")" = \
     '["activity.activate","activity.create","activity.publish_version","activity.rollback"]' ]; then
  ok "GAME-006 audit rows for publish/activate/rollback ($G006_OPS)"
else
  fail "GAME-006 audit rows ($G006_OPS)"
fi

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

# UI-001 closure: the proposal-published resource--oplog page (manual v2)
# reads back the GAME-002 recharge execution credential through its own
# published list binding, filtered by the resolved operationId.
G002_RECHARGE_OP=$(jq -r --arg id "$NEW_ID" \
  '[.result.items[] | select(.target == $id or (.inputSummary | contains($id))) | .operationId] | last // empty' \
  "$WORK/g002-oplog-recharge.json")
execute_binding "$UI_PAGE" list "{\"form\":{\"current\":1,\"pageSize\":5,\"operationId\":\"$G002_RECHARGE_OP\"}}" \
  "$WORK/ui001-oplog-by-credential.json"
if [ -n "$G002_RECHARGE_OP" ] && jq -e --arg op "$G002_RECHARGE_OP" \
  '.result.data.total == 1 and .result.data.items[0].operationId == $op and .result.data.items[0].result == "success"' \
  "$WORK/ui001-oplog-by-credential.json" > /dev/null; then
  ok "UI-001 resource--oplog binding resolves GAME-002 credential ($G002_RECHARGE_OP)"
else
  fail "UI-001 resource--oplog credential lookup ($G002_RECHARGE_OP)"; cat "$WORK/ui001-oplog-by-credential.json"
fi

# --- Summary ---
echo ""
echo "==> Demo-game E2E result: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] || exit 1
exit 0

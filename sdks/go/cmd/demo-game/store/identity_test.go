package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-004: identity mapping and merge datasets. The seed carries the GAME-008
// TargetRef drill data: role numbers that repeat across servers as different
// people (ambiguous), accounts owning characters on several servers
// (cross-server listing), and S2→S1 merge redirect rows with original
// fingerprint / merge version semantics (merged resolution).

func invokeIdentity(fn func(context.Context, []byte) ([]byte, error), payload map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	out, err := fn(context.Background(), raw)
	if err != nil {
		return nil, err
	}
	var view map[string]any
	if err := json.Unmarshal(out, &view); err != nil {
		return nil, err
	}
	return view, nil
}

func identityItems(t *testing.T, view map[string]any) []map[string]any {
	t.Helper()
	items, ok := view["items"].([]any)
	if !ok {
		t.Fatalf("collection lacks items: %v", view)
	}
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		rows = append(rows, it.(map[string]any))
	}
	return rows
}

func identityResolution(t *testing.T, s *store.Store, payload map[string]any) map[string]any {
	t.Helper()
	view, err := invokeIdentity(s.ResolveRole, payload)
	if err != nil {
		t.Fatalf("player.resolve_role(%v): %v", payload, err)
	}
	return view
}

func identityPlayersOf(t *testing.T, view map[string]any) []map[string]any {
	t.Helper()
	items, ok := view["players"].([]any)
	if !ok {
		t.Fatalf("resolution lacks players: %v", view)
	}
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		rows = append(rows, it.(map[string]any))
	}
	return rows
}

func playerRowOf(t *testing.T, s *store.Store, id string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": id})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.PlayerGet(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.get %s: %v", id, err)
	}
	var row map[string]any
	if err := json.Unmarshal(out, &row); err != nil {
		t.Fatal(err)
	}
	if row["id"] == nil {
		t.Fatalf("player %s not found", id)
	}
	return row
}

func TestSeedIdentityDataset(t *testing.T) {
	s := seededStore(t)

	// Same role number, two different people on s2/s3 (the ambiguous pair).
	p1 := playerRowOf(t, s, "20001")
	p2 := playerRowOf(t, s, "20002")
	if p1["roleId"] != "30001" || p2["roleId"] != "30001" {
		t.Fatalf("ambiguous pair roleIds: %s / %s, want 30001/30001", p1["roleId"], p2["roleId"])
	}
	if p1["serverId"] != "s2" || p2["serverId"] != "s3" {
		t.Fatalf("ambiguous pair servers: %s / %s, want s2/s3", p1["serverId"], p2["serverId"])
	}
	if p1["accountId"] == p2["accountId"] {
		t.Fatalf("same-number pair must be different people: shared account %s", p1["accountId"])
	}

	// Every seeded player carries identity fields.
	for _, id := range allSeededPlayerIDs(t, s) {
		row := playerRowOf(t, s, id)
		if row["roleId"] == "" || row["accountId"] == "" {
			t.Fatalf("player %s misses identity fields: %v", id, row)
		}
	}

	// Merge redirect rows: two S2→S1 waves with versioned semantics.
	view, err := invokeIdentity(s.ResolveRole, map[string]any{"roleId": "30002"})
	if err != nil {
		t.Fatal(err)
	}
	rd, _ := view["redirect"].(map[string]any)
	if rd == nil {
		t.Fatalf("redirect 30002 missing: %v", view)
	}
	if rd["oldServerId"] != "s2" || rd["newPlayerId"] != "20003" ||
		rd["fingerprint"] != "orig:s2:30002" || rd["mergedAt"] == "" {
		t.Fatalf("merge wave v1 wrong: %v", rd)
	}
}

func TestRolesByAccountCrossServer(t *testing.T) {
	s := seededStore(t)

	view, err := invokeIdentity(s.RolesByAccount, map[string]any{"accountId": "acc-101"})
	if err != nil {
		t.Fatalf("roles_by_account: %v", err)
	}
	rows := identityItems(t, view)
	if len(rows) != 4 {
		t.Fatalf("acc-101 must list 4 characters, got %d: %v", len(rows), view)
	}
	servers := map[string]bool{}
	for _, r := range rows {
		servers[r["serverId"].(string)] = true
		wantAccount := r["accountId"].(string)
		if wantAccount != "acc-101" {
			t.Fatalf("foreign account leaked into listing: %v", r)
		}
	}
	if len(servers) != 3 {
		t.Fatalf("acc-101 must span all three servers, got %v", servers)
	}
	if view["total"].(float64) != 4 {
		t.Fatalf("envelope total wrong: %v", view)
	}

	// Pagination caps the page but keeps the total.
	raw, _ := json.Marshal(map[string]any{"accountId": "acc-101", "current": 2, "pageSize": 3})
	out, err := s.RolesByAccount(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	if page["total"].(float64) != 4 || len(page["items"].([]any)) != 1 || page["page"].(float64) != 2 {
		t.Fatalf("paged envelope wrong: %v", page)
	}

	// Unknown account: empty full set, not an error.
	view, err = invokeIdentity(s.RolesByAccount, map[string]any{"accountId": "acc-999"})
	if err != nil {
		t.Fatalf("unknown account must be an empty set: %v", err)
	}
	if len(identityItems(t, view)) != 0 {
		t.Fatalf("unknown account must list nothing: %v", view)
	}

	// Missing account id is a validation error.
	if _, err := invokeIdentity(s.RolesByAccount, map[string]any{}); err == nil {
		t.Fatal("empty accountId must fail with account_required")
	}
}

func TestResolveRoleStates(t *testing.T) {
	s := seededStore(t)

	// current: a plain seeded role number.
	view := identityResolution(t, s, map[string]any{"roleId": "20013"})
	if view["resolution"] != "current" {
		t.Fatalf("20013 must resolve current: %v", view)
	}
	if players := identityPlayersOf(t, view); len(players) != 1 || players[0]["id"] != "20013" {
		t.Fatalf("current resolution must carry the owner: %v", view)
	}
	if view["redirect"] != nil {
		t.Fatalf("current resolution must not carry a redirect: %v", view)
	}

	// ambiguous: 30001 lives on s2 and s3 as two different people.
	view = identityResolution(t, s, map[string]any{"roleId": "30001"})
	if view["resolution"] != "ambiguous" {
		t.Fatalf("30001 must resolve ambiguous: %v", view)
	}
	players := identityPlayersOf(t, view)
	if len(players) != 2 || players[0]["id"] != "20001" || players[1]["id"] != "20002" {
		t.Fatalf("ambiguous must list both owners: %v", view)
	}

	// serverId disambiguates the ambiguity.
	view = identityResolution(t, s, map[string]any{"roleId": "30001", "serverId": "s3"})
	if view["resolution"] != "current" {
		t.Fatalf("30001@s3 must resolve current: %v", view)
	}
	if players := identityPlayersOf(t, view); len(players) != 1 || players[0]["id"] != "20002" {
		t.Fatalf("scoped resolution must carry only the s3 owner: %v", view)
	}

	// merged: pre-merge numbers resolve to their post-merge players, both waves.
	for role, want := range map[string]struct {
		player  string
		version float64
	}{
		"30002": {player: "20003", version: 1},
		"30005": {player: "20006", version: 2},
	} {
		view = identityResolution(t, s, map[string]any{"roleId": role})
		if view["resolution"] != "merged" {
			t.Fatalf("%s must resolve merged: %v", role, view)
		}
		rd, _ := view["redirect"].(map[string]any)
		if rd == nil || rd["newPlayerId"] != want.player || rd["mergeVersion"] != want.version {
			t.Fatalf("%s redirect wrong: %v", role, view)
		}
		if players := identityPlayersOf(t, view); len(players) != 1 || players[0]["id"] != want.player {
			t.Fatalf("%s must carry its post-merge player: %v", role, view)
		}
	}

	// A wrong-server probe on a merged identity finds neither live row nor
	// redirect — not_found, not a silent merged match.
	view = identityResolution(t, s, map[string]any{"roleId": "30002", "serverId": "s1"})
	if view["resolution"] != "not_found" {
		t.Fatalf("30002@s1 must be not_found: %v", view)
	}

	// Unknown numbers are not_found; empty input is a validation error.
	view = identityResolution(t, s, map[string]any{"roleId": "no-such-role"})
	if view["resolution"] != "not_found" {
		t.Fatalf("unknown role must be not_found: %v", view)
	}
	if _, err := invokeIdentity(s.ResolveRole, map[string]any{}); err == nil {
		t.Fatal("empty roleId must fail with role_required")
	}
}

func TestIdentityCreatedPlayerDefaults(t *testing.T) {
	s := seededStore(t)
	id := mustPlayerCreate(t, s, "identity-created")
	row := playerRowOf(t, s, id)
	if row["roleId"] != id {
		t.Fatalf("created player must default roleId to its id, got %v", row["roleId"])
	}
	if row["accountId"] != "" {
		t.Fatalf("created player carries no account mapping: %v", row["accountId"])
	}
	view := identityResolution(t, s, map[string]any{"roleId": id})
	if view["resolution"] != "current" {
		t.Fatalf("created player must resolve current by its id: %v", view)
	}
}

func TestIdentitySurvivesRestart(t *testing.T) {
	path := t.TempDir() + "/identity-demo.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(7, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	view := identityResolution(t, s2, map[string]any{"roleId": "30001"})
	if view["resolution"] != "ambiguous" || len(identityPlayersOf(t, view)) != 2 {
		t.Fatalf("ambiguous pair lost across restart: %v", view)
	}
	view = identityResolution(t, s2, map[string]any{"roleId": "30002"})
	if view["resolution"] != "merged" {
		t.Fatalf("merge redirect lost across restart: %v", view)
	}
	rows := identityItems(t, mustView(t, s2, "acc-101"))
	if len(rows) != 4 {
		t.Fatalf("account grouping lost across restart: %d rows", len(rows))
	}
}

func mustView(t *testing.T, s *store.Store, accountID string) map[string]any {
	t.Helper()
	view, err := invokeIdentity(s.RolesByAccount, map[string]any{"accountId": accountID})
	if err != nil {
		t.Fatalf("roles_by_account %s: %v", accountID, err)
	}
	return view
}

func TestIdentityBackfillsLegacyDatabase(t *testing.T) {
	path := t.TempDir() + "/identity-legacy.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(7, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	// Reduce the database to the exact pre-DGR-004 shape: no redirect rows,
	// players without identity fields.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DELETE FROM demo_identity_redirects"); err != nil {
		t.Fatalf("erase redirects: %v", err)
	}
	if _, err := raw.Exec("UPDATE demo_players SET role_id = '', account_id = ''"); err != nil {
		t.Fatalf("erase identity fields: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	assertIdentityDataset(t, s2)
	_ = s2.Close()

	// Third boot: the backfill committed once — nothing shifts on reopen.
	sb3, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s3, err := store.NewStore("demo-game", "demo", sb3)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	assertIdentityDataset(t, s3)
}

// assertIdentityDataset checks the full identity drill set after a fresh seed
// or a legacy backfill: ambiguous pair, merged waves, account grouping.
func assertIdentityDataset(t *testing.T, s *store.Store) {
	t.Helper()
	if row := playerRowOf(t, s, "20001"); row["roleId"] != "30001" || row["accountId"] == "" {
		t.Fatalf("identity backfill left 20001 wrong: %v", row)
	}
	view := identityResolution(t, s, map[string]any{"roleId": "30001"})
	if view["resolution"] != "ambiguous" || len(identityPlayersOf(t, view)) != 2 {
		t.Fatalf("ambiguous pair not restored: %v", view)
	}
	view = identityResolution(t, s, map[string]any{"roleId": "30005"})
	if view["resolution"] != "merged" {
		t.Fatalf("merge wave v2 not restored: %v", view)
	}
	if rows := identityItems(t, mustView(t, s, "acc-101")); len(rows) != 4 {
		t.Fatalf("account grouping not restored: %d rows", len(rows))
	}
}

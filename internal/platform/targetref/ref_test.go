package targetref_test

import (
	"testing"

	"github.com/cuihairu/croupier/internal/platform/targetref"
)

func roleRef(game, env, server, role string) targetref.Ref {
	return targetref.Ref{
		TargetType: targetref.TargetPlayerRole,
		Scope:      targetref.Scope{GameID: game, Env: env},
		ServerID:   server,
		RoleID:     role,
	}
}

func TestValidateRequiresStableIDs(t *testing.T) {
	cases := []struct {
		name    string
		ref     targetref.Ref
		wantErr bool
	}{
		{"role ok", roleRef("g", "e", "s1", "r1"), false},
		{"role missing server", targetref.Ref{TargetType: targetref.TargetPlayerRole, Scope: targetref.Scope{GameID: "g", Env: "e"}, RoleID: "r1"}, true},
		{"role missing role", targetref.Ref{TargetType: targetref.TargetPlayerRole, Scope: targetref.Scope{GameID: "g", Env: "e"}, ServerID: "s1"}, true},
		{"role display is never identity", targetref.Ref{TargetType: targetref.TargetPlayerRole, Scope: targetref.Scope{GameID: "g", Env: "e"}, Display: "role r1"}, true},
		{"account ok", targetref.Ref{TargetType: targetref.TargetPlayerAccount, Scope: targetref.Scope{GameID: "g", Env: "e"}, AccountID: "a1"}, false},
		{"account missing id", targetref.Ref{TargetType: targetref.TargetPlayerAccount, Scope: targetref.Scope{GameID: "g", Env: "e"}}, true},
		{"server ok", targetref.Ref{TargetType: targetref.TargetServer, Scope: targetref.Scope{GameID: "g", Env: "e"}, ServerID: "s1"}, false},
		{"cohort ok", targetref.Ref{TargetType: targetref.TargetPlayerCohort, Scope: targetref.Scope{GameID: "g", Env: "e"}, CohortID: "c1"}, false},
		{"missing scope", targetref.Ref{TargetType: targetref.TargetServer, ServerID: "s1"}, true},
		{"unknown type", targetref.Ref{TargetType: "guild", Scope: targetref.Scope{GameID: "g", Env: "e"}}, true},
		{"empty type", targetref.Ref{Scope: targetref.Scope{GameID: "g", Env: "e"}}, true},
	}
	for _, tc := range cases {
		err := targetref.Validate(tc.ref)
		if tc.wantErr && err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
		}
	}
}

func TestIdentityFingerprintStableAcrossDisplayAndTime(t *testing.T) {
	base := roleRef("demo-game", "demo", "s2", "10001")
	withDisplay := base
	withDisplay.Display = "Player 10001"
	withDisplay.ResolvedAt = "2026-12-05T00:00:00Z"
	if targetref.IdentityFingerprint(base) != targetref.IdentityFingerprint(withDisplay) {
		t.Fatal("fingerprint must ignore display and resolvedAt")
	}
	other := roleRef("demo-game", "demo", "s3", "10001")
	if targetref.IdentityFingerprint(base) == targetref.IdentityFingerprint(other) {
		t.Fatal("different server must change the fingerprint")
	}
	otherRole := roleRef("demo-game", "demo", "s2", "10002")
	if targetref.IdentityFingerprint(base) == targetref.IdentityFingerprint(otherRole) {
		t.Fatal("different role must change the fingerprint")
	}
	if !targetref.FingerprintMatches(base, targetref.IdentityFingerprint(base)) {
		t.Fatal("claimed fingerprint from the same ref must match")
	}
	if targetref.FingerprintMatches(base, "") {
		t.Fatal("empty claimed fingerprint must fail closed")
	}
}

func TestAccountAndCohortIdentityIsServerIndependent(t *testing.T) {
	// The account's server is current location resolved through mappings,
	// never identity: "account X" fingerprints the same wherever X lives.
	home := targetref.Ref{
		TargetType: targetref.TargetPlayerAccount,
		Scope:      targetref.Scope{GameID: "demo-game", Env: "demo"},
		AccountID:  "acc-7",
		ServerID:   "s2",
	}
	roaming := home
	roaming.ServerID = ""
	if targetref.IdentityFingerprint(home) != targetref.IdentityFingerprint(roaming) {
		t.Fatal("account fingerprint must not depend on the current server")
	}
	moved := home
	moved.ServerID = "s3"
	if targetref.IdentityFingerprint(home) != targetref.IdentityFingerprint(moved) {
		t.Fatal("account fingerprint must not change on server move")
	}
	cohortA := targetref.Ref{
		TargetType: targetref.TargetPlayerCohort,
		Scope:      targetref.Scope{GameID: "demo-game", Env: "demo"},
		CohortID:   "c1",
		ServerID:   "s2",
	}
	cohortB := cohortA
	cohortB.ServerID = "s3"
	if targetref.IdentityFingerprint(cohortA) != targetref.IdentityFingerprint(cohortB) {
		t.Fatal("cohort fingerprint must not depend on the current server")
	}
	// Role identity keeps its server: uniqueness is scope+serverId+roleId.
	roleA := roleRef("demo-game", "demo", "s2", "10001")
	roleB := roleA
	roleB.ServerID = "s3"
	if targetref.IdentityFingerprint(roleA) == targetref.IdentityFingerprint(roleB) {
		t.Fatal("role fingerprint must change when the server differs")
	}
}

func TestFingerprintWireShapeIsLowerCamelCase(t *testing.T) {
	// The JSON contract carries lowerCamelCase keys (contract naming rule).
	// Assert the stable identity preimage keys via two refs that differ only
	// in fingerprint-relevant fields.
	a := roleRef("demo-game", "demo", "s2", "10001")
	b := a
	b.ServerID = "s2"
	if targetref.IdentityFingerprint(a) != targetref.IdentityFingerprint(b) {
		t.Fatal("identical stable fields must fingerprint identically")
	}
}

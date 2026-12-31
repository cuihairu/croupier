package svc

import (
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
)

func TestDemoApprovalScopes_PrefersDefaultGame(t *testing.T) {
	bindings := []model.GameEnvBinding{
		{GameID: "default", Env: "prod"},
		{GameID: "default", Env: "dev"},
		{GameID: "other", Env: "prod"},
		{GameID: "other", Env: "stage"},
	}
	scopes := demoApprovalScopes(bindings)
	if len(scopes) != 2 {
		t.Fatalf("expected 2 scopes (default game only), got %d: %+v", len(scopes), scopes)
	}
	seen := map[string]bool{}
	for _, s := range scopes {
		if s.GameID != "default" {
			t.Fatalf("unexpected game %q in scopes", s.GameID)
		}
		seen[s.Env] = true
	}
	if !seen["prod"] || !seen["dev"] {
		t.Fatalf("expected default game's prod/dev envs, got %+v", scopes)
	}
}

func TestDemoApprovalScopes_FallsBackToFirstGame(t *testing.T) {
	// With no default game, pick the first game by (game_id, env) order, aligned with
	// resolveFirstAuthorizedGame's first authorized scope.
	bindings := []model.GameEnvBinding{
		{GameID: "beta", Env: "prod"},
		{GameID: "alpha", Env: "stage"},
		{GameID: "alpha", Env: "dev"},
	}
	scopes := demoApprovalScopes(bindings)
	if len(scopes) != 2 {
		t.Fatalf("expected alpha's 2 envs, got %d: %+v", len(scopes), scopes)
	}
	for _, s := range scopes {
		if s.GameID != "alpha" {
			t.Fatalf("expected first game alpha, got %q", s.GameID)
		}
	}
}

func TestDemoApprovalScopes_EmptyBindingsFallback(t *testing.T) {
	scopes := demoApprovalScopes(nil)
	if len(scopes) != len(fallbackDefaultEnvs) {
		t.Fatalf("expected %d fallback scopes, got %d", len(fallbackDefaultEnvs), len(scopes))
	}
	for _, s := range scopes {
		if s.GameID != "default" {
			t.Fatalf("fallback scope game should be default, got %q", s.GameID)
		}
	}
}

func TestSeedDemoApprovalsInto_StatesAndTwoPerson(t *testing.T) {
	store := approvals.NewMemStore()
	scopes := []GameScope{{GameID: "default", Env: "dev"}}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	created := seedDemoApprovalsInto(store, scopes, now)
	if created != len(demoApprovalFixtures) {
		t.Fatalf("expected %d records, created %d", len(demoApprovalFixtures), created)
	}

	list, total, err := store.List(approvals.Filter{GameID: "default", Env: "dev"}, approvals.Page{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != len(demoApprovalFixtures) {
		t.Fatalf("expected total %d, got %d", len(demoApprovalFixtures), total)
	}

	countByState := map[string]int{}
	for _, a := range list {
		countByState[a.State]++
		switch a.State {
		case "pending":
			// Two-person review demo: the requester must not be the demo account admin
			if a.Actor == "admin" {
				t.Errorf("pending %s actor should not be admin", a.ID)
			}
			if a.Approver != "" || a.ReviewedAt != nil {
				t.Errorf("pending %s should have no approver/reviewedAt", a.ID)
			}
			if a.Reason != "" {
				t.Errorf("pending %s should have no reason", a.ID)
			}
		case "approved", "rejected":
			if a.Approver == "" {
				t.Errorf("reviewed %s missing approver", a.ID)
			}
			if a.ReviewedAt == nil || a.ReviewedAt.Before(a.CreatedAt) {
				t.Errorf("reviewed %s reviewedAt must be set and after createdAt", a.ID)
			}
			if a.State == "rejected" && a.Reason == "" {
				t.Errorf("rejected %s missing reason", a.ID)
			}
		default:
			t.Errorf("unexpected state %q", a.State)
		}
		if a.GameID != "default" || a.Env != "dev" {
			t.Errorf("record %s has wrong scope %s/%s", a.ID, a.GameID, a.Env)
		}
		if len(a.Payload) == 0 || a.FunctionID == "" || a.Route == "" {
			t.Errorf("record %s missing function payload fields", a.ID)
		}
	}
	if countByState["pending"] != 2 || countByState["approved"] != 4 || countByState["rejected"] != 2 {
		t.Fatalf("expected 2 pending / 4 approved / 2 rejected, got %+v", countByState)
	}

	// Approvers span at least 3 accounts, all different from the requesters (cross-role
	// combinations such as ops request + admin review and planning request + security
	// review); the delegation (delegatedFrom) case appears exactly once, on an approved
	// record.
	approvers := map[string]bool{}
	delegated := 0
	for _, a := range list {
		if a.Approver != "" {
			approvers[a.Approver] = true
			if a.Approver == a.Actor {
				t.Errorf("record %s approver %q must differ from actor", a.ID, a.Approver)
			}
		}
		if a.Metadata["delegatedFrom"] != "" {
			delegated++
			if a.State != "approved" {
				t.Errorf("delegated record %s should be approved, got %s", a.ID, a.State)
			}
		}
	}
	if len(approvers) != 3 {
		t.Fatalf("expected 3 distinct approvers admin/reviewer01/reviewer02, got %+v", approvers)
	}
	for _, want := range []string{"admin", "reviewer01", "reviewer02"} {
		if !approvers[want] {
			t.Fatalf("expected approver %q in seed, got %+v", want, approvers)
		}
	}
	if delegated != 1 {
		t.Fatalf("expected exactly 1 delegated (转审) record, got %d", delegated)
	}

	// The same clock tick in a second scope must not collide. A subsequent
	// restart in the original scope must not recreate already seeded records.
	if n := seedDemoApprovalsInto(store, scopes, now.Add(time.Hour)); n != 0 {
		t.Fatalf("restart duplicated %d approvals", n)
	}
	created2 := seedDemoApprovalsInto(store, []GameScope{{GameID: "default", Env: "prod"}}, now)
	if created2 != len(demoApprovalFixtures) {
		t.Fatalf("second scope should seed %d records, got %d", len(demoApprovalFixtures), created2)
	}
	prodList, prodTotal, err := store.List(approvals.Filter{GameID: "default", Env: "prod"}, approvals.Page{})
	if err != nil {
		t.Fatalf("list prod: %v", err)
	}
	if prodTotal != len(demoApprovalFixtures) || len(prodList) != len(demoApprovalFixtures) {
		t.Fatalf("expected prod scope isolated, got total=%d len=%d", prodTotal, len(prodList))
	}
}

func TestSeedDemoApprovals_GateGuards(t *testing.T) {
	// Non-dev config: skip immediately, without touching the store
	prodCtx := &ServiceContext{Config: config.Config{}}
	prodCtx.Config.Server.Mode = "prod"
	// isDevelopmentConfig returns false only when CROUPIER_MODE is explicitly prod
	t.Setenv("CROUPIER_MODE", "prod")
	seedDemoApprovals(prodCtx) // store/gameModel are nil; must not panic

	store := approvals.NewMemStore()
	devCtx := &ServiceContext{Config: config.Config{}, ApprovalsStore: store}
	seedDemoApprovals(devCtx) // nil GameModel; skip
	list, total, err := store.List(approvals.Filter{}, approvals.Page{})
	if err != nil || total != 0 || len(list) != 0 {
		t.Fatalf("nil GameModel should skip seeding, got total=%d err=%v", total, err)
	}
}

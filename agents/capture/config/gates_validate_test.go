package config

import (
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/gate"
)

// ValidateGates full-truth validation tests: static validation (Validate*) and
// construction-time checks (New*: reconcile-table routing uniqueness) plus event
// coarse-filter legality — all three layers must be intercepted.
// Equivalence with agent-side buildGateSet is locked by runner package pinning tests.

func validGates() Gates {
	var g Gates
	g.Reconcile.Rules = []gate.ReconcileRule{
		{Name: "item-ledger", ItemTable: "game.item", LedgerTable: "game.ledger",
			ItemKey: "1", LedgerKey: "0", WindowSec: 60},
	}
	g.CEP.OffHours = []gate.OffHoursRule{
		{Name: "wallet-night", Table: "game.wallet",
			Windows: []gate.OffHoursWindow{{StartMin: 120, EndMin: 240}}},
	}
	g.Lineage.Rules = []gate.LineageRule{
		{Name: "wallet-allow", Table: "game.wallet", Ops: []string{"update"},
			AllowAccounts: []string{"app"}},
	}
	g.Event.Ops = []string{"insert", "update"}
	return g
}

func TestValidateGates_Valid(t *testing.T) {
	if err := ValidateGates(validGates()); err != nil {
		t.Fatalf("valid gates rejected: %v", err)
	}
}

func TestValidateGates_ReconcileStaticInvalid(t *testing.T) {
	g := validGates()
	g.Reconcile.Rules[0].ItemTable = "not-a-qualified-table"
	err := ValidateGates(g)
	if err == nil || !strings.Contains(err.Error(), "itemTable must be") {
		t.Fatalf("want itemTable validation error, got %v", err)
	}
}

func TestValidateGates_ReconcileDuplicateRouting(t *testing.T) {
	// Static validation passes, construction-time check intercepts: two rules route the same item table.
	g := validGates()
	g.Reconcile.Rules = append(g.Reconcile.Rules, g.Reconcile.Rules[0])
	g.Reconcile.Rules[1].Name = "item-ledger-2"
	err := ValidateGates(g)
	if err == nil || !strings.Contains(err.Error(), "already used by rule") {
		t.Fatalf("want duplicate routing error, got %v", err)
	}
}

func TestValidateGates_CEPInvalid(t *testing.T) {
	g := validGates()
	g.CEP.OffHours[0].Windows = nil
	err := ValidateGates(g)
	if err == nil || !strings.Contains(err.Error(), "windows") {
		t.Fatalf("want cep windows validation error, got %v", err)
	}
}

func TestValidateGates_LineageInvalid(t *testing.T) {
	g := validGates()
	g.Lineage.Rules[0].AllowAccounts = nil
	err := ValidateGates(g)
	if err == nil || !strings.Contains(err.Error(), "allowAccounts") {
		t.Fatalf("want allowAccounts validation error, got %v", err)
	}
}

func TestValidateGates_EventOpsInvalid(t *testing.T) {
	g := validGates()
	g.Event.Ops = []string{"truncate"}
	err := ValidateGates(g)
	if err == nil || !strings.Contains(err.Error(), "event filter") {
		t.Fatalf("want event filter error, got %v", err)
	}
}

func TestValidateGates_EmptyGatesValid(t *testing.T) {
	// Empty rule set is legal (all gates off, consistent with default behavior).
	if err := ValidateGates(Gates{}); err != nil {
		t.Fatalf("empty gates rejected: %v", err)
	}
}

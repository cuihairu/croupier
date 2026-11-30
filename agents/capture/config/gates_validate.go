package config

import (
	"fmt"

	"github.com/cuihairu/croupier/agents/capture/filter"
	"github.com/cuihairu/croupier/agents/capture/gate"
)

// ValidateGates validates the full truth of the gate rule set (single implementation, prevents drift between the two sides):
// static rule validation (Validate*: table-name shape / required / severity) + construction-time checks (New*:
// reconcile-table routing uniqueness, etc.) + event coarse-filter legality. Consumers in two places:
//   - agent-side runner.buildGateSet (startup load + panel push hot-apply, keep last-good);
//   - central-panel dry-run (internal/api/ops POST /capture/gates/validate,
//     intercepts bad versions that "agent would reject" before publish, avoiding the operational noise of a successful publish ≠ effective deploy).
//
// Validate-only, does not construct runtime gate objects — dry-run surface produces no side effects.
func ValidateGates(g Gates) error {
	if err := gate.ValidateReconcileRules(g.Reconcile.Rules); err != nil {
		return err
	}
	if err := gate.ValidateCEPRules(g.CEP.OffHours, g.CEP.Burst, g.CEP.Probing); err != nil {
		return err
	}
	if err := gate.ValidateLineageRules(g.Lineage.Rules); err != nil {
		return err
	}
	if len(g.Reconcile.Rules) > 0 {
		if _, err := gate.NewReconcile(g.Reconcile.Rules); err != nil {
			return fmt.Errorf("reconcile gate: %w", err)
		}
	}
	if len(g.CEP.OffHours)+len(g.CEP.Burst)+len(g.CEP.Probing) > 0 {
		if _, err := gate.NewCEP(g.CEP.OffHours, g.CEP.Burst, g.CEP.Probing); err != nil {
			return fmt.Errorf("cep gate: %w", err)
		}
	}
	if len(g.Lineage.Rules) > 0 {
		if _, err := gate.NewLineage(g.Lineage.Rules); err != nil {
			return fmt.Errorf("lineage gate: %w", err)
		}
	}
	if len(g.Event.Ops) > 0 {
		if _, err := filter.NewEventFilter(g.Event.Ops); err != nil {
			return fmt.Errorf("event filter: %w", err)
		}
	}
	return nil
}

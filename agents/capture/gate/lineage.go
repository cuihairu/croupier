package gate

import (
	"fmt"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// RuleLineageWhitelistViolation is the lineage gate rule ID (design §4.4).
const RuleLineageWhitelistViolation = "lineage.whitelist_violation"

// LineageRule is gate 3, lineage (design §4.3): a write to a monitored table
// by a non-whitelisted account = anomaly (manual DB edits that bypass the
// approval flow).
//
// C1 degraded state (honesty list): binlog/WAL events carry no session
// account, so `account` is always empty (§3.3). Empty-account events are
// **skipped and counted in Degraded** (neither a false positive nor letting
// anything through: an alert with no attribution subject would only be noise
// once it lands). Once the source side supplies accounts (general log/audit
// side channel under evaluation), this gate takes effect with zero changes.
// The panel "degraded" annotation ships with the panel config batch.
type LineageRule struct {
	Name          string   `yaml:"name" json:"name"`
	Table         string   `yaml:"table" json:"table"`
	Ops           []string `yaml:"ops" json:"ops"`
	AllowAccounts []string `yaml:"allowAccounts" json:"allowAccounts"`
	Severity      string   `yaml:"severity" json:"severity"`
}

// Validate performs static validation of a lineage rule.
func (r LineageRule) Validate() error {
	if r.Name == "" {
		return fmt.Errorf("lineage rule name is required")
	}
	if !isQualifiedTable(r.Table) {
		return fmt.Errorf("lineage rule %s: table must be \"db.table\", got %q", r.Name, r.Table)
	}
	if err := checkOps(r.Ops); err != nil {
		return fmt.Errorf("lineage rule %s: %w", r.Name, err)
	}
	if len(r.AllowAccounts) == 0 {
		return fmt.Errorf("lineage rule %s: allowAccounts must not be empty (app account at minimum)", r.Name)
	}
	return checkSeverity(r.Severity)
}

// ValidateLineageRules validates all lineage rules (config.Load blocks at startup).
func ValidateLineageRules(rules []LineageRule) error {
	for i, r := range rules {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("lineage rules[%d]: %w", i, err)
		}
	}
	return nil
}

// LineageGate is the lineage gate: per-event account whitelist check.
type LineageGate struct {
	rules    []*LineageRule
	allow    []map[string]bool
	degraded int64 // skip count for empty-account events (C1 always empty → equals total evaluations; panel degraded annotation)
}

// NewLineage builds a lineage gate (rules first pass ValidateLineageRules; defensively re-checked here).
func NewLineage(rules []LineageRule) (*LineageGate, error) {
	if err := ValidateLineageRules(rules); err != nil {
		return nil, err
	}
	g := &LineageGate{rules: make([]*LineageRule, len(rules)), allow: make([]map[string]bool, len(rules))}
	for i := range rules {
		g.rules[i] = &rules[i]
		m := make(map[string]bool, len(rules[i].AllowAccounts))
		for _, a := range rules[i].AllowAccounts {
			m[a] = true
		}
		g.allow[i] = m
	}
	return g, nil
}

// Degraded returns the cumulative skip count for empty accounts (C1 always empty: equals total lineage gate evaluations).
func (g *LineageGate) Degraded() int64 { return g.degraded }

// Evaluate consumes one change event: hits the whitelist rule of the table on violating writes.
func (g *LineageGate) Evaluate(ev *connector.ChangeEvent) []Hit {
	table := ev.Database + "." + ev.Table
	var hits []Hit
	for i, r := range g.rules {
		if r.Table != table || !opAllowed(r.Ops, ev.Operation) {
			continue
		}
		if ev.Account == "" {
			g.degraded++ // source provided no account: skip (degraded state, no false positive)
			continue
		}
		if g.allow[i][ev.Account] {
			continue
		}
		detail := fmt.Sprintf("account %q writes %s outside allow list", ev.Account, ev.Operation)
		hits = append(hits, hitOf(RuleLineageWhitelistViolation, r.Severity, r.Table, ev.Account, detail, *ev))
	}
	sortHitOrder(hits)
	return hits
}

package runner

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// Filter stats wiring chain (filter policy profile, §8 semantics): evaluated counts only events that reach gate
// evaluation; policy_apply_errors counts apply failures under keep last-good; rule_evaluation_errors keeps the
// event on detection failure and counts on the gate, aggregated each sweep (generalized from the SkippedNoDelta semantics).

func statsEvent(op connector.Operation) connector.ChangeEvent {
	return connector.ChangeEvent{
		SourceType: "mysql", Database: "game", Table: "items", Operation: op,
		After: contractRow("junk", "9001"), Position: connector.Position{Kind: "gtid", Value: "g1"},
		TsUnixMs: time.Now().UnixMilli(),
	}
}

// cepSkipRules: a single-event delta rule whose deltaField points at an out-of-range column (mis-keyed spec shape):
// the event reaches the gate but the delta cannot be numericized = detection failure keeps the event and only counts.
func cepSkipRules() string {
	return `{"cep":{"burst":[{"name":"amount-spike","table":"game.items","ops":["update"],"deltaField":"9","threshold":100,"mode":"single","severity":"warn"}]}}`
}

func TestConsumeCountsEvaluated(t *testing.T) {
	r := New(testConfig(t, true), nil)

	// Startup = empty file rules: no gate instances, events pass through without counted evaluated
	r.consume(statsEvent("insert"))
	if st := r.Stats(); st.Evaluated != 0 {
		t.Fatalf("no gates: Evaluated = %d, want 0", st.Evaluated)
	}

	if err := r.applyGates(context.Background(), []byte(reconcileRulesFor())); err != nil {
		t.Fatalf("applyGates: %v", err)
	}
	r.consume(statsEvent("insert"))   // in allowlist -> enters gate evaluation
	r.consume(statsEvent("update"))   // not in allowlist -> dropped by coarse filtering, not counted
	r.consume(statsEvent("truncate")) // invalid operation shape -> counts FilteredError, not evaluated

	st := r.Stats()
	if st.Evaluated != 1 || st.FilteredNoMatch != 1 || st.FilteredError != 1 {
		t.Fatalf("stats = %+v, want Evaluated=1 FilteredNoMatch=1 FilteredError=1", st)
	}
}

func TestApplyGatesFailureCountsPolicyApplyErrors(t *testing.T) {
	r := New(testConfig(t, true), nil)
	if err := r.applyGates(context.Background(), []byte(reconcileRulesFor())); err != nil {
		t.Fatalf("applyGates: %v", err)
	}

	if err := r.applyGates(context.Background(), []byte(`not-json`)); err == nil {
		t.Fatal("malformed json should fail to apply")
	}
	if err := r.applyGates(context.Background(), []byte(`{"event":{"ops":["bogus"]}}`)); err == nil {
		t.Fatal("invalid rules should fail to apply")
	}
	if st := r.Stats(); st.PolicyApplyErrors != 2 {
		t.Fatalf("PolicyApplyErrors = %d, want 2", st.PolicyApplyErrors)
	}

	// Apply failure = not applied (keep last-good): the old gates stay in place; the counter is the observable signal
	gs := r.gates.Load()
	if gs.event == nil || gs.reconcile == nil {
		t.Fatalf("last-good gateSet must survive apply failures: %+v", gs)
	}
}

func TestSweepAggregatesRuleEvalErrors(t *testing.T) {
	r := New(testConfig(t, true), nil)
	if err := r.applyGates(context.Background(), []byte(cepSkipRules())); err != nil {
		t.Fatalf("applyGates: %v", err)
	}

	// Event is kept (not dropped, not silent), counted on the gate, aggregated by sweep into the unified observability surface
	e := statsEvent("update")
	r.consume(e)
	if st := r.Stats(); st.RuleEvalErrors != 0 {
		t.Fatalf("before sweep RuleEvalErrors = %d, want 0", st.RuleEvalErrors)
	}
	r.sweepGates(time.Now().UnixMilli())
	if st := r.Stats(); st.RuleEvalErrors != 1 {
		t.Fatalf("RuleEvalErrors = %d, want 1", st.RuleEvalErrors)
	}

	r.consume(e)
	r.sweepGates(time.Now().UnixMilli())
	if st := r.Stats(); st.RuleEvalErrors != 2 {
		t.Fatalf("RuleEvalErrors = %d, want 2", st.RuleEvalErrors)
	}

	// Hot-swap to a new gate instance: the on-gate counter resets to zero, baseline reset adds no phantom delta
	if err := r.applyGates(context.Background(), []byte(cepSkipRules())); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	r.sweepGates(time.Now().UnixMilli())
	if st := r.Stats(); st.RuleEvalErrors != 2 {
		t.Fatalf("RuleEvalErrors after hot-swap = %d, want 2 (no phantom delta)", st.RuleEvalErrors)
	}
	r.consume(e)
	r.sweepGates(time.Now().UnixMilli())
	if st := r.Stats(); st.RuleEvalErrors != 3 {
		t.Fatalf("RuleEvalErrors = %d, want 3", st.RuleEvalErrors)
	}
}

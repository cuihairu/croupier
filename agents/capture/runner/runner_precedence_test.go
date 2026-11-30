package runner

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/filter"
)

// Precedence-chain contract for moving business rules out of YAML (CDC platformization batch, phase 3):
// file rules are only a fallback — they take effect at startup, and once a published central
// version (config_versions capture.gates) is pulled and applied it overrides them wholesale;
// without a central version, file rules keep serving as the fallback.

func TestFileRulesFallbackOverriddenByCenterPublish(t *testing.T) {
	cfg := testConfig(t, true)
	cfg.Capture.Gates.Event.Ops = []string{"delete"} // file rule: allow only delete
	r := New(cfg, nil)

	if gs := r.gates.Load(); gs == nil || gs.event == nil {
		t.Fatal("file event filter missing at startup")
	} else if got := gs.event.Evaluate("delete"); got != filter.ResultMatch {
		t.Fatalf("file rule Evaluate(delete) = %v, want match", got)
	}

	// Central version applied: the op whitelist switches to insert — the file rule is overridden wholesale.
	script := &scriptedFetch{results: []fetchResult{
		{version: "5", payload: []byte(`{"event":{"ops":["insert"]}}`)},
	}}
	r.fetchConfig = script.fetch
	if applied, err := r.newGatesPuller().PullOnce(context.Background()); err != nil || !applied {
		t.Fatalf("center pull = %v, %v; want applied", applied, err)
	}

	gs := r.gates.Load()
	if gs.event == nil {
		t.Fatal("center event filter missing after apply")
	}
	if got := gs.event.Evaluate("delete"); got != filter.ResultNoMatch {
		t.Fatalf("after center apply Evaluate(delete) = %v, want no-match (file rule overridden)", got)
	}
	if got := gs.event.Evaluate("insert"); got != filter.ResultMatch {
		t.Fatalf("after center apply Evaluate(insert) = %v, want match (center rule active)", got)
	}
	// appliedRevision follows the central version: the registration label reflects central publish state, not file semantics.
	if v := r.appliedGatesRevision.Load(); v == nil || *v != "5" {
		t.Fatalf("appliedGatesRevision = %v, want 5", r.appliedGatesRevision.Load())
	}
}

func TestFileRulesHoldWithoutCenterVersion(t *testing.T) {
	cfg := testConfig(t, true)
	cfg.Capture.Gates.Event.Ops = []string{"delete"}
	r := New(cfg, nil)

	// Server has not published (fetchConfig semantics: empty version -> nil response) -> this pull is a
	// no-op; file rules keep serving as the fallback and appliedRevision is not recorded.
	r.fetchConfig = (&scriptedFetch{results: []fetchResult{
		{nilResp: true},
	}}).fetch
	if applied, err := r.newGatesPuller().PullOnce(context.Background()); err != nil || applied {
		t.Fatalf("unpublished pull = %v, %v; want no-op", applied, err)
	}

	if gs := r.gates.Load(); gs == nil || gs.event == nil {
		t.Fatal("file event filter missing")
	} else if got := gs.event.Evaluate("delete"); got != filter.ResultMatch {
		t.Fatalf("file rule Evaluate(delete) = %v, want match (fallback holds)", got)
	}
	if r.appliedGatesRevision.Load() != nil {
		t.Fatalf("appliedGatesRevision = %v, want nil without center version", *r.appliedGatesRevision.Load())
	}
}

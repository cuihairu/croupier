package runner

import (
	"context"
	"errors"
	"testing"
)

// appliedRevision reporting chain (CDC platformization batch, phase 3): the puller's onApply records
// the applied version -> buildPayload piggybacks it as the captureGatesRevision label (refreshed via
// re-registration of server session labels). A not-yet-ready reg (test/startup window) tolerates skips.
func TestAppliedRevisionLabelFollowsPull(t *testing.T) {
	r := New(testConfig(t, true), nil)

	// No console version applied yet: no label (console-side semantics = file rules)
	if req, err := r.buildPayload(context.Background()); err != nil {
		t.Fatalf("buildPayload: %v", err)
	} else if _, ok := req.Labels["captureGatesRevision"]; ok {
		t.Fatalf("labels = %v, want no revision label before apply", req.Labels)
	}

	script := &scriptedFetch{results: []fetchResult{
		{version: "7", payload: []byte(reconcileRuleJSON("item-ledger", "game.items", "game.ledger"))},
		{version: "9", payload: []byte(reconcileRuleJSON("item-ledger", "game.items", "game.ledger"))},
	}}
	r.fetchConfig = script.fetch
	puller := r.newGatesPuller()

	if applied, err := puller.PullOnce(context.Background()); err != nil || !applied {
		t.Fatalf("v7 pull = %v, %v; want applied", applied, err)
	}
	req, err := r.buildPayload(context.Background())
	if err != nil {
		t.Fatalf("buildPayload: %v", err)
	}
	if got := req.Labels["captureGatesRevision"]; got != "7" {
		t.Fatalf("captureGatesRevision = %q, want 7", got)
	}

	// Version advances: the label follows (no panic with reg not ready — re-registration is best-effort)
	if applied, err := puller.PullOnce(context.Background()); err != nil || !applied {
		t.Fatalf("v9 pull = %v, %v; want applied", applied, err)
	}
	req, err = r.buildPayload(context.Background())
	if err != nil {
		t.Fatalf("buildPayload: %v", err)
	}
	if got := req.Labels["captureGatesRevision"]; got != "9" {
		t.Fatalf("captureGatesRevision = %q, want 9", got)
	}

	// Failed apply (invalid rules) does not advance the version cursor; the label keeps the last applied value
	r.fetchConfig = (&scriptedFetch{results: []fetchResult{
		{version: "10", payload: []byte(`{"reconcile":`)},
	}}).fetch
	puller = r.newGatesPuller()
	if _, err := puller.PullOnce(context.Background()); err == nil {
		t.Fatal("invalid payload must fail apply")
	}
	req, err = r.buildPayload(context.Background())
	if err != nil {
		t.Fatalf("buildPayload: %v", err)
	}
	if got := req.Labels["captureGatesRevision"]; got != "9" {
		t.Fatalf("captureGatesRevision after failed apply = %q, want 9 (keep last applied)", got)
	}
}

func TestAppliedRevisionSyncFailureTolerated(t *testing.T) {
	r := New(testConfig(t, true), nil)
	// reg stays nil (Run not assembled): the onApply callback must not panic on a missing re-registration handle
	script := &scriptedFetch{results: []fetchResult{
		{version: "3", payload: []byte(reconcileRuleJSON("item-ledger", "game.items", "game.ledger"))},
	}}
	r.fetchConfig = script.fetch
	if _, err := r.newGatesPuller().PullOnce(context.Background()); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if r.appliedGatesRevision.Load() == nil || *r.appliedGatesRevision.Load() != "3" {
		t.Fatalf("appliedGatesRevision = %v, want 3", r.appliedGatesRevision.Load())
	}
}

func TestFetchErrorDoesNotAdvanceRevision(t *testing.T) {
	r := New(testConfig(t, true), nil)
	r.fetchConfig = (&scriptedFetch{results: []fetchResult{
		{err: errors.New("dial timeout")},
	}}).fetch
	if _, err := r.newGatesPuller().PullOnce(context.Background()); err == nil {
		t.Fatal("fetch error must propagate")
	}
	if r.appliedGatesRevision.Load() != nil {
		t.Fatalf("failed fetch must not record revision, got %v", *r.appliedGatesRevision.Load())
	}
}

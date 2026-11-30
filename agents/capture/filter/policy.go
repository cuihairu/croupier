// Package filter defines the capture-agent filter policy contract (CDC
// platformization batch, phase one, per the user directive; finalized draft
// dated 2026-10-11): a unified policy header, database/table authorization
// matching (include/exclude plus default deny), rule dependency checks, and
// four-way classification of execution results. The design is documented in
// docs/design/cdc-filter-policy-design.md; the task breakdown is phase one of
// the "CDC platformization batch" in todo.md.
//
// This is a pure logic package: no MySQL driver, no panel API, no I/O —
// event-level matching and filtering decisions are unit-tested with zero
// external dependencies; runner wiring (phase two) only consumes this
// package's types.
package filter

import "fmt"

// PolicyKind is the policy carrier type (a closed set of four rule kinds,
// filter policy profile §1).
type PolicyKind string

const (
	KindSource    PolicyKind = "source"    // SourceFilterPolicy: capture scope
	KindEvent     PolicyKind = "event"     // EventFilterPolicy: coarse event filtering
	KindDetection PolicyKind = "detection" // DetectionPolicy: three-gate detection rules
	KindDelivery  PolicyKind = "delivery"  // DeliveryPolicy: output and subscriptions (server side)
)

// Valid reports whether the kind is in the closed set.
func (k PolicyKind) Valid() bool {
	switch k {
	case KindSource, KindEvent, KindDetection, KindDelivery:
		return true
	}
	return false
}

// PolicyState is the policy lifecycle state (closed set). retired is
// read-only archival and is no longer distributed.
type PolicyState string

const (
	StateDraft     PolicyState = "draft"
	StatePublished PolicyState = "published"
	StateRetired   PolicyState = "retired"
)

// Valid reports whether the state is in the closed set.
func (s PolicyState) Valid() bool {
	switch s {
	case StateDraft, StatePublished, StateRetired:
		return true
	}
	return false
}

// PolicyHeader is the unified policy header (filter policy profile §1:
// identity/scope/revision/lifecycle). Type-specific configuration bodies are
// not part of the header — the body is typed per _KIND (implemented kind by
// kind starting in phase two); the distribution surface is a binding envelope
// of header + body.
//
// Revision semantics (profile §2): publishing produces an immutable revision;
// the panel must distinguish desiredRevision (expected) from appliedRevision
// (actually in effect on the agent). This header is the shared value carrier
// for both sides; the applied-alignment check lives in the runner reporting
// chain (phase three).
type PolicyHeader struct {
	PolicyID  string      `json:"policyId"`            // unique within scope
	Kind      PolicyKind  `json:"kind"`                // closed set of four kinds
	GameID    string      `json:"gameId"`              // required scope (publish validation red line: no cross-game leakage)
	Env       string      `json:"env"`                 // required scope (publish validation red line: no cross-environment leakage)
	SourceID  string      `json:"sourceId,omitempty"`  // empty = all data sources in the scope
	Revision  int64       `json:"revision"`            // >= 1, incremented on each publish
	State     PolicyState `json:"state"`               // lifecycle closed set
	CreatedBy string      `json:"createdBy,omitempty"` // publisher (for audit)
	CreatedAt int64       `json:"createdAt,omitempty"` // unix ms
}

// Validate performs a self-check of the policy header (the minimum agent-side
// gate for publish validation; the server-side structural check reuses the
// same rules when implemented in a separate batch, so the two sides do not
// each define their own).
func (h *PolicyHeader) Validate() error {
	if h.PolicyID == "" {
		return fmt.Errorf("filter: policyId required")
	}
	if !h.Kind.Valid() {
		return fmt.Errorf("filter: unknown policy kind %q", h.Kind)
	}
	if h.GameID == "" || h.Env == "" {
		return fmt.Errorf("filter: policy %s: gameId/env scope required", h.PolicyID)
	}
	if h.Revision < 1 {
		return fmt.Errorf("filter: policy %s: revision must be >= 1, got %d", h.PolicyID, h.Revision)
	}
	if !h.State.Valid() {
		return fmt.Errorf("filter: policy %s: unknown state %q", h.PolicyID, h.State)
	}
	return nil
}

// NewerThan decides version advancement (the base semantics of distribution
// idempotency): returns true only when the candidate is strictly newer than
// the current revision. Equal revisions mean the same policy (no-op), and
// rolling back to an older revision is rejected — a rollback must publish a
// new revision with the historical content (per the immutable-log rule in
// profile §2), not rewind a pointer.
func (h *PolicyHeader) NewerThan(currentRevision int64) bool {
	return h.Revision > currentRevision
}

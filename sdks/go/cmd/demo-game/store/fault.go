package store

import (
	"sort"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
)

// Fault wiring: the fault controller is a demo-process-level drill surface
// (see package fault). Store handlers consult it only inside batch
// mutations, where partial_success rules decide which items fail — the call
// wraps in batches but the item skipping commits with the exactly-once
// mutation, so a partial application is recorded as THE receipt for that
// call. A store without a controller (all existing tests) injects nothing.

// SetFaults attaches the drill controller (nil detaches). Call once during
// process startup, before the SDK client registers handlers.
func (s *Store) SetFaults(c *fault.Controller) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults = c
}

// Faults returns the attached controller (nil = no injection).
func (s *Store) Faults() *fault.Controller {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.faults
}

// faultItemsLocked resolves the failed-item set for one batch call. Caller
// holds s.mu (the controller lock is a leaf — no lock ordering cycle).
func (s *Store) faultItemsLocked(functionID string, ids []string) map[string]string {
	if s.faults == nil {
		return nil
	}
	return s.faults.FaultItems(functionID, ids)
}

// batchFailure is the per-call view of injected partial failures: the ids
// the rules marked, in call order, plus the rule error code.
type batchFailure struct {
	skipped map[string]string // id -> errorCode
}

// newBatchFailure resolves injected failures for ids under functionID.
func newBatchFailure(s *Store, functionID string, ids []string) batchFailure {
	return batchFailure{skipped: s.faultItemsLocked(functionID, ids)}
}

// fail takes one item: returns the injected error code when the rule marks
// the id, ok=false when the item must be skipped.
func (f batchFailure) fail(id string) (string, bool) {
	code, hit := f.skipped[id]
	return code, hit
}

// response merges the injected-failure fields into a batch receipt map:
// succeeded/failedCount/failedIds ride alongside the existing keys (the
// contract schemas accept additional properties, so the shape stays
// additive — never renames or removes). applied is the count the handler
// actually mutated, i.e. already excluding injected skips.
func (f batchFailure) response(out map[string]any, applied int) map[string]any {
	if len(f.skipped) == 0 {
		return out
	}
	failedIDs := make([]string, 0, len(f.skipped))
	for id := range f.skipped {
		failedIDs = append(failedIDs, id)
	}
	sort.Strings(failedIDs)
	out["succeeded"] = applied
	out["failedCount"] = len(f.skipped)
	out["failedIds"] = failedIDs
	return out
}

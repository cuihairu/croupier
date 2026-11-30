package filter

import "fmt"

// EventFilter is the coarse event filter executor (EventFilterPolicy v1:
// operation type whitelist).
//
// Boundary (filter policy profile §1.2 semantics in code): only cheap,
// deterministic checks — v1 filters by operation type only; db/table scoping
// belongs to SourceFilter (default-deny authorization semantics, unlike the
// event filter's allow semantics, so the two share no matcher); metadata
// existence filters (require before-image/account, etc.) come in later
// batches.
//
// Failure semantics (profile §5): unknown operation = ResultError (the event
// shape is unevaluable; the consumer counts and drops it — the event cannot
// enter any gate, and the drop is observable via a counter, so it is not
// silent); a legal operation not on the whitelist = ResultNoMatch; an empty
// whitelist = everything passes (zero-overhead passthrough).
type EventFilter struct {
	ops map[string]struct{}
}

// NewEventFilter builds and validates: ops must be a subset of the closed
// operation set (insert/update/delete); an empty list is legal (callers
// short-circuit the nil-equivalent passthrough semantics with len(ops)==0;
// this still returns a usable instance).
func NewEventFilter(ops []string) (*EventFilter, error) {
	f := &EventFilter{ops: make(map[string]struct{}, len(ops))}
	for _, op := range ops {
		switch op {
		case "insert", "update", "delete":
			f.ops[op] = struct{}{}
		default:
			return nil, fmt.Errorf("filter: event filter op %q not in closed set (insert/update/delete)", op)
		}
	}
	return f, nil
}

// Evaluate makes the event-level coarse filter decision.
func (f *EventFilter) Evaluate(op string) Result {
	if len(f.ops) == 0 {
		return ResultMatch
	}
	if _, ok := f.ops[op]; ok {
		return ResultMatch
	}
	switch op {
	case "insert", "update", "delete":
		return ResultNoMatch
	default:
		// Illegal operation shape: the rule cannot be evaluated (Error
		// semantics), not an unmet condition.
		return ResultError
	}
}

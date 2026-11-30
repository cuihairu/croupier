package spec

import "testing"

// NormalizeExecutionState normalizes legacy rows: empty and unknown values ->
// bound; only unbound (leading/trailing whitespace tolerated) stays unbound.
func TestNormalizeExecutionState(t *testing.T) {
	cases := []struct {
		in   string
		want ExecutionState
	}{
		{"", ExecutionStateBound},
		{"bound", ExecutionStateBound},
		{"Bound", ExecutionStateBound},
		{"unbound", ExecutionStateUnbound},
		{"  unbound  ", ExecutionStateUnbound},
		{"whatever", ExecutionStateBound},
	}
	for _, tc := range cases {
		if got := NormalizeExecutionState(tc.in); got != tc.want {
			t.Errorf("NormalizeExecutionState(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

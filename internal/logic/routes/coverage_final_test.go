package routes

import (
	"context"
	"testing"
)

// The `return "other"` branch of extractObjectName (get_routes_logic.go:62) is unreachable:
// strings.Split returns at least 1 element for any input (including the empty string), so len(parts) > 0 is always true.
// This test pins the behavioral boundary of that defensive dead branch.
func TestExtractObjectNameSplitSemantics(t *testing.T) {
	logic := &GetRoutesLogic{ctx: context.Background()}
	cases := map[string]string{
		"player.getList": "player",
		"single":         "single",
		"":               "",
		"a.b.c.d":        "a",
		".leading":       "",
		"trailing.":      "trailing",
		"player..double": "player",
	}
	for input, want := range cases {
		if got := logic.extractObjectName(input); got != want {
			t.Errorf("extractObjectName(%q) = %q, want %q", input, got, want)
		}
	}
}

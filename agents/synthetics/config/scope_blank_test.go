package config

import "testing"

// TestValidateRejectsBlankGameScopeInEveryBuild: scope validation does not depend on the build
// combination (it applies equally to trimmed builds like no_go_plugin) -- agent.id/gameId/env
// must be non-empty after trimming; blank/whitespace values are always deterministically rejected
// with no implicit fallback (todo.md:29 explicit ownership for all four classes).
// This file has no build tag: both the default and trimmed builds run it.
func TestValidateRejectsBlankGameScopeInEveryBuild(t *testing.T) {
	blanks := []string{"", "   ", "\t\n"}
	for _, field := range []string{"id", "gameId", "env"} {
		for _, blank := range blanks {
			c := valid()
			switch field {
			case "id":
				c.Agent.ID = blank
			case "gameId":
				c.Agent.GameID = blank
			case "env":
				c.Agent.Env = blank
			}
			if err := c.Validate(); err == nil {
				t.Fatalf("blank %s=%q accepted", field, blank)
			}
		}
	}
}

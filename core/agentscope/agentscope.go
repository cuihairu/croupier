// Package agentscope centralizes the blank-rejection rule for the registration identity fields
// that explicitly scope the four Agent types (game/env etc.): reject on whitespace-only values and report
// the first missing field in declaration order. Each entry point keeps its own wording
// and call timing; this package provides a single rule implementation (game-environment-scope §14.7).
package agentscope

import (
	"fmt"
	"strings"
)

// NonBlank reports whether v keeps any non-whitespace content.
func NonBlank(v string) bool { return strings.TrimSpace(v) != "" }

// Identity validates the four registration identity fields (id/serverAddr/gameId/env) in declaration order, reporting
// "agent.<field> is required" when missing (the existing English wording used by devops/capture/synthetics).
func Identity(agentID, serverAddr, gameID, env string) error {
	fields := []struct{ name, value string }{
		{"id", agentID},
		{"serverAddr", serverAddr},
		{"gameId", gameID},
		{"env", env},
	}
	for _, f := range fields {
		if !NonBlank(f.value) {
			return fmt.Errorf("agent.%s is required", f.name)
		}
	}
	return nil
}

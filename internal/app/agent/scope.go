// Common validation for explicit agent ownership (game/env): a single agent
// process binds a single (gameId, env) scope (scope spec §14). The sidecar entry
// point calls this after parsing YAML; consistency across the four agent kinds
// (sidecar/devops/capture/synthetics) is verified uniformly by
// agentscope_consistency_test.go (todo.md:29).
//
// The blank-rejection rule and the four-field English message have a single
// implementation in core/agentscope; the sidecar side validates only game/env and
// keeps the entry point's own Chinese message (each entry's error copy is that
// entry's responsibility).
package agent

import (
	"fmt"

	"github.com/cuihairu/croupier/core/agentscope"
)

// ValidateAgentScope requires both game and env to be non-empty after trimming whitespace.
func ValidateAgentScope(gameID, env string) error {
	if !agentscope.NonBlank(gameID) || !agentscope.NonBlank(env) {
		return fmt.Errorf("agent.gameId 和 agent.env 为必填（作用域规范 §14，单 agent 单 game+env）")
	}
	return nil
}

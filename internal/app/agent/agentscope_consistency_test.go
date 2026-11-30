package agent

import (
	"testing"
	"time"

	captureconfig "github.com/cuihairu/croupier/agents/capture/config"
	devopsconfig "github.com/cuihairu/croupier/agents/devops/config"
	syntheticsconfig "github.com/cuihairu/croupier/agents/synthetics/config"
)

// TestFourAgentKindsRejectBlankGameScope (todo.md:29): sidecar/devops/
// capture/synthetics — the four agent kinds share one explicit-ownership rule:
// gameId/env must be non-empty after trimming; blank/whitespace is always
// rejected deterministically, never implicitly falling back to dev/prod/default.
// The same assertion for synthetics is also covered by a tagless test in
// agents/synthetics/config, so it holds equally under the no_go_plugin trimmed
// build.
func TestFourAgentKindsRejectBlankGameScope(t *testing.T) {
	blanks := []string{"", "   ", "\t\n"}

	// gameID(env string, blank string) returns the validation result with that
	// scope field replaced by blank; valid would return each kind's minimal valid
	// config (capture/sidecar business blocks default to off).
	kinds := []struct {
		name   string
		gameID func(blank string) error
		env    func(blank string) error
	}{
		{
			name: "sidecar",
			gameID: func(blank string) error {
				return ValidateAgentScope(blank, "prod")
			},
			env: func(blank string) error {
				return ValidateAgentScope("demo", blank)
			},
		},
		{
			name: "devops",
			gameID: func(blank string) error {
				c := devopsconfig.Config{Agent: devopsconfig.Agent{ID: "a", ServerAddr: "s", GameID: blank, Env: "prod"}}
				return c.Validate()
			},
			env: func(blank string) error {
				c := devopsconfig.Config{Agent: devopsconfig.Agent{ID: "a", ServerAddr: "s", GameID: "demo", Env: blank}}
				return c.Validate()
			},
		},
		{
			name: "capture",
			gameID: func(blank string) error {
				c := captureconfig.Config{Agent: captureconfig.Agent{ID: "a", ServerAddr: "s", GameID: blank, Env: "prod"}}
				return c.Validate()
			},
			env: func(blank string) error {
				c := captureconfig.Config{Agent: captureconfig.Agent{ID: "a", ServerAddr: "s", GameID: "demo", Env: blank}}
				return c.Validate()
			},
		},
		{
			name: "synthetics",
			gameID: func(blank string) error {
				c := syntheticsConfig(blank, "prod")
				return c.Validate()
			},
			env: func(blank string) error {
				c := syntheticsConfig("demo", blank)
				return c.Validate()
			},
		},
	}

	for _, k := range kinds {
		for _, blank := range blanks {
			if err := k.gameID(blank); err == nil {
				t.Errorf("%s: blank gameId=%q accepted", k.name, blank)
			}
			if err := k.env(blank); err == nil {
				t.Errorf("%s: blank env=%q accepted", k.name, blank)
			}
		}
		// A valid scope must pass (guards against a fake closure that rejects
		// everything, valid inputs included).
		if err := k.gameID("demo"); err != nil {
			t.Errorf("%s: valid gameId rejected: %v", k.name, err)
		}
		if err := k.env("prod"); err != nil {
			t.Errorf("%s: valid env rejected: %v", k.name, err)
		}
	}
}

// syntheticsConfig builds a minimal valid synthetics config (the business block
// is valid; only the scope is injectable).
func syntheticsConfig(gameID, env string) syntheticsconfig.Config {
	return syntheticsconfig.Config{
		Agent: syntheticsconfig.Agent{ID: "a", ServerAddr: "s", GameID: gameID, Env: env},
		Synthetics: syntheticsconfig.Synthetics{
			Interval: time.Second,
			Targets:  []syntheticsconfig.Target{{Name: "t", URL: "http://127.0.0.1", Method: "GET", Timeout: time.Second, ExpectedStatus: 200, TargetCategory: "game"}},
		},
	}
}

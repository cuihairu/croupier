package agent

// Game protocol probe adapters (probe.targets[].protocol name → core/healthprobe
// layer-3 Checker) register into the core/healthprobe adapter registry via
// init; the blank import makes them effective in the agent binary (same wiring
// as db driver registration, see probe_drivers.go). core/healthprobe keeps
// zero external dependencies; game protocol knowledge lives only inside the
// adapter packages.
import (
	_ "github.com/cuihairu/croupier/core/healthprobe/games/minecraft"
)

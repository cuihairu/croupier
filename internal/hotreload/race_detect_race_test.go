//go:build race

package hotreload

// testBinaryRaceEnabled reports whether the test binary was built with -race.
// runtime/race has no public API since Go 1.27, so build tags define it separately in the two modes.
const testBinaryRaceEnabled = true

//go:build !race

package hotreload

// testBinaryRaceEnabled reports whether the test binary is compiled with -race.
// runtime/race has no public API in Go 1.27, so build tags define it separately for both modes.
const testBinaryRaceEnabled = false

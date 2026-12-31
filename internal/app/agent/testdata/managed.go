// A portable managed program for the supervisor lifecycle and binary update tests.
package main

import (
	"os"
	"time"
)

var version string

func main() {
	if version == "broken" {
		os.Exit(3)
	}
	// A short-lived non-broken instance is sufficient for the restart-policy
	// state machine and avoids Windows process cleanup delays.
	time.Sleep(50 * time.Millisecond)
}

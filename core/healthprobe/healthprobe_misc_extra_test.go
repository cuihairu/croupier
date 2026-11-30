package healthprobe

// healthprobe supplemental tests (zero blocks across files): the DNS
// resolution failure arm of icmp.go (triggered deterministically with a
// non-IP, invalid-literal hostname — this environment wildcard-resolves
// .invalid DNS, so the original no-such-host.invalid guard was skipped on
// this machine) and the write-failure arm of timeline.go (/dev/full always
// yields ENOSPC).
//
// Honestly skipped (all unreachable defensive arms): icmp.go's
// message.Marshal error arm (116-117, the request body is always a valid
// &icmp.Echo{...} struct, Marshal cannot fail), timeline.go's json.Marshal
// error arm (45-47, WindowEvent is all string/int64 fields, serialization
// always succeeds), and process_unix.go's FindProcess error arm (24-25,
// unix's findProcess always constructs &Process{pid} with a nil error; in
// practice even -1 takes the Signal(0) already-released arm rather than
// this one).

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// An invalid hostname literal (non-IP with illegal characters) makes
// ResolveIPAddr fail deterministically, without relying on DNS wildcard
// resolution behavior.
func TestICMPCheckDNSFailureDeterministic(t *testing.T) {
	err := NewICMPChecker("999.999.999.999", time.Second, 1).Check(context.Background())
	require.ErrorContains(t, err, "dns:")
}

// Writing to /dev/full always yields ENOSPC -> the Write error propagates
// (timeline 48-50).
func TestFileTimelineWriteFailure(t *testing.T) {
	tl, err := OpenFileTimeline("/dev/full")
	require.NoError(t, err)
	t.Cleanup(func() { _ = tl.Close() })

	err = tl.AppendWindow(WindowEvent{Kind: "unavailable", Window: Window{Target: "x"}})
	require.Error(t, err)
	require.False(t, errors.Is(err, nil), "write must fail, not succeed")
}

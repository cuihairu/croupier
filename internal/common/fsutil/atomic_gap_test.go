package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tmpFilePattern reports whether name looks like the temp file created by
// WriteFileAtomic for base (".<base>-RANDOM.tmp").
func tmpFilePattern(name, base string) bool {
	return strings.HasPrefix(name, "."+base+"-") && strings.HasSuffix(name, ".tmp")
}

// TestWriteFileAtomicChmodError covers the os.Chmod error branch: a concurrent
// goroutine unlinks the temp file between creation and chmod. On Linux writes
// through the still-open fd keep succeeding, so the deferred
// os.Chmod(tmpName, perm) fails with ENOENT while Write and Close succeeded.
func TestWriteFileAtomicChmodError(t *testing.T) {
	dir := t.TempDir()
	base := "state.json"

	var stop int32
	go func() {
		for atomic.LoadInt32(&stop) == 0 {
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if tmpFilePattern(e.Name(), base) {
					_ = os.Remove(filepath.Join(dir, e.Name()))
				}
			}
		}
	}()
	defer atomic.StoreInt32(&stop, 1)

	// A large payload widens the write window so the unlink reliably lands
	// before the chmod executes.
	payload := make([]byte, 8*1024*1024)

	hit := false
	deadline := time.Now().Add(15 * time.Second)
	for !hit && time.Now().Before(deadline) {
		// A round where the unlinker loses the race completes the full
		// write+rename and leaves the final file behind; clear it so the
		// end-of-test invariant only reflects the last (failed) attempt.
		_ = os.Remove(filepath.Join(dir, base))
		err := WriteFileAtomic(filepath.Join(dir, base), payload, 0o644)
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && pathErr.Op == "chmod" {
			hit = true
		}
	}
	require.True(t, hit, "expected the concurrently unlinked temp file to make os.Chmod fail")

	// The failed attempt must not leave the final file behind.
	_, statErr := os.Stat(filepath.Join(dir, base))
	assert.True(t, os.IsNotExist(statErr), "final file must not exist after a failed write")
}

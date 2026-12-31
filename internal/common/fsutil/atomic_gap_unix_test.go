//go:build linux

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWriteFileAtomicCloseError(t *testing.T) {
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skipf("/proc/self/fd unavailable: %v", err)
	}
	dir := t.TempDir()
	base := "state.json"

	var stop int32
	go func() {
		for atomic.LoadInt32(&stop) == 0 {
			entries, err := os.ReadDir("/proc/self/fd")
			if err != nil {
				continue
			}
			for _, e := range entries {
				link, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name()))
				if err != nil {
					continue
				}
				// Only ever touch fds pointing at our temp file.
				if strings.HasPrefix(link, dir+string(os.PathSeparator)) &&
					tmpFilePattern(filepath.Base(link), base) {
					fd, err := strconv.Atoi(e.Name())
					if err != nil {
						continue
					}
					_ = syscall.Close(fd)
				}
			}
		}
	}()
	defer atomic.StoreInt32(&stop, 1)

	hit := false
	deadline := time.Now().Add(15 * time.Second)
	for !hit && time.Now().Before(deadline) {
		// Empty payload: Write never issues a syscall, so the closed fd is
		// reported by Close instead of Write.
		err := WriteFileAtomic(filepath.Join(dir, base), nil, 0o644)
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && pathErr.Op == "close" {
			hit = true
		}
	}
	require.True(t, hit, "expected the invalidated temp fd to make tmp.Close fail")
}

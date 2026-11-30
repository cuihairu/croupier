package crash

// Additional dumps.go tests: List's ReadDir non-"not exist" error arm (root path occupied by a file
// -> ENOTDIR, does not hit the IsNotExist short-circuit, error is propagated).
//
// Honest skip: List's e.Info() failure arm (dumps.go:52, race tolerance for entries cleaned up during polling)
// -- requires deleting an entry in the window between ReadDir returning and per-entry Info, with no deterministic
// injection seam; unstable race injection would undermine test reliability.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDumpStoreListReadDirError(t *testing.T) {
	occupied := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(occupied, []byte("x"), 0o600))

	s := NewDumpStore(occupied)
	snaps, err := s.List("proc")
	require.Error(t, err, "ENOTDIR must surface instead of the not-exist short-circuit")
	require.Nil(t, snaps)
}

//go:build !windows

package schema

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func makeUnreadableSchema(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.Symlink("missing-target.json", path))
}

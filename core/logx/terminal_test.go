package logx

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsTerminal(t *testing.T) {
	// regular file is not a terminal
	f, err := os.Create(filepath.Join(t.TempDir(), "regular.txt"))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	assert.False(t, isTerminal(f))

	// character device (/dev/null) is treated as a terminal
	devNull, err := os.Open("/dev/null")
	require.NoError(t, err)
	defer func() { _ = devNull.Close() }()
	assert.True(t, isTerminal(devNull))
}

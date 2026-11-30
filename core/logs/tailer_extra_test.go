package logs

// Extra tests for tailer.go / inode_unix.go: Drain's directory-path skip arm, readLine's
// bufio.ErrBufferFull continuation arm (>64KB line), clip's short line/overlong cut/max<3
// fallback arms, and inodeOf's *syscall.Stat_t hit and Sys non-that-type fallback arms.
//
// Honestly skipped: drainFile's Seek error arm (tailer.go:118-119) -- on a regular file
// Seek fails only if the fd is closed or the offset is negative, while the offset is always
// non-negative on a freshly opened file with no public injection seam; the os.Open failure
// arm (97-99) is covered by TestMissingFileSkipped (a nonexistent path makes open return nil).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDrainSkipsDirectoryPath(t *testing.T) {
	dir := t.TempDir()
	tr := NewTailer([]string{dir}, 0, 0)
	require.Empty(t, tr.Drain())
}

func TestReadLineBufferFull(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	// >64KB line with no newline prefix -> ReadSlice triggers ErrBufferFull continuation
	long := strings.Repeat("a", 100_000) + "\n"
	require.NoError(t, os.WriteFile(path, []byte(long), 0o644))

	got := NewTailer([]string{path}, 0, 0).Drain()
	require.Len(t, got, 1, "buffer-full line must still surface as one entry")
	require.Len(t, got[0].Message, DefaultMaxLineBytes)
}

func TestClipEdgeArms(t *testing.T) {
	// not over the limit -> unchanged
	require.Equal(t, "abc", clip("abc", 5))
	// exactly at the limit -> unchanged
	require.Equal(t, "abc", clip("abc", 3))
	// overlong with max>=3 -> cut at a rune boundary + ellipsis
	require.Equal(t, "ab...", clip("abcdef", 5))
	// max<3 -> fallback to 0, ellipsis only (arm 186-188)
	require.Equal(t, "...", clip("abcdef", 2))
	require.Equal(t, "...", clip("abcdef", 0))
}

func TestInodeOfArms(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.log")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.NotZero(t, inodeOf(info), "real file stat must yield inode")

	// Sys() not *syscall.Stat_t -> fallback to 0
	require.Zero(t, inodeOf(fakeSysFileInfo{sys: "not-a-stat"}))
	require.Zero(t, inodeOf(fakeSysFileInfo{sys: nil}))
}

// fakeSysFileInfo exists only to drive inodeOf down the Sys() type-assertion failure branch.
type fakeSysFileInfo struct{ sys any }

func (f fakeSysFileInfo) Name() string       { return "f" }
func (f fakeSysFileInfo) Size() int64        { return 0 }
func (f fakeSysFileInfo) Mode() os.FileMode  { return 0 }
func (f fakeSysFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeSysFileInfo) IsDir() bool        { return false }
func (f fakeSysFileInfo) Sys() any           { return f.sys }

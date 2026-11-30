package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// C-010: sessionID passes the [A-Za-z0-9_-] whitelist before entering filepath.Join.
// Valid ids land in dir as usual; invalid ids (with ../, /, \, whitespace, semicolons)
// are rejected right at OpenCast and must not create files outside dir
// (latent path-traversal surface).
func TestOpenCast_RejectsPathTraversalSessionID(t *testing.T) {
	dir := t.TempDir()
	hdr := CastHeader{Width: 80, Height: 24}

	valid := []string{"sess-1", "abc123", "A_B-c", "session_2026_11"}
	for _, id := range valid {
		w, err := OpenCast(dir, id, hdr, time.Now())
		require.NoError(t, err, "valid id %q", id)
		require.FileExists(t, filepath.Join(dir, id+".cast"))
		require.NoError(t, w.Close())
	}

	invalid := []string{
		"", "../evil", "a/b", `a\b`, "a..b", "a b", "a;b", "..", ".", "a*b", "a?b", "a:b",
	}
	for _, id := range invalid {
		w, err := OpenCast(dir, id, hdr, time.Now())
		require.Error(t, err, "invalid id %q should be rejected", id)
		assert.Nil(t, w)
		if id != "" {
			assert.Contains(t, err.Error(), "invalid characters", "id %q", id)
		}
	}

	// Path traversal must not drop files outside dir: evil.cast / b.cast must not appear in the parent directory.
	parent := filepath.Dir(dir)
	assert.NoFileExists(t, filepath.Join(parent, "evil.cast"))
	assert.NoFileExists(t, filepath.Join(parent, "b.cast"))
	assert.NoFileExists(t, filepath.Join(parent, "..", "evil.cast"))
}

// C-010: castFileName stays pure concat even when constructed directly (validation lives at the OpenCast entry, not in callers).
func TestCastFileName_AppendsExtension(t *testing.T) {
	assert.Equal(t, "sess-1.cast", castFileName("sess-1"))
}

// C-010: the validCastSessionID whitelist is independently assertable (including empty-string rejection).
func TestValidCastSessionID_Allowlist(t *testing.T) {
	for _, ok := range []string{"sess-1", "abc", "A_B-c", "0123456789abcdef"} {
		assert.True(t, validCastSessionID.MatchString(ok), "should match %q", ok)
	}
	for _, bad := range []string{"", "../", "a/b", `a\b`, "a b", "a;b", "a.b", "a..b"} {
		assert.False(t, validCastSessionID.MatchString(bad), "should reject %q", bad)
	}
}

// C-010: OpenCast still errors when dir is empty (existing semantics preserved).
func TestOpenCast_RequiresDir(t *testing.T) {
	_, err := OpenCast("", "sess-1", CastHeader{Version: 2}, time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cast dir is required")
}

// C-010: after a valid id is written to disk the header line exists (replay format preserved).
func TestOpenCast_WritesHeader(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenCast(dir, "sess-hdr", CastHeader{Version: 2, Width: 80, Height: 24}, time.Now())
	require.NoError(t, err)
	require.NoError(t, w.Close())
	raw, err := os.ReadFile(filepath.Join(dir, "sess-hdr.cast"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"version":2`)
	assert.Contains(t, string(raw), `"width":80`)
}

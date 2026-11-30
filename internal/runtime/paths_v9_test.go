// Coverage target: pin down the fallback behavior of DefaultBootstrapDataDir/findConfigsDir when the working directory is
// deleted (os.Getwd fails) -- when executableDir is still usable, fall back
// to configs under the executable directory; the function never returns an empty string.
// Note: the 4 fallback statements in paths.go that depend on os.Executable() itself failing
// (DefaultBootstrapDataDir's wd/"configs" fallback and executableDir's
// error branch) are unreachable within a Linux test process (/proc/self/exe is always readable).
package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultBootstrapDataDir_DeletedWorkdir(t *testing.T) {
	originalWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(originalWd) }()

	// Enter a directory that is then deleted: os.Getwd() will return ENOENT.
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tmpDir); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Getwd(); err == nil {
		t.Skip("os.Getwd still succeeds after cwd removal; cannot exercise fallback")
	}

	dir := DefaultBootstrapDataDir()
	if dir == "" {
		t.Fatal("DefaultBootstrapDataDir returned empty string with deleted cwd")
	}
	if filepath.Base(dir) != "configs" {
		t.Errorf("expected path ending with 'configs', got %s", dir)
	}
	// When executableDir succeeds, the fallback path is configs under the executable directory.
	if exe, err := os.Executable(); err == nil {
		want := filepath.Join(filepath.Dir(exe), "configs")
		if dir != want {
			t.Errorf("DefaultBootstrapDataDir() = %s, want executable-relative fallback %s", dir, want)
		}
	}

	if got := findConfigsDir(); got != "" {
		t.Logf("findConfigsDir with deleted cwd = %s", got)
	}
}

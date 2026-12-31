// Test executable-relative fallback when the working directory is unavailable.
package runtime

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func unavailableWorkdir(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Windows does not allow deleting the current directory.
		orig := osGetwd
		osGetwd = func() (string, error) { return "", os.ErrNotExist }
		t.Cleanup(func() { osGetwd = orig })
	} else {
		dir := t.TempDir()
		t.Chdir(dir)
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := osGetwd(); err == nil {
		t.Fatal("expected getwd to fail")
	}
}

func TestDefaultBootstrapDataDir_DeletedWorkdir(t *testing.T) {
	restoreExecutable(t)
	exe := filepath.Join(t.TempDir(), "x", "bin", "test")
	osExecutable = func() (string, error) { return exe, nil }
	unavailableWorkdir(t)

	if got := findConfigsDir(); got != "" {
		t.Fatalf("findConfigsDir() = %q, want empty", got)
	}
	want := filepath.Join(filepath.Dir(exe), "configs")
	if got := DefaultBootstrapDataDir(); got != want {
		t.Fatalf("DefaultBootstrapDataDir() = %q, want executable-relative fallback %q", got, want)
	}
}

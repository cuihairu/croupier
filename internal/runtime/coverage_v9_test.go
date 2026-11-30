package runtime

// coverage_v9_test.go adds candidate-directory boundary cases for paths.go:
// a regular file named configs should be skipped, a symlink to a directory should be accepted,
// and executableDir should return a stable absolute path.
//
// Note: the 4 fallback statements in paths.go that depend on os.Executable() returning an error
// (DefaultBootstrapDataDir's Getwd/"configs" fallback and executableDir's error branch) are
// unreachable in a Linux test process: Go 1.26's os.Executable only trims the " (deleted)"
// suffix after the binary is removed, without returning an error, and /proc/self/exe is
// always readable. So the practical coverage ceiling for this package is 80.0% (16/20).

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFindConfigsDir_IgnoresFileNamedConfigsV9 confirms a regular file named configs
// is not treated as the config directory and the function continues falling back.
func TestFindConfigsDir_IgnoresFileNamedConfigsV9(t *testing.T) {
	originalWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(originalWd) }()

	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "configs"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}

	if got := findConfigsDir(); got != "" {
		t.Errorf("findConfigsDir() = %q, want empty when configs is a regular file", got)
	}
}

// TestFindConfigsDir_FollowsSymlinkV9 confirms a symlink to a directory is accepted.
func TestFindConfigsDir_FollowsSymlinkV9(t *testing.T) {
	originalWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(originalWd) }()

	tmpDir := t.TempDir()
	realDir := filepath.Join(tmpDir, "real-configs")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(tmpDir, "configs")); err != nil {
		t.Skipf("symlink creation failed: %v", err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}

	got := findConfigsDir()
	if got == "" {
		t.Fatal("findConfigsDir() = empty, want symlinked configs dir to be accepted")
	}
	if filepath.Base(got) != "configs" {
		t.Errorf("findConfigsDir() = %q, want base name 'configs'", got)
	}
}

// TestDefaultBootstrapDataDir_FileConfigsFallsBackV9 confirms DefaultBootstrapDataDir
// falls back to the executable directory when configs is a regular file.
func TestDefaultBootstrapDataDir_FileConfigsFallsBackV9(t *testing.T) {
	originalWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(originalWd) }()

	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "configs"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}

	dir := DefaultBootstrapDataDir()
	if dir == "" {
		t.Fatal("DefaultBootstrapDataDir() returned empty string")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable failed: %v", err)
	}
	want := filepath.Join(filepath.Dir(exe), "configs")
	if dir != want {
		t.Errorf("DefaultBootstrapDataDir() = %q, want executable fallback %q", dir, want)
	}
}

// TestExecutableDir_IdempotentV9 confirms repeated calls return the same absolute path.
func TestExecutableDir_IdempotentV9(t *testing.T) {
	first, err := executableDir()
	if err != nil {
		t.Skipf("executableDir() error = %v", err)
	}
	second, err := executableDir()
	if err != nil {
		t.Fatalf("second executableDir() error = %v", err)
	}
	if first != second {
		t.Errorf("executableDir() not stable: %q vs %q", first, second)
	}
	if !filepath.IsAbs(first) {
		t.Errorf("executableDir() = %q, want absolute path", first)
	}
}

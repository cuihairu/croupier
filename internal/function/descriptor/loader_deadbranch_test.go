package descriptor

import (
	"os"
	"path/filepath"
	"testing"
)

// The `if desc.ID == ""` at loader.go:60 is a defensive branch: probe requires
// "id" to be a non-empty string, and encoding/json uses last-wins for duplicate
// keys, so identical bytes always yield a non-empty desc.ID. This test
// documents that semantics and proves the branch is unreachable.
func TestLoadAll_DuplicateIDKeyLastWins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup.json")
	if err := os.WriteFile(path, []byte(`{"id":"first","id":"second"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	descs, err := LoadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(descs) != 1 {
		t.Fatalf("want 1 descriptor, got %d", len(descs))
	}
	if descs[0].ID != "second" {
		t.Fatalf("duplicate key must be last-wins, got ID %q", descs[0].ID)
	}
}

// A case-different key ("ID") does not match probe's exact "id", so it is
// skipped in the probe stage and never reaches the desc.ID == "" branch.
func TestLoadAll_CaseInsensitiveKeySkippedByProbe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upper.json")
	if err := os.WriteFile(path, []byte(`{"ID":"upper"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	descs, err := LoadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(descs) != 0 {
		t.Fatalf("uppercase key should be skipped by probe, got %d", len(descs))
	}
}

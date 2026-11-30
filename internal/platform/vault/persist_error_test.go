package vault

// The persist-to-disk failure path: an OpenFile failure (path+".tmp"
// occupied by a directory of the same name) must return an error and roll
// back in-memory state — Write removes the new entry, Delete restores the
// deleted entry, keeping storage and memory consistent. Failures in
// write/flush/close/rename need real I/O injection; they are defensive
// branches and are not covered here.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalProvider_WritePersistFailureRollsBack(t *testing.T) {
	t.Setenv("VAULT_TEST_PASS", "persist-pass")
	path := filepath.Join(t.TempDir(), "vault.json")
	p := localTestProvider(t, path, 0, nil)
	unlockOK(t, p)
	if err := p.Write(context.Background(), "a", "1"); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	// path+".tmp" occupied by a directory → persist's OpenFile must fail.
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	err := p.Write(context.Background(), "b", "2")
	if err == nil || !strings.Contains(err.Error(), "vault store write") {
		t.Fatalf("Write err = %v, want vault store write failure", err)
	}
	metas, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(metas) != 1 || metas[0].Path != "a" {
		t.Fatalf("after failed Write entries = %v, want only [a]", metas)
	}
}

func TestLocalProvider_DeletePersistFailureRestores(t *testing.T) {
	t.Setenv("VAULT_TEST_PASS", "persist-pass")
	path := filepath.Join(t.TempDir(), "vault.json")
	p := localTestProvider(t, path, 0, nil)
	unlockOK(t, p)
	if err := p.Write(context.Background(), "a", "1"); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	err := p.Delete(context.Background(), "a")
	if err == nil || !strings.Contains(err.Error(), "vault store write") {
		t.Fatalf("Delete err = %v, want vault store write failure", err)
	}
	metas, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(metas) != 1 || metas[0].Path != "a" {
		t.Fatalf("after failed Delete entries = %v, want [a] restored", metas)
	}
}

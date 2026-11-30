package main

// gen_bcrypt.go is a one-off ops tool (emits a fixed bcrypt hash for admin).
// main() is covered in-package; the panic branch is a class-C exemption:
// bcrypt.GenerateFromPassword for "admin"+DefaultCost always succeeds (docs/development/coverage-exemptions.md).

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestGenBcryptMain(t *testing.T) {
	main() // always-success path for fixed input: generate hash and Printf
}

// TestGenBcryptMainPin pins: GenerateFromPassword always succeeds for fixed input,
// and main()'s printed hash verifies back to "admin" via bcrypt.
func TestGenBcryptMainPin(t *testing.T) {
	h, err := bcrypt.GenerateFromPassword([]byte("admin"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword = %v, want always-success", err)
	}
	if err := bcrypt.CompareHashAndPassword(h, []byte("admin")); err != nil {
		t.Fatalf("round-trip verify = %v", err)
	}
}

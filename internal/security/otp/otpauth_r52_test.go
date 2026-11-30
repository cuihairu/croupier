package otp

// R52 coverage gap fix: the two flanks of otpauth.go
//   - :89-90 the recoveryRandRead error branch of GenerateRecoveryCodes -- mirrors the
//     randRead injection precedent in coverage_gapfix_test.go (recoveryRandRead is also
//     a package-level seam variable). This test is serial (no t.Parallel): parallel case bodies in the
//     package only resume after all serial cases finish, so seam variable replacement is race-free.
//   - :139-140 the got-side hex.DecodeString failure branch of RecoveryCodeMatches --
//     registered dead-by-contract (no test written): got is always the return value of HashRecoveryCode
//     = hex.EncodeToString(sha256) output (64 hex chars), DecodeString always
//     succeeds on it, unreachable for any input (Encode->Decode round trip, judged dead like the re-Marshal family).

import (
	"errors"
	"testing"
)

func TestGenerateRecoveryCodes_RandReadError(t *testing.T) {
	injected := errors.New("injected recovery entropy failure")
	orig := recoveryRandRead
	recoveryRandRead = func(b []byte) (int, error) { return 0, injected }
	t.Cleanup(func() { recoveryRandRead = orig })

	codes, err := GenerateRecoveryCodes()
	if !errors.Is(err, injected) {
		t.Fatalf("GenerateRecoveryCodes() error = %v, want injected recovery entropy failure", err)
	}
	if len(codes) != 0 {
		t.Fatalf("GenerateRecoveryCodes() codes = %v, want empty on entropy failure", codes)
	}
}

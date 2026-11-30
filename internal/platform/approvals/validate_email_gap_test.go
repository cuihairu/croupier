package approvals

// validate_email_gap_test.go covers the Display Name rejection branch of
// validateEmailAddress (notification.go:828-830): mail.ParseAddress can parse a
// "Name <addr>" form successfully, but when the canonical address differs from
// the raw input it must be rejected — the display name may carry an SMTP
// command injection payload.
//
// Reachability argument for the remaining unsatisfied branches in this package
// (see the delivery report for details):
//   - model.go:113-115 encodeMetadataJSON Marshal failure: the input is a
//     map[string]string, always JSON-serializable, dead branch
//   - notification.go:617/862/912 Marshal failures in the three Send calls:
//     the payload's top level and nested values are all strings, always
//     serializable, dead branch
//   - workflow_store.go:140-142 History Marshal failure:
//     []WorkflowHistoryEntry holds only time/string fields, always
//     serializable, dead branch
//   - workflow_store.go:261-263 Permissions Marshal failure:
//     []DelegationPermission is a slice of string enums, always serializable,
//     dead branch

import (
	"net/mail"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateEmailAddressRejectsDisplayName_I(t *testing.T) {
	cases := []string{
		// Display-name form: ParseAddress succeeds but the canonical address != the raw input.
		`Display Name <ops@example.com>`,
		`<ops@example.com>`,
	}
	for _, addr := range cases {
		got, err := validateEmailAddress(addr)
		require.Error(t, err, "display-name form must be rejected: %q", addr)
		assert.Contains(t, err.Error(), "display name not allowed")
		assert.Empty(t, got)
	}

	// A bare address is still accepted and returned as-is (regression guard).
	got, err := validateEmailAddress("ops@example.com")
	require.NoError(t, err)
	assert.Equal(t, "ops@example.com", got)
}

// The parseEmailAddress seam injects a "parsed successfully but control
// characters preserved" return value, driving validateEmailAddress's
// defense-in-depth last-resort branch (that branch is unreachable under the
// current net/mail implementation — see the comment at the parseEmailAddress
// seam in notification.go).
func TestValidateEmailAddressDefenseInDepthViaSeam(t *testing.T) {
	orig := parseEmailAddress
	parseEmailAddress = func(addr string) (*mail.Address, error) {
		return &mail.Address{Address: addr}, nil
	}
	t.Cleanup(func() { parseEmailAddress = orig })

	for _, addr := range []string{"evil@x.com\r\nRCPT TO:<evil@y.com>", "a b@x.com", "a\tb@x.com"} {
		got, err := validateEmailAddress(addr)
		require.Error(t, err, "control characters must be rejected: %q", addr)
		assert.Contains(t, err.Error(), "control characters rejected")
		assert.Empty(t, got)
	}
}

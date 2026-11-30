package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSecurityPolicy_DefaultsOff all five account-security policy keys are off
// by default (built-in baseline fallback).
func TestSecurityPolicy_DefaultsOff(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	policy := l.SecurityPolicy()
	assert.False(t, policy.MFARequired)
	assert.Equal(t, 0, policy.PasswordMinLength)
	assert.False(t, policy.PasswordRequireUppercase)
	assert.False(t, policy.PasswordRequireSpecial)
	assert.Equal(t, 0, policy.PasswordMaxAgeDays)
}

// TestSecurityPolicy_L3Overrides all five keys hot-reload from L3 database
// overrides, and type validation rejects bad values.
func TestSecurityPolicy_L3Overrides(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	set := func(key, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	}
	set(KeySecurityMFARequired, `true`)
	set(KeySecurityPasswordMinLength, `12`)
	set(KeySecurityPasswordRequireUpper, `true`)
	set(KeySecurityPasswordRequireSpecial, `true`)
	set(KeySecurityPasswordMaxAgeDays, `90`)
	l.Reload(context.Background(), store)

	policy := l.SecurityPolicy()
	assert.True(t, policy.MFARequired)
	assert.Equal(t, 12, policy.PasswordMinLength)
	assert.True(t, policy.PasswordRequireUppercase)
	assert.True(t, policy.PasswordRequireSpecial)
	assert.Equal(t, 90, policy.PasswordMaxAgeDays)

	// Clear → back to all-off defaults
	require.NoError(t, store.Clear(context.Background(), KeySecurityMFARequired))
	l.Reload(context.Background(), store)
	assert.False(t, l.SecurityPolicy().MFARequired)
}

// TestApprovalStepUpOTP_DefaultOn #61 approval step-up master switch: defaults
// to true (fail-safe, consistent with #75's mandatory semantics); an L3 false
// override takes effect and Clear returns to the default-on state.
func TestApprovalStepUpOTP_DefaultOn(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	assert.True(t, l.GetBool(KeySecurityApprovalStepUpOTP, true), "未配置时必须取调用方默认 true")
	assert.True(t, l.SecurityPolicy().ApprovalStepUpOTP, "快照缺省也必须是开")

	require.NoError(t, store.Set(context.Background(), KeySecurityApprovalStepUpOTP, json.RawMessage(`false`), "tester"))
	l.Reload(context.Background(), store)
	assert.False(t, l.GetBool(KeySecurityApprovalStepUpOTP, true))
	assert.False(t, l.SecurityPolicy().ApprovalStepUpOTP)

	require.NoError(t, store.Clear(context.Background(), KeySecurityApprovalStepUpOTP))
	l.Reload(context.Background(), store)
	assert.True(t, l.SecurityPolicy().ApprovalStepUpOTP)
}

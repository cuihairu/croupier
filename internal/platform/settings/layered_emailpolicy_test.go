package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEmailPolicySnapshot covers L3 read/write of the registration email
// policy keys (OPEN-ISSUES #51c): the defaults are an empty string plus
// off, and AuthSnapshot.Email exposes them in sync.
func TestEmailPolicySnapshot(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	snap := l.EmailPolicy()
	assert.Equal(t, "", snap.DomainWhitelist)
	assert.False(t, snap.AliasRestriction)
	assert.Equal(t, "default", snap.Sources[KeyAuthEmailDomainWhitelist])

	require.NoError(t, store.Set(context.Background(), KeyAuthEmailDomainWhitelist, json.RawMessage(`"example.com, foo.io"`), "tester"))
	require.NoError(t, store.Set(context.Background(), KeyAuthEmailAliasRestriction, json.RawMessage(`true`), "tester"))
	l.Reload(context.Background(), store)

	snap = l.EmailPolicy()
	assert.Equal(t, "example.com, foo.io", snap.DomainWhitelist)
	assert.True(t, snap.AliasRestriction)
	assert.Equal(t, "database", snap.Sources[KeyAuthEmailDomainWhitelist])
	assert.Equal(t, "database", snap.Sources[KeyAuthEmailAliasRestriction])

	auth := l.AuthSnapshot()
	assert.Equal(t, "example.com, foo.io", auth.Email.DomainWhitelist)
	assert.True(t, auth.Email.AliasRestriction)
}

// TestEmailPolicySnapshot_VerificationRequired covers L3 read/write of the
// registration email verification switch (second #51c batch): default off;
// seeding a bool key at L3 must store bare JSON; AuthSnapshot exposes it.
func TestEmailPolicySnapshot_VerificationRequired(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	snap := l.EmailPolicy()
	assert.False(t, snap.VerificationRequired)
	assert.Equal(t, "default", snap.Sources[KeyAuthEmailVerificationRequired])

	require.NoError(t, store.Set(context.Background(), KeyAuthEmailVerificationRequired, json.RawMessage(`true`), "tester"))
	l.Reload(context.Background(), store)

	snap = l.EmailPolicy()
	assert.True(t, snap.VerificationRequired)
	assert.Equal(t, "database", snap.Sources[KeyAuthEmailVerificationRequired])
	assert.True(t, l.AuthSnapshot().Email.VerificationRequired)
}

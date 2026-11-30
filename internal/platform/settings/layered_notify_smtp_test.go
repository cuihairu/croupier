package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNotifySMTP_TransportKeys exercises L3 read/write of the SMTP transport
// detail keys (OPEN-ISSUES #55): defaults are empty strings/false (auto
// encryption + PLAIN + certificate verification); after overriding,
// NotifySMTP and NotificationSnapshot expose the values in sync.
func TestNotifySMTP_TransportKeys(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	cfg := l.NotifySMTP()
	assert.Equal(t, "", cfg.Encryption)
	assert.Equal(t, "", cfg.AuthType)
	assert.False(t, cfg.InsecureSkipVerify)

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	}
	set(KeyNotifySMTPEncryption, `"ssl"`)
	set(KeyNotifySMTPAuthType, `"login"`)
	set(KeyNotifySMTPInsecureSkipVerify, `true`)
	l.Reload(context.Background(), store)

	cfg = l.NotifySMTP()
	assert.Equal(t, "ssl", cfg.Encryption)
	assert.Equal(t, "login", cfg.AuthType)
	assert.True(t, cfg.InsecureSkipVerify)

	snap := l.NotificationSnapshot()
	assert.Equal(t, "ssl", snap.SMTPEncryption)
	assert.Equal(t, "login", snap.SMTPAuthType)
	assert.True(t, snap.SMTPInsecureSkipVerify)
}

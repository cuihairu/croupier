package croupier

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Provider handshake auth (CR-FIX-11): connectMetadata injects config.AuthToken into
// the handshake metadata["authToken"] (a platform-reserved key that the agent validates
// then discards, never entering session metadata), and must not pollute the user-configured InstanceMetadata map.
func TestTCPManagerConnectMetadataCarriesAuthToken(t *testing.T) {
	m := &TCPManager{config: ClientConfig{
		InstanceMetadata: map[string]string{"serverId": "s1"},
		AuthToken:        " secret ",
	}}
	meta := m.connectMetadata()
	assert.Equal(t, "secret", meta["authToken"], "token must be trimmed into metadata")
	assert.Equal(t, "s1", meta["serverId"], "user metadata must survive")
	_, polluted := m.config.InstanceMetadata["authToken"]
	assert.False(t, polluted, "user's InstanceMetadata map must not be mutated")
}

func TestTCPManagerConnectMetadataOmitsEmptyToken(t *testing.T) {
	m := &TCPManager{config: ClientConfig{
		InstanceMetadata: map[string]string{"serverId": "s1"},
		AuthToken:        "   ",
	}}
	meta := m.connectMetadata()
	_, ok := meta["authToken"]
	assert.False(t, ok, "blank token must not be sent")
	assert.Equal(t, "s1", meta["serverId"])
}

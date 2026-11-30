// UserMetadata regression: user-defined instance metadata filtering (reserved keys + blank-key stripping).
package agentlocal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUserMetadata_NilAndEmpty(t *testing.T) {
	t.Parallel()
	assert.Nil(t, UserMetadata(nil))
	assert.Nil(t, UserMetadata(map[string]string{}))
}

func TestUserMetadata_KeepsUserKeysDropsReserved(t *testing.T) {
	t.Parallel()
	in := map[string]string{
		"serverId":         "s1",
		"pod":              "game-7c4d",
		"sdkLanguage":      "go",   // reserved key: stripped
		"gameId":           "demo", // reserved key: stripped
		"protocol_version": "1",    // reserved key: stripped
	}
	out := UserMetadata(in)
	assert.Equal(t, map[string]string{"serverId": "s1", "pod": "game-7c4d"}, out)
	// input is not mutated
	assert.Len(t, in, 5)
}

func TestUserMetadata_BlankKeysDropped(t *testing.T) {
	t.Parallel()
	out := UserMetadata(map[string]string{"": "v", "  ": "v2", "real": "kept"})
	assert.Equal(t, map[string]string{"real": "kept"}, out)
}

func TestUserMetadata_AllReservedReturnsNil(t *testing.T) {
	t.Parallel()
	out := UserMetadata(map[string]string{"sdkVersion": "1.0.0", "env": "dev"})
	assert.Nil(t, out, "全部为保留键/空键时应返回 nil，避免空 map 上报")
}

func TestReservedMetadataKeys_ContainPlatformFixedKeys(t *testing.T) {
	t.Parallel()
	// platform reserved keys kept in sync with handleProviderConnect's fixed fields: on collision the agent drops the user value.
	for _, key := range []string{"sdkLanguage", "sdkVersion", "sdkName", "protocol_version", "gameId", "env"} {
		assert.Contains(t, ReservedMetadataKeys, key)
	}
}

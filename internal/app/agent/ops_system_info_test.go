package agent

// §10.5 fingerprint item that can land first: SystemInfo self-reports the
// sha256 of the agent binary contents (running instance fingerprint; spawn
// semantics: the value stays the same as long as the process is not
// restarted) — an anchor for lost-contact triage and the wire prerequisite
// for the self-upgrade fingerprint surface, without depending on the four
// §10.5 decisions.

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetSystemInfoCarriesSelfBinaryFingerprint(t *testing.T) {
	info := GetSystemInfo("agent-a", "test", nil)
	require.NotNil(t, info)

	self, err := os.Executable()
	require.NoError(t, err)
	want := sha256HexFile(self)
	require.NotEmpty(t, want, "test binary must be hashable")

	fp := info.GetAgentBinarySha256()
	assert.Equal(t, want, fp, "SystemInfo carries the running binary sha256")
	assert.Regexp(t, `^[0-9a-f]{64}$`, fp)
}

func TestSelfBinaryFingerprintStableAcrossCalls(t *testing.T) {
	// spawn semantics: repeated reads within the same process are stable
	// (cached once, no repeated IO).
	a := GetSystemInfo("agent-a", "test", nil).GetAgentBinarySha256()
	b := GetSystemInfo("agent-a", "test", nil).GetAgentBinarySha256()
	assert.Equal(t, a, b)
}

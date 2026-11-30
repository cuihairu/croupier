package protocol

// Additional message.go tests: SupportedVersions / IsSupportedVersion version window checks and
// MsgIDString's unreached arms for the six message names of supervisor log / alert events / capture config.
//
// No honest skips: pure functions, all arms reachable.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSupportedVersionsWindow(t *testing.T) {
	versions := SupportedVersions()
	// The current window collapses to [1,1], so the list is exactly [Version1]; once the window opens (N-1), derived
	// logic must report all supported versions rather than only the current one.
	require.Equal(t, []int{int(Version1)}, versions)
	// Derived properties: descending order, every version falls within the accepted window.
	require.Greater(t, len(versions), 0)
	for i, v := range versions {
		require.True(t, IsSupportedVersion(uint8(v)), "version %d not in window", v)
		if i > 0 {
			require.Less(t, versions[i], versions[i-1], "versions must be sorted descending")
		}
	}
	require.True(t, IsSupportedVersion(Version1))
	require.True(t, IsSupportedVersion(MinSupportedVersion))
	require.False(t, IsSupportedVersion(0))
	require.False(t, IsSupportedVersion(Version1+1))
}

func TestMsgIDStringLateOpsArms(t *testing.T) {
	for _, msgID := range []uint32{
		MsgGetSupervisorLogRequest, MsgGetSupervisorLogResponse,
		MsgAlertEventRequest, MsgAlertEventResponse,
		MsgCaptureConfigRequest, MsgCaptureConfigResponse,
	} {
		require.NotEqual(t, "Unknown", MsgIDString(msgID), "msgID %#x", msgID)
	}
	require.Equal(t, "GetSupervisorLogRequest", MsgIDString(MsgGetSupervisorLogRequest))
	require.Equal(t, "AlertEventResponse", MsgIDString(MsgAlertEventResponse))
}

package rbac

// Coverage-sweep follow-up: exported SplitLogicalPermission (used by the personal-center permission
// tree) was at 0% -- internal splitLogicalPermission is tested; this locks the exported passthrough
// to the documented wildcard contract (the backend's only wildcard implementation's outward face).

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSplitLogicalPermission_ExportedPassthrough(t *testing.T) {
	cases := []struct {
		in           string
		wantResource string
		wantAction   string
	}{
		{"", "*", "*"},
		{"*", "*", "*"},
		{"admin:all", "*", "*"},
		{"players:view", "players", "view"},
		{"players", "players", "*"},
		{"players:", "players", "*"},
		{"players:all", "players", "*"},
		{"  Players:View  ", "players", "view"}, // case and whitespace normalized
	}
	for _, tc := range cases {
		resource, action := SplitLogicalPermission(tc.in)
		assert.Equal(t, tc.wantResource, resource, "resource(%q)", tc.in)
		assert.Equal(t, tc.wantAction, action, "action(%q)", tc.in)
	}
}

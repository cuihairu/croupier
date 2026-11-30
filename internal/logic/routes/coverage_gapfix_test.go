package routes

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// strings.Split always returns a non-empty slice, so the "other" fallback
// branch is only reachable when an empty slice is injected via the seam.
func TestExtractObjectName_EmptyPartsFallbackSeam(t *testing.T) {
	orig := splitFunctionID
	splitFunctionID = func(string, string) []string { return nil }
	t.Cleanup(func() { splitFunctionID = orig })

	logic := &GetRoutesLogic{}
	assert.Equal(t, "other", logic.extractObjectName("player.get"))
}

package normalizer

import (
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
)

// ResolveConflict: source not involved in a conflict -> false; field has no conflict -> false.
func TestResolveConflictEdgeCases(t *testing.T) {
	tracker := NewSemanticProvenanceTracker()
	tracker.TrackString("identityField", "player_id", spec.SemanticSourceSDKExplicit, "d1", "user1")
	tracker.TrackString("identityField", "id", spec.SemanticSourceSDKExplicit, "d2", "user2")

	// This source has no conflicting value
	assert.False(t, tracker.ResolveConflict("identityField", spec.SemanticSourcePlatformReview, "admin"))
	// The field is not in the conflict list
	assert.False(t, tracker.ResolveConflict("no-such-field", spec.SemanticSourceSDKExplicit, "admin"))
}

package hotreload

// handle_summary_gap_test.go group K acceptance supplement: regression cases for the Handle error
// aggregation path (ScriptHandler returns an error for an extension with no registered interpreter;
// Handle must aggregate them into a "reload handler errors" return).
//
// The only remaining gap in Handle's 93.3% is handlers.go:320-322 (assetHandler error
// append): AssetHandler.Handle always returns nil -- asset hook failures are only logged
// and never propagated -- so that branch is dead under the current contract and cannot be covered.

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandlerManagerHandleAggregatesSubHandlerError_K(t *testing.T) {
	m := NewHandlerManager(slog.New(slog.NewTextHandler(&strings.Builder{}, nil)))

	// NewHandlerManager registers no interpreters, so .unknownext directly reports
	// "no interpreter registered", driving Handle through the errors aggregation return.
	err := m.Handle(context.Background(), ReloadEvent{
		Type: ReloadTypeScript,
		Path: "/tmp/k-gap/script.unregisteredext",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reload handler errors")
	assert.Contains(t, err.Error(), "no interpreter registered")

	// The known-type success path and the unknown-type warn path are already covered; what
	// is added here is only the aggregated-return branch.
}

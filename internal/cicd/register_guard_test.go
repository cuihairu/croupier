package cicd_test

// registry fail-fast contract (coverage sweep): Register must panic on an empty kind /
// nil factory; provider registration is a one-time startup action, and a silently accepted
// misregistration would only explode at first New(), so fail fast as a programming error.

import (
	"testing"

	"github.com/cuihairu/croupier/internal/cicd"
	"github.com/stretchr/testify/assert"
)

func TestRegister_EmptyKindOrNilFactoryPanics(t *testing.T) {
	assert.PanicsWithValue(t, "cicd: Register requires kind and factory", func() {
		cicd.Register("", func(cicd.Config) (cicd.Provider, error) { return nil, nil })
	})
	assert.PanicsWithValue(t, "cicd: Register requires kind and factory", func() {
		cicd.Register("probe-empty-kind", nil)
	})
	assert.PanicsWithValue(t, "cicd: Register requires kind and factory", func() {
		cicd.Register("probe-nil-factory", nil)
	})
	// Failed registration attempts must not pollute the registry
	assert.NotContains(t, cicd.Kinds(), "probe-empty-kind")
	assert.NotContains(t, cicd.Kinds(), "probe-nil-factory")
}

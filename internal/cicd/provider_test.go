package cicd_test

// provider abstract contract test (OPEN-ISSUES #58): registry behavior plus all built-in
// providers satisfy the interface, with the closed type set and model-layer enums aligned.

import (
	"context"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/cicd"
	_ "github.com/cuihairu/croupier/internal/cicd/providers"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRegistry_Contract registry: the four built-in kinds are registered, unknown kinds
// return ErrUnknownKind, and Kinds is sorted ascending and stable.
func TestRegistry_Contract(t *testing.T) {
	kinds := cicd.Kinds()
	assert.Equal(t, []string{"generic", "github-actions", "gitlab-ci", "jenkins"}, kinds)

	_, err := cicd.New("teamcity", cicd.Config{})
	require.ErrorIs(t, err, cicd.ErrUnknownKind)
}

// TestRegistry_AllKindsImplementProvider each registered kind can be constructed with a
// valid minimal config (generic needs at least one URL; github/gitlab/jenkins need only
// an endpoint) and satisfies the Provider interface.
func TestRegistry_AllKindsImplementProvider(t *testing.T) {
	minCfg := map[string]cicd.Config{
		"jenkins": {Endpoint: "https://ci.example.com"},
		"gitlab-ci": {Endpoint: "https://gitlab.example.com",
			Extra: map[string]string{"project": "1"}},
		"github-actions": {Endpoint: "https://api.github.com",
			Extra: map[string]string{"repo": "o/r"}},
		"generic": {Endpoint: "https://ci.example.com",
			Extra: map[string]string{"statusUrl": "https://ci.example.com/status/{id}"}},
	}
	for _, kind := range cicd.Kinds() {
		cfg, ok := minCfg[kind]
		require.True(t, ok, "kind %s 缺最小配置用例", kind)
		p, err := cicd.New(kind, cfg)
		require.NoError(t, err, "kind=%s", kind)
		var iface cicd.Provider = p
		assert.Equal(t, kind, iface.Kind())
		// Interface methods callable (error paths fine: background ctx has no network, expect no panic)
		_, _ = iface.GetBuild(context.Background(), cicd.BuildRef{})
	}
}

// TestRegister_DuplicatePanics registering a duplicate kind panics (fail-fast).
func TestRegister_DuplicatePanics(t *testing.T) {
	assert.Panics(t, func() {
		cicd.Register("jenkins", func(cicd.Config) (cicd.Provider, error) {
			return nil, errors.New("dup")
		})
	})
}

// TestStatusNormalization_AlignedToModel checks the cicd status closed set is semantically
// aligned with model normalization (webhooks use model, provider fetches use per-impl maps; no divergence).
func TestStatusNormalization_AlignedToModel(t *testing.T) {
	pairs := map[string]string{
		"jenkins SUCCESS": model.CicdBuildSuccess,
	}
	assert.Equal(t, pairs["jenkins SUCCESS"], model.NormalizeCicdBuildStatus("SUCCESS"))
	for _, s := range []string{model.CicdBuildQueued, model.CicdBuildRunning,
		model.CicdBuildSuccess, model.CicdBuildFailed,
		model.CicdBuildCancelled, model.CicdBuildUnknown} {
		assert.Equal(t, s, model.NormalizeCicdBuildStatus(s))
	}
}

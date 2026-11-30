package runtime

// Extra coverage for the service.go provider path: Reconcile's providerBlock error propagation arm,
// providerBlock's three error arms (release load / manifest decode / block parse),
// providerBindingFromInstallation's invalid ConfigJSON / missing provider name /
// default type / empty providerConfig arms, plus the pure-function branches of
// stringValue, bindingStatus and mustJSONValue.
//
// Note: the default type arm at 325 is reachable only when the manifest has no provider block:
// ParseProviderBlock itself fills in openapi as the default type for an existing provider block.

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	extmanifest "github.com/cuihairu/croupier/internal/core/extension/manifest"
	"github.com/cuihairu/croupier/internal/model"
	extensiongorm "github.com/cuihairu/croupier/internal/repo/gorm/extension"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newProviderFixtureDB creates an external-platform installation + a fixture with the given
// manifest/release version, returning (service, installation, db). When releaseVersion is
// empty, no release row is created.
func newProviderFixtureDB(t *testing.T, releaseVersion, manifestJSON string) (*Service, *model.ExtensionInstallation, *gorm.DB) {
	t.Helper()
	db := setupTestDB(t)
	installation := &model.ExtensionInstallation{
		ExtensionID:    "acme.external-platform",
		ReleaseVersion: releaseVersion,
		Enabled:        true,
	}
	require.NoError(t, db.Create(installation).Error)
	if manifestJSON != "" {
		require.NoError(t, db.Create(&model.ExtensionRelease{
			ExtensionID:  installation.ExtensionID,
			Version:      releaseVersion,
			ManifestJSON: model.JSON(manifestJSON),
		}).Error)
	}
	s := NewService(
		extensiongorm.NewInstallationRepo(db),
		extensiongorm.NewReleaseRepo(db),
		extensiongorm.NewBindingRepo(db),
		extensiongorm.NewEventRepo(db),
	)
	return s, installation, db
}

// providerBlock: release load failure propagation (297) + Reconcile propagation (58).
func TestProviderBlock_LoadReleaseError(t *testing.T) {
	s, installation, _ := newProviderFixtureDB(t, "9.9.9", "") // No matching release row
	_, err := s.Reconcile(context.Background(), installation.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load extension release")
}

// providerBlock: invalid manifest JSON (302).
func TestProviderBlock_BadManifestJSON(t *testing.T) {
	s, installation, _ := newProviderFixtureDB(t, "2.0.0", "not-json")
	_, err := s.Reconcile(context.Background(), installation.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode extension release")
}

// providerBlock: malformed provider block (307).
func TestProviderBlock_BadProviderBlock(t *testing.T) {
	s, installation, _ := newProviderFixtureDB(t, "2.0.0", `{"provider":"not-an-object"}`)
	_, err := s.Reconcile(context.Background(), installation.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse provider block")
}

// Reconcile: manifest without a provider block -> empty block -> default type openapi (325),
// provider bindings coexist with built-in bindings, and events are persisted.
func TestReconcile_ProviderBindingDefaultType(t *testing.T) {
	db := setupTestDB(t)
	installation := &model.ExtensionInstallation{
		ExtensionID:    "acme.external-platform",
		ReleaseVersion: "2.0.0",
		Enabled:        true,
		ConfigJSON:     model.JSON(`{"provider":"stripe","config":{"api_key":"k"}}`),
	}
	require.NoError(t, db.Create(installation).Error)
	require.NoError(t, db.Create(&model.ExtensionRelease{
		ExtensionID:  installation.ExtensionID,
		Version:      "2.0.0",
		ManifestJSON: model.JSON(`{"summary":"no provider block"}`),
	}).Error)
	s := NewService(
		extensiongorm.NewInstallationRepo(db),
		extensiongorm.NewReleaseRepo(db),
		extensiongorm.NewBindingRepo(db),
		extensiongorm.NewEventRepo(db),
	)
	result, err := s.Reconcile(context.Background(), installation.ID)
	require.NoError(t, err)
	// Built-in default 1 + provider 1
	assert.Equal(t, 2, result.Applied)

	var bindings []model.ExtensionRuntimeBinding
	require.NoError(t, db.Where("installation_id = ?", installation.ID).Find(&bindings).Error)
	var provider *model.ExtensionRuntimeBinding
	for i := range bindings {
		if bindings[i].BindingType == "provider" {
			provider = &bindings[i]
			break
		}
	}
	require.NotNil(t, provider, "必须产出 provider 绑定")
	assert.Equal(t, "stripe", provider.BindingKey)
	var spec map[string]any
	require.NoError(t, json.Unmarshal(provider.SpecJSON, &spec))
	assert.Equal(t, extmanifest.DefaultProviderType, spec["type"])
	assert.Equal(t, true, spec["enabled"])
}

// providerBindingFromInstallation: invalid ConfigJSON -> nil (316).
func TestProviderBindingFromInstallation_BadConfigJSON(t *testing.T) {
	item := &model.ExtensionInstallation{
		ExtensionID: "acme.external-platform",
		ConfigJSON:  model.JSON("not-json"),
	}
	assert.Nil(t, providerBindingFromInstallation(item, extmanifest.ProviderBlock{Type: "webhook"}))
}

// providerBindingFromInstallation: missing provider name / cleaned to empty -> nil (321).
func TestProviderBindingFromInstallation_MissingProvider(t *testing.T) {
	item := &model.ExtensionInstallation{ExtensionID: "acme.external-platform"}
	assert.Nil(t, providerBindingFromInstallation(item, extmanifest.ProviderBlock{}))

	item.ConfigJSON = model.JSON(`{"provider":"   "}`)
	assert.Nil(t, providerBindingFromInstallation(item, extmanifest.ProviderBlock{}))
}

// providerBindingFromInstallation: both config and secret_refs missing -> providerConfig
// is nil and config is null in SpecJSON (343); secret_refs are merged into providerConfig.
func TestProviderBindingFromInstallation_EmptyProviderConfig(t *testing.T) {
	// No config / no secret_refs -> providerConfig nil
	item := &model.ExtensionInstallation{
		ExtensionID: "acme.external-platform",
		ConfigJSON:  model.JSON(`{"provider":"stripe"}`),
	}
	binding := providerBindingFromInstallation(item, extmanifest.ProviderBlock{Type: "webhook", Operations: []string{"charge"}})
	require.Len(t, binding, 1)
	var spec map[string]any
	require.NoError(t, json.Unmarshal(binding[0].SpecJSON, &spec))
	assert.Nil(t, spec["config"])
	assert.Equal(t, []any{"charge"}, spec["operations"])
	assert.Equal(t, "disabled", binding[0].Status, "Enabled=false → disabled")

	// secret_refs present -> providerConfig is non-empty (merged with config, secret takes precedence)
	item.SecretRefsJSON = model.JSON(`{"secret_key":"ref:vault"}`)
	binding = providerBindingFromInstallation(item, extmanifest.ProviderBlock{})
	require.Len(t, binding, 1)
	require.NoError(t, json.Unmarshal(binding[0].SpecJSON, &spec))
	require.Contains(t, spec["config"], "secret_key")
}

// stringValue: three arms for nil config / missing key / non-string value (364/368/373).
func TestStringValue_Arms(t *testing.T) {
	assert.Empty(t, stringValue(nil, "provider"))
	assert.Empty(t, stringValue(map[string]any{}, "provider"))
	assert.Empty(t, stringValue(map[string]any{"provider": nil}, "provider"))
	assert.Equal(t, "42", stringValue(map[string]any{"provider": 42}, "provider"))
	assert.Equal(t, "stripe", stringValue(map[string]any{"provider": "  stripe  "}, "provider"))
}

// bindingStatus: disabled branch (380) and active branch.
func TestBindingStatus_Arms(t *testing.T) {
	assert.Equal(t, "active", bindingStatus(true))
	assert.Equal(t, "disabled", bindingStatus(false))
}

// mustJSONValue: marshal failure (NaN cannot be serialized) -> empty JSON (386).
func TestMustJSONValue_MarshalError(t *testing.T) {
	out := mustJSONValue(map[string]any{"v": math.NaN()})
	assert.Len(t, strings.TrimSpace(string(out)), 0)
}

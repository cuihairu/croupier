package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// M6 large-document guard threshold parsing: 0=default 500, positive=explicit value, negative=disabled.
func TestPipelineOperationGuardThreshold(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 500, DefaultPipelineOperationGuard)

	threshold, enabled := (OpenAPIConfig{}).PipelineOperationGuardThreshold()
	assert.True(t, enabled)
	assert.Equal(t, DefaultPipelineOperationGuard, threshold)

	threshold, enabled = (OpenAPIConfig{PipelineOperationGuard: 120}).PipelineOperationGuardThreshold()
	assert.True(t, enabled)
	assert.Equal(t, 120, threshold)

	threshold, enabled = (OpenAPIConfig{PipelineOperationGuard: -1}).PipelineOperationGuardThreshold()
	assert.False(t, enabled)
	assert.Zero(t, threshold)
}

// M6 config contract: openapi.pipelineOperationGuard must parse with a lowerCamelCase key
// (config naming contract; uppercase/snake_case drift forbidden).
func TestOpenAPIConfigYAMLKeys(t *testing.T) {
	t.Parallel()

	var c Config
	require.NoError(t, yaml.Unmarshal([]byte("openapi:\n  pipelineOperationGuard: 120\n"), &c))
	assert.Equal(t, 120, c.OpenAPI.PipelineOperationGuard)
}

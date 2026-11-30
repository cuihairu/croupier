package converter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- ToOpenAPIOperation: Schema.UnmarshalJSON failure branch ----

// InputSchema is valid JSON but not a valid OpenAPI Schema (type is not a string/array)
// -> openapi3.Schema.UnmarshalJSON returns an error.
func TestToOpenAPIOperation_InputSchemaInvalidSchemaV5(t *testing.T) {
	t.Parallel()
	_, err := ToOpenAPIOperation(ProviderFunctionDescriptorDesc{
		OperationID: "player.get",
		Summary:     "Get Player",
		InputSchema: `{"type":123}`,
	})
	require.Error(t, err)
}

// ---- OutputSchema, same as above ----
func TestToOpenAPIOperation_OutputSchemaInvalidSchemaV5(t *testing.T) {
	t.Parallel()
	_, err := ToOpenAPIOperation(ProviderFunctionDescriptorDesc{
		OperationID:  "player.get",
		OutputSchema: `{"type":123}`,
	})
	require.Error(t, err)
}

// ---- Risk extension: make branch when Extensions is not yet initialized because Resource is empty ----
func TestToOpenAPIOperation_RiskWithoutResourceV5(t *testing.T) {
	t.Parallel()
	op, err := ToOpenAPIOperation(ProviderFunctionDescriptorDesc{
		OperationID: "player.ban",
		Risk:        "high",
	})
	require.NoError(t, err)
	require.NotNil(t, op.Extensions)
	assert.Equal(t, "high", op.Extensions["x-risk"])
	assert.NotContains(t, op.Extensions, "x-resource")
}

// ---- Operation extension: make branch when both Resource and Risk are empty ----
func TestToOpenAPIOperation_OperationOnlyV5(t *testing.T) {
	t.Parallel()
	op, err := ToOpenAPIOperation(ProviderFunctionDescriptorDesc{
		OperationID: "player.kick",
		Operation:   "kick",
	})
	require.NoError(t, err)
	require.NotNil(t, op.Extensions)
	assert.Equal(t, "kick", op.Extensions["x-operation"])
	assert.NotContains(t, op.Extensions, "x-resource")
	assert.NotContains(t, op.Extensions, "x-risk")
}

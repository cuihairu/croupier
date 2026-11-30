package console

// Tech-debt regression test: TransformDefault's Params["value"] was
// previously returned directly as json.RawMessage without JSON validity
// checks; an invalid value from a direct DB edit or bypassing spec validation
// would surface as a 500 at final Marshal rather than a semantic 422. The
// agreed fix: when value is present and non-empty, validate with json.Valid
// and return a ValidationError if invalid; a missing/empty value stays as-is
// (validDefaultParams guards it at the spec validation layer).

import (
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Invalid JSON fallback value → ValidationError (422), with the error message locating the default transform.
func TestResolveSelectorValue_DefaultTransformInvalidJSON(t *testing.T) {
	for _, invalid := range []string{`{"a":`, `not-json`, `{"a":1,`} {
		_, _, err := resolveSelectorValue(spec.ValueSource{
			Kind: spec.SourcePageState,
			Key:  "missing",
			Transform: &spec.TransformSpec{
				Type:   spec.TransformDefault,
				Params: map[string]json.RawMessage{"value": json.RawMessage(invalid)},
			},
		}, ConsoleBindingExecutionContext{PageState: map[string]json.RawMessage{}})
		require.Error(t, err, "invalid value %q must be rejected", invalid)
		codeErr, ok := err.(*errorx.CodeError)
		require.True(t, ok)
		assert.Equal(t, 422, codeErr.Code)
		assert.Contains(t, err.Error(), "default transform value is not valid JSON")
	}
}

// Valid JSON fallback value → returned as-is (no re-encoding).
func TestResolveSelectorValue_DefaultTransformValidJSONPassthrough(t *testing.T) {
	val, found, err := resolveSelectorValue(spec.ValueSource{
		Kind: spec.SourcePageState,
		Key:  "missing",
		Transform: &spec.TransformSpec{
			Type:   spec.TransformDefault,
			Params: map[string]json.RawMessage{"value": json.RawMessage(`{"page":1,"size":20}`)},
		},
	}, ConsoleBindingExecutionContext{PageState: map[string]json.RawMessage{}})
	require.NoError(t, err)
	assert.True(t, found)
	assert.JSONEq(t, `{"page":1,"size":20}`, string(val))
	assert.Equal(t, `{"page":1,"size":20}`, string(val), "合法兜底值必须原样透传")
}

// A missing or empty value → unchanged (returns an empty RawMessage, left to
// the spec validation layer); must not be falsely reported as invalid JSON.
func TestResolveSelectorValue_DefaultTransformMissingValueKept(t *testing.T) {
	for name, params := range map[string]map[string]json.RawMessage{
		"missing": {},
		"empty":   {"value": json.RawMessage(``)},
	} {
		val, found, err := resolveSelectorValue(spec.ValueSource{
			Kind: spec.SourcePageState,
			Key:  "missing",
			Transform: &spec.TransformSpec{
				Type:   spec.TransformDefault,
				Params: params,
			},
		}, ConsoleBindingExecutionContext{PageState: map[string]json.RawMessage{}})
		require.NoError(t, err, "%s: 缺失/空 value 不在校验范围", name)
		assert.True(t, found)
		assert.Empty(t, val)
	}
}

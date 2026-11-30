package executionlog

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// hugeNumberMarshaler's MarshalJSON emits 1e999: syntactically a valid JSON
// number (marshal/compact pass), but the round-trip decode overflows
// float64, hitting normalizeJSON's Unmarshal-failure fallback branch.
type hugeNumberMarshaler struct{}

func (hugeNumberMarshaler) MarshalJSON() ([]byte, error) { return []byte("1e999"), nil }

func TestEncodePayloadInvalidJSONRoundTrip(t *testing.T) {
	out := encodePayload(hugeNumberMarshaler{}, DefaultMaxPayloadBytes)
	var decoded map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(out), &decoded), "输出必须是合法 JSON: %s", out)
	assert.Contains(t, decoded, "logUnserializable")
	assert.False(t, exceedsBytes(hugeNumberMarshaler{}, DefaultMaxPayloadBytes))
}

// Marshal failure (injection seam) → encodePayload falls back to the
// logEncodeError summary and exceedsBytes treats the payload as within
// the limit.
func TestEncodePayloadMarshalErrorSeam(t *testing.T) {
	orig := marshalPayload
	marshalPayload = func(v interface{}) ([]byte, error) { return nil, errors.New("boom") }
	t.Cleanup(func() { marshalPayload = orig })

	assert.Equal(t,
		model.JSON(`{"logEncodeError":true}`),
		encodePayload(map[string]interface{}{"k": "v"}, DefaultMaxPayloadBytes))
	assert.False(t, exceedsBytes(map[string]interface{}{"k": "v"}, DefaultMaxPayloadBytes))
}

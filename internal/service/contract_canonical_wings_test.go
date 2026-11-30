package service

// Coverage sweep round 16 (wt-api): contract_service.go canonicalJSONBytes
// residual wings cleanup - invalid JSON passthrough wing (proposal summary
// neither crashes nor swallows pre-existing bad lines). The Marshal-failure
// wing (1752) is registered as unreachable: v comes from valid json.Unmarshal
// output (map/slice/string/float64/bool/nil) with no Marshal failure path; no fake cases.

import (
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
)

func TestCanonicalJSONBytes_InvalidRawPassthrough(t *testing.T) {
	// empty raw -> nil (existing convention)
	assert.Nil(t, canonicalJSONBytes(nil))

	// invalid JSON -> passthrough as-is (no crash, no swallow)
	raw := model.JSON(`{"broken":`)
	assert.Equal(t, raw, canonicalJSONBytes(raw))
}

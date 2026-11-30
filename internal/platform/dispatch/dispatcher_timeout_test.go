package dispatch

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/stretchr/testify/assert"
)

// requestTimeoutBudget: parsing and clamping semantics for the metadata timeout_ms contract.
func TestRequestTimeoutBudget(t *testing.T) {
	cases := []struct {
		name string
		meta map[string]string
		want time.Duration
	}{
		{"缺失", nil, 0},
		{"空串", map[string]string{"timeoutMs": "  "}, 0},
		{"垃圾值", map[string]string{"timeoutMs": "abc"}, 0},
		{"零", map[string]string{"timeoutMs": "0"}, 0},
		{"负值", map[string]string{"timeoutMs": "-5"}, 0},
		{"有效值", map[string]string{"timeoutMs": "2500"}, 2500 * time.Millisecond},
		{"低于 1s 提到 1s", map[string]string{"timeoutMs": "100"}, time.Second},
		{"高于 60s 截到 60s", map[string]string{"timeoutMs": "120000"}, 60 * time.Second},
		{"边界 1s", map[string]string{"timeoutMs": "1000"}, time.Second},
		{"边界 60s", map[string]string{"timeoutMs": "60000"}, 60 * time.Second},
		{"带空白", map[string]string{"timeoutMs": " 3000 "}, 3 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, requestTimeoutBudget(tc.meta))
		})
	}
}

// deadlineRecorder records the ctx deadline received by Call.
var _ transport.SessionCaller = (*deadlineRecorder)(nil)

type deadlineRecorder struct {
	deadlineMs int64 // remaining milliseconds from construction time; 0 = no deadline
	has        bool
}

func (r *deadlineRecorder) Call(ctx context.Context, msgID uint32, reqBody []byte) (uint32, []byte, error) {
	d, ok := ctx.Deadline()
	r.has = ok
	if ok {
		r.deadlineMs = time.Until(d).Milliseconds()
	}
	return msgID, nil, nil
}

// The declared budget is authoritative: when ctx already carries a budget
// (30s), callAgent must not tighten it down to the global default (15s) —
// the declared 30s contract must take real effect.
func TestCallAgentRespectsDeclaredBudget(t *testing.T) {
	rec := &deadlineRecorder{}
	d := NewDispatcher(nil)
	d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{"a1": rec}})

	// 1) No declared budget → the global default deadline applies
	ctx := context.Background()
	_, err := d.callAgent(ctx, "a1", 1, nil)
	assert.NoError(t, err)
	assert.True(t, rec.has)
	assert.InDelta(t, 15000, rec.deadlineMs, 1500, "default budget should be ~15s")

	// 2) Declared 30s budget → must not be truncated by the 15s default
	bCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = d.callAgent(bCtx, "a1", 1, nil)
	assert.NoError(t, err)
	assert.True(t, rec.has)
	assert.InDelta(t, 30000, rec.deadlineMs, 1500, "declared budget must not be tightened by the default")
}

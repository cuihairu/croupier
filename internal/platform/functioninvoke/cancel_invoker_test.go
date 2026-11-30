package functioninvoke

// GAME-010 slice 4: unit tests for the dispatch face of the cancellation
// confirmation production invoker (via the Dispatcher, the same transport face
// as the convergence loop). The credential-state semantics are tested in the
// gameops package; here only the transport behavior is verified.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDispatcherCancelInvoker_ReturnsGameEnvelope(t *testing.T) {
	converger, svcCtx := setupConverger(t, &perFuncCaller{payloads: map[string][]byte{
		"demo.cancel": []byte(`{"operationId":"` + convergeOpID + `","outcome":"canceled","gameReceipt":"cancel-ok"}`),
	}})
	_ = converger
	registerDispatchAgent(t, svcCtx.RegistryStore, "a1", "demo.query", "demo.durable", "demo.cancel")
	invoker := NewDispatcherCancelInvoker(svcCtx)
	payload, err := invoker.InvokeCancel(context.Background(), "demo.cancel", []byte(`{"operationId":"x"}`), "test-game", "test-env", "alice")
	require.NoError(t, err)
	assert.JSONEq(t, `{"operationId":"`+convergeOpID+`","outcome":"canceled","gameReceipt":"cancel-ok"}`, string(payload))
}

// transport failure propagates as-is: ConfirmCancellation relies on this to
// leave credentials untouched (it must not invent a cancellation outcome).
func TestDispatcherCancelInvoker_TransportErrorPropagates(t *testing.T) {
	_, svcCtx := setupConverger(t, &perFuncCaller{err: context.DeadlineExceeded})
	invoker := NewDispatcherCancelInvoker(svcCtx)
	_, err := invoker.InvokeCancel(context.Background(), "demo.cancel", []byte(`{}`), "test-game", "test-env", "alice")
	require.Error(t, err)
}

// Dispatcher not wired → the confirmation channel is unavailable (≠ cancellation succeeded).
func TestDispatcherCancelInvoker_NilDispatcherUnavailable(t *testing.T) {
	invoker := NewDispatcherCancelInvoker(nil)
	_, err := invoker.InvokeCancel(context.Background(), "demo.cancel", []byte(`{}`), "g", "e", "alice")
	require.ErrorIs(t, err, gameops.ErrCancelChannelUnavailable)
}

// an empty response body is not trustworthy: a missing envelope means failure,
// never a canceled outcome.
func TestDispatcherCancelInvoker_EmptyResponseRejected(t *testing.T) {
	_, svcCtx := setupConverger(t, &perFuncCaller{payloads: map[string][]byte{}})
	invoker := NewDispatcherCancelInvoker(svcCtx)
	_, err := invoker.InvokeCancel(context.Background(), "demo.cancel", []byte(`{}`), "test-game", "test-env", "alice")
	require.Error(t, err)
}

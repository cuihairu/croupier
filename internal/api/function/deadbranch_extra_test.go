package function

import (
	"context"
	"encoding/json"
	"testing"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests below document unreachable defensive branches in this package
// (following internal/analytics/mq/deadbranch_doc_test.go conventions):
//
//  1. The service error branches of the eight handlers in handler.go
//     (:54/:99/:186/:203/:218/:264/:301/:316): the helpers.go implementations
//     behind FunctionsPending/FunctionCopy/FunctionPublish/FunctionInstances/
//     FunctionInstancesAll/FunctionWarnings/BatchCopyFunctions/
//     BatchDeleteFunctions are all stubs whose only return statement is
//     `return &XxxResponse{...}, nil`; the error is always nil, so the
//     handlers' `if err != nil` branches cannot trigger.
//  2. helpers.go rawJSONFromBytes (:1239): json.Marshal(string(value)) on a
//     string always succeeds (invalid UTF-8 is merely replaced with U+FFFD),
//     so the error branch cannot trigger.
//  3. helpers.go functionHistory (:227): FunctionHistory is always
//     initialized with non-nil items (function_history_logic.go:40
//     `items := []FunctionHistoryItem{...}`), so the items==nil branch
//     cannot trigger.

func TestStubServiceFunctionsNeverReturnErrorV11(t *testing.T) {
	svcCtx := &svc.ServiceContext{RegistryStore: reg.NewStore()}
	ctx := context.Background()

	resp, err := functionsPending(ctx, svcCtx, &FunctionsPendingRequest{})
	require.NoError(t, err)
	require.NotNil(t, resp)

	copyResp, err := functionCopy(ctx, svcCtx, &FunctionCopyRequest{})
	require.NoError(t, err)
	require.NotNil(t, copyResp)

	pubResp, err := functionPublish(ctx, svcCtx, &FunctionPublishRequest{})
	require.NoError(t, err)
	require.NotNil(t, pubResp)

	instResp, err := functionInstances(ctx, svcCtx, &FunctionInstancesRequest{})
	require.NoError(t, err)
	require.NotNil(t, instResp)

	allResp, err := functionInstancesAll(ctx, svcCtx, &FunctionInstancesAllRequest{})
	require.NoError(t, err)
	require.NotNil(t, allResp)

	warnResp, err := functionWarnings(ctx, svcCtx, &FunctionWarningsRequest{})
	require.NoError(t, err)
	require.NotNil(t, warnResp)

	batchCopyResp, err := batchCopyFunctions(ctx, svcCtx, &BatchCopyFunctionsRequest{})
	require.NoError(t, err)
	require.NotNil(t, batchCopyResp)

	batchDelResp, err := batchDeleteFunctions(ctx, svcCtx, &BatchDeleteFunctionsRequest{})
	require.NoError(t, err)
	require.NotNil(t, batchDelResp)
}

func TestRawJSONFromBytesMarshalStringNeverFailsV11(t *testing.T) {
	// Non-JSON bytes fall back to JSON string encoding.
	out := rawJSONFromBytes([]byte("not-json\x00\xff"))
	require.NotNil(t, out)
	var decoded string
	require.NoError(t, json.Unmarshal(out, &decoded))
	assert.Equal(t, "not-json\x00\ufffd", decoded)

	// Valid JSON is preserved as-is; empty input returns nil.
	assert.Equal(t, json.RawMessage(`{"a":1}`), rawJSONFromBytes([]byte(`{"a":1}`)))
	assert.Nil(t, rawJSONFromBytes(nil))
}

func TestFunctionHistoryLogicNeverReturnsNilItemsV11(t *testing.T) {
	svcCtx := setupTestServiceContext(t)
	createTestFunction(t, svcCtx.DB, "demo.histv11", "HistV11")

	resp, err := functionHistory(context.Background(), svcCtx, &FunctionHistoryRequest{ID: "demo.histv11", Limit: 10, Offset: 0})
	require.NoError(t, err)
	require.NotNil(t, resp.Items)
	assert.NotEmpty(t, resp.Items, "FunctionHistory always seeds a function_created item; the items==nil guard is dead code")
}

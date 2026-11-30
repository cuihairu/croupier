package function

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Following the deadbranch convention (aligned with
// internal/analytics/mq/deadbranch_doc_test.go), this file records the
// conclusions for this package's remaining unreachable branches, 18
// statements in total:
//
//  1. Eight service error branches in handler.go (:54 FunctionsPending,
//     :99 FunctionCopy, :186 FunctionPublish, :203 FunctionInstances,
//     :218 FunctionInstancesAll, :264 FunctionWarnings, :301
//     BatchCopyFunctions, :316 BatchDeleteFunctions, 2 statements each):
//     the corresponding helpers are stubs that always return a nil error
//     (functionsPending/functionCopy/functionPublish/functionInstances/
//     functionInstancesAll/functionWarnings/batchCopyFunctions/batchDeleteFunctions);
//     the Service layer is pure delegation, so no error input can be constructed.
//  2. helpers.go:227 functionHistory's items==nil branch: the logic-layer
//     FunctionHistory always returns a non-nil slice when err==nil (at least a
//     function-created entry; an out-of-range offset returns a non-nil empty
//     slice).
//  3. helpers.go:1239 rawJSONFromBytes' json.Marshal(string) error branch:
//     there is no failing input for marshaling a string.
//
// These branches form the theoretical upper bound on this package's statement
// coverage (804/822 = 97.8%).

// TestStubServicesNeverReturnError drives all eight stub services one by one
// to show err is always nil for any svcCtx/request shape, so the handler error
// branches are unreachable.
func TestStubServicesNeverReturnError(t *testing.T) {
	ctx := context.Background()
	empty := &svc.ServiceContext{}

	t.Run("FunctionsPending", func(t *testing.T) {
		_, err := NewService(empty).FunctionsPending(ctx, &FunctionsPendingRequest{})
		assert.NoError(t, err)
	})

	t.Run("FunctionCopy", func(t *testing.T) {
		_, err := NewService(empty).FunctionCopy(ctx, &FunctionCopyRequest{ID: "stub.fn"})
		assert.NoError(t, err)
	})

	t.Run("FunctionPublish", func(t *testing.T) {
		_, err := NewService(empty).FunctionPublish(ctx, &FunctionPublishRequest{ID: "stub.fn"})
		assert.NoError(t, err)
	})

	t.Run("FunctionInstances nil store", func(t *testing.T) {
		resp, err := NewService(empty).FunctionInstances(ctx, &FunctionInstancesRequest{ID: "stub.fn"})
		require.NoError(t, err)
		assert.Empty(t, resp.Items)
	})

	t.Run("FunctionInstancesAll nil store", func(t *testing.T) {
		resp, err := NewService(empty).FunctionInstancesAll(ctx, &FunctionInstancesAllRequest{})
		require.NoError(t, err)
		assert.Empty(t, resp.Instances)
	})

	t.Run("FunctionWarnings nil store", func(t *testing.T) {
		resp, err := NewService(empty).FunctionWarnings(ctx, &FunctionWarningsRequest{})
		require.NoError(t, err)
		assert.Empty(t, resp.Items)
	})

	t.Run("BatchCopyFunctions", func(t *testing.T) {
		resp, err := NewService(empty).BatchCopyFunctions(ctx, &BatchCopyFunctionsRequest{
			Functions: []FunctionCopyRequest{{ID: "a.fn"}, {ID: "b.fn"}},
		})
		require.NoError(t, err)
		require.Len(t, resp.Results, 2)
	})

	t.Run("BatchDeleteFunctions per-item failure still nil error", func(t *testing.T) {
		f := newInvokeFixture(t)
		require.NoError(t, f.db.Migrator().DropTable("functions"))
		resp, err := NewService(f.svcCtx).BatchDeleteFunctions(ctx, &BatchDeleteFunctionsRequest{
			FunctionIds: []string{"ghost.fn"},
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"ghost.fn"}, resp.Failed)
	})
}

// TestFunctionHistoryItemsNeverNil shows the logic layer always returns a
// non-nil slice when err==nil, making helpers.go:227's items==nil branch
// unreachable.
func TestFunctionHistoryItemsNeverNil(t *testing.T) {
	f := newInvokeFixture(t)
	resp, err := NewService(f.svcCtx).FunctionHistory(context.Background(), &FunctionHistoryRequest{ID: "doc.history.fn"})
	require.NoError(t, err)
	require.NotNil(t, resp.Items)
	require.GreaterOrEqual(t, len(resp.Items), 1)
	assert.Equal(t, "function_created", resp.Items[0].Action)
}

// TestRawJSONFromBytesInvalidBytes shows invalid JSON bytes take the string
// marshal path and always succeed (json.Marshal has no failing string input),
// so the :1239 error branch is unreachable.
func TestRawJSONFromBytesInvalidBytes(t *testing.T) {
	out := rawJSONFromBytes([]byte("plain text"))
	require.NotNil(t, out)
	assert.Equal(t, []byte(`"plain text"`), []byte(out))
}

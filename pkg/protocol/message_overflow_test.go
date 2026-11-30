//go:build !race

package protocol

import (
	"math"
	"testing"
	"unsafe"
)

// Overflow branch: forge a slice header whose length overflows HeaderSize+len(data) (without touching
// or allocating its backing memory) and verify NewMessageBody rejects it instead of out-of-bounds access.
// This test is mutually exclusive with -race: -race implies checkptr, which aborts the process with
// fatal error: unsafe.Slice result straddles multiple allocations on a forged cross-allocation slice before
// the function under test even runs. Build tags have no runtime equivalent, so isolation is by tag;
// checkptr can also be enabled separately via -gcflags=all=-d=checkptr, same constraint applies.
func TestNewMessageBodyOverflowReturnsNil(t *testing.T) {
	backing := make([]byte, 1)
	forged := unsafe.Slice(unsafe.SliceData(backing), math.MaxInt-7)
	if got := NewMessageBody(MsgInvokeRequest, 1, forged); got != nil {
		t.Fatal("overflowing body should be nil")
	}
}

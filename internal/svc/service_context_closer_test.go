package svc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// AUD-024: RegisterCloser is the release hook for background workers of the service lifecycle. Close
// must invoke every registered closer (before the pools are released), idempotently and without
// double invocation.
func TestServiceContext_CloseRunsRegisteredClosers(t *testing.T) {
	ctx := &ServiceContext{}
	var n int
	ctx.RegisterCloser(func() { n++ })
	ctx.RegisterCloser(func() { n++ })

	ctx.Close()
	require.Equal(t, 2, n, "Close 必须调用全部注册的 closer")

	// Idempotent: a second Close must not invoke them again.
	ctx.Close()
	require.Equal(t, 2, n, "Close 幂等，不得重复调用 closer")
}

func TestServiceContext_RegisterCloserNilSafe(t *testing.T) {
	var nilCtx *ServiceContext
	require.NotPanics(t, func() { nilCtx.RegisterCloser(func() {}) })

	ctx := &ServiceContext{}
	require.NotPanics(t, func() { ctx.RegisterCloser(nil) })
	require.NotPanics(t, func() { ctx.Close() })
}

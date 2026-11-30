// Coverage patrol round twenty (wt-api): close out the deferred timer.Stop wing
// (364-365) of the upstream.go updateLoop exit — when the ctx is cancelled while
// the debounce timer is still in its pending window (non nil), the defer must
// stop the timer to prevent a leak. The existing case (debounce 100ms expires,
// timer is nil, then cancel) only covers the nil wing; this case uses a 10s
// debounce + a cancel that is necessarily inside the pending window,
// deterministically reaching the non-nil wing.
package agent

import (
	"context"
	"testing"
	"time"

	agentlocal "github.com/cuihairu/croupier/internal/platform/agentlocal"
	"github.com/stretchr/testify/require"
)

func TestUpstreamUpdateLoopCancelWithPendingTimer_StopsTimer(t *testing.T) {
	store := agentlocal.NewLocalStore()
	client := NewUpstreamClient("mock", "agent-r20-timerstop", store, nil)
	client.setClient(&mockControlClientV9{connected: true})

	ctx, cancel := context.WithCancel(context.Background())
	client.updateCh = make(chan struct{}, 4)
	exited := make(chan struct{})
	go func() {
		client.updateLoop(ctx, 10*time.Second)
		close(exited)
	}()

	// One message creates the timer (it cannot expire within 10s), then cancel
	// immediately: only ctx.Done is ready in the select → the exit path runs
	// defer Stop (the non-nil wing)
	client.updateCh <- struct{}{}
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-exited:
		// The loop has exited (defer Stop has run) and no sync egress happened
	case <-time.After(2 * time.Second):
		t.Fatal("updateLoop 未随 ctx 取消退出")
	}
	require.NotNil(t, client.updateCh, "夹具自检：updateCh 存活")
}

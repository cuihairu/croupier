package hotreload

// core_k_gaps_test.go fills in the watcher.Errors event branch in watchLoop:
// fsnotify's Errors is an exported channel, so the test injects an error event directly,
// driving watchLoop down the "File watcher error" logging path.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWatchLoopLogsWatcherError_K(t *testing.T) {
	sb := &syncedBuffer{}
	hrIface, err := NewHotReloader(&Config{WatchDirs: []string{}}, slog.New(slog.NewTextHandler(sb, nil)))
	require.NoError(t, err)
	hr := hrIface.(*croupierHotReloader)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		hr.watchLoop(ctx)
		close(done)
	}()

	// The Errors channel is unbuffered; watchLoop blocked on select receives immediately.
	go func() {
		hr.watcher.Errors <- errors.New("injected watcher error k")
	}()

	assert.Eventually(t, func() bool {
		return strings.Contains(sb.String(), "File watcher error")
	}, 3*time.Second, 10*time.Millisecond, "watcher error must be logged by watchLoop")

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchLoop did not exit after context cancellation")
	}
	require.NoError(t, hr.Stop())
}

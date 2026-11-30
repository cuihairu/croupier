package runner

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/config"
	"github.com/stretchr/testify/require"
)

// fakeRecorder synchronizes lifecycle events via channels (avoids data races from sleeping and reading shared fields).
type fakeRecorder struct {
	started chan struct{}
	stopped chan error
}

func newFakeRecorder() *fakeRecorder {
	return &fakeRecorder{started: make(chan struct{}, 1), stopped: make(chan error, 1)}
}

func (f *fakeRecorder) Start(context.Context, map[string]string) {
	select {
	case f.started <- struct{}{}:
	default:
	}
}

func (f *fakeRecorder) Stop(_ context.Context, err error) {
	select {
	case f.stopped <- err:
	default:
	}
}

func (f *fakeRecorder) Connected(context.Context)           {}
func (f *fakeRecorder) Disconnected(context.Context, error) {}
func (f *fakeRecorder) Count(context.Context, string, int64, map[string]string) {
}
func (f *fakeRecorder) Observe(context.Context, string, float64, map[string]string) {}

// After SetRecorder installs a custom recorder, Run should trigger Start; after ctx
// cancellation it should trigger Stop and return (with capture.enabled=false,
// Run=register online + wait on ctx, the shortest exit path).
func TestSetRecorder_LifecycleStartStopObserved(t *testing.T) {
	cfg := config.Config{Agent: config.Agent{ID: "cap-tel", GameID: "g", Env: "test"}}
	r := New(cfg, nil)

	rec := newFakeRecorder()
	r.SetRecorder(rec)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	select {
	case <-rec.started:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("expected Start recorded")
	}
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case stopErr := <-rec.stopped:
		// Clean shutdown (ctx canceled and Run returns nil) — Stop must carry no error
		// (review finding 861): normal signal-driven shutdown always equals
		// context.Canceled and must not be recorded as an error.
		require.Nil(t, stopErr, "clean shutdown Stop must not carry error")
		// Stop fires before Run returns (defer order); waiting on done is a sufficient backstop.
		<-done
	case <-time.After(5 * time.Second):
		t.Fatal("expected Run to return after cancel")
	}
}

// SetRecorder(nil) falls back to noop (default-off = zero-overhead path contract).
func TestSetRecorder_NilFallsBackToNoop(t *testing.T) {
	cfg := config.Config{Agent: config.Agent{ID: "cap-tel", GameID: "g", Env: "test"}}
	r := New(cfg, nil)
	r.SetRecorder(nil)
	require.NotNil(t, r.rec)
}

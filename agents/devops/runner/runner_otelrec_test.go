package runner

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeRecorder syncs lifecycle events via channels (avoids data races from
// sleeping before reading shared fields).
type fakeRecorder struct {
	started chan struct{}
}

func newFakeRecorder() *fakeRecorder {
	return &fakeRecorder{started: make(chan struct{}, 1)}
}

func (f *fakeRecorder) Start(context.Context, map[string]string) {
	select {
	case f.started <- struct{}{}:
	default:
	}
}

func (f *fakeRecorder) Stop(context.Context, error)         {}
func (f *fakeRecorder) Connected(context.Context)           {}
func (f *fakeRecorder) Disconnected(context.Context, error) {}
func (f *fakeRecorder) Count(context.Context, string, int64, map[string]string) {
}
func (f *fakeRecorder) Observe(context.Context, string, float64, map[string]string) {}

// With a custom recorder wired via SetRecorder, Run should trigger Start; Run returns
// once ctx is cancelled (with devops.enabled=false, Run = register online + wait on ctx,
// the shortest exit path).
func TestSetRecorder_LifecycleStartObserved(t *testing.T) {
	r := New(testConfig(false), nil)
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
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("expected Run to return after cancel")
	}
}

// SetRecorder(nil) falls back to noop (default-off = zero-overhead path contract).
func TestSetRecorder_NilFallsBackToNoop(t *testing.T) {
	r := New(testConfig(false), nil)
	r.SetRecorder(nil)
	require.NotNil(t, r.rec)
}

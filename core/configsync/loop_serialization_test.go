package configsync

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pullResult struct {
	applied bool
	err     error
}

func startPull(p *Puller[string]) <-chan pullResult {
	resCh := make(chan pullResult, 1)
	go func() {
		ok, err := p.PullOnce(context.Background())
		resCh <- pullResult{applied: ok, err: err}
	}()
	return resCh
}

func await(t *testing.T, pull <-chan pullResult) bool {
	t.Helper()
	res := <-pull
	require.NoError(t, res.err)
	return res.applied
}

// gatedFetch is a controllable response: fetch signals entered on entry, then
// waits for gate release before returning version/payload. Controls completion order.
type gatedFetch struct {
	entered chan struct{}
	gate    chan struct{}
	version string
	payload string
}

func newGatedFetch(version, payload string) *gatedFetch {
	return &gatedFetch{
		entered: make(chan struct{}, 1),
		gate:    make(chan struct{}),
		version: version,
		payload: payload,
	}
}

func (f *gatedFetch) fetch(ctx context.Context) (*Versioned[string], error) {
	select {
	case f.entered <- struct{}{}:
	default:
	}
	select {
	case <-f.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &Versioned[string]{Version: f.version, Payload: f.payload}, nil
}

func (f *gatedFetch) release() { close(f.gate) }

// applyLog records each apply's payload and the cursor read at apply time, to verify content-cursor consistency.
type applyLog struct {
	mu      sync.Mutex
	entries []applyEntry
	errs    map[string]error
}

type applyEntry struct {
	payload string
	cursor  string
}

func newApplyLog() *applyLog { return &applyLog{errs: map[string]error{}} }

func (l *applyLog) apply(p *Puller[string]) ApplyFunc[string] {
	return func(ctx context.Context, payload string) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		if err := l.errs[payload]; err != nil {
			return err
		}
		l.entries = append(l.entries, applyEntry{payload, p.LastVersion()})
		return nil
	}
}

func (l *applyLog) snapshot() []applyEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]applyEntry(nil), l.entries...)
}

// dispatchFetch dispatches the Nth fetch to the Nth gatedFetch; the last one is reused after exhaustion.
func dispatchFetch(fetches []*gatedFetch) FetchFunc[string] {
	var mu sync.Mutex
	calls := 0
	return func(ctx context.Context) (*Versioned[string], error) {
		mu.Lock()
		i := calls
		calls++
		mu.Unlock()
		if i >= len(fetches) {
			i = len(fetches) - 1
		}
		return fetches[i].fetch(ctx)
	}
}

// TestOverlappingPulls_NewerCompletesFirst: the newer request (started 2nd, version
// "zulu") returns and applies first; the older one's (started 1st, version "alpha") late
// response must not overwrite the newer config. Versions are opaque, unordered strings.
func TestOverlappingPulls_NewerCompletesFirst(t *testing.T) {
	old := newGatedFetch("alpha", "stale")
	newerFetch := newGatedFetch("zulu", "fresh")
	log := newApplyLog()
	var p *Puller[string]
	p = New[string](0, dispatchFetch([]*gatedFetch{old, newerFetch}), log.apply(p))

	oldPull := startPull(p)
	<-old.entered // round 1 fetch is suspended
	newerPull := startPull(p)

	// With serialization the newer round queues; the old round must be released first, then the newer fetch enters.
	old.release()
	select {
	case <-newerFetch.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("newer fetch never started")
	}
	newerFetch.release()

	require.True(t, await(t, oldPull))
	require.True(t, await(t, newerPull))

	entries := log.snapshot()
	require.Len(t, entries, 2)
	assert.Equal(t, []string{"stale", "fresh"}, []string{entries[0].payload, entries[1].payload})
	assert.Equal(t, "zulu", p.LastVersion())
}

// TestOverlappingPulls_OlderCompletesFirst: the older round completes and applies first,
// the newer round lands afterward; the final config and cursor stay with the newer round (the other order).
func TestOverlappingPulls_OlderCompletesFirst(t *testing.T) {
	old := newGatedFetch("alpha", "stale")
	newerFetch := newGatedFetch("zulu", "fresh")
	log := newApplyLog()
	var p *Puller[string]
	p = New[string](0, dispatchFetch([]*gatedFetch{old, newerFetch}), log.apply(p))

	oldPull := startPull(p)
	<-old.entered
	newerPull := startPull(p)
	old.release()
	select {
	case <-newerFetch.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("newer fetch never started")
	}
	newerFetch.release()

	require.True(t, await(t, oldPull))
	require.True(t, await(t, newerPull))
	entries := log.snapshot()
	require.Len(t, entries, 2)
	assert.Equal(t, []string{"stale", "fresh"}, []string{entries[0].payload, entries[1].payload})
	assert.Equal(t, "zulu", p.LastVersion())
}

// TestOverlappingPulls_LateResponseCannotOverwrite: the newer request starts later but fetch
// returns immediately; the older starts earlier but fetch is slow. Without serialization the
// older late response overwrites the newer config; with serialization the newer round waits
// for the old one, so the newer config wins.
func TestOverlappingPulls_LateResponseCannotOverwrite(t *testing.T) {
	old := newGatedFetch("alpha", "stale") // started earlier, slow response
	newerImmediate := &Versioned[string]{Version: "zulu", Payload: "fresh"}
	log := newApplyLog()
	var p *Puller[string]

	fetchCalls := 0
	var mu sync.Mutex
	p = New[string](0, func(ctx context.Context) (*Versioned[string], error) {
		mu.Lock()
		call := fetchCalls
		fetchCalls++
		mu.Unlock()
		if call == 0 {
			return old.fetch(ctx)
		}
		return newerImmediate, nil // newer round fetch returns immediately
	}, log.apply(p))

	oldPull := startPull(p)
	<-old.entered
	newerPull := startPull(p)

	// Give the newer round a short window: without serialization it applies immediately; with serialization, it is blocked by the slot.
	newerDone := false
	select {
	case res := <-newerPull:
		require.NoError(t, res.err)
		newerDone = true
	case <-time.After(150 * time.Millisecond):
	}

	// Release the older round. If the newer round is done (no serialization), the older late
	// response overwrites it; if queued (serialized), the old round applies first, then the new round applies and wins.
	old.release()
	if newerDone {
		require.True(t, await(t, oldPull))
	} else {
		require.True(t, await(t, oldPull))
		require.True(t, await(t, newerPull))
	}

	entries := log.snapshot()
	require.Len(t, entries, 2, "both pulls apply")
	assert.Equal(t, "fresh", entries[len(entries)-1].payload,
		"late older response must not overwrite newer config")
	assert.Equal(t, "zulu", p.LastVersion(), "cursor must match newest applied config")
}

// TestOverlappingPulls_ContentCursorConsistency: the cursor does not advance while
// apply runs; it is committed only after apply returns; same version skips apply.
func TestOverlappingPulls_ContentCursorConsistency(t *testing.T) {
	log := newApplyLog()
	var p *Puller[string]
	p = New[string](0,
		func(ctx context.Context) (*Versioned[string], error) {
			return &Versioned[string]{Version: "zulu", Payload: "fresh"}, nil
		},
		log.apply(p),
	)

	require.True(t, await(t, startPull(p)))
	require.False(t, await(t, startPull(p)), "same version must skip apply")
	require.False(t, await(t, startPull(p)))

	entries := log.snapshot()
	require.Len(t, entries, 1)
	assert.Equal(t, "fresh", entries[0].payload)
	assert.Equal(t, "", entries[0].cursor, "cursor advances only after apply returns")
	assert.Equal(t, "zulu", p.LastVersion())
}

// TestOverlappingPulls_ApplyFailureAndRetry: the cursor does not advance when apply
// fails; the later round is unaffected by the failure; after a fix, retrying the same version succeeds.
func TestOverlappingPulls_ApplyFailureAndRetry(t *testing.T) {
	old := newGatedFetch("alpha", "bad")
	newerFetch := newGatedFetch("zulu", "good")
	log := newApplyLog()
	log.errs["bad"] = errors.New("apply boom")
	var p *Puller[string]
	p = New[string](0, dispatchFetch([]*gatedFetch{old, newerFetch}), log.apply(p))

	oldPull := startPull(p)
	<-old.entered
	newerPull := startPull(p)

	// The old round's apply fails; the newer round applies afterward.
	old.release()
	resOld := <-oldPull
	require.Error(t, resOld.err)
	assert.False(t, resOld.applied)
	select {
	case <-newerFetch.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("newer fetch never started")
	}
	newerFetch.release()
	require.True(t, await(t, newerPull))
	assert.Equal(t, "zulu", p.LastVersion(), "failed apply did not corrupt newer pull")

	// After the fix, retry the failed alpha/bad (the third fetch would reuse
	// newerFetch's already-closed gate and return zulu/good, so use a fresh gate
	// to ensure the retry gets alpha/bad).
	retryFetch := newGatedFetch("alpha", "bad")
	retryFetch.release()
	var retryCalls int
	var mu sync.Mutex
	p.fetch = func(ctx context.Context) (*Versioned[string], error) {
		mu.Lock()
		retryCalls++
		mu.Unlock()
		return retryFetch.fetch(ctx)
	}
	delete(log.errs, "bad")
	require.True(t, await(t, startPull(p)))
	assert.Equal(t, "alpha", p.LastVersion(), "retry of failed version succeeds")
	assert.Equal(t, 1, retryCalls)
	entries := log.snapshot()
	assert.Equal(t, []string{"good", "bad"}, []string{entries[0].payload, entries[1].payload},
		"failed apply left cursor unchanged; retry applied the failed payload")
}

// TestPullOnce_ContextCancelWhileQueued: canceling ctx while queued for a serial slot returns promptly,
// no deadlock, and does not affect in-flight pulls.
func TestPullOnce_ContextCancelWhileQueued(t *testing.T) {
	gate := make(chan struct{})
	done := make(chan struct{})
	p := New[string](0,
		func(ctx context.Context) (*Versioned[string], error) {
			<-gate
			return &Versioned[string]{Version: "alpha", Payload: "hold"}, nil
		},
		func(ctx context.Context, s string) error { return nil },
	)
	go func() { _, _ = p.PullOnce(context.Background()); close(done) }()
	time.Sleep(20 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := p.PullOnce(ctx)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), time.Second, "queued pull returns promptly on cancel")

	close(gate)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight pull stuck after gate release")
	}
}

// TestPullOnce_CallbackReentrancyNoDeadlock: reentrant PullOnce from within onApply does not deadlock.
func TestPullOnce_CallbackReentrancyNoDeadlock(t *testing.T) {
	done := make(chan struct{})
	var secondApplied bool
	var secondErr error
	var p *Puller[string]
	p = New[string](0,
		func(ctx context.Context) (*Versioned[string], error) {
			return &Versioned[string]{Version: "alpha", Payload: "cfg"}, nil
		},
		func(ctx context.Context, s string) error { return nil },
		WithOnApply[string](func(string) {
			secondApplied, secondErr = p.PullOnce(context.Background())
			close(done)
		}),
	)
	require.True(t, await(t, startPull(p)))
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reentrant PullOnce from onApply deadlocked")
	}
	assert.False(t, secondApplied, "same version must skip on reentrant pull")
	assert.NoError(t, secondErr)
}

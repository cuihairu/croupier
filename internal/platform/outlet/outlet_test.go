package outlet

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubOutlet struct {
	name  string
	calls atomic.Int64

	fn func(ctx context.Context, ev AlertEvent) (DeliveryOutcome, error)
}

func (s *stubOutlet) Name() string { return s.name }

func (s *stubOutlet) Deliver(ctx context.Context, ev AlertEvent) (DeliveryOutcome, error) {
	s.calls.Add(1)
	return s.fn(ctx, ev)
}

func sampleEvent() AlertEvent {
	return AlertEvent{
		Kind:             KindSupervisorBreaker,
		Severity:         SeverityCritical,
		EventID:          "agent-1:42",
		DedupKey:         "supervisor.breaker_tripped:agent-1:42",
		Title:            "breaker tripped",
		Body:             "too many restart failures",
		OccurredAtUnixMs: 1760000000000,
		Scope:            Scope{AgentID: "agent-1"},
	}
}

func TestManagerRegisterAndNames(t *testing.T) {
	m := NewManager()
	a := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "herald"}, nil
	}}
	b := &stubOutlet{name: "webhook", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "webhook"}, nil
	}}
	m.Register(a)
	m.Register(nil) // nil is ignored
	m.Register(b)

	if got := m.Names(); len(got) != 2 || got[0] != "herald" || got[1] != "webhook" {
		t.Fatalf("Names() = %v, want [herald webhook]", got)
	}
}

// Chain fallback: stop on first successful outlet; later outlets are not tried
// (§5.1 primary success = chain terminates).
func TestManagerChainStopsOnFirstSuccess(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {} // do not actually sleep in tests
	a := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "herald"}, nil
	}}
	b := &stubOutlet{name: "webhook", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "webhook"}, nil
	}}
	m.Register(a)
	m.Register(b)

	m.Dispatch(sampleEvent())

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.calls.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if a.calls.Load() != 1 {
		t.Fatalf("first outlet calls = %d, want 1", a.calls.Load())
	}
	if b.calls.Load() != 0 {
		t.Fatalf("second outlet calls = %d, want 0 (chain stops on first success)", b.calls.Load())
	}
	if m.Failures() != 0 {
		t.Fatalf("Failures() = %d, want 0", m.Failures())
	}
}

// Chain fallback: a Retryable failure in the first outlet slides to the next
// (§5.1 primary failure slides to the next outlet).
func TestManagerChainSlidesOnRetryableFailure(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {} // do not actually sleep in tests
	a := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "herald", Retryable: true},
			errors.New("dial tcp: connection refused")
	}}
	b := &stubOutlet{name: "webhook", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "webhook"}, nil
	}}
	m.Register(a)
	m.Register(b)

	m.Dispatch(sampleEvent())

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && b.calls.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if a.calls.Load() != dispatchAttempts {
		t.Fatalf("first outlet calls = %d, want %d (retries exhausted)", a.calls.Load(), dispatchAttempts)
	}
	if b.calls.Load() != 1 {
		t.Fatalf("second outlet calls = %d, want 1 (chain must slide)", b.calls.Load())
	}
	if m.Failures() != 1 {
		t.Fatalf("Failures() = %d, want 1 (failed outlet counted)", m.Failures())
	}
}

// Chain fallback: a Permanent rejection does not slide (retrying is pointless;
// the chain terminates — §5.1: only Retryable slides to the next outlet).
func TestManagerChainStopsOnPermanent(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) { t.Error("permanent error must not retry") }
	a := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "herald", Retryable: false},
			Permanent(errors.New("herald: 422: category not registered"))
	}}
	b := &stubOutlet{name: "webhook", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "webhook"}, nil
	}}
	m.Register(a)
	m.Register(b)

	m.Dispatch(sampleEvent())

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.calls.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	if a.calls.Load() != 1 {
		t.Fatalf("first outlet calls = %d, want 1 (no retry on permanent)", a.calls.Load())
	}
	if b.calls.Load() != 0 {
		t.Fatalf("second outlet calls = %d, want 0 (permanent stops chain)", b.calls.Load())
	}
	if m.Failures() != 1 {
		t.Fatalf("Failures() = %d, want 1", m.Failures())
	}
}

// The internal outlet is unaffected by fallback: it always delivers even when
// all external outlets fail (§5.1 station notifications are reachable under any
// configuration).
func TestManagerInternalDeliveredDespiteExternalFailure(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {} // do not actually sleep in tests
	sink := &recordingSink{}
	m.Register(NewInternalOutlet(sink, DefaultStationRecipient))
	a := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "herald", Retryable: true},
			errors.New("dial tcp: connection refused")
	}}
	m.Register(a)

	m.Dispatch(sampleEvent())

	deadline := time.Now().Add(2 * time.Second)
	notices := sink.snapshot()
	for time.Now().Before(deadline) && len(notices) == 0 {
		time.Sleep(5 * time.Millisecond)
		notices = sink.snapshot()
	}
	if len(notices) != 1 {
		t.Fatalf("station notices = %d, want 1 (internal must always deliver)", len(notices))
	}
	if notices[0].To != DefaultStationRecipient {
		t.Fatalf("notice.To = %q, want default recipient", notices[0].To)
	}
	// Dispatch is async: the external outlet's failure count is concurrent
	// with internal delivery, so wait for the count to settle here.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && m.Failures() != 1 {
		time.Sleep(5 * time.Millisecond)
	}
	if m.Failures() != 1 {
		t.Fatalf("Failures() = %d, want 1 (external failure still counted)", m.Failures())
	}
}

// recordingSink records StationNotices (test-only). Dispatch delivers
// asynchronously, so Create and reads must be mutually exclusive (reading the
// slice directly is a DATA RACE under -race).
type recordingSink struct {
	mu      sync.Mutex
	notices []StationNotice
}

func (r *recordingSink) Create(_ context.Context, n StationNotice) error {
	r.mu.Lock()
	r.notices = append(r.notices, n)
	r.mu.Unlock()
	return nil
}

// snapshot returns a copy of the notices recorded so far (the only safe way
// to read across goroutines).
func (r *recordingSink) snapshot() []StationNotice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]StationNotice(nil), r.notices...)
}

func TestManagerRetriesTransportThenSucceeds(t *testing.T) {
	m := NewManager()
	retries := 0
	m.sleep = func(d time.Duration) {
		if d != dispatchRetryDelay {
			t.Errorf("sleep(%v), want %v", d, dispatchRetryDelay)
		}
		retries++
	}
	o := &stubOutlet{name: "herald"}
	o.fn = func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		if o.calls.Load() < 3 {
			return DeliveryOutcome{Delivered: false, Channel: "herald", Retryable: true},
				errors.New("dial tcp: connection refused") // transport-class: retryable
		}
		return DeliveryOutcome{Delivered: true, Channel: "herald"}, nil
	}
	m.Register(o)

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && o.calls.Load() < 3 {
		time.Sleep(5 * time.Millisecond)
	}
	if o.calls.Load() != 3 {
		t.Fatalf("Deliver calls = %d, want 3 (two retries)", o.calls.Load())
	}
	if retries != 2 {
		t.Fatalf("sleep calls = %d, want 2", retries)
	}
	if m.Failures() != 0 {
		t.Fatalf("Failures() = %d, want 0 after eventual success", m.Failures())
	}
}

func TestManagerStopsRetryOnPermanent(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) { t.Error("permanent error must not retry") }
	o := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "herald", Retryable: false},
			Permanent(errors.New("herald: 422: category not registered"))
	}}
	m.Register(o)

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && o.calls.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	if o.calls.Load() != 1 {
		t.Fatalf("Deliver calls = %d, want 1 (no retry on permanent)", o.calls.Load())
	}
	if m.Failures() != 1 {
		t.Fatalf("Failures() = %d, want 1", m.Failures())
	}
}

func TestManagerExhaustsRetriesAndCounts(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	o := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "herald", Retryable: true},
			errors.New("dial tcp: timeout")
	}}
	m.Register(o)

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && o.calls.Load() < dispatchAttempts {
		time.Sleep(5 * time.Millisecond)
	}
	if o.calls.Load() != dispatchAttempts {
		t.Fatalf("Deliver calls = %d, want %d", o.calls.Load(), dispatchAttempts)
	}
	if m.Failures() != 1 {
		t.Fatalf("Failures() = %d, want 1", m.Failures())
	}
}

func TestManagerRecoversFromOutletPanic(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	o := &stubOutlet{name: "herald", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		panic("outlet exploded")
	}}
	m.Register(o)

	m.Dispatch(sampleEvent()) // the panic is recovered and does not spread
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && o.calls.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	if o.calls.Load() != 1 {
		t.Fatalf("Deliver calls = %d, want 1", o.calls.Load())
	}
	if m.Failures() != 0 {
		t.Fatalf("Failures() = %d, want 0 (panic happens before failure count)", m.Failures())
	}
}

func TestPermanentWrapping(t *testing.T) {
	if Permanent(nil) != nil {
		t.Fatal("Permanent(nil) must stay nil")
	}
	wrapped := Permanent(errors.New("refused"))
	if !isPermanent(wrapped) {
		t.Fatal("wrapped error must report permanent")
	}
	if isPermanent(errors.New("plain")) {
		t.Fatal("plain error must not report permanent")
	}
	if unwrapped := errors.Unwrap(wrapped); unwrapped == nil || unwrapped.Error() != "refused" {
		t.Fatalf("Unwrap = %v, want refused", unwrapped)
	}
}

func TestDispatchWithoutOutlets(t *testing.T) {
	m := NewManager()
	m.Dispatch(sampleEvent()) // no outlets: an empty fan-out does not panic
	if m.Failures() != 0 {
		t.Fatalf("Failures() = %d, want 0", m.Failures())
	}
}

func TestManagerDispatchExternalSkipsInternal(t *testing.T) {
	sink := &recordingSink{}
	internal := &InternalOutlet{sink: sink, defaultRecipient: DefaultStationRecipient}
	capture := &stubOutlet{name: "capture", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: true, Channel: "capture"}, nil
	}}
	m := NewManager()
	m.Register(internal)
	m.Register(capture)

	outcome, err := m.DispatchExternal(context.Background(), sampleEvent())
	if err != nil || !outcome.Delivered || outcome.Channel != "capture" {
		t.Fatalf("outcome = %+v err = %v, want capture delivered", outcome, err)
	}
	// The internal outlet is skipped: nothing persisted.
	if len(sink.notices) != 0 {
		t.Fatalf("internal outlet must be skipped by DispatchExternal, got %d notices", len(sink.notices))
	}
}

func TestManagerDispatchExternalChainExhaustionReturnsLast(t *testing.T) {
	first := &stubOutlet{name: "a", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "a"}, errors.New("a down")
	}}
	second := &stubOutlet{name: "b", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "b"}, errors.New("b down")
	}}
	m := NewManager()
	m.Register(first)
	m.Register(second)

	outcome, err := m.DispatchExternal(context.Background(), sampleEvent())
	// Chain exhausted: return the last external outlet's closing outcome.
	if err == nil || outcome.Channel != "b" {
		t.Fatalf("outcome = %+v err = %v, want last outlet b with error", outcome, err)
	}
}

func TestManagerDispatchExternalSlidesOnRetryable(t *testing.T) {
	failing := &stubOutlet{name: "a", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		return DeliveryOutcome{Delivered: false, Channel: "a"}, errors.New("a down")
	}}
	called := false
	backup := &stubOutlet{name: "b", fn: func(context.Context, AlertEvent) (DeliveryOutcome, error) {
		called = true
		return DeliveryOutcome{Delivered: true, Channel: "b"}, nil
	}}
	m := NewManager()
	m.Register(failing)
	m.Register(backup)

	outcome, err := m.DispatchExternal(context.Background(), sampleEvent())
	if err != nil || !outcome.Delivered || outcome.Channel != "b" || !called {
		t.Fatalf("outcome = %+v err = %v called = %v, want slide to b", outcome, err, called)
	}
}

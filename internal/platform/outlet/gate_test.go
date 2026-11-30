package outlet

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// recordingOutlet records received envelopes (used to assert that gate
// annotations reach the external outlet).
type recordingOutlet struct {
	name string
	mu   sync.Mutex
	evs  []AlertEvent
}

func (r *recordingOutlet) Name() string { return r.name }

func (r *recordingOutlet) Deliver(_ context.Context, ev AlertEvent) (DeliveryOutcome, error) {
	r.mu.Lock()
	r.evs = append(r.evs, ev)
	r.mu.Unlock()
	return DeliveryOutcome{Delivered: true, Channel: r.name}, nil
}

func (r *recordingOutlet) events() []AlertEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]AlertEvent(nil), r.evs...)
}

// Suppression silences the whole chain (station included): one evaluation
// covers the chain entry, zero deliveries at the outlet, and suppression is not
// counted as a delivery failure (suppression is not a failure — counters and
// logging are the gate's responsibility).
func TestGateSuppressesWholeChain(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	sink := &recordingSink{}
	ext := &recordingOutlet{name: "herald"}
	m.Register(NewInternalOutlet(sink, DefaultStationRecipient))
	m.Register(ext)

	var calls atomic.Int64
	m.SetGate(func(context.Context, AlertEvent) (bool, map[string]string) {
		calls.Add(1)
		return true, map[string]string{MetaMaintenanceSuppressed: "true"}
	})

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && calls.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let the window in which delivery "should have happened" pass

	if calls.Load() != 1 {
		t.Fatalf("gate calls = %d, want 1 (evaluated once at chain entry)", calls.Load())
	}
	if got := sink.snapshot(); len(got) != 0 {
		t.Fatalf("station notices = %d, want 0 (suppressed incl. internal)", len(got))
	}
	if got := ext.events(); len(got) != 0 {
		t.Fatalf("external deliveries = %d, want 0", len(got))
	}
	if m.Failures() != 0 {
		t.Fatalf("Failures() = %d, want 0 (suppression is not a failure)", m.Failures())
	}
}

// fail-open still reports: the source_unknown annotation reaches the station
// body suffix and the external outlet envelope.
func TestGateUnknownAnnotatesAndDelivers(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	sink := &recordingSink{}
	ext := &recordingOutlet{name: "herald"}
	m.Register(NewInternalOutlet(sink, DefaultStationRecipient))
	m.Register(ext)
	m.SetGate(func(context.Context, AlertEvent) (bool, map[string]string) {
		return false, map[string]string{MetaSourceUnknown: "true"}
	})

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	notices := sink.snapshot()
	for time.Now().Before(deadline) && len(notices) == 0 {
		time.Sleep(5 * time.Millisecond)
		notices = sink.snapshot()
	}
	if len(notices) != 1 {
		t.Fatalf("station notices = %d, want 1 (fail-open must still deliver)", len(notices))
	}
	want := sampleEvent().Body + " [" + MetaSourceUnknown + "]"
	if notices[0].Content != want {
		t.Fatalf("notice.Content = %q, want %q", notices[0].Content, want)
	}
	// The annotated envelope uses the same async chain: poll until the deadline
	// for the external delivery to arrive.
	evs := ext.events()
	for time.Now().Before(deadline) && len(evs) == 0 {
		time.Sleep(5 * time.Millisecond)
		evs = ext.events()
	}
	if len(evs) != 1 {
		t.Fatalf("external deliveries = %d, want 1", len(evs))
	}
	if got := evs[0].Metadata[MetaSourceUnknown]; got != "true" {
		t.Fatalf("external Metadata[%s] = %q, want true", MetaSourceUnknown, got)
	}
}

// Events without a server location bypass the gate (design §1.2): delivered
// as-is, no annotation, zero gate calls.
func TestGateSkippedWithoutAgentID(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	sink := &recordingSink{}
	m.Register(NewInternalOutlet(sink, DefaultStationRecipient))

	var calls atomic.Int64
	m.SetGate(func(context.Context, AlertEvent) (bool, map[string]string) {
		calls.Add(1)
		return true, map[string]string{MetaMaintenanceSuppressed: "true"}
	})

	ev := sampleEvent()
	ev.Scope = Scope{} // no server location
	m.Dispatch(ev)
	deadline := time.Now().Add(2 * time.Second)
	notices := sink.snapshot()
	for time.Now().Before(deadline) && len(notices) == 0 {
		time.Sleep(5 * time.Millisecond)
		notices = sink.snapshot()
	}
	if len(notices) != 1 {
		t.Fatalf("station notices = %d, want 1 (ungated event must deliver)", len(notices))
	}
	if calls.Load() != 0 {
		t.Fatalf("gate calls = %d, want 0 (no server location → no gate)", calls.Load())
	}
	if got := notices[0].Content; got != sampleEvent().Body {
		t.Fatalf("notice.Content = %q, want unannotated body", got)
	}
}

// DispatchExternal suppression: returns an explainable reason with zero
// deliveries on the external chain.
func TestDispatchExternalSuppressed(t *testing.T) {
	m := NewManager()
	ext := &recordingOutlet{name: "herald"}
	m.Register(ext)
	m.SetGate(func(context.Context, AlertEvent) (bool, map[string]string) {
		return true, map[string]string{MetaMaintenanceSuppressed: "true"}
	})

	outcome, err := m.DispatchExternal(context.Background(), sampleEvent())
	if !errors.Is(err, ErrSuppressedByMaintenance) || outcome.Delivered {
		t.Fatalf("outcome = %+v err = %v, want ErrSuppressedByMaintenance", outcome, err)
	}
	if got := ext.events(); len(got) != 0 {
		t.Fatalf("external deliveries = %d, want 0", len(got))
	}
	if m.Failures() != 0 {
		t.Fatalf("Failures() = %d, want 0", m.Failures())
	}
}

// DispatchExternal unscoped events bypass the gate: v1 report push path
// semantics unchanged.
func TestDispatchExternalUnscopedEventBypassesGate(t *testing.T) {
	m := NewManager()
	ext := &recordingOutlet{name: "herald"}
	m.Register(ext)
	var calls atomic.Int64
	m.SetGate(func(context.Context, AlertEvent) (bool, map[string]string) {
		calls.Add(1)
		return true, nil
	})

	ev := sampleEvent()
	ev.Scope = Scope{}
	outcome, err := m.DispatchExternal(context.Background(), ev)
	if err != nil || !outcome.Delivered || outcome.Channel != "herald" {
		t.Fatalf("outcome = %+v err = %v, want delivered", outcome, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("gate calls = %d, want 0", calls.Load())
	}
}

// With no gate wired, semantics are unchanged (default pass-through; regression
// guard).
func TestManagerNoGateDeliversPlain(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	sink := &recordingSink{}
	ext := &recordingOutlet{name: "herald"}
	m.Register(NewInternalOutlet(sink, DefaultStationRecipient))
	m.Register(ext)

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	notices := sink.snapshot()
	for time.Now().Before(deadline) && len(notices) == 0 {
		time.Sleep(5 * time.Millisecond)
		notices = sink.snapshot()
	}
	if len(notices) != 1 {
		t.Fatalf("station notices = %d, want 1", len(notices))
	}
	if got := notices[0].Content; got != sampleEvent().Body {
		t.Fatalf("notice.Content = %q, want unannotated body", got)
	}
	// The external chain is delivered asynchronously after the station: poll
	// until the deadline for arrival instead of racing the goroutine.
	evs := ext.events()
	for time.Now().Before(deadline) && len(evs) == 0 {
		time.Sleep(5 * time.Millisecond)
		evs = ext.events()
	}
	if len(evs) != 1 || len(evs[0].Metadata) != 0 {
		t.Fatalf("external events = %+v, want one event without metadata", evs)
	}
}

// Unwiring annotation (SetGate(nil)) returns to pass-through.
func TestSetGateNilUnwires(t *testing.T) {
	m := NewManager()
	m.sleep = func(time.Duration) {}
	sink := &recordingSink{}
	m.Register(NewInternalOutlet(sink, DefaultStationRecipient))
	m.SetGate(func(context.Context, AlertEvent) (bool, map[string]string) {
		return true, nil
	})
	m.SetGate(nil)

	m.Dispatch(sampleEvent())
	deadline := time.Now().Add(2 * time.Second)
	notices := sink.snapshot()
	for time.Now().Before(deadline) && len(notices) == 0 {
		time.Sleep(5 * time.Millisecond)
		notices = sink.snapshot()
	}
	if len(notices) != 1 {
		t.Fatalf("station notices = %d, want 1 after unwire", len(notices))
	}
}

func TestMetadataSuffix(t *testing.T) {
	if got := metadataSuffix(nil); got != "" {
		t.Fatalf("suffix(nil) = %q, want empty", got)
	}
	if got := metadataSuffix(map[string]string{}); got != "" {
		t.Fatalf("suffix(empty) = %q, want empty", got)
	}
	if got := metadataSuffix(map[string]string{MetaSourceUnknown: "true"}); got != " [source_unknown]" {
		t.Fatalf("suffix = %q, want \" [source_unknown]\"", got)
	}
	got := metadataSuffix(map[string]string{
		MetaMaintenanceSuppressed: "true",
		MetaSourceUnknown:         "true",
	})
	if got != " [maintenance_suppressed source_unknown]" {
		t.Fatalf("suffix = %q, want sorted deterministic output", got)
	}
}

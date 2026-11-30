package registry

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// TestMetricsStoreSupervisorEventHook covers the new supervisor event hook:
// only deduplicated new events fire, nil events are skipped, retransmissions
// do not re-fire, and the callback runs asynchronously outside the lock.
// The callback runs one goroutine per event (async outside the lock), so
// collection is guarded by a mutex; cross-event arrival order is not
// guaranteed (the outlet side folds duplicates by event identity via herald
// dedup), so assertions compare as sets.
func TestMetricsStoreSupervisorEventHook(t *testing.T) {
	s := NewMetricsStoreWithConfig(MetricsStoreConfig{MaxMemoryEntries: 10, MaxTotalEntries: 100})

	var mu sync.Mutex
	var got []string
	s.SetOnSupervisorEvent(func(ctx context.Context, agentID string, ev *opsv1.SupervisorEvent) {
		if ctx == nil {
			t.Error("ctx must not be nil")
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, agentID+":"+ev.GetEvent()+":"+strconv.FormatInt(ev.GetSeq(), 10))
	})

	mk := func(seq, ts int64, ev string) *opsv1.MetricsReport {
		return &opsv1.MetricsReport{SupervisorEvents: []*opsv1.SupervisorEvent{
			{Seq: seq, TsUnix: ts, Event: ev, Process: "gs", Message: "m"},
		}}
	}

	s.Add("agent-1", mk(1, 100, "detect_down"))
	s.Add("agent-1", mk(2, 200, "breaker_tripped"))
	// Retransmission: neither seq nor ts is newer; dropped without firing.
	s.Add("agent-1", mk(2, 200, "breaker_tripped"))
	// nil event is skipped.
	s.Add("agent-1", nil)
	// Agent restart resets the cursor: seq goes backwards but ts is newer → fires as a new event.
	s.Add("agent-1", mk(3, 150, "manual_start"))

	want := []string{
		"agent-1:breaker_tripped:2",
		"agent-1:detect_down:1",
		"agent-1:manual_start:3",
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("hook calls = %d (%v), want 3", len(got), got)
	}
	sorted := append([]string(nil), got...)
	sort.Strings(sorted)
	for i := range want {
		if sorted[i] != want[i] {
			t.Fatalf("hook events = %v, want %v", got, want)
		}
	}
}

func TestMetricsStoreSupervisorEventHookNilSafe(t *testing.T) {
	s := NewMetricsStoreWithConfig(MetricsStoreConfig{MaxMemoryEntries: 10, MaxTotalEntries: 100})
	report := &opsv1.MetricsReport{SupervisorEvents: []*opsv1.SupervisorEvent{
		{Seq: 1, TsUnix: 100, Event: "detect_down"},
	}}
	s.Add("agent-1", report) // no hook set: must not panic
}

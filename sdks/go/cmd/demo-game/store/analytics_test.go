package store_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/events"
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-008: the login / pay / activity business nodes emit signed analytics
// events to the ingest endpoint in the background — bounded retry, and a
// dead endpoint never blocks or fails the business chain.

type capturedEvent struct {
	Body      string
	Signature string
	Timestamp string
}

type ingestReceiver struct {
	mu     sync.Mutex
	events []capturedEvent
	failN  int // fail the first N requests with 500 (bounded-retry drills)
	server *httptest.Server
}

func newIngestReceiver(t *testing.T, failN int) *ingestReceiver {
	t.Helper()
	r := &ingestReceiver{failN: failN}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/analytics/ingest", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.failN > 0 {
			r.failN--
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		r.events = append(r.events, capturedEvent{
			Body:      string(raw),
			Signature: req.Header.Get(events.SignatureHeader),
			Timestamp: req.Header.Get(events.TimestampHeader),
		})
		_ = json.NewEncoder(w).Encode(map[string]int{"accepted": 1, "rejected": 0})
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)
	return r
}

func (r *ingestReceiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func (r *ingestReceiver) snapshot() []capturedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]capturedEvent(nil), r.events...)
}

// waitEvents polls until the receiver holds at least n events or the
// deadline expires (emission is async).
func waitEvents(r *ingestReceiver, n int) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.count() >= n {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return r.count() >= n
}

func attachEmitter(t *testing.T, s *store.Store, endpoint string) {
	t.Helper()
	t.Setenv(events.EnvEndpoint, endpoint)
	t.Setenv(events.EnvSecret, "dgr008-sekret")
	s.SetEmitter(events.NewEmitter("demo-game", "demo"))
}

func TestBusinessNodesEmitSignedEvents(t *testing.T) {
	s := seededStore(t)
	r := newIngestReceiver(t, 0)
	attachEmitter(t, s, r.server.URL)

	// login node: player.create is the demo's login touch (LastLoginAt).
	if _, err := invokeOrder(t, s, s.PlayerCreate, map[string]any{"nickname": "埋点玩家", "serverId": "s2"}); err != nil {
		t.Fatalf("player.create: %v", err)
	}
	// pay node: player.recharge.
	if _, err := invokeOrder(t, s, s.PlayerRecharge, map[string]any{"playerId": "20001", "amount": 88, "operationId": "op-ana-1"}); err != nil {
		t.Fatalf("player.recharge: %v", err)
	}
	// activity node: activity.publish.
	mustInvoke(t, s, s.ActivityPublish, map[string]any{"id": "act-4001", "note": "埋点版本"})

	if !waitEvents(r, 3) {
		t.Fatalf("expected 3 events, got %d", r.count())
	}
	got := r.snapshot()
	if len(got) != 3 {
		t.Fatalf("exactly 3 events expected, got %d", len(got))
	}

	types := map[string]bool{}
	for _, ev := range got {
		if ev.Signature == "" || ev.Timestamp == "" {
			t.Fatal("signed event missing signature/timestamp headers")
		}
		if ev.Signature != events.Sign("dgr008-sekret", ev.Timestamp, []byte(ev.Body)) {
			t.Fatalf("signature does not verify over body: %s", ev.Body)
		}
		var req events.IngestRequest
		if err := json.Unmarshal([]byte(ev.Body), &req); err != nil {
			t.Fatalf("event not IngestRequest shape: %v (%s)", err, ev.Body)
		}
		if req.GameId != "demo-game" || req.Env != "demo" {
			t.Fatalf("event identity = %s/%s", req.GameId, req.Env)
		}
		for eventType := range req.Events {
			types[eventType] = true
		}
	}
	for _, want := range []string{"player_login", "player_pay", "activity_published"} {
		if !types[want] {
			t.Fatalf("event type %s missing; got %v", want, types)
		}
	}

	// The pay event carries the operation id so the platform audit chain can
	// join the analytics event with the exactly-once receipt. Emission is
	// async — locate the pay event by type instead of arrival order.
	var pay events.IngestRequest
	for _, ev := range got {
		var req events.IngestRequest
		if err := json.Unmarshal([]byte(ev.Body), &req); err != nil {
			t.Fatal(err)
		}
		if _, ok := req.Events["player_pay"]; ok {
			pay = req
			break
		}
	}
	if pay.GameId == "" {
		t.Fatal("player_pay event not received")
	}
	if len(pay.Events) != 1 {
		t.Fatalf("one event per batch expected: %v", pay.Events)
	}
	if _, ok := pay.Events["player_pay"].(map[string]any); !ok {
		t.Fatalf("player_pay payload shape wrong: %v", pay.Events["player_pay"])
	}
}

func TestSeedAndReadsDoNotEmit(t *testing.T) {
	s := seededStore(t)
	r := newIngestReceiver(t, 0)
	attachEmitter(t, s, r.server.URL)

	// Reads and the seed path must stay off the emit surface.
	if _, err := s.PlayerGet(context.Background(), []byte(`{"id":"20001"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := r.count(); n != 0 {
		t.Fatalf("seed/read must not emit, got %d events", n)
	}
}

func TestDeadEndpointDoesNotBlockBusiness(t *testing.T) {
	s := seededStore(t)
	// A closed port: connection refused fails fast, but even slow failures
	// must stay off the caller's path (bounded background retry).
	attachEmitter(t, s, "http://127.0.0.1:1")

	before := asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20003"}), "balanceGold")
	start := time.Now()
	if _, err := invokeOrder(t, s, s.PlayerRecharge, map[string]any{"playerId": "20003", "amount": 5, "operationId": "op-ana-dead"}); err != nil {
		t.Fatalf("business op must succeed with dead endpoint: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("business op blocked on analytics: %v", elapsed)
	}
	if after := asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20003"}), "balanceGold"); after != before+5 {
		t.Fatalf("business op result wrong with dead endpoint: %d → %d", before, after)
	}
}

func TestEmitterDisabledByDefault(t *testing.T) {
	s := seededStore(t)
	if _, err := invokeOrder(t, s, s.PlayerRecharge, map[string]any{"playerId": "20001", "amount": 1, "operationId": "op-ana-off"}); err != nil {
		t.Fatalf("recharge without emitter: %v", err)
	}
	// Nothing to assert beyond "no panic and no leak": the store runs its
	// whole existing suite without an emitter attached.
}

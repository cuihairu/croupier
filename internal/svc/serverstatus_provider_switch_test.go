// Batch S4 switch verification: on the same gate wiring surface (installServerStatusGate),
// atlas <-> http <-> noop is a configuration-only switch. Each source hits a real httptest server, covering
// the three status outcomes and degradation: in maintenance = whole-chain silence / not in maintenance = deliver unannotated /
// source down = fail-open delivery tagged source_unknown.
package svc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	"github.com/cuihairu/croupier/internal/platform/serverstatus"
)

// switchConfig builds a switch config: identical except for the provider key and its providers.<key> section
// - proof of "same gate surface, configuration-only switch".
func switchConfig(t *testing.T, provider, baseURL string, tune func(*config.ServerStatusSourceConfig)) config.Config {
	t.Helper()
	key := provider
	if key == "" {
		key = serverstatus.ProviderAtlas // empty provider = default atlas (batch S4)
	}
	src := config.ServerStatusSourceConfig{BaseURL: baseURL}
	if tune != nil {
		tune(&src)
	}
	return config.Config{ServerStatus: config.ServerStatusConfig{
		Enabled:         true,
		Provider:        provider,
		CacheTtlSeconds: 60,
		Providers: map[string]config.ServerStatusSourceConfig{
			key: src,
		},
	}}
}

// dispatchExpect sends one agent-location event and asserts its delivery shape (wantSuppressed = whole-chain
// silence with zero deliveries; otherwise it must arrive with the expected metadata annotation).
func dispatchExpect(t *testing.T, cfg config.Config, wantSuppressed, wantSourceUnknown bool) {
	t.Helper()
	m := outlet.NewManager()
	ch := make(chan outlet.AlertEvent, 4)
	m.Register(&captureOutlet{out: ch})
	installServerStatusGate(cfg, m)

	m.Dispatch(agentEnvelope())
	if wantSuppressed {
		select {
		case ev := <-ch:
			t.Fatalf("suppressed event reached outlet: %+v", ev)
		case <-time.After(200 * time.Millisecond):
		}
		return
	}
	select {
	case ev := <-ch:
		if wantSourceUnknown && ev.Metadata[outlet.MetaSourceUnknown] != "true" {
			t.Fatalf("Metadata[source_unknown] = %q, want true: %v", ev.Metadata[outlet.MetaSourceUnknown], ev.Metadata)
		}
		if !wantSourceUnknown && len(ev.Metadata) != 0 {
			t.Fatalf("clean delivery must not be annotated: %v", ev.Metadata)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event must reach the outlet")
	}
}

// Default source = atlas (provider field left empty); the atlas default needs no field configuration (only
// baseUrl): /v1/discovery/servers/{id} path parameter + status enum check -
// in maintenance -> whole-chain silence.
func TestProviderSwitchDefaultAtlasSuppresses(t *testing.T) {
	var hits atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		id := strings.TrimPrefix(r.URL.Path, "/v1/discovery/servers/")
		_, _ = w.Write([]byte(`{"id":"` + id + `","status":"maintenance"}`))
	}))
	defer ts.Close()

	dispatchExpect(t, switchConfig(t, "", ts.URL, nil), true, false)
	if got := hits.Load(); got != 1 {
		t.Fatalf("atlas source hits = %d, want 1", got)
	}
}

// Same default source, status = online (not in maintenance) -> deliver unannotated.
func TestProviderSwitchDefaultAtlasRunningDelivers(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/v1/discovery/servers/")
		_, _ = w.Write([]byte(`{"id":"` + id + `","status":"online"}`))
	}))
	defer ts.Close()

	dispatchExpect(t, switchConfig(t, "", ts.URL, nil), false, false)
}

// Switch to the http source (change only the provider key + providers.http section): a simple status JSON
// (custom field name + fieldMapping + boolean maintenance flag) -> in maintenance -> whole-chain silence.
func TestProviderSwitchHTTPSuppresses(t *testing.T) {
	// Written by the handler goroutine, read by the test goroutine: atomics remove the data race
	// (three consecutive full -race failures were caused by this test).
	var gotMatch atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status.json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotMatch.Store(r.URL.Query().Get("agentId"))
		_, _ = w.Write([]byte(`{"frozen": true}`))
	}))
	defer ts.Close()

	cfg := switchConfig(t, "http", ts.URL, func(s *config.ServerStatusSourceConfig) {
		s.StatusPath = "/status.json"
		s.FieldMapping = map[string]string{"inMaintenance": "frozen"}
	})
	dispatchExpect(t, cfg, true, false)
	if v, _ := gotMatch.Load().(string); v != "agent-1" {
		t.Fatalf("http source match param = %q, want agent-1", v)
	}
}

// Degradation check (http source down: connection refused) -> fail-open delivery + source_unknown.
func TestProviderSwitchHTTPDownDeliversUnknown(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	base := ts.URL
	ts.Close() // source down: no listener on the port

	cfg := switchConfig(t, "http", base, func(s *config.ServerStatusSourceConfig) {
		s.TimeoutMs = 1500
	})
	dispatchExpect(t, cfg, false, true)
}

// Switch to noop (only the provider key changes, no status source needed): never reports maintenance -> deliver unannotated.
func TestProviderSwitchNoopDelivers(t *testing.T) {
	dispatchExpect(t, switchConfig(t, "noop", "", nil), false, false)
}

// Default atlas but baseUrl never configured: wiring bypasses the gate (fail-open only covers
// "source went down", not "never configured") - deliver unannotated, same as enabled=false.
func TestProviderSwitchDefaultAtlasNoBaseURLBypasses(t *testing.T) {
	cfg := config.Config{ServerStatus: config.ServerStatusConfig{Enabled: true}}
	dispatchExpect(t, cfg, false, false)
}

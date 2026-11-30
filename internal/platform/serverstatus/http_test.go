package serverstatus

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"

	"testing"
	"time"
)

// Registry: the http factory is built in; its product's Name is the registry key.
func TestHTTPProvider_Registered(t *testing.T) {
	factory := Lookup(ProviderHTTP)
	if factory == nil {
		t.Fatal("http factory not registered")
	}
	if got := factory(Options{BaseURL: "http://x"}).Name(); got != ProviderHTTP {
		t.Fatalf("name = %q, want %q", got, ProviderHTTP)
	}
}

// Zero-config semantics: StatusPath empty = baseUrl is the endpoint (located
// via query parameters); Fields empty = read contract key names directly, bool
// inMaintenance taken as-is — a "simple service that can return a status JSON"
// works with zero mapping configuration.
func TestHTTPProvider_ZeroConfigContractKeys(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.URL.Query().Get("agentId") != "agent-7" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"inMaintenance": true, "healthy": true}`))
	}))
	defer srv.Close()

	p := NewHTTPProvider(Options{BaseURL: srv.URL, Token: "tok-1"})
	st, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "agent-7"})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if !st.InMaintenance || !st.Healthy || st.Source != ProviderHTTP {
		t.Fatalf("status = %+v", st)
	}
	if gotAuth != "Bearer tok-1" {
		t.Fatalf("auth header = %q", gotAuth)
	}
}

// A single-object response without the match key field is accepted wholesale
// (URL is the identity: a single-server status endpoint need not echo its own
// id); carrying it with a non-matching value → no mapping. Array responses get
// no such exemption.
func TestHTTPProvider_SingleObjectMatching(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"frozen": true}`))
	}))
	defer srv.Close()
	p := NewHTTPProvider(Options{
		BaseURL: srv.URL,
		Atlas:   AtlasOptions{Fields: map[string]string{"inMaintenance": "frozen"}},
	})
	st, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "agent-7"})
	if err != nil || !st.InMaintenance {
		t.Fatalf("url-as-identity: st = %+v err = %v", st, err)
	}

	mismatch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"agentId":"other","frozen": false}`))
	}))
	defer mismatch.Close()
	p2 := NewHTTPProvider(Options{BaseURL: mismatch.URL})
	if _, err := p2.GetServerStatus(context.Background(), ServerRef{AgentID: "agent-7"}); !errors.Is(err, ErrNoMapping) {
		t.Fatalf("mismatch err = %v, want ErrNoMapping", err)
	}
}

// Array responses are filtered by the match field and the first entry is taken (same semantics as atlas).
func TestHTTPProvider_ArrayFilteredByMatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"agentId":"other","inMaintenance":true},{"agentId":"agent-7","inMaintenance":false}]`))
	}))
	defer srv.Close()
	p := NewHTTPProvider(Options{BaseURL: srv.URL})
	st, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "agent-7"})
	if err != nil || st.InMaintenance || st.Source != ProviderHTTP {
		t.Fatalf("st = %+v err = %v", st, err)
	}
}

// String booleans default to matching "true": literal boolean strings are
// common in simple sources; enum-style services switch semantics via the
// inMaintenanceStatus config.
func TestHTTPProvider_StringStatusForms(t *testing.T) {
	mk := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
	}
	// default "true" string equality
	srv := mk(`{"inMaintenance":"true"}`)
	defer srv.Close()
	p := NewHTTPProvider(Options{BaseURL: srv.URL})
	st, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "a"})
	if err != nil || !st.InMaintenance {
		t.Fatalf(`literal "true": st = %+v err = %v`, st, err)
	}
	// a string other than "true" means not in maintenance
	srv2 := mk(`{"inMaintenance":"draining"}`)
	defer srv2.Close()
	p2 := NewHTTPProvider(Options{BaseURL: srv2.URL})
	if st, err := p2.GetServerStatus(context.Background(), ServerRef{AgentID: "a"}); err != nil || st.InMaintenance {
		t.Fatalf("non-matching enum: st = %+v err = %v", st, err)
	}
	// enum semantics are configurable
	srv3 := mk(`{"inMaintenance":"draining"}`)
	defer srv3.Close()
	p3 := NewHTTPProvider(Options{
		BaseURL: srv3.URL,
		Atlas:   AtlasOptions{InMaintenanceStatus: "draining"},
	})
	if st, err := p3.GetServerStatus(context.Background(), ServerRef{AgentID: "a"}); err != nil || !st.InMaintenance {
		t.Fatalf("configured enum: st = %+v err = %v", st, err)
	}
}

// Subpath and field mapping: statusPath is appended to baseUrl, and all three window field mappings are accepted as given.
func TestHTTPProvider_StatusPathAndWindow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"state":"maintenance","ok":false,"from":"2026-10-12T00:00:00Z","to":"2026-10-13T00:00:00Z","why":"发版"}`))
	}))
	defer srv.Close()
	p := NewHTTPProvider(Options{
		BaseURL: srv.URL,
		Atlas: AtlasOptions{
			StatusPath:          "/api/status",
			InMaintenanceStatus: "maintenance",
			Fields: map[string]string{
				"inMaintenance": "state",
				"healthy":       "ok",
				"windowStart":   "from",
				"windowEnd":     "to",
				"windowNote":    "why",
			},
		},
	})
	st, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "a"})
	if err != nil || !st.InMaintenance || st.Healthy {
		t.Fatalf("st = %+v err = %v", st, err)
	}
	if st.Window == nil || st.Window.Note != "发版" || st.Window.Start.IsZero() || st.Window.End.IsZero() {
		t.Fatalf("window = %+v", st.Window)
	}
}

// statusPath containing an {id} placeholder = path-parameter semantics (same engine as atlas).
func TestHTTPProvider_PathPlaceholder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/servers/agent-7" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"inMaintenance": true}`))
	}))
	defer srv.Close()
	p := NewHTTPProvider(Options{
		BaseURL: srv.URL,
		Atlas:   AtlasOptions{StatusPath: "/servers/{id}"},
	})
	st, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "agent-7"})
	if err != nil || !st.InMaintenance {
		t.Fatalf("st = %+v err = %v", st, err)
	}
}

// When baseUrl already carries a fixed query, locator parameters continue with & (common shape for simple sources).
func TestHTTPProvider_BaseURLWithQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("slot") != "1" || r.URL.Query().Get("agentId") != "agent-7" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"inMaintenance": false}`))
	}))
	defer srv.Close()
	p := NewHTTPProvider(Options{BaseURL: srv.URL + "/status?slot=1"})
	if _, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "agent-7"}); err != nil {
		t.Fatalf("query continuation: %v", err)
	}
}

// Fail-open semantics (same as atlas): unconfigured baseURL / HTTP 500 /
// timeout / bad JSON → ErrProviderUnavailable; ref without locator keys →
// ErrNoMapping.
func TestHTTPProvider_FailsOpen(t *testing.T) {
	p := NewHTTPProvider(Options{})
	if _, err := p.GetServerStatus(context.Background(), ServerRef{AgentID: "a"}); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("unconfigured err = %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	p2 := NewHTTPProvider(Options{BaseURL: srv.URL})
	if _, err := p2.GetServerStatus(context.Background(), ServerRef{AgentID: "a"}); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("http500 err = %v", err)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer slow.Close()
	p3 := NewHTTPProvider(Options{BaseURL: slow.URL, Timeout: 10 * time.Millisecond})
	if _, err := p3.GetServerStatus(context.Background(), ServerRef{AgentID: "a"}); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("timeout err = %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer bad.Close()
	p4 := NewHTTPProvider(Options{BaseURL: bad.URL})
	if _, err := p4.GetServerStatus(context.Background(), ServerRef{AgentID: "a"}); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("bad json err = %v", err)
	}
	p5 := NewHTTPProvider(Options{BaseURL: srv.URL})
	if _, err := p5.GetServerStatus(context.Background(), ServerRef{}); !errors.Is(err, ErrNoMapping) {
		t.Fatalf("empty ref err = %v", err)
	}
}

// ListServers: both an array and a {servers|items}-wrapped payload work; a
// single-server status object decoding to an empty list is not an error (the
// interface allows an empty list).
func TestHTTPProvider_ListServers(t *testing.T) {
	array := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"agentId":"a1","host":"h1","healthy":true,"inMaintenance":false}]`))
	}))
	defer array.Close()
	p := NewHTTPProvider(Options{BaseURL: array.URL})
	rows, err := p.ListServers(context.Background())
	if err != nil || len(rows) != 1 || rows[0].AgentID != "a1" || rows[0].Host != "h1" || !rows[0].Healthy {
		t.Fatalf("array rows = %+v err = %v", rows, err)
	}

	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"agentId":"a2","inMaintenance":true}]}`))
	}))
	defer wrapped.Close()
	p2 := NewHTTPProvider(Options{BaseURL: wrapped.URL})
	rows2, err := p2.ListServers(context.Background())
	if err != nil || len(rows2) != 1 || !rows2[0].InMaintenance {
		t.Fatalf("wrapped rows = %+v err = %v", rows2, err)
	}

	single := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"inMaintenance": false}`))
	}))
	defer single.Close()
	p3 := NewHTTPProvider(Options{BaseURL: single.URL})
	rows3, err := p3.ListServers(context.Background())
	if err != nil || len(rows3) != 0 {
		t.Fatalf("single-object rows = %+v err = %v", rows3, err)
	}
}

// Gate full chain (http source stub): the three-branch verdicts follow the same
// semantics as atlas. Each branch uses its own agentId to avoid the same-ref
// TTL cache (cache hits never re-query the source).
func TestGate_WithHTTPStub(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("agentId") {
		case "free":
			_, _ = w.Write([]byte(`{"inMaintenance": false}`))
		case "maintained":
			_, _ = w.Write([]byte(`{"inMaintenance": true}`))
		default:
			_, _ = w.Write([]byte(`[{"agentId":"someone-else","inMaintenance":true}]`))
		}
	}))
	defer srv.Close()
	g := NewGate(NewHTTPProvider(Options{BaseURL: srv.URL}), NewCache(0), nil)
	ctx := context.Background()

	if v := g.Evaluate(ctx, ServerRef{AgentID: "free"}); v.Suppressed || v.SourceUnknown || v.Source != ProviderHTTP {
		t.Fatalf("running verdict = %+v", v)
	}
	if v := g.Evaluate(ctx, ServerRef{AgentID: "maintained"}); !v.Suppressed || v.Source != ProviderHTTP {
		t.Fatalf("maintenance verdict = %+v", v)
	}
	if v := g.Evaluate(ctx, ServerRef{AgentID: "ghost"}); v.Suppressed || !v.SourceUnknown {
		t.Fatalf("no-row verdict = %+v", v)
	}
}

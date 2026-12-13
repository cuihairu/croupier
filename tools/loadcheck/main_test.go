package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPercentile_NearestRank(t *testing.T) {
	vals := make([]time.Duration, 100)
	for i := range vals {
		vals[i] = time.Duration(i+1) * time.Millisecond
	}
	if got := percentile(vals, 50); got != 50*time.Millisecond {
		t.Fatalf("p50 = %v, want 50ms", got)
	}
	if got := percentile(vals, 95); got != 95*time.Millisecond {
		t.Fatalf("p95 = %v, want 95ms", got)
	}
	if got := percentile(vals, 99); got != 99*time.Millisecond {
		t.Fatalf("p99 = %v, want 99ms", got)
	}
	if got := percentile(vals[:1], 95); got != time.Millisecond {
		t.Fatalf("p95 single sample = %v, want 1ms", got)
	}
	if got := percentile(nil, 95); got != 0 {
		t.Fatalf("p95 empty = %v, want 0", got)
	}
}

func newFakeServer(t *testing.T, latency time.Duration, failPath string) *httptest.Server {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			var creds map[string]string
			_ = json.NewDecoder(r.Body).Decode(&creds)
			if creds["password"] != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "test-token"})
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		hits.Add(1)
		if r.URL.Path == failPath {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		time.Sleep(latency)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[],"total":0}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRun_AdvisoryVsEnforcedP95(t *testing.T) {
	srv := newFakeServer(t, 15*time.Millisecond, "")
	eps := []Endpoint{{Name: "slow", Method: http.MethodGet, Path: "/api/v1/functions", Auth: true}}

	// Advisory mode: no -max-p95 set -> slow endpoint still passes.
	var out bytes.Buffer
	rep, err := run(context.Background(), Config{
		BaseURL: srv.URL, Username: "admin", Password: "secret",
		Concurrency: 4, Requests: 16, Endpoints: eps,
	}, &out)
	if err != nil {
		t.Fatalf("advisory run failed: %v", err)
	}
	if !rep.Advisory || len(rep.Stats) != 1 || rep.Stats[0].P95MS < 15 {
		t.Fatalf("unexpected advisory report: %+v", rep)
	}

	// Enforced mode: 1ms gate must fail against a 15ms endpoint.
	_, err = run(context.Background(), Config{
		BaseURL: srv.URL, Username: "admin", Password: "secret",
		Concurrency: 4, Requests: 16, MaxP95: time.Millisecond, Endpoints: eps,
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "p95") {
		t.Fatalf("expected p95 gate failure, got %v", err)
	}
}

func TestRun_ErrorsAlwaysFail(t *testing.T) {
	srv := newFakeServer(t, 0, "/api/v1/broken")
	var out bytes.Buffer
	_, err := run(context.Background(), Config{
		BaseURL: srv.URL, Username: "admin", Password: "secret",
		Concurrency: 2, Requests: 6,
		Endpoints: []Endpoint{{Name: "broken", Method: http.MethodGet, Path: "/api/v1/broken", Auth: true}},
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "error rate") {
		t.Fatalf("expected error-rate failure even in advisory mode, got %v", err)
	}
}

func TestRun_LoginFailureAndScopeHeaders(t *testing.T) {
	srv := newFakeServer(t, 0, "")
	var out bytes.Buffer
	if _, err := run(context.Background(), Config{
		BaseURL: srv.URL, Username: "admin", Password: "wrong",
		Concurrency: 1, Requests: 1, Endpoints: defaultEndpoints()[:1],
	}, &out); err == nil {
		t.Fatal("expected login failure")
	}

	var gotGame, gotEnv string
	scopeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotGame = r.Header.Get("X-Game-ID")
		gotEnv = r.Header.Get("X-Env")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer scopeSrv.Close()
	if _, err := run(context.Background(), Config{
		BaseURL: scopeSrv.URL, Token: "direct-token", GameID: "g1", Env: "prod",
		Concurrency: 1, Requests: 2,
		Endpoints: []Endpoint{{Name: "scoped", Method: http.MethodGet, Path: "/x", Auth: true}},
	}, &out); err != nil {
		t.Fatalf("token run failed: %v", err)
	}
	if gotGame != "g1" || gotEnv != "prod" {
		t.Fatalf("scope headers = %q/%q, want g1/prod", gotGame, gotEnv)
	}
}

func TestWriteBenchstat_Format(t *testing.T) {
	var buf bytes.Buffer
	writeBenchstat(&buf, Report{
		Concurrency: 8,
		Stats:       []Stats{{Endpoint: "healthz", Count: 100, MeanMS: 1.5}},
	})
	want := "BenchmarkLoadCheck/healthz-8\t100\t1500000 ns/op"
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("benchstat output %q missing %q", buf.String(), want)
	}
}

func TestEndpointFlags_Set(t *testing.T) {
	var eps endpointFlags
	if err := eps.Set(`recharge=POST /api/v1/functions/player.recharge/invoke {"params":{"playerId":"1","amount":1}}`); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if len(eps) != 1 || eps[0].Method != http.MethodPost || !strings.Contains(eps[0].Body, "playerId") {
		t.Fatalf("unexpected parsed endpoint: %+v", eps)
	}
	if err := eps.Set("bad-no-equals"); err == nil {
		t.Fatal("expected error for malformed endpoint spec")
	}
	_ = fmt.Sprint(eps.String())
}

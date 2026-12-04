//go:build !no_go_plugin

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/synthetics/pluginhost"
)

// newMockDemoGM stands in for the demo stack's authenticated operator
// surface: login accepts exactly one credential pair, the verify path
// requires the Bearer token a good login returned.
func newMockDemoGM(t *testing.T, user, pass string, loginStatus *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login" && r.Method == http.MethodPost:
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if loginStatus != nil {
				loginStatus.Add(1)
			}
			if body.Username == user && body.Password == pass {
				_, _ = w.Write([]byte(`{"token":"mock-token-abcdef","user":{"username":"` + user + `","roles":["admin"]}}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/v1/games" && r.Method == http.MethodGet:
			if r.Header.Get("Authorization") != "Bearer mock-token-abcdef" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":1,"name":"demo-game"}],"total":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDemoGMProbe_OkPathMasksCredentials(t *testing.T) {
	var logins atomic.Int32
	srv := newMockDemoGM(t, "demo-admin", "demo-pass-1", &logins)
	out, err := (&demoGMProbe{}).Check(t.Context(), pluginhost.CheckInput{
		Target:      "demo",
		Timeout:     5 * time.Second,
		PayloadJSON: `{"url":"` + srv.URL + `"}`,
		Credentials: map[string]string{"DEMO_GM_USERNAME": "demo-admin", "DEMO_GM_PASSWORD": "demo-pass-1"},
	})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !out.OK || out.Status != 200 {
		t.Fatalf("ok=%v status=%d error=%q", out.OK, out.Status, out.Error)
	}
	for _, want := range []string{"login ok verified /api/v1/games", "token="} {
		if !strings.Contains(out.Detail, want) {
			t.Fatalf("detail %q missing %q", out.Detail, want)
		}
	}
	// Credential boundary: neither the password nor the token body may
	// appear in detail or error, in either direction.
	if strings.Contains(out.Detail, "demo-pass-1") || strings.Contains(out.Detail, "mock-token-abcdef") {
		t.Fatalf("detail leaked a secret: %q", out.Detail)
	}
	if logins.Load() != 1 {
		t.Fatalf("expected exactly one login, got %d", logins.Load())
	}
}

func TestDemoGMProbe_WrongPasswordIsBusinessFailure(t *testing.T) {
	srv := newMockDemoGM(t, "demo-admin", "demo-pass-1", nil)
	out, err := (&demoGMProbe{}).Check(t.Context(), pluginhost.CheckInput{
		Target:      "demo",
		Timeout:     5 * time.Second,
		PayloadJSON: `{"url":"` + srv.URL + `"}`,
		Credentials: map[string]string{"DEMO_GM_USERNAME": "demo-admin", "DEMO_GM_PASSWORD": "entirely-wrong"},
	})
	if err != nil {
		t.Fatalf("wrong password must stay a business failure, got degradation %v", err)
	}
	if out.OK {
		t.Fatal("wrong password must not pass")
	}
	if !strings.Contains(out.Error, "login status=401") {
		t.Fatalf("error %q missing login status", out.Error)
	}
	if strings.Contains(out.Error, "entirely-wrong") || strings.Contains(out.Detail, "entirely-wrong") {
		t.Fatalf("failure output leaked the password: error=%q detail=%q", out.Error, out.Detail)
	}
}

func TestDemoGMProbe_VerifyFailureReported(t *testing.T) {
	srv := newMockDemoGM(t, "demo-admin", "demo-pass-1", nil)
	out, err := (&demoGMProbe{}).Check(t.Context(), pluginhost.CheckInput{
		Target:      "demo",
		Timeout:     5 * time.Second,
		PayloadJSON: `{"url":"` + srv.URL + `","verifyPath":"/api/v1/missing"}`,
		Credentials: map[string]string{"DEMO_GM_USERNAME": "demo-admin", "DEMO_GM_PASSWORD": "demo-pass-1"},
	})
	if err != nil {
		t.Fatalf("verify failure must stay a business failure, got %v", err)
	}
	if out.OK || !strings.Contains(out.Error, "verify status=404") {
		t.Fatalf("verify failure misreported: ok=%v error=%q", out.OK, out.Error)
	}
}

func TestDemoGMProbe_ConfigurationErrors(t *testing.T) {
	cases := []struct {
		name        string
		payload     string
		credentials map[string]string
		want        string
	}{
		{"missing url", `{"verifyPath":"/x"}`, map[string]string{"DEMO_GM_USERNAME": "u", "DEMO_GM_PASSWORD": "p"}, "configuration"},
		{"bad url", `{"url":"not-a-url"}`, map[string]string{"DEMO_GM_USERNAME": "u", "DEMO_GM_PASSWORD": "p"}, "configuration"},
		{"bad scheme", `{"url":"ftp://host"}`, map[string]string{"DEMO_GM_USERNAME": "u", "DEMO_GM_PASSWORD": "p"}, "configuration"},
		{"bad verify path", `{"url":"http://host","verifyPath":"games"}`, map[string]string{"DEMO_GM_USERNAME": "u", "DEMO_GM_PASSWORD": "p"}, "configuration"},
		{"missing credentials", `{"url":"http://host"}`, map[string]string{}, "configuration"},
		{"bad payload", `not-json`, map[string]string{"DEMO_GM_USERNAME": "u", "DEMO_GM_PASSWORD": "p"}, "configuration"},
	}
	for _, tc := range cases {
		out, err := (&demoGMProbe{}).Check(t.Context(), pluginhost.CheckInput{
			Target: "demo", Timeout: 5 * time.Second,
			PayloadJSON: tc.payload, Credentials: tc.credentials,
		})
		if err != nil {
			t.Fatalf("%s: configuration error must stay a business failure, got %v", tc.name, err)
		}
		if out.OK || !strings.Contains(out.Error, tc.want) {
			t.Fatalf("%s: ok=%v error=%q", tc.name, out.OK, out.Error)
		}
	}
}

func TestDemoGMProbe_Describe(t *testing.T) {
	name, version, err := (&demoGMProbe{}).Describe(t.Context())
	if err != nil || name != "probe-demo-gm" || version == "" {
		t.Fatalf("describe: %q %q %v", name, version, err)
	}
}

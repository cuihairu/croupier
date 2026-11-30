package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/security/jwtutil"
)

func TestExtensionSyncPullerPullOnce(t *testing.T) {
	rt := NewExtensionRuntime()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if r.URL.Path != "/api/v1/agents/agent-1/extensions" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{
			"code":200,
			"message":"success",
			"payload":{
				"agent_id":"agent-1",
				"generated_at":200,
				"version":"v200",
				"installations":[
					{"installationId":12,"extensionId":"official.analytics","configJson":"{}"}
				]
			}
		}`))
	}))
	defer srv.Close()

	p := NewExtensionSyncPuller(srv.URL, "agent-1", "", 0, rt)
	if err := p.PullOnce(context.Background()); err != nil {
		t.Fatalf("pull once failed: %v", err)
	}
	snap := rt.Snapshot()
	if len(snap.Installations) != 1 || snap.Installations[0].InstallationID != 12 {
		t.Fatalf("unexpected runtime snapshot: %+v", snap.Installations)
	}
}

// TestExtensionSyncPuller_MachineTokenHeader verifies ARCH-021: a puller configured with a machine-identity
// token carries the dedicated X-Croupier-Agent-Token header in requests, and without configuration it sends
// none (the server still rejects with 401, but the puller must not silently pass through with no credentials).
func TestExtensionSyncPuller_MachineTokenHeader(t *testing.T) {
	const token = "machine-token-abc"
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get(jwtutil.MachineTokenHeader)
		// The server rejects (no valid secret); recording the header is all that matters here.
		http.Error(w, `{"error":"machine_token_invalid","message":"bad"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()

	rt := NewExtensionRuntime()

	// With token: the header must be present and equal the configured value.
	withToken := NewExtensionSyncPuller(srv.URL, "agent-1", token, 0, rt)
	_ = withToken.PullOnce(context.Background())
	if gotHeader != token {
		t.Fatalf("expected header %q, got %q", token, gotHeader)
	}

	// Without token: the header must be empty.
	gotHeader = "sentinel"
	noToken := NewExtensionSyncPuller(srv.URL, "agent-1", "", 0, rt)
	_ = noToken.PullOnce(context.Background())
	if gotHeader != "" {
		t.Fatalf("expected empty header, got %q", gotHeader)
	}
}

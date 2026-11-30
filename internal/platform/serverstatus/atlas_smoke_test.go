// Local atlas smoke test (atlas alignment acceptance: design §4 "real API alignment + env-gated smoke"):
// start a real atlas (memory store), set CROUPIER_ATLAS_SMOKE_BASE_URL, and run to verify the full chain of
// AtlasProvider path-parameter lookup / status enum evaluation / inventory parsing against the real
// discovery API. Without the env var the test always skips (CI and regular unit tests do not depend on an
// atlas process). Asserted values are compared field by field against the raw discovery response (no
// assumptions about current operational state).
//
// The test can provision its own target server (recommended): also set
// CROUPIER_ATLAS_SMOKE_REGISTRY_BASE_URL to point at the registry service; the test first registers and
// heartbeats (idempotent; re-registering can bring an offline old server back into rotation — on the atlas
// side an offline API source server cannot be restored by heartbeats alone). Without it, an existing server
// from the inventory is used (it must be visible to discovery).
//
// Local rerun (all atlas memory store defaults suffice; no postgres/redis needed):
//
//	cd ~/workspaces/atlas && go build -o /tmp/atlasd ./cmd/atlas
//	ATLAS_HTTP_ADDR=:18091 ATLAS_REGISTRY_ADDR=:18092 ATLAS_ADMIN_ADDR=:18093 \
//	  ATLAS_GRPC_ADDR=:18094 ATLAS_STORE=memory /tmp/atlasd &
//	CROUPIER_ATLAS_SMOKE_BASE_URL=http://127.0.0.1:18091 \
//	  CROUPIER_ATLAS_SMOKE_REGISTRY_BASE_URL=http://127.0.0.1:18092 \
//	  go test ./internal/platform/serverstatus/ -run TestAtlasSmoke -v
//	# Optional: switch to maintenance state for the smoke test
//	curl -s -X POST http://127.0.0.1:18093/v1/admin/servers/srv-smoke/maintenance -d '{}'
//	# Run the same test again; the adapter verdict must follow discovery to maintenance.
package serverstatus

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestAtlasSmoke(t *testing.T) {
	base := os.Getenv("CROUPIER_ATLAS_SMOKE_BASE_URL")
	if base == "" {
		t.Skip("CROUPIER_ATLAS_SMOKE_BASE_URL not set; local atlas smoke skipped")
	}
	serverID := os.Getenv("CROUPIER_ATLAS_SMOKE_SERVER_ID")
	if serverID == "" {
		serverID = "srv-smoke"
	}
	if registry := os.Getenv("CROUPIER_ATLAS_SMOKE_REGISTRY_BASE_URL"); registry != "" {
		setupSmokeServer(t, registry, serverID)
	}

	p := NewAtlasProvider(Options{
		BaseURL: base,
		Token:   os.Getenv("CROUPIER_ATLAS_SMOKE_TOKEN"),
		Timeout: 3 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Inventory: discovery /servers wraps {"servers":[...]} and must include the target server.
	rows, err := p.ListServers(ctx)
	if err != nil {
		t.Fatalf("ListServers: %v", err)
	}
	found := false
	for _, r := range rows {
		if r.AgentID == serverID {
			found = true
		}
	}
	if !found {
		t.Fatalf("ListServers = %+v, want server %q (offline/starting servers are hidden; set CROUPIER_ATLAS_SMOKE_REGISTRY_BASE_URL for self-contained setup)", rows, serverID)
	}

	// Single server: the adapter verdict must match the raw discovery status enum.
	raw := map[string]interface{}{}
	resp, err := http.Get(base + "/v1/discovery/servers/" + serverID)
	if err != nil {
		t.Fatalf("raw discovery: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw discovery http %d: %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("raw discovery decode: %v", err)
	}
	status, _ := raw["status"].(string)

	st, err := p.GetServerStatus(ctx, ServerRef{AgentID: serverID})
	if err != nil {
		t.Fatalf("GetServerStatus: %v", err)
	}
	if st.Source != ProviderAtlas {
		t.Fatalf("source = %q, want atlas", st.Source)
	}
	if want := status == "maintenance"; st.InMaintenance != want {
		t.Fatalf("InMaintenance = %v, want %v (discovery status = %q)", st.InMaintenance, want, status)
	}
}

// setupSmokeServer idempotently provisions the smoke target: register (starting) followed immediately by
// heartbeat (the first valid heartbeat promotes to online; it must happen within the aging window, or the
// server becomes suspect).
func setupSmokeServer(t *testing.T, registry, serverID string) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second}
	post := func(path string, body map[string]interface{}) {
		raw, _ := json.Marshal(body)
		resp, err := client.Post(registry+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("smoke setup %s: %v", path, err)
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			t.Fatalf("smoke setup %s: http %d: %s", path, resp.StatusCode, data)
		}
	}
	post("/v1/registry/servers/register", map[string]interface{}{
		"server_id": serverID,
		"name":      "smoke",
		"type":      "gameserver",
		"region":    "local",
		"endpoint":  map[string]interface{}{"host": "127.0.0.1", "port": 7000},
	})
	post("/v1/registry/servers/"+serverID+"/heartbeat", map[string]interface{}{
		"status": "online",
	})
}

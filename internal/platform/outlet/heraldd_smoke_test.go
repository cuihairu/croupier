// heraldd local smoke (herald profile §7 acceptance gate: "run heraldd smoke
// locally, CI does not depend on external networks"): start a real heraldd,
// then run with CROUPIER_HERALD_SMOKE_ADDR=<addr> set. Verifies the full
// HeraldOutlet chain against a real herald: category registration, acceptance,
// and dedup folding. Skipped whenever the env var is unset (CI and regular
// unit tests do not depend on a herald process).
//
// Local re-run (herald-side configuration per /tmp/herald-smoke.yaml: log
// provider + groups seeding + delivery.category_urgency seeding (the default
// normal goes to the Inbox surface, not enough IM intensity to pass the log
// channel) + dedup.enabled (off by default = gate pass-through, no folding)):
//
//	cd ~/workspaces/herald && go build -o /tmp/heraldd ./cmd/heraldd
//	heraldd serve --config /tmp/herald-smoke.yaml &
//	CROUPIER_HERALD_SMOKE_ADDR=http://127.0.0.1:18090 \
//	  go test ./internal/platform/outlet/ -run TestHeralddSmoke -v
package outlet

import (
	"context"
	"os"
	"testing"
	"time"

	heraldsdk "github.com/cuihairu/herald/apps-sdk/go"
)

func TestHeralddSmoke(t *testing.T) {
	addr := os.Getenv("CROUPIER_HERALD_SMOKE_ADDR")
	if addr == "" {
		t.Skip("CROUPIER_HERALD_SMOKE_ADDR not set; local heraldd smoke skipped")
	}
	const token = "smoke-trigger-token"

	// Category registration (one-shot, herald-side recipe — the smoke injects
	// directly via the config face).
	admin := heraldsdk.New(addr, "croupier", token)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := admin.RegisterCategory(ctx, HeraldCategoryAgentAlerts, "urgent"); err != nil {
		t.Fatalf("RegisterCategory(agent-alerts): %v", err)
	}
	if err := admin.RegisterCategory(ctx, HeraldCategoryAvailability, "urgent"); err != nil {
		t.Fatalf("RegisterCategory(availability): %v", err)
	}

	o := NewHeraldOutlet(addr, "croupier", token, "group:gm-ops")
	ev := sampleEvent()
	if _, err := o.Deliver(ctx, ev); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	// Re-dispatch with the same EventID+DedupKey: dedup folds it (herald-side
	// idempotency; accepted deliveries are not re-sent).
	out, err := admin.Dispatch(ctx, heraldsdk.DispatchRequest{
		Category:  categoryForKind(ev.Kind),
		Urgency:   urgencyForSeverity(ev.Severity),
		Audiences: []string{HeraldDefaultTarget},
		EventID:   ev.EventID,
		DedupKey:  ev.DedupKey,
		Title:     ev.Title,
		Body:      ev.Body,
	})
	if err != nil {
		t.Fatalf("re-Dispatch: %v", err)
	}
	if !out.Suppressed {
		t.Fatalf("same EventID re-dispatch must be suppressed (dedup fold), got %+v", out)
	}
}

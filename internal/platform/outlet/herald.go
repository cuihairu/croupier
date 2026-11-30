// herald outlet: the first built-in implementation of the Outlet interface.
// croupier acts as the integrator that keeps event semantics in its own
// vocabulary, delivering through the herald apps-sdk/go trigger Client (no
// in-house REST wrapper); the courier-style wiring — croupier configures no
// channels and no recipients, Audiences is always the configured default
// audience ref (resolved on the herald side, see the herald integration
// profile §3/§4). herald Errors (rejections: credentials/contract, retrying
// is pointless) and Transport errors (network layer, retryable) are
// classified separately.
package outlet

import (
	"context"
	"strings"

	heraldsdk "github.com/cuihairu/herald/apps-sdk/go"
)

// Herald categories (herald profile §2 category table; categories must be
// registered on the herald side, with courier-style seeding through the
// herald config file, not on the croupier side).
const (
	HeraldCategoryAgentAlerts  = "agent-alerts" // capture/devops/supervisor alerts
	HeraldCategoryAvailability = "availability" // healthprobe windows
)

// HeraldDefaultTarget is the fixed v1 default audience ref (profile §3: v1
// does not name audiences per event; category-based default routing applies
// — the herald dispatch face requires at least one audience ref, so this
// config is mandatory; herald resolves the ref to a group/on-call roster).
const HeraldDefaultTarget = "group:gm-ops"

// Built-in defaults for optional config fields (applied when the
// configs/server.yaml `herald:` section is left empty; tokenEnv defaults to
// HERALD_TRIGGER_TOKEN — the credential comes from an environment variable
// reference, never written into the config file).
const (
	HeraldDefaultApp      = "croupier"
	HeraldDefaultTokenEnv = "HERALD_TRIGGER_TOKEN"
)

// categoryForKind maps the closed kind set onto herald categories (profile
// §2 category table, prefix mapping; unknown kinds fall back to
// agent-alerts — anything outside the closed set is a caller bug, not a
// reason to silently mint a new category).
func categoryForKind(kind string) string {
	if strings.HasPrefix(kind, "probe.") {
		return HeraldCategoryAvailability
	}
	return HeraldCategoryAgentAlerts
}

// urgencyForSeverity maps croupier's three severity tiers onto herald
// urgency (the same mapping as the herald event adaptation face:
// critical→critical, warning→urgent, info→normal).
func urgencyForSeverity(severity string) string {
	switch severity {
	case SeverityCritical:
		return "critical"
	case SeverityWarning:
		return "urgent"
	default:
		return "normal"
	}
}

// HeraldOutlet delivers envelopes via the herald apps-sdk Dispatch (trigger
// face).
type HeraldOutlet struct {
	client *heraldsdk.Client
	target string
}

// NewHeraldOutlet builds the outlet for one herald namespace. Empty
// app/target take the built-in defaults; baseURL and token are
// empty-checked by the caller (an enabled deployment missing either must not
// register the outlet; the svc wiring owns that).
func NewHeraldOutlet(baseURL, app, token, target string) *HeraldOutlet {
	if app == "" {
		app = HeraldDefaultApp
	}
	if target == "" {
		target = HeraldDefaultTarget
	}
	return &HeraldOutlet{
		client: heraldsdk.New(baseURL, app, token),
		target: target,
	}
}

// Name implements Outlet.
func (h *HeraldOutlet) Name() string { return "herald" }

// Deliver maps the envelope onto one dispatch call. Rejection-class errors
// (herald Errors) are wrapped as Permanent — retrying is pointless;
// Transport errors are returned as-is for the manager to retry. When
// ev.Target is non-empty it overrides the default audience (e.g.
// category-leader:<slug> — report shards target the category leader,
// incident-reports §6). The body is followed by gate annotations (e.g.
// source_unknown — the herald DispatchRequest has no free metadata slot, so
// the trailing note is the minimal face for annotating whoever is paged).
func (h *HeraldOutlet) Deliver(ctx context.Context, ev AlertEvent) (DeliveryOutcome, error) {
	category := categoryForKind(ev.Kind)
	audience := h.target
	if ev.Target != "" {
		audience = ev.Target
	}
	_, err := h.client.Dispatch(ctx, heraldsdk.DispatchRequest{
		Category:  category,
		Urgency:   urgencyForSeverity(ev.Severity),
		Audiences: []string{audience},
		DedupKey:  ev.DedupKey,
		EventID:   ev.EventID,
		Title:     ev.Title,
		Body:      ev.Body + metadataSuffix(ev.Metadata),
	})
	if err != nil {
		if heraldsdk.IsTransport(err) {
			return DeliveryOutcome{Delivered: false, Channel: category, Retryable: true}, err
		}
		return DeliveryOutcome{Delivered: false, Channel: category, Retryable: false}, Permanent(err)
	}
	return DeliveryOutcome{Delivered: true, Channel: category}, nil
}

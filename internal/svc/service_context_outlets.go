package svc

import (
	"context"
	"os"
	"strconv"
	"strings"

	"log/slog"

	"github.com/cuihairu/croupier/internal/platform/outlet"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// registerOutlets wires the alert outlet chain (plugin-mechanism §5.1): the internal outlet is always
// registered first (always present by default, zero outbound sends, unaffected by degradation); herald is
// registered as the primary external outlet when explicitly enabled with complete credentials, otherwise noop is registered -- the actual registration item enforcing the zero-config = zero-outbound red line.
// When MetricsStore is missing (trimmed deployment), no wiring occurs -- outlets are reached only via the supervisor hook.
func registerOutlets(ctx *ServiceContext) {
	if ctx.MetricsStore == nil {
		return
	}
	manager := outlet.NewManager()
	manager.Register(outlet.NewInternalOutlet(messageSink{db: ctx.DB}, outlet.DefaultStationRecipient))
	cfg := ctx.Config.Herald
	external := false
	if cfg.Enabled && strings.TrimSpace(cfg.BaseURL) != "" {
		tokenEnv := cfg.TokenEnv
		if tokenEnv == "" {
			tokenEnv = outlet.HeraldDefaultTokenEnv
		}
		token := os.Getenv(tokenEnv)
		app := cfg.App
		if app == "" {
			app = outlet.HeraldDefaultApp
		}
		target := cfg.Target
		if target == "" {
			target = outlet.HeraldDefaultTarget
		}
		if token == "" {
			slog.WarnContext(context.Background(), "herald outlet enabled but token env missing; falling back to noop",
				"tokenEnv", tokenEnv)
		} else {
			manager.Register(outlet.NewHeraldOutlet(cfg.BaseURL, app, token, target))
			external = true
			slog.InfoContext(context.Background(), "herald outlet registered", "app", app, "target", target)
		}
	}
	if !external {
		manager.Register(outlet.NewNoopOutlet())
	}
	ctx.OutletManager = manager
	ctx.StationSink = messageSink{db: ctx.DB}
	ctx.MetricsStore.SetOnSupervisorEvent(supervisorEventToOutlet(manager))
	wireServerStatusGate(ctx)
}

// supervisorEventToOutlet maps new supervisor events into the unified envelope: the v1 closed set consumes only
// breaker_tripped (severity always critical; outlets ignore all other types without changes).
// event_id/dedup_key carry agentId -- seq is an agent-local cursor reset on restart, so without a prefix
// collisions across agents are inevitable.
func supervisorEventToOutlet(m *outlet.Manager) func(ctx context.Context, agentID string, ev *opsv1.SupervisorEvent) {
	return func(_ context.Context, agentID string, ev *opsv1.SupervisorEvent) {
		if m == nil || ev == nil || ev.GetEvent() != "breaker_tripped" {
			return
		}
		title := "supervisor: breaker tripped for " + ev.GetProcess()
		body := ev.GetMessage()
		if body == "" {
			body = "too many restart failures"
		}
		m.Dispatch(outlet.AlertEvent{
			Kind:             outlet.KindSupervisorBreaker,
			Severity:         outlet.SeverityCritical,
			EventID:          agentID + ":" + strconv.FormatInt(ev.GetSeq(), 10),
			DedupKey:         "supervisor.breaker_tripped:" + agentID + ":" + strconv.FormatInt(ev.GetSeq(), 10),
			Title:            title,
			Body:             body,
			OccurredAtUnixMs: ev.GetTsUnix() * 1000,
			Scope:            outlet.Scope{AgentID: agentID},
		})
	}
}

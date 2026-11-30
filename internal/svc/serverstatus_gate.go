package svc

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	"github.com/cuihairu/croupier/internal/platform/serverstatus"
)

// wireServerStatusGate wires the serverStatus config into the outlet-chain maintenance-status gate hook
// (server-status-provider design §5): called at the end of registerOutlets; the gate is installed only when enabled=true
// and the provider is registered, otherwise it is not installed -- zero config = zero behavior change (everything is reported as before).
func wireServerStatusGate(ctx *ServiceContext) {
	if ctx == nil || ctx.OutletManager == nil {
		return
	}
	installServerStatusGate(ctx.Config, ctx.OutletManager)
}

// installServerStatusGate is pure wiring (testable): config -> serverstatus.Options mapping
// + NewGate + manager.SetGate. When matchBy is not agentId (host/ip), v1 events
// carry only agentId in scope and agent_sessions has no host column to join on -- fall back to agentId and raise
// a warning (do not silently ignore the config). The token is resolved via the tokenEnv environment variable (credentials never written to config
// files -- same policy as herald).
func installServerStatusGate(cfg config.Config, manager *outlet.Manager) {
	scfg := cfg.ServerStatus
	if !scfg.Enabled {
		return
	}
	providerKey := strings.TrimSpace(scfg.Provider)
	if providerKey == "" {
		// Batch S4: when enabled=true the default provider changes from noop to atlas -- source selection needs zero config,
		// only providers.atlas.baseUrl (the missing-baseUrl bypass check is below).
		providerKey = serverstatus.ProviderAtlas
		slog.InfoContext(context.Background(), "serverStatus.provider empty; defaulting to atlas",
			"provider", providerKey)
	}
	factory := serverstatus.Lookup(providerKey)
	if factory == nil {
		slog.WarnContext(context.Background(), "serverStatus enabled but provider not registered; maintenance gate bypassed",
			"provider", scfg.Provider)
		return
	}
	// A non-noop source without baseUrl is unavailable (same rule as the external-services card), bypass:
	// no gate is installed -- fail-open applies only to "the source is down", not to "never configured".
	source := scfg.Providers[providerKey]
	if providerKey != serverstatus.ProviderNoop && strings.TrimSpace(source.BaseURL) == "" {
		slog.WarnContext(context.Background(), "serverStatus enabled but provider source has no baseUrl; maintenance gate bypassed",
			"provider", providerKey, "missingKey", "serverStatus.providers."+providerKey+".baseUrl")
		return
	}
	matchKey := strings.TrimSpace(scfg.MatchBy)
	if matchKey != "agentId" {
		slog.WarnContext(context.Background(), "serverStatus.matchBy host/ip not resolvable from v1 events (scope carries agentId only); falling back to agentId",
			"matchBy", scfg.MatchBy)
		matchKey = "agentId"
	}
	opts := serverstatus.Options{
		BaseURL: source.BaseURL,
		Token:   os.Getenv(source.TokenEnv),
		Timeout: time.Duration(source.TimeoutMs) * time.Millisecond,
		Atlas: serverstatus.AtlasOptions{
			StatusPath:          source.StatusPath,
			MatchKey:            matchKey,
			InMaintenanceStatus: source.InMaintenanceStatus,
			Fields:              source.FieldMapping,
		},
	}
	gate := serverstatus.NewGate(factory(opts),
		serverstatus.NewCache(time.Duration(scfg.CacheTtlSeconds)*time.Second), nil)
	manager.SetGate(func(ctx context.Context, ev outlet.AlertEvent) (bool, map[string]string) {
		v := gate.Evaluate(ctx, serverstatus.ServerRef{
			AgentID: ev.Scope.AgentID,
			GameID:  ev.Scope.GameID,
			Env:     ev.Scope.Env,
		})
		if !v.Suppressed && !v.SourceUnknown {
			return false, nil
		}
		meta := make(map[string]string, 2)
		if v.Suppressed {
			meta[outlet.MetaMaintenanceSuppressed] = "true"
		}
		if v.SourceUnknown {
			meta[outlet.MetaSourceUnknown] = "true"
		}
		return v.Suppressed, meta
	})
	slog.InfoContext(context.Background(), "serverStatus maintenance gate wired",
		"provider", providerKey, "matchBy", matchKey, "cacheTtlSeconds", scfg.CacheTtlSeconds)
}

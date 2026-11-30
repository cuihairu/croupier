package agent

import (
	"context"
	"errors"

	"github.com/cuihairu/croupier/core/configsync"
)

// WithProbeConfig configures declarative probes (`probe.targets[]`, R2). Validation failure returns an error
// and skips assembly — silently probing less at runtime because of bad config would quietly disable the observability surface. An empty
// targets list still assembles (R4: empty static set = only server-derived db targets are received).
func (a *App) WithProbeConfig(cfg *ProbeConfig) error {
	if a == nil || cfg == nil {
		return nil
	}
	if a.upstream == nil {
		return errors.New("agent upstream not initialized")
	}
	pm, err := NewProbeManager(cfg.Targets, ProbeManagerOptions{
		AgentID:             a.agentID,
		GameID:              a.upstream.GameID(),
		Env:                 a.upstream.Env(),
		Send:                a.upstream.AlertEventSender(),
		MaxDetailsPerWindow: cfg.MaxDetailsPerWindow,
	})
	if err != nil {
		return err
	}
	a.probeManager = pm
	// Fold normal-state statistics into the metrics batch surface (§13.1: probe statistics ride along with system metrics).
	a.upstream.WithProbeSampler(pm)
	return nil
}

// ProbeManager returns the assembled probe surface (nil when not configured).
func (a *App) ProbeManager() *ProbeManager {
	if a == nil {
		return nil
	}
	return a.probeManager
}

// startProbes starts periodic probing (one goroutine per target, exits on ctx cancellation).
func (a *App) startProbes(ctx context.Context) {
	if a == nil || a.probeManager == nil {
		return
	}
	go a.probeManager.Start(ctx)
}

// startProbePolicy starts the sampling policy downlink poll (probe.policy, §13.3 C). It does not start when the probe
// surface is not configured; while not ready it runs at the locally configured interval, and hot-updates once the policy arrives.
func (a *App) startProbePolicy(ctx context.Context) {
	if a == nil || a.probeManager == nil || a.upstream == nil {
		return
	}
	NewProbePolicyPuller(a.probeManager, a.fetchProbePolicy, configsync.DefaultInterval, nil).Start(ctx)
}

// fetchProbePolicy pulls the sampling policy (via MsgProbePolicyRequest on the control conn;
// empty version = not published, Puller keeps the status quo).
func (a *App) fetchProbePolicy(ctx context.Context) (*configsync.Versioned[string], error) {
	resp, err := a.upstream.PullProbePolicy(ctx)
	if err != nil {
		return nil, err
	}
	return &configsync.Versioned[string]{Version: resp.GetVersion(), Payload: resp.GetPolicyJson()}, nil
}

// startProbeDBTargets starts the db probe target downlink poll (R4: derived by the server from
// db_sources.owner_agent_id ownership; does not start when the probe surface is not assembled).
func (a *App) startProbeDBTargets(ctx context.Context) {
	if a == nil || a.probeManager == nil || a.upstream == nil {
		return
	}
	NewProbeDBTargetsPuller(a.probeManager, a.fetchProbeDBTargets, configsync.DefaultInterval, nil).Start(ctx)
}

// fetchProbeDBTargets pulls db targets (via MsgProbeDBTargetsRequest on the control conn;
// version = content hash of the target set; even an empty set has a hash).
func (a *App) fetchProbeDBTargets(ctx context.Context) (*configsync.Versioned[string], error) {
	resp, err := a.upstream.PullProbeDBTargets(ctx)
	if err != nil {
		return nil, err
	}
	return &configsync.Versioned[string]{Version: resp.GetVersion(), Payload: resp.GetTargetsJson()}, nil
}

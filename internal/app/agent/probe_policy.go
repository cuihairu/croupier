package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/healthprobe"
)

// ProbePolicyFetch is the downlink fetch seam for the sampling policy (in production, via UpstreamClient.PullProbePolicy
// over the control conn; injected in tests). An empty version string = the server has not published.
type ProbePolicyFetch func(ctx context.Context) (*configsync.Versioned[string], error)

// ProbePolicyPuller polls the probe.policy sampling policy downlink (review profile §13.3 C):
// config_versions asset -> server reads by agent session scope -> agent polls periodically ->
// hot-applied (the interval function is read fresh on each call, so the next round follows it without restarting probes).
//
// Degradation semantics (explicitly documented): fetch failures or policy parse failures always keep the last known policy; if the server
// has not published (empty version and empty payload), keep the current state and do not clear the applied policy.
type ProbePolicyPuller struct {
	puller *configsync.Puller[string]
	pm     *ProbeManager
}

// NewProbePolicyPuller assembles the sampling-policy puller. interval<=0 uses the configsync default
// of 30s. A missing fetch makes PullOnce fail; a missing probe surface is equivalent to not published (the pull normalizes directly to
// no delivery, which is not an error and does not take effect silently).
func NewProbePolicyPuller(pm *ProbeManager, fetch ProbePolicyFetch, interval time.Duration, log *slog.Logger) *ProbePolicyPuller {
	if log == nil {
		log = slog.Default()
	}
	p := &ProbePolicyPuller{pm: pm}
	p.puller = configsync.New[string](interval,
		func(ctx context.Context) (*configsync.Versioned[string], error) {
			if fetch == nil {
				return nil, fmt.Errorf("probe policy puller not initialized (fetch required)")
			}
			if p.pm == nil {
				return nil, nil
			}
			v, err := fetch(ctx)
			if err != nil {
				return nil, err
			}
			// Empty version and empty payload = server has not published: normalize to no delivery, do not trigger apply/onApply.
			if v != nil && v.Version == "" && strings.TrimSpace(v.Payload) == "" {
				return nil, nil
			}
			return v, nil
		},
		func(_ context.Context, payload string) error {
			return p.applyPolicy(payload)
		},
		configsync.WithOnError[string](func(err error) {
			log.Warn("probe policy pull failed", "error", err)
		}),
		configsync.WithOnApply[string](func(version string) {
			log.Info("probe policy applied", "version", version)
		}),
	)
	return p
}

// Start launches polling (one immediate round + periodic loop, exits on ctx cancellation). With no probe surface, it is a no-op
// and returns -- without probes there is no sampling frequency to speak of.
func (p *ProbePolicyPuller) Start(ctx context.Context) {
	if p == nil || p.pm == nil {
		return
	}
	p.puller.Start(ctx)
}

// PullOnce performs one fetch and hot-apply round; it returns whether a new version was actually applied this round and any error.
func (p *ProbePolicyPuller) PullOnce(ctx context.Context) (bool, error) {
	if p == nil {
		return false, fmt.Errorf("probe policy puller not initialized")
	}
	return p.puller.PullOnce(ctx)
}

// LastVersion returns the version of the last applied policy (empty string if never applied).
func (p *ProbePolicyPuller) LastVersion() string {
	if p == nil {
		return ""
	}
	return p.puller.LastVersion()
}

// applyPolicy validates and hot-applies the policy snapshot (it shares the core/healthprobe parser with the panel publish precheck
// as the single source of truth -- the same rejection avoids divergent bad-policy handling on both sides). Empty payload = not published, keep current state.
func (p *ProbePolicyPuller) applyPolicy(payload string) error {
	if strings.TrimSpace(payload) == "" {
		return nil
	}
	policy, err := healthprobe.ParseProbePolicy(payload)
	if err != nil {
		return err
	}
	p.pm.SetPolicy(policy)
	return nil
}

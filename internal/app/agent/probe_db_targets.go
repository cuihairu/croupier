package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/healthprobe"
)

// ProbeDBTargetsFetch is the downlink fetch seam for db probe targets (in production, via
// UpstreamClient.PullProbeDBTargets over the control conn; injected in tests). version =
// content hash of the target set (non-empty; an empty set also has a hash).
type ProbeDBTargetsFetch func(ctx context.Context) (*configsync.Versioned[string], error)

// ProbeDBTargetsPuller polls db probe targets downlink (R4: periodic db probing is delegated to the owning agent;
// derived by the server when pulling by db_sources.owner_agent_id; does not write
// config_versions and has no push channel).
//
// Degradation semantics (explicitly documented): fetch failures keep the last known target set; empty version and empty payload = the server
// cannot derive targets, which also keeps the current state (unlike the sampling policy's empty version = keep current state: an empty **set**
// on this channel is a real state -- removing all ownership must make the agent unload dynamic probes, and the empty-set hash is its version).
type ProbeDBTargetsPuller struct {
	puller *configsync.Puller[string]
	pm     *ProbeManager
}

// NewProbeDBTargetsPuller assembles the target puller. interval<=0 uses the configsync default
// of 30s. A missing fetch makes PullOnce fail; a missing probe surface is equivalent to no ownership (the pull normalizes directly to
// no delivery, which is not an error and does not take effect silently).
func NewProbeDBTargetsPuller(pm *ProbeManager, fetch ProbeDBTargetsFetch, interval time.Duration, log *slog.Logger) *ProbeDBTargetsPuller {
	if log == nil {
		log = slog.Default()
	}
	p := &ProbeDBTargetsPuller{pm: pm}
	p.puller = configsync.New[string](interval,
		func(ctx context.Context) (*configsync.Versioned[string], error) {
			if fetch == nil {
				return nil, fmt.Errorf("probe db targets puller not initialized (fetch required)")
			}
			if p.pm == nil {
				return nil, nil
			}
			v, err := fetch(ctx)
			if err != nil {
				return nil, err
			}
			// Empty version + empty payload = server cannot derive: normalize to no delivery and keep the current targets.
			if v != nil && v.Version == "" && strings.TrimSpace(v.Payload) == "" {
				return nil, nil
			}
			return v, nil
		},
		func(_ context.Context, payload string) error {
			return p.applyTargets(payload)
		},
		configsync.WithOnError[string](func(err error) {
			log.Warn("probe db targets pull failed", "error", err)
		}),
		configsync.WithOnApply[string](func(version string) {
			log.Info("probe db targets applied", "version", version)
		}),
	)
	return p
}

// Start launches polling (one immediate round + periodic loop, exits on ctx cancellation). With no probe surface, it is a no-op
// and returns -- without a probe surface there are no targets to load.
func (p *ProbeDBTargetsPuller) Start(ctx context.Context) {
	if p == nil || p.pm == nil {
		return
	}
	p.puller.Start(ctx)
}

// PullOnce performs one fetch and hot-apply round; it returns whether a new version was actually applied this round and any error.
func (p *ProbeDBTargetsPuller) PullOnce(ctx context.Context) (bool, error) {
	if p == nil {
		return false, fmt.Errorf("probe db targets puller not initialized")
	}
	return p.puller.PullOnce(ctx)
}

// LastVersion returns the content hash of the last applied target set (empty string if never applied).
func (p *ProbeDBTargetsPuller) LastVersion() string {
	if p == nil {
		return ""
	}
	return p.puller.LastVersion()
}

// applyTargets parses the target-set JSON and applies it as a diff. An empty payload is a protocol violation and fails (the version cursor
// does not advance, so the next round retries) -- an empty **set** is valid (unload all dynamic probes), an empty **payload** is not.
func (p *ProbeDBTargetsPuller) applyTargets(payload string) error {
	if strings.TrimSpace(payload) == "" {
		return fmt.Errorf("probe db targets: empty targets payload")
	}
	var cfgs []healthprobe.TargetConfig
	if err := json.Unmarshal([]byte(payload), &cfgs); err != nil {
		return fmt.Errorf("probe db targets: parse targets json: %w", err)
	}
	return p.pm.ApplyTargets(cfgs)
}

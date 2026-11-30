// devops-agent: bastion-style remote access proxy for intranets (agent-core
// profile §7 skeleton).
//
// Assembly: config.Load (devops.enabled defaults to off; registration/online is
// unaffected) -> runner (registration/heartbeat + execlog audit truth + session
// establishment chain Broker) -> supervisable.Main (signal discipline/heartbeat
// ticks/exit-code contract). Protocol channels (guacd/SSH) are a separate batch.
// OTel observability surface (OBS-AGENT-001): telemetry.enabled=false (default)
// builds no exporter/periodic export job (runner runs NoopRecorder at zero cost);
// when true, agentrec.Build assembles the OTLP export and flushes it via Shutdown
// at the end of run.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/cuihairu/croupier/agents/devops/config"
	"github.com/cuihairu/croupier/agents/devops/runner"
	"github.com/cuihairu/croupier/core/supervisable"
	"github.com/cuihairu/croupier/internal/telemetry/agentrec"
)

func main() {
	configPath := flag.String("config", "configs/devops-agent.yaml", "path to devops-agent yaml config")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		// Version output goes to stdout (the install script self-check captures
		// stdout; slog defaults to stderr)
		fmt.Printf("devops-agent version %s (commit %s, built %s)\n", runner.Version, runner.GitCommit, runner.BuildTime)
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		// exit 2 = config error (distinct from runtime failure 1 so supervision
		// logs can tell them apart).
		slog.Error("load config failed", "path", *configPath, "error", err)
		os.Exit(2)
	}

	r := runner.New(cfg, slog.Default())
	rec, err := agentrec.Build(context.Background(), cfg.Telemetry, slog.Default())
	if err != nil {
		// fail-closed: telemetry.enabled=true on a no_otel trimmed build must not
		// silently run without an exporter.
		slog.Error("telemetry setup failed", "error", err)
		os.Exit(2)
	}
	r.SetRecorder(rec)

	os.Exit(supervisable.Main("devops-agent", func(ctx context.Context) error {
		defer func() { _ = rec.Shutdown(context.Background()) }()
		return r.Run(ctx)
	}, supervisable.WithHeartbeat(cfg.Agent.HeartbeatFile, 0)))
}

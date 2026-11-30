// capture-agent: game database change-capture (CDC) agent (#66 is the capture C1 skeleton).
//
// Assembly: config.Load (capture.enabled defaults to off) -> runner (registration/
// heartbeat + event stream consumption + offset persistence + Readiness DB probing)
// -> supervisable.Main (signal discipline/heartbeat ticks/exit-code contract --
// hosted by a supervisor, it ships as a qualified supervised subject).
// Logs go through slog -> stderr (the dashboard log entry reuses the supervisor
// log download chain, design §4).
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

	"github.com/cuihairu/croupier/agents/capture/config"
	"github.com/cuihairu/croupier/agents/capture/runner"
	"github.com/cuihairu/croupier/core/supervisable"
	"github.com/cuihairu/croupier/internal/telemetry/agentrec"
)

func main() {
	configPath := flag.String("config", "configs/capture-agent.yaml", "path to capture-agent yaml config")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		// Version output goes to stdout (the install script self-check captures
		// stdout; slog defaults to stderr)
		fmt.Printf("capture-agent version %s (commit %s, built %s)\n", runner.Version, runner.GitCommit, runner.BuildTime)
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

	os.Exit(supervisable.Main("capture-agent", func(ctx context.Context) error {
		defer func() { _ = rec.Shutdown(context.Background()) }()
		return r.Run(ctx)
	}, supervisable.WithHeartbeat(cfg.Agent.HeartbeatFile, 0)))
}

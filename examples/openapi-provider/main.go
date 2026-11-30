// Command openapi-provider demonstrates the full integration of a game-side HTTP service
// with an Agent openapi provider: this process plays two roles --
//
//  1. the game-side HTTP API (/players CRUD + /openapi.json contract export);
//  2. an embedded Croupier Agent registering the API above with the Server using an
//     auto-generated providers.yaml (type: openapi), function IDs players.<operationId>.
//
// Quick start (start croupier-server first):
//
//	go run ./examples/openapi-provider -server 127.0.0.1:19090 -http 127.0.0.1:8091
//
// Then check the Function Catalog console for players.player.list / player.get /
// player.create / player.update / player.delete / player.kick.
//
// To run only the HTTP API (with your own / production Agent), add -no-agent;
// see README.md and docs/guide/integrations/agent-providers.md for providers.yaml syntax.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	agentcore "github.com/cuihairu/croupier/internal/app/agent"
)

// exit is the test injection point for os.Exit: main only exits through it, so tests
// can swap it in and call main to assert exit codes without terminating the test process; production is equivalent to os.Exit(code).
var exit = os.Exit

// embeddedAgent is run's minimal dependency surface on the embedded Agent (production implementation is *agentcore.App).
type embeddedAgent interface {
	SetLocalAddr(addr string)
	SetUpstreamTransportKind(kind string)
	WithUpstreamMetadata(meta agentcore.UpstreamMetadata)
	Run(ctx context.Context) error
}

var _ embeddedAgent = (*agentcore.App)(nil)

// agentFactory builds the embedded Agent: the injection point for run, so tests can pass
// a fake and avoid process-level side effects (port binding, upstream reconnects).
type agentFactory func(serverAddr, agentID, configDir string) embeddedAgent

// runConfig collects all CLI inputs run needs (one field per flag in newFlagSet).
type runConfig struct {
	serverAddr string
	httpAddr   string
	gameID     string
	env        string
	agentID    string
	localAddr  string
	configDir  string
	metadata   string
	noAgent    bool
}

func main() {
	exit(runMain(os.Args[0], os.Args[1:], os.Stderr))
}

// runMain parses the command-line flags and runs the demo, returning the process exit
// code: 0=clean exit or -h, 2=flag parse error, 1=runtime error (logs printed by run).
func runMain(name string, args []string, output io.Writer) int {
	fs, cfg := newFlagSet(name, output)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return exitCode(run(ctx, *cfg, defaultNewAgent))
}

// exitCode maps the result of run to a process exit code.
func exitCode(err error) int {
	if err != nil {
		return 1
	}
	return 0
}

// newFlagSet defines all CLI flags; names, defaults and help text match the original
// flag.Parse version exactly. It uses ContinueOnError so runMain maps exit codes itself,
// preserving the original flag.ExitOnError semantics (-h prints usage, exits 0; other
// flag errors print error+usage, exit 2). Returns *runConfig: flag writes field addresses, so the caller must keep the same struct.
func newFlagSet(name string, output io.Writer) (*flag.FlagSet, *runConfig) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(output)
	cfg := &runConfig{}
	fs.StringVar(&cfg.serverAddr, "server", "127.0.0.1:19090", "croupier-server 控制面 TCP 地址")
	fs.StringVar(&cfg.httpAddr, "http", "127.0.0.1:8091", "本 demo HTTP API 监听地址")
	fs.StringVar(&cfg.gameID, "game-id", "default", "注册函数归属的游戏 ID")
	fs.StringVar(&cfg.env, "env", "dev", "注册函数归属的环境")
	fs.StringVar(&cfg.agentID, "agent-id", "openapi-demo-agent", "Agent 实例 ID")
	fs.StringVar(&cfg.localAddr, "local-addr", "127.0.0.1:19091", "Agent 本地 SDK 监听地址（供 SDK 连接，demo 中不使用）")
	fs.StringVar(&cfg.configDir, "config-dir", "", "Agent 配置目录（默认使用临时目录，自动写入 providers.yaml）")
	fs.StringVar(&cfg.metadata, "metadata", "", "provider 实例元数据（k=v 逗号分隔，可多项，如 serverId=demo-1,pod=p-1；随注册上报 sdk-distribution 页）")
	fs.BoolVar(&cfg.noAgent, "no-agent", false, "只启动 HTTP API，不内嵌 Agent（供外部 Agent 接入）")
	return fs, cfg
}

// run is the demo body: it starts the game-side HTTP API first, then decides whether to
// embed an Agent based on noAgent, and finally blocks until ctx ends (SIGINT/SIGTERM),
// shutting down HTTP gracefully. Failure paths keep the original error log and exit-code semantics (error -> runMain -> exit(1)).
func run(ctx context.Context, cfg runConfig, newAgent agentFactory) error {
	// -- Role 1: game-side HTTP API ------------------------------------------------
	api := newPlayersAPI()
	mux := http.NewServeMux()
	api.Register(mux)
	ln, err := net.Listen("tcp", cfg.httpAddr)
	if err != nil {
		slog.Error("http listen failed", "addr", cfg.httpAddr, "error", err)
		return fmt.Errorf("http listen %s: %w", cfg.httpAddr, err)
	}
	httpSrv := &http.Server{Handler: mux}
	go serveHTTP(httpSrv, ln)
	baseURL := "http://" + ln.Addr().String()
	slog.Info("players demo API ready",
		"baseUrl", baseURL,
		"openapi", baseURL+"/openapi.json",
		"functions", "players.player.{list,get,create,update,delete,kick}")

	if cfg.noAgent {
		<-ctx.Done()
		shutdownHTTP(httpSrv)
		return nil
	}

	// -- Role 2: embedded Agent (providers.yaml -> openapi provider) ------------------------
	dir, err := resolveConfigDir(cfg.configDir)
	if err != nil {
		shutdownHTTP(httpSrv)
		return err
	}
	// -metadata startup flag (#10): k=v comma-separated; a parse failure is a startup error
	// (exit code 1), never silently dropped -- a bad metadata config must not silently start a service that shows no data on the sdk-distribution page.
	instanceMetadata, err := parseInstanceMetadata(cfg.metadata)
	if err != nil {
		slog.Error("parse -metadata failed", "error", err)
		shutdownHTTP(httpSrv)
		return fmt.Errorf("parse -metadata: %w", err)
	}
	providersYAML := fmt.Sprintf(`# 由 demo 自动生成；生产部署请放在 Agent 配置目录并自行维护。
# 字段说明见 docs/guide/integrations/agent-providers.md
providers:
  players:
    enabled: true
    type: openapi
    game_id: %q
    env: %q
%s    config:
      baseUrl: %q
      openapiSpec: %q
      timeout: "5s"
`, cfg.gameID, cfg.env, yamlMetadataBlock(instanceMetadata), baseURL, baseURL+"/openapi.json")
	providersPath := filepath.Join(dir, "providers.yaml")
	if err := os.WriteFile(providersPath, []byte(providersYAML), 0o644); err != nil {
		slog.Error("write providers.yaml failed", "path", providersPath, "error", err)
		shutdownHTTP(httpSrv)
		return fmt.Errorf("write providers.yaml: %w", err)
	}
	slog.Info("providers.yaml written", "path", providersPath, "metadata", len(instanceMetadata))

	agent := newAgent(cfg.serverAddr, cfg.agentID, dir)
	agent.SetLocalAddr(cfg.localAddr)
	agent.SetUpstreamTransportKind("tcp")
	agent.WithUpstreamMetadata(agentcore.UpstreamMetadata{
		GameID:            cfg.gameID,
		Env:               cfg.env,
		Version:           "openapi-demo-1.0",
		DialTimeout:       5 * time.Second,
		RequestTimeout:    10 * time.Second,
		HeartbeatInterval: 2,
	})
	go runAgent(ctx, agent)

	<-ctx.Done()
	shutdownHTTP(httpSrv)
	return nil
}

// parseInstanceMetadata parses the -metadata startup flag (#10): k=v comma-separated,
// several allowed (e.g. serverId=demo-1,pod=p-1). Empty/whitespace input returns nil (no
// metadata). Reserved keys are stripped and warned about on the agent side, so they are
// not revalidated here. Semantics match the Go SDK demo's CROUPIER_INSTANCE_METADATA.
func parseInstanceMetadata(raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	metadata := map[string]string{}
	for _, pair := range strings.Split(trimmed, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		key, value, found := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return nil, fmt.Errorf("pair %q must be key=value", pair)
		}
		metadata[key] = strings.TrimSpace(value)
	}
	return metadata, nil
}

// yamlMetadataBlock renders instance metadata as a providers.yaml metadata block (keys in
// dictionary order, deterministic output). An empty map returns an empty string so no
// empty block is emitted. The block ends with a newline, ready to splice into the template.
func yamlMetadataBlock(metadata map[string]string) string {
	if len(metadata) == 0 {
		return ""
	}
	keys := make([]string, 0, len(metadata))
	for key := range metadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("    # 用户自报实例元数据：随注册上报，sdk-distribution 页展示/过滤（保留键会被 agent 剥离并告警）\n")
	b.WriteString("    metadata:\n")
	for _, key := range keys {
		fmt.Fprintf(&b, "      %q: %q\n", key, metadata[key])
	}
	return b.String()
}

// resolveConfigDir normalizes the Agent config directory: an empty value creates a temp
// directory (the demo default), then ensures it exists. On failure it prints the same error logs as the original implementation and returns the error.
func resolveConfigDir(dir string) (string, error) {
	if dir == "" {
		tmp, err := os.MkdirTemp("", "openapi-provider-demo-*")
		if err != nil {
			slog.Error("create temp config dir failed", "error", err)
			return "", err
		}
		dir = tmp
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Error("prepare config dir failed", "dir", dir, "error", err)
		return "", err
	}
	return dir, nil
}

// serveHTTP runs http.Server.Serve: http.ErrServerClosed from a normal shutdown (Shutdown/
// Close) is expected, other errors (e.g. repeated Accept failures) are logged. Serve never
// returns nil (net/http/server.go returns only ErrServerClosed or an error), so no need to
// check err != nil.
func serveHTTP(srv *http.Server, ln net.Listener) {
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		slog.Error("http server stopped", "error", err)
	}
}

// runAgent runs the embedded Agent: an explicit ctx cancellation is a normal shutdown and
// is not logged; an early Agent failure while ctx is still valid is abnormal and logged.
func runAgent(ctx context.Context, agent embeddedAgent) {
	if err := agent.Run(ctx); err != nil && ctx.Err() == nil {
		slog.Error("agent stopped", "error", err)
	}
}

// defaultNewAgent constructs the Agent for the production path (object creation only, no connection).
func defaultNewAgent(serverAddr, agentID, configDir string) embeddedAgent {
	return agentcore.NewWithConfigDir(serverAddr, agentID, configDir)
}

func shutdownHTTP(srv *http.Server) {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

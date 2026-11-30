// Package runner wires the devops agent: registration/heartbeat (core/register, with game_id+env labels in the payload,
// role=devops) plus execlog audit-truth persistence, the session-establishment chain (Broker), and the session data plane
// (Hub: SSH three-way data flow / window resizing / backpressure / disconnect cleanup / asciicast replay archive). With
// `devops.enabled=false` it only registers (visible in the dashboard, session plane off; agent-core profile §7.4).
//
// Allowlist distribution: the config_versions key devops.allowlist (namespace=ops) is fetched via wire
// (PullDevopsAllowlist) and hot-applied via core/configsync (file config is the fallback; a published center version
// overrides it wholesale; dashboard publish precheck and agent apply share the same validation truth).
//
// Honest boundaries: the dashboard→server→agent session-establishment downstream channel and streaming relay are not wired
// (the agent-side session plane exposes the wiring point via Hub.Attach; the relay comes with the downstream control batch);
// RDP/VNC (the guacd channel) is a separate batch — Open explicitly rejects it when the allowlist declares rdp/vnc.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/agents/controlconn"
	"github.com/cuihairu/croupier/agents/devops/config"
	"github.com/cuihairu/croupier/agents/devops/session"
	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/execlog"
	"github.com/cuihairu/croupier/core/otelrec"
	"github.com/cuihairu/croupier/core/register"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/proto"
)

// devopsAllowlistConfigKey is the allowlist key in config_versions (the server-side internal/server constant has the same name;
// matching keys on both sides are the wire contract).
const devopsAllowlistConfigKey = "devops.allowlist"

// Version is the agent version carried in registration (can be overridden via ldflags).
var Version = "dev"

// GitCommit/BuildTime build metadata (injected by the Makefile agent-devops target, carried in registration).
var (
	GitCommit = "unknown"
	BuildTime = "unknown"
)

// Runner hosts a supervisable.RunFunc.
type Runner struct {
	cfg    config.Config
	log    *slog.Logger
	rec    otelrec.Recorder
	broker *session.Broker
	hub    *session.Hub
	// relay is the session-relay plane (AGENT-002): wired at registration time (when the hub does not yet exist, open honestly
	// reports "session plane closed"), and connected via SetHub once the hub is built in Run.
	relay *session.Relay

	// conn is the most recent upstream connection produced by Dial (allowlist fetching follows reconnects).
	conn atomic.Pointer[controlconn.MuxSession]
	// fetchAllowlist is the fetch seam (injected by tests; in production uses conn.PullDevopsAllowlist).
	fetchAllowlist func(ctx context.Context) (*configsync.Versioned[[]byte], error)
	// applyAllowlist is the hot-apply seam (asserted in tests; in production it validates + swaps + logs).
	applyAllowlist func(ctx context.Context, payload []byte) error
}

// New assembles a Runner. cfg must first be validated by config.Load.
func New(cfg config.Config, log *slog.Logger) *Runner {
	if log == nil {
		log = slog.Default()
	}
	r := &Runner{cfg: cfg, log: log, rec: otelrec.Discard()}
	r.relay = session.NewRelay(nil, r.log)
	r.fetchAllowlist = func(ctx context.Context) (*configsync.Versioned[[]byte], error) {
		c := r.conn.Load()
		if c == nil || !c.Connected() {
			return nil, errors.New("control conn not ready")
		}
		resp, err := c.PullDevopsAllowlist(ctx, &opsv1.DevopsAllowlistConfigRequest{AgentId: r.cfg.Agent.ID})
		if err != nil {
			return nil, err
		}
		// Empty version = the server has never published an allowlist: return a nil payload and the Puller keeps its current state.
		if strings.TrimSpace(resp.GetVersion()) == "" {
			return nil, nil
		}
		return &configsync.Versioned[[]byte]{Version: resp.GetVersion(), Payload: []byte(resp.GetAllowlistJson())}, nil
	}
	return r
}

// SetRecorder wires the OTel observability surface (nil = noop; must be called before Run).
func (r *Runner) SetRecorder(rec otelrec.Recorder) {
	if rec == nil {
		rec = otelrec.Discard()
	}
	r.rec = rec
}

// Broker returns the session-establishment chain handle (for test observation).
func (r *Runner) Broker() *session.Broker { return r.broker }

// Hub returns the session data-plane handle (the wiring point for the downstream relay batch; for test observation).
func (r *Runner) Hub() *session.Hub { return r.hub }

// Run is a supervisable.RunFunc: register online + wire the audit/session plane, wrapping up when ctx is cancelled.
func (r *Runner) Run(ctx context.Context) (runErr error) {
	r.rec.Start(ctx, map[string]string{"agent": r.cfg.Agent.ID, "role": "devops"})
	// On a clean shutdown (ctx cancelled and Run returns nil), Stop carries no error; only a real failure carries one (the named
	// return value lets the defer see the actual exit reason instead of ctx.Err()).
	defer func() { r.rec.Stop(ctx, runErr) }()
	reg := register.New(register.Config{
		AgentID: r.cfg.Agent.ID,
		Dial: func(context.Context) (register.Conn, error) {
			// Fallback sweep for a very early disconnect that misses the callback (see the SetOnClosed race in the controlconn comment):
			// if the old connection is dead but the callback has not been attached yet, explicitly close the session plane.
			if old := r.conn.Load(); old != nil && !old.Connected() {
				r.relay.OnConnClosed()
			}
			c, err := controlconn.DialMux(r.cfg.Agent.ServerAddr, tlsFromCfg(r.cfg), r.relay)
			if err == nil {
				r.conn.Store(c)
				c.SetOnClosed(r.relay.OnConnClosed)
				r.relay.SetSender(func(ctx context.Context, msgID uint32, msg proto.Message) error {
					return c.Send(ctx, msgID, msg)
				})
			}
			return c, err
		},
		Payload: r.buildPayload,
		Logger:  r.log,
		OnConnected: func() {
			r.rec.Connected(ctx)
			r.log.Info("registered upstream", "agent", r.cfg.Agent.ID, "gameId", r.cfg.Agent.GameID, "env", r.cfg.Agent.Env)
		},
	})
	reg.Start(ctx)
	defer reg.Stop()

	if !r.cfg.Devops.Enabled {
		r.log.Info("devops sessions disabled, registration only", "agent", r.cfg.Agent.ID)
		<-ctx.Done()
		return nil
	}

	// Audit-truth persistence (audit-first prerequisite): if the writer cannot be opened there is no audit channel and the session
	// plane must not serve — return an error and exit for the supervisor, never degrading to "allow without audit".
	writer, err := execlog.OpenFileWriter(r.cfg.ExeclogDir(), "exec.log", execlog.WriterOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = writer.Close() }()
	logger := execlog.New(writer)

	recorder, err := session.OpenRecorder(r.cfg.SessionDir())
	if err != nil {
		return err
	}
	defer func() { _ = recorder.Close() }()

	// The real SSH channel (credentials and host-key policy loaded at construction; failure means no session plane).
	target, err := session.NewSSHChannelTarget(sshConfigFromCfg(r.cfg))
	if err != nil {
		return fmt.Errorf("devops ssh channel: %w", err)
	}
	if r.cfg.Devops.SSH.InsecureHostKey {
		r.log.Warn("devops ssh host key verification DISABLED (insecureHostKey=true) — test use only")
	}

	allow := session.NewAllowlist(r.cfg.Devops.Allowlist)
	r.broker = session.NewBroker(
		allow,
		&session.ExecAudit{Gate: logger.Gate(), Log: logger},
		target,
		recorder,
		"devops", r.cfg.Agent.ID, r.cfg.Agent.GameID, r.cfg.Agent.Env,
	)
	r.broker.SetSessionObserver(func(event string, success bool) {
		outcome := "ok"
		if !success {
			outcome = "fail"
		}
		r.rec.Count(ctx, "session", 1, map[string]string{"event": event, "outcome": outcome})
	})
	castDir := filepath.Join(r.cfg.SessionDir(), "casts")
	r.hub = session.NewHub(r.broker, recorder, castDir, session.HubConfig{}, r.log)
	defer func() { _ = r.hub.Close() }()
	// Session relay connected: once the hub is built, server-downstream open/input/resize/close land on the Broker/Hub chain,
	// with output/end returned over the upstream event stream (AGENT-002).
	r.relay.SetHub(r.hub)

	// Allowlist via configsync (same channel semantics as capture gates / probe policy: periodic fetch → version comparison →
	// validation → whole hot swap; a bad version keeps last-good).
	r.newAllowlistPuller().Start(ctx)
	r.rec.Count(ctx, "allowlist_apply", 1, map[string]string{"outcome": "ready"})

	r.log.Info("devops session plane enabled",
		"allowlist", allow.Len(), "channel", target.Name(),
		"castDir", castDir, "user", r.cfg.Devops.SSH.User)

	<-ctx.Done()
	return nil
}

// newAllowlistPuller is the allowlist downstream fetcher (tests can call PullOnce synchronously without starting a goroutine).
func (r *Runner) newAllowlistPuller() *configsync.Puller[[]byte] {
	if r.applyAllowlist == nil {
		r.applyAllowlist = r.applyAllowlistCenter
	}
	return configsync.New[[]byte](configsync.DefaultInterval, r.fetchAllowlist, r.applyAllowlist,
		configsync.WithOnApply[[]byte](func(version string) {
			r.log.Info("devops allowlist version applied", "version", version)
		}))
}

// applyAllowlistCenter hot-swaps the allowlist wholesale after validation (dashboard publish precheck and agent apply share the
// same validation truth; any invalid entry rejects the whole batch, keeping last-good).
func (r *Runner) applyAllowlistCenter(ctx context.Context, payload []byte) error {
	entries, err := config.ParseAllowlistJSON(payload)
	if err != nil {
		r.rec.Count(ctx, "errors", 1, map[string]string{"kind": "allowlist_parse"})
		return err
	}
	if err := config.ValidateAllowlist(entries); err != nil {
		r.rec.Count(ctx, "errors", 1, map[string]string{"kind": "allowlist_validate"})
		return err
	}
	if r.broker == nil {
		return errors.New("broker not wired")
	}
	prev, cur := r.broker.SwapAllowlist(entries)
	r.rec.Count(ctx, "allowlist_apply", 1, map[string]string{"outcome": "ok"})
	r.log.Info("devops allowlist swapped", "previous", prev, "current", cur)
	return nil
}

// buildPayload assembles the RegisterRequest (role=devops; no function surface — core-series agents have no function registration
// capability by design, not by defect).
func (r *Runner) buildPayload(context.Context) (*agentv1.RegisterRequest, error) {
	host, _ := os.Hostname()
	return &agentv1.RegisterRequest{
		AgentId: r.cfg.Agent.ID,
		Version: Version,
		GameId:  r.cfg.Agent.GameID,
		Env:     r.cfg.Agent.Env,
		Labels: map[string]string{
			"role":      "devops",
			"hostname":  host,
			"os":        runtime.GOOS,
			"arch":      runtime.GOARCH,
			"gitCommit": GitCommit,
			"buildTime": BuildTime,
		},
	}, nil
}

// sshConfigFromCfg maps the config surface to SSH channel wiring parameters.
func sshConfigFromCfg(cfg config.Config) session.SSHConfig {
	s := cfg.Devops.SSH
	return session.SSHConfig{
		User:            s.User,
		PrivateKeyFile:  s.PrivateKeyFile,
		PasswordFile:    s.PasswordFile,
		KnownHostsFile:  s.KnownHostsFile,
		InsecureHostKey: s.InsecureHostKey,
		ConnectTimeout:  time.Duration(s.ConnectTimeoutMs) * time.Millisecond,
	}
}

func tlsFromCfg(cfg config.Config) *controlconn.TLS {
	t := cfg.OutboundTLS
	if !t.Enabled {
		return nil
	}
	return &controlconn.TLS{
		Enabled:            true,
		CertFile:           t.CertFile,
		KeyFile:            t.KeyFile,
		CAFile:             t.CAFile,
		ServerName:         t.ServerName,
		InsecureSkipVerify: t.InsecureSkipVerify,
	}
}

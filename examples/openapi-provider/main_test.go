package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	agentcore "github.com/cuihairu/croupier/internal/app/agent"
)

const testTimeout = 5 * time.Second

// fakeAgent implements embeddedAgent: records config calls; Run blocks to ctx cancel or returns.
type fakeAgent struct {
	entered chan struct{}
	done    chan struct{}
	wait    bool
	runErr  error

	onceEntered sync.Once
	onceDone    sync.Once

	mu      sync.Mutex
	addr    string
	kind    string
	meta    agentcore.UpstreamMetadata
	gotMeta bool
}

func newFakeAgent(wait bool, runErr error) *fakeAgent {
	return &fakeAgent{
		entered: make(chan struct{}),
		done:    make(chan struct{}),
		wait:    wait,
		runErr:  runErr,
	}
}

func (f *fakeAgent) SetLocalAddr(addr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addr = addr
}

func (f *fakeAgent) SetUpstreamTransportKind(kind string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kind = kind
}

func (f *fakeAgent) WithUpstreamMetadata(meta agentcore.UpstreamMetadata) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.meta = meta
	f.gotMeta = true
}

func (f *fakeAgent) Run(ctx context.Context) error {
	f.onceEntered.Do(func() { close(f.entered) })
	defer f.onceDone.Do(func() { close(f.done) })
	if f.wait {
		<-ctx.Done()
	}
	return f.runErr
}

func (f *fakeAgent) snapshot() (addr, kind string, meta agentcore.UpstreamMetadata, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addr, f.kind, f.meta, f.gotMeta
}

// unusedFactory returns a factory for cases that never reach the Agent branch.
func unusedFactory(t *testing.T) agentFactory {
	t.Helper()
	return func(serverAddr, agentID, configDir string) embeddedAgent {
		t.Errorf("agent factory must not be called here (server=%q agent=%q dir=%q)", serverAddr, agentID, configDir)
		return newFakeAgent(true, nil)
	}
}

// TestMain_ExitCodeOnUnknownFlag covers main itself: replaces os.Exit and asserts exit
// code 2 on an invalid flag (matching the original flag.ExitOnError behavior).
func TestMain_ExitCodeOnUnknownFlag(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	oldExit := exit
	defer func() { exit = oldExit }()

	var code int
	exit = func(c int) { code = c }
	os.Args = []string{"openapi-provider", "-definitely-not-a-flag"}

	main()

	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestRunMain_HelpFlag(t *testing.T) {
	var buf bytes.Buffer
	code := runMain("openapi-provider", []string{"-h"}, &buf)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	out := buf.String()
	if !strings.Contains(out, "Usage of openapi-provider:") {
		t.Fatalf("usage header missing in %q", out)
	}
	for _, name := range []string{"-server", "-http", "-game-id", "-env", "-agent-id", "-local-addr", "-config-dir", "-no-agent"} {
		if !strings.Contains(out, name) {
			t.Fatalf("flag %s missing in usage output %q", name, out)
		}
	}
}

func TestRunMain_UnknownFlag(t *testing.T) {
	var buf bytes.Buffer
	code := runMain("openapi-provider", []string{"-bogus"}, &buf)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(buf.String(), "flag provided but not defined: -bogus") {
		t.Fatalf("error text missing in %q", buf.String())
	}
}

// TestRunMain_ListenFailure covers the runtime error path: HTTP port in use -> run
// returns error -> exit code 1 (covers signal.NotifyContext / defer stop / exitCode(err)).
func TestRunMain_ListenFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	code := runMain("openapi-provider", []string{"-http", ln.Addr().String(), "-no-agent"}, io.Discard)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestExitCode(t *testing.T) {
	if got := exitCode(nil); got != 0 {
		t.Fatalf("exitCode(nil) = %d, want 0", got)
	}
	if got := exitCode(errors.New("boom")); got != 1 {
		t.Fatalf("exitCode(err) = %d, want 1", got)
	}
}

// TestNewFlagSet_Declarations locks the CLI contract: flags/defaults must not drift.
func TestNewFlagSet_Declarations(t *testing.T) {
	fs, cfg := newFlagSet("openapi-provider", io.Discard)
	wantDefaults := map[string]string{
		"server":     "127.0.0.1:19090",
		"http":       "127.0.0.1:8091",
		"game-id":    "default",
		"env":        "dev",
		"agent-id":   "openapi-demo-agent",
		"local-addr": "127.0.0.1:19091",
		"config-dir": "",
		"metadata":   "",
		"no-agent":   "false",
	}
	gotDefaults := map[string]string{}
	fs.VisitAll(func(f *flag.Flag) {
		gotDefaults[f.Name] = f.DefValue
		if f.Usage == "" {
			t.Errorf("flag %s has empty usage", f.Name)
		}
	})
	if len(gotDefaults) != len(wantDefaults) {
		t.Fatalf("flags = %v, want %v", gotDefaults, wantDefaults)
	}
	for name, want := range wantDefaults {
		if gotDefaults[name] != want {
			t.Errorf("flag %s default = %q, want %q", name, gotDefaults[name], want)
		}
	}

	if err := fs.Parse([]string{"-http", "10.0.0.1:9000", "-game-id", "g2", "-env", "qa", "-no-agent"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.httpAddr != "10.0.0.1:9000" || cfg.gameID != "g2" || cfg.env != "qa" || !cfg.noAgent {
		t.Fatalf("cfg = %+v, want parsed values applied", *cfg)
	}
	if cfg.serverAddr != "127.0.0.1:19090" || cfg.agentID != "openapi-demo-agent" || cfg.configDir != "" {
		t.Fatalf("cfg = %+v, want untouched defaults for unset flags", *cfg)
	}
}

// TestDefaultNewAgent covers production Agent construction (no connection).
func TestDefaultNewAgent(t *testing.T) {
	a := defaultNewAgent("127.0.0.1:19090", "openapi-demo-agent", t.TempDir())
	if a == nil {
		t.Fatal("defaultNewAgent returned nil")
	}
	if _, ok := a.(*agentcore.App); !ok {
		t.Fatalf("type = %T, want *agentcore.App", a)
	}
	a.SetLocalAddr("127.0.0.1:0")
	a.SetUpstreamTransportKind("tcp")
}

// waitForHTTP polls until the service is available; fails early if run exits.
func waitForHTTP(t *testing.T, url string, errCh <-chan error) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for {
		select {
		case err := <-errCh:
			t.Fatalf("run exited early: %v", err)
		default:
		}
		resp, err := http.Get(url)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", url)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func runInGoroutine(t *testing.T, ctx context.Context, cfg runConfig, factory agentFactory) <-chan error {
	t.Helper()
	errCh := make(chan error, 1)
	go func() { errCh <- run(ctx, cfg, factory) }()
	return errCh
}

func waitRunResult(t *testing.T, errCh <-chan error) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(testTimeout):
		t.Fatal("run did not return in time")
		return nil
	}
}

// TestRun_NoAgentServesHTTP covers the -no-agent lifecycle: start service -> requests
// available -> graceful shutdown after ctx ends (run returns nil).
func TestRun_NoAgentServesHTTP(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe listen: %v", err)
	}
	addr := probe.Addr().String()
	probe.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := runInGoroutine(t, ctx, runConfig{httpAddr: addr, noAgent: true}, unusedFactory(t))

	baseURL := "http://" + addr
	waitForHTTP(t, baseURL+"/players", errCh)

	resp, err := http.Get(baseURL + "/openapi.json")
	if err != nil {
		t.Fatalf("get openapi.json: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("openapi.json: status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	cancel()
	if err := waitRunResult(t, errCh); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
}

// TestRun_AgentPath covers the embedded Agent branch: providers.yaml written,
// Agent config injected, shutdown after ctx ends; the Agent uses a fake (no port binding/upstream reconnect).
func TestRun_AgentPath(t *testing.T) {
	fake := newFakeAgent(true, nil)
	var gotServer, gotAgentID, gotDir string
	factory := func(serverAddr, agentID, configDir string) embeddedAgent {
		gotServer, gotAgentID, gotDir = serverAddr, agentID, configDir
		return fake
	}

	dir := t.TempDir()
	cfg := runConfig{
		serverAddr: "127.0.0.1:19090",
		httpAddr:   "127.0.0.1:0",
		gameID:     "demo",
		env:        "qa",
		agentID:    "demo-agent",
		localAddr:  "127.0.0.1:0",
		configDir:  dir,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := runInGoroutine(t, ctx, cfg, factory)

	select {
	case <-fake.entered:
	case <-time.After(testTimeout):
		t.Fatal("agent Run was not started")
	}

	raw, err := os.ReadFile(filepath.Join(dir, "providers.yaml"))
	if err != nil {
		t.Fatalf("read providers.yaml: %v", err)
	}
	yaml := string(raw)
	for _, want := range []string{
		"providers:",
		"type: openapi",
		"enabled: true",
		`game_id: "demo"`,
		`env: "qa"`,
		`timeout: "5s"`,
	} {
		if !strings.Contains(yaml, want) {
			t.Errorf("providers.yaml missing %q:\n%s", want, yaml)
		}
	}
	baseURL := regexp.MustCompile(`baseUrl: "([^"]+)"`).FindStringSubmatch(yaml)
	if baseURL == nil || !strings.HasPrefix(baseURL[1], "http://127.0.0.1:") {
		t.Fatalf("baseUrl missing or malformed in:\n%s", yaml)
	}
	specURL := regexp.MustCompile(`openapiSpec: "([^"]+)"`).FindStringSubmatch(yaml)
	if specURL == nil || specURL[1] != baseURL[1]+"/openapi.json" {
		t.Fatalf("openapiSpec = %v, want baseUrl+/openapi.json in:\n%s", specURL, yaml)
	}

	// providers.yaml points at this process's real API: contract is fetchable here
	resp, err := http.Get(specURL[1])
	if err != nil {
		t.Fatalf("get openapi spec: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("openapi spec status = %d, want 200", resp.StatusCode)
	}

	if gotServer != "127.0.0.1:19090" || gotAgentID != "demo-agent" || gotDir != dir {
		t.Fatalf("factory args = (%q, %q, %q), want (127.0.0.1:19090, demo-agent, %s)", gotServer, gotAgentID, gotDir, dir)
	}
	addr, kind, meta, ok := fake.snapshot()
	if !ok {
		t.Fatal("WithUpstreamMetadata was not called")
	}
	if addr != "127.0.0.1:0" || kind != "tcp" {
		t.Fatalf("agent config = addr %q kind %q, want 127.0.0.1:0/tcp", addr, kind)
	}
	if meta.GameID != "demo" || meta.Env != "qa" || meta.Version != "openapi-demo-1.0" ||
		meta.DialTimeout != 5*time.Second || meta.RequestTimeout != 10*time.Second || meta.HeartbeatInterval != 2 {
		t.Fatalf("metadata = %+v, want demo/qa/openapi-demo-1.0 with 5s/10s/2", meta)
	}

	cancel()
	if err := waitRunResult(t, errCh); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
	select {
	case <-fake.done:
	case <-time.After(testTimeout):
		t.Fatal("agent goroutine did not finish after cancel")
	}
}

// TestRun_ConfigDirFailures covers config-dir/write-file failures inside run
// (was slog.Error + os.Exit(1); now returns error -> exit code 1).
func TestRun_ConfigDirFailures(t *testing.T) {
	t.Run("mkdtemp fails", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
		cfg := runConfig{httpAddr: "127.0.0.1:0", configDir: ""}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := runInGoroutine(t, ctx, cfg, unusedFactory(t))
		if err := waitRunResult(t, errCh); err == nil {
			t.Fatal("want error when temp config dir cannot be created")
		}
	})

	t.Run("mkdirall fails", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		cfg := runConfig{httpAddr: "127.0.0.1:0", configDir: filepath.Join(file, "child")}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := runInGoroutine(t, ctx, cfg, unusedFactory(t))
		if err := waitRunResult(t, errCh); err == nil {
			t.Fatal("want error when config dir cannot be prepared")
		}
	})

	t.Run("write providers.yaml fails", func(t *testing.T) {
		dir := t.TempDir()
		// providers.yaml is a directory -> WriteFile must fail (EISDIR)
		if err := os.Mkdir(filepath.Join(dir, "providers.yaml"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		cfg := runConfig{httpAddr: "127.0.0.1:0", configDir: dir}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := runInGoroutine(t, ctx, cfg, unusedFactory(t))
		if err := waitRunResult(t, errCh); err == nil {
			t.Fatal("want error when providers.yaml cannot be written")
		}
	})
}

// TestResolveConfigDir covers config-dir resolution branches (empty -> temp dir / existing
// dir / temp-dir failure / MkdirAll failure).
func TestResolveConfigDir(t *testing.T) {
	t.Run("empty creates temp dir", func(t *testing.T) {
		dir, err := resolveConfigDir("")
		if err != nil {
			t.Fatalf("resolveConfigDir: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if dir == "" || filepath.Dir(dir) != os.TempDir() {
			t.Fatalf("dir = %q, want a fresh dir under %s", dir, os.TempDir())
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Fatalf("stat(%q) = %v, want an existing directory", dir, err)
		}
	})

	t.Run("existing dir passes through", func(t *testing.T) {
		want := t.TempDir()
		got, err := resolveConfigDir(want)
		if err != nil {
			t.Fatalf("resolveConfigDir: %v", err)
		}
		if got != want {
			t.Fatalf("dir = %q, want %q", got, want)
		}
	})

	t.Run("mkdtemp fails", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
		dir, err := resolveConfigDir("")
		if err == nil {
			t.Fatal("want error when TMPDIR does not exist")
		}
		if dir != "" {
			t.Fatalf("dir = %q, want empty on error", dir)
		}
	})

	t.Run("mkdirall fails", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		dir, err := resolveConfigDir(filepath.Join(file, "child"))
		if err == nil {
			t.Fatal("want error when target path is under a regular file")
		}
		if dir != "" {
			t.Fatalf("dir = %q, want empty on error", dir)
		}
	})
}

// failingListener makes Serve return immediately with a non-ErrServerClosed error,
// covering serveHTTP's error-logging branch (Accept failure cannot be injected).
type failingListener struct {
	err error
}

func (l failingListener) Accept() (net.Conn, error) { return nil, l.err }
func (l failingListener) Close() error              { return nil }
func (l failingListener) Addr() net.Addr            { return dummyAddr{} }

type dummyAddr struct{}

func (dummyAddr) Network() string { return "tcp" }
func (dummyAddr) String() string  { return "127.0.0.1:0" }

func TestServeHTTP_UnexpectedAcceptError(t *testing.T) {
	srv := &http.Server{Handler: http.NewServeMux()}
	done := make(chan struct{})
	go func() {
		serveHTTP(srv, failingListener{err: errors.New("accept boom")})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("serveHTTP did not return on listener error")
	}
}

func TestServeHTTP_ServerClosedIsNormal(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: http.NewServeMux()}
	done := make(chan struct{})
	go func() {
		serveHTTP(srv, ln)
		close(done)
	}()
	if err := srv.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("serveHTTP did not return after server close")
	}
}

// TestRunAgent covers three embedded-Agent exit shapes: normal return, early failure
// with live ctx, failure after cancel (production signal shutdown is run's <-ctx.Done).
func TestRunAgent(t *testing.T) {
	t.Run("nil error", func(t *testing.T) {
		runAgent(context.Background(), newFakeAgent(false, nil))
	})

	t.Run("error with live ctx", func(t *testing.T) {
		runAgent(context.Background(), newFakeAgent(false, errors.New("agent boom")))
	})

	t.Run("error after cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		runAgent(ctx, newFakeAgent(false, errors.New("agent boom")))
	})
}

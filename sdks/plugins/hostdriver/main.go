//go:build !no_go_plugin

// Command hostdriver drives the REAL Croupier plugin hosts (the sidecar
// function host and the synthetics probe controller) against one
// external plugin process given on the command line. It exists for the
// plugin SDK test suites (sdks/plugins/python/tests via pytest,
// sdks/plugins/js/test via jest): the suite builds this binary and runs
// scenarios against the reference plugins, so the proof is a full
// host⇄plugin round trip through the real go-plugin handshake — not a
// mock of either side.
//
// Usage:
//
//	hostdriver -mode func|probe -scenario <name> -command <prog> [-args a,b]
//
// -args is a comma-separated plugin argv (empty = none). Each scenario
// prints "PASS <scenario>: <detail>" or "FAIL <scenario>: <reason>" and
// exits 0/1; the assertions live here so pytest stays a thin runner.
//
// Scenarios (func mode drives funcplugin.NewHost, probe mode drives
// pluginhost.NewController — the same hosts production code uses):
//
//	func-register      describe+list: version 1.2.3 and the four declared
//	                   plugin.pyecho.* functions register with metadata
//	func-invoke        plugin.pyecho.echo maps and returns the envelope
//	func-envelope      fail_unavailable/fail_rejected translate; unknown
//	                   ids and malformed params are bad_response
//	func-timeout       slow sleep under a short call deadline reports the
//	                   plugin_timeout host degradation cause
//	probe-check-ok     a passing target maps onto the shared probe result
//	probe-check-fail   a failing target maps as ok=false with the reason
//	probe-version      the controller stamps the described plugin version
//	probe-tcp          payloadJson reaches a real TCP reference probe and
//	                   success/refused/timeout retain their distinct
//	                   target/plugin semantics
//	probe-mc-slp       the game-protocol reference probe (Minecraft SLP)
//	                   passes against a speaking server and a silent non-SLP
//	                   listener stays a plugin business failure; -target
//	                   host:port drives a REAL game server instead of the
//	                   in-process mock (PROBE-001 real-target path)
//	probe-demo-gm      the credentialed management-protocol probe (PROBE-001
//	                   DEMO track): login credentials ride secretEnv, a good
//	                   pair passes with no secret in any output, a wrong
//	                   pair stays a business failure carrying no secret, a
//	                   missing reference degrades before launch; -target
//	                   base-url drives the REAL demo stack (credentials
//	                   from DEMO_GM_USERNAME/DEMO_GM_PASSWORD)
//	probe-credentials  secretEnv references resolve and ride the Check call
//	                   across languages; a chatty plugin's echoed secret is
//	                   scrubbed from the mapped result; a missing reference
//	                   degrades with plugin_credential_missing before launch
//
// funcbench mode (hostdriver -mode funcbench -scenario bench-invoke) is a
// latency measurement tool, not an assertion scenario: it prints one
// BENCH-inline and one BENCH-plugin stats line (mean/p50/p95/max per
// call) quantifying the extra IPC the plugin hop adds over an in-process
// call; see runFuncBench for what each side measures.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/agents/sidecar/funcplugin"
	synconfig "github.com/cuihairu/croupier/agents/synthetics/config"
	"github.com/cuihairu/croupier/agents/synthetics/pluginhost"
)

func main() {
	mode := flag.String("mode", "func", "host to drive: func | probe | funcbench")
	scenario := flag.String("scenario", "", "scenario name (see the package comment)")
	command := flag.String("command", "", "plugin executable the host launches")
	args := flag.String("args", "", "comma-separated plugin argv; empty = none")
	n := flag.Int("n", 300, "funcbench: timed samples per measurement")
	warmup := flag.Int("warmup", 20, "funcbench: untimed warmup invokes before sampling")
	target := flag.String("target", "", "probe-mc-slp: host:port of a real game target; probe-demo-gm: base URL of a real demo stack (default: in-process mocks)")
	flag.Parse()

	if *scenario == "" || *command == "" {
		fmt.Fprintln(os.Stderr, "hostdriver: -scenario and -command are required")
		os.Exit(2)
	}
	var pluginArgs []string
	if strings.TrimSpace(*args) != "" {
		pluginArgs = strings.Split(*args, ",")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var err error
	switch *mode {
	case "func":
		err = runFuncScenario(ctx, *scenario, *command, pluginArgs)
	case "probe":
		err = runProbeScenario(*scenario, *command, pluginArgs, *target)
	case "funcbench":
		err = runFuncBench(ctx, *scenario, *command, pluginArgs, *n, *warmup)
	default:
		err = fmt.Errorf("unknown -mode %q", *mode)
	}
	if err != nil {
		fmt.Printf("FAIL %s: %v\n", *scenario, err)
		os.Exit(1)
	}
}

// benchStats summarises per-call wall times over one measurement.
type benchStats struct {
	N    int
	Mean time.Duration
	P50  time.Duration
	P95  time.Duration
	Max  time.Duration
}

// benchMeasure runs fn n times and summarises the per-call wall times.
func benchMeasure(n int, fn func() error) (benchStats, error) {
	if n <= 0 {
		return benchStats{}, fmt.Errorf("sample count must be positive, got %d", n)
	}
	samples := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		if err := fn(); err != nil {
			return benchStats{}, err
		}
		samples = append(samples, time.Since(start))
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	var total time.Duration
	for _, s := range samples {
		total += s
	}
	pick := func(p float64) time.Duration {
		idx := int(p * float64(len(samples)))
		if idx >= len(samples) {
			idx = len(samples) - 1
		}
		if idx < 0 {
			idx = 0
		}
		return samples[idx]
	}
	return benchStats{
		N:    n,
		Mean: total / time.Duration(n),
		P50:  pick(0.50),
		P95:  pick(0.95),
		Max:  samples[len(samples)-1],
	}, nil
}

func printBench(label string, s benchStats) {
	fmt.Printf("BENCH %s n=%d mean=%.3fms p50=%.3fms p95=%.3fms max=%.3fms\n",
		label, s.N, ms(s.Mean), ms(s.P50), ms(s.P95), ms(s.Max))
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// runFuncBench measures the extra latency the plugin hop adds to one
// function invocation: "inline" runs the reference plugin's echo work
// (JSON parse/validate/marshal) in-process as the zero-IPC baseline,
// "plugin" drives the same echo through the REAL host→plugin gRPC round
// trip, so (plugin - inline) ≈ local IPC + host dispatch + wire
// marshaling. Timing-sensitive by design, hence not a CI gate; the SDK
// suites only assert the output shape.
func runFuncBench(ctx context.Context, scenario, command string, pluginArgs []string, n, warmup int) error {
	if scenario != "bench-invoke" {
		return failf("unknown funcbench scenario %q", scenario)
	}
	if warmup < 0 {
		return failf("warmup must be >= 0, got %d", warmup)
	}

	inline, err := benchMeasure(n, func() error {
		var params struct {
			Message string `json:"message"`
		}
		if e := json.Unmarshal([]byte(`{"message":"bench"}`), &params); e != nil {
			return e
		}
		if params.Message == "" {
			return fmt.Errorf("message must be a non-empty string")
		}
		if _, e := json.Marshal(map[string]string{"message": params.Message}); e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		return failf("inline baseline: %v", err)
	}

	h, err := funcplugin.NewHost(
		funcplugin.AgentScope{GameID: "game-1", Env: "prod"},
		[]funcplugin.PluginConfig{{
			Name:    "pyecho",
			Command: command,
			Args:    pluginArgs,
			Timeout: 10 * time.Second,
		}},
		nil,
	)
	if err != nil {
		return failf("NewHost: %v", err)
	}
	if err := h.Start(ctx); err != nil {
		return failf("host start: %v", err)
	}
	defer h.Stop()

	for i := 0; i < warmup; i++ {
		if _, cause := h.Invoke(ctx, "plugin.pyecho.echo", `{"message":"bench"}`, 5*time.Second); cause != "" {
			return failf("warmup invoke %d degraded with cause %s", i, cause)
		}
	}
	plugin, err := benchMeasure(n, func() error {
		out, cause := h.Invoke(ctx, "plugin.pyecho.echo", `{"message":"bench"}`, 5*time.Second)
		if cause != "" {
			return fmt.Errorf("degraded with cause %s", cause)
		}
		if !out.OK || out.ErrorCode != "" {
			return fmt.Errorf("envelope ok=%v code=%q", out.OK, out.ErrorCode)
		}
		return nil
	})
	if err != nil {
		return failf("plugin hop: %v", err)
	}

	printBench("inline", inline)
	printBench("plugin", plugin)
	return nil
}

// failf is the scenario assertion helper: a non-nil error fails the
// scenario with the failing fact in the message.
// resolveProbeSecret returns the credential value that seeds
// HOSTDRIVER_PROBE_TOKEN for the probe-credentials boundary check. It is
// injected via HOSTDRIVER_PROBE_SECRET when the operator provides one;
// otherwise a per-run random value is generated so no fixed credential
// ever lives in the binary (C-016). The value is only a probe fixture,
// never a production credential.
func resolveProbeSecret() (string, error) {
	if injected := os.Getenv("HOSTDRIVER_PROBE_SECRET"); injected != "" {
		return injected, nil
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func failf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

func runFuncScenario(ctx context.Context, scenario, command string, pluginArgs []string) error {
	h, err := funcplugin.NewHost(
		funcplugin.AgentScope{GameID: "game-1", Env: "prod"},
		[]funcplugin.PluginConfig{{
			Name:    "pyecho",
			Command: command,
			Args:    pluginArgs,
			Timeout: 10 * time.Second,
		}},
		nil,
	)
	if err != nil {
		return failf("NewHost: %v", err)
	}
	if err := h.Start(ctx); err != nil {
		return failf("host start: %v", err)
	}
	defer h.Stop()

	switch scenario {
	case "func-register":
		want := map[string]bool{
			"plugin.pyecho.echo":             false,
			"plugin.pyecho.fail_unavailable": false,
			"plugin.pyecho.fail_rejected":    false,
			"plugin.pyecho.slow":             false,
		}
		regs := h.Registered()
		for _, reg := range regs {
			if reg.Plugin != "pyecho" {
				continue
			}
			if reg.Version != "1.2.3" {
				return failf("plugin %s described version %q, want 1.2.3", reg.Plugin, reg.Version)
			}
			if _, known := want[reg.Declared.ID]; !known {
				return failf("plugin declared unexpected function %s", reg.Declared.ID)
			}
			want[reg.Declared.ID] = true
			if reg.Metadata == nil {
				return failf("function %s registered without shared metadata", reg.Declared.ID)
			}
		}
		for id, seen := range want {
			if !seen {
				return failf("declared function %s did not register; got %d registrations", id, len(regs))
			}
		}
		fmt.Printf("PASS func-register: %d declared functions registered with shared metadata and version 1.2.3\n", len(regs))
		return nil

	case "func-invoke":
		out, cause := h.Invoke(ctx, "plugin.pyecho.echo", `{"message":"hello-from-go"}`, 5*time.Second)
		if cause != "" {
			return failf("invoke degraded with cause %s", cause)
		}
		if !out.OK || out.ErrorCode != "" {
			return failf("invoke envelope: ok=%v code=%q msg=%q", out.OK, out.ErrorCode, out.ErrorMessage)
		}
		if !strings.Contains(out.ResultJSON, "hello-from-go") {
			return failf("mapped result lost the message: %q", out.ResultJSON)
		}
		fmt.Printf("PASS func-invoke: echo carried %q back through the envelope\n", out.ResultJSON)
		return nil

	case "func-envelope":
		// Unregistered ids never reach the plugin — the host gates them
		// with a plugin_not_configured cause — so the plugin-side envelope
		// cases below are all host-routed (registered) ids.
		cases := []struct {
			id     string
			params string
			code   string
		}{
			{"plugin.pyecho.fail_unavailable", `{}`, "target_unavailable"},
			{"plugin.pyecho.fail_rejected", `{}`, "target_rejected"},
			{"plugin.pyecho.echo", `{not-json`, "bad_response"},
			{"plugin.pyecho.echo", `{"message":""}`, "bad_response"},
			{"plugin.pyecho.echo", `[]`, "bad_response"},
		}
		for _, tc := range cases {
			out, cause := h.Invoke(ctx, tc.id, tc.params, 5*time.Second)
			if cause != "" {
				return failf("%s degraded with cause %s; business failures must stay in the envelope", tc.id, cause)
			}
			if out.OK || out.ErrorCode != tc.code {
				return failf("%s: ok=%v code=%q, want ok=false code=%s", tc.id, out.OK, out.ErrorCode, tc.code)
			}
		}
		fmt.Println("PASS func-envelope: all five business failures stayed on the closed-set envelope")
		return nil

	case "func-timeout":
		started := time.Now()
		out, cause := h.Invoke(ctx, "plugin.pyecho.slow", `{"sleep_ms":15000}`, 500*time.Millisecond)
		elapsed := time.Since(started)
		if !strings.Contains(cause, "plugin_timeout") {
			return failf("short call deadline must report plugin_timeout, got cause %q ok=%v", cause, out.OK)
		}
		if elapsed > 5*time.Second {
			return failf("invoke was not bounded by the call deadline: %v", elapsed)
		}
		fmt.Printf("PASS func-timeout: call bounded in %v and reported %s\n", elapsed.Round(time.Millisecond), cause)
		return nil

	default:
		return failf("unknown func scenario %q", scenario)
	}
}

func runProbeScenario(scenario, command string, pluginArgs []string, gameTarget string) error {
	ctl := pluginhost.NewController(
		synconfig.Synthetics{
			Plugins: []synconfig.PluginConfig{{
				Name:    "probe-echo",
				Command: command,
				Args:    pluginArgs,
				Timeout: 10 * time.Second,
			}},
		},
		nil,
	)
	defer ctl.Stop()

	switch scenario {
	case "probe-check-ok":
		out := ctl.Check(context.Background(), synconfig.Target{
			Name:    "ok-target",
			Plugin:  "probe-echo",
			Timeout: 5 * time.Second,
		})
		if out.Cause != "" {
			return failf("check degraded with cause %s", out.Cause)
		}
		if !out.Result.OK || out.Result.Target != "ok-target" || out.Result.Status != 200 {
			return failf("check result: ok=%v target=%q status=%d error=%q", out.Result.OK, out.Result.Target, out.Result.Status, out.Result.Error)
		}
		if !strings.Contains(out.Detail, "probe-echo checked ok-target") {
			return failf("plugin detail lost: %q", out.Detail)
		}
		fmt.Printf("PASS probe-check-ok: ok-target passed with status %d and detail\n", out.Result.Status)
		return nil

	case "probe-check-fail":
		out := ctl.Check(context.Background(), synconfig.Target{
			Name:    "fail-target",
			Plugin:  "probe-echo",
			Timeout: 5 * time.Second,
		})
		if out.Cause != "" {
			return failf("a business failure must stay out of the degradation causes, got %s", out.Cause)
		}
		if out.Result.OK || out.Result.Status != 500 || !strings.Contains(out.Result.Error, "synthetic probe failure") {
			return failf("check result: ok=%v status=%d error=%q", out.Result.OK, out.Result.Status, out.Result.Error)
		}
		fmt.Println("PASS probe-check-fail: fail-target reported ok=false with the synthetic reason")
		return nil

	case "probe-version":
		// Version reports the described metadata of a started process, so
		// the scenario runs one check first to bring the plugin up.
		out := ctl.Check(context.Background(), synconfig.Target{
			Name:    "ok-target",
			Plugin:  "probe-echo",
			Timeout: 5 * time.Second,
		})
		if out.Cause != "" {
			return failf("warmup check degraded with cause %s", out.Cause)
		}
		version := ctl.Version("probe-echo")
		if !strings.Contains(version, "1.0.0") {
			return failf("controller stamped version %q, want it to contain 1.0.0", version)
		}
		fmt.Printf("PASS probe-version: controller stamped %q\n", version)
		return nil

	case "probe-tcp":
		listener, listenErr := net.Listen("tcp", "127.0.0.1:0")
		if listenErr != nil {
			return fmt.Errorf("start local TCP target: %w", listenErr)
		}
		defer listener.Close()
		_, portStr, _ := net.SplitHostPort(listener.Addr().String())
		port, _ := strconv.Atoi(portStr)
		payload := fmt.Sprintf(`{"host":"127.0.0.1","port":%d}`, port)

		check := func(name string, timeoutMS int) pluginhost.CheckOutcome {
			return ctl.Check(context.Background(), synconfig.Target{
				Name:        name,
				Plugin:      "probe-echo",
				Timeout:     time.Duration(timeoutMS) * time.Millisecond,
				PayloadJSON: payload,
			})
		}

		open := check("tcp-open", 5000)
		if open.Cause != "" {
			return failf("open TCP check degraded with cause %s", open.Cause)
		}
		if !open.Result.OK || open.Result.Status != 200 {
			return failf("open TCP check: ok=%v status=%d detail=%q error=%q", open.Result.OK, open.Result.Status, open.Detail, open.Result.Error)
		}

		var closedPort int
		closedListener, closeErr := net.Listen("tcp", "127.0.0.1:0")
		if closeErr != nil {
			return fmt.Errorf("reserve closed TCP port: %w", closeErr)
		}
		_, closedPortStr, _ := net.SplitHostPort(closedListener.Addr().String())
		closedPort, _ = strconv.Atoi(closedPortStr)
		closedListener.Close()

		closedPayload := fmt.Sprintf(`{"host":"127.0.0.1","port":%d}`, closedPort)
		closed := ctl.Check(context.Background(), synconfig.Target{
			Name: "tcp-refused", Plugin: "probe-echo", Timeout: 2 * time.Second,
			PayloadJSON: closedPayload,
		})
		if closed.Cause != "" {
			return failf("refused TCP check degraded with cause %s", closed.Cause)
		}
		if closed.Result.OK || !strings.Contains(strings.ToLower(closed.Result.Error), "refused") {
			return failf("refused TCP check: ok=%v error=%q", closed.Result.OK, closed.Result.Error)
		}

		controllerCall := func(timeoutMS int, payload string) pluginhost.CheckOutcome {
			return ctl.Check(context.Background(), synconfig.Target{
				Name: "tcp-cancel", Plugin: "probe-echo", Timeout: time.Duration(timeoutMS) * time.Millisecond,
				PayloadJSON: payload,
			})
		}
		timedOut := controllerCall(80, `{"sleep_ms":1000}`)
		if !strings.Contains(timedOut.Cause, pluginhost.CauseTimeout) {
			return failf("timeout cause=%q want prefix %q", timedOut.Cause, pluginhost.CauseTimeout)
		}
		fmt.Printf("PASS probe-tcp: payload reached plugin; open=%v refused=%q timeout=%q\n", open.Result.OK, closed.Result.Error, timedOut.Cause)
		return nil

	case "probe-mc-slp":
		// Game-protocol reference probe (Minecraft SLP, PROBE-001):
		// Describe/Check against a speaking game server, and the
		// guarantee that a silent non-SLP listener stays a plugin
		// business failure rather than a host degradation. With
		// -target host:port the scenario drives a REAL game server
		// (assertions stay generic: version/protocol present);
		// without it an in-process mock SLP server asserts exact
		// values so SDK suites stay hermetic.
		addr := gameTarget
		genericAssertions := false
		if strings.TrimSpace(addr) == "" {
			mockAddr, stopMock, mockErr := startMockSLPServer(mcMockStatus)
			if mockErr != nil {
				return fmt.Errorf("start mock SLP server: %w", mockErr)
			}
			defer stopMock()
			addr = mockAddr
		} else {
			genericAssertions = true
		}
		host, portStr, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			return fmt.Errorf("slp target %q: %w", addr, splitErr)
		}
		port, _ := strconv.Atoi(portStr)
		payload := fmt.Sprintf(`{"host":%q,"port":%d}`, host, port)
		ok := ctl.Check(context.Background(), synconfig.Target{
			Name: "mc-slp", Plugin: "probe-echo", Timeout: 5 * time.Second, PayloadJSON: payload,
		})
		if ok.Cause != "" {
			return failf("slp check degraded with cause %s", ok.Cause)
		}
		if !ok.Result.OK || ok.Result.Status != 200 {
			return failf("slp check: ok=%v status=%d error=%q", ok.Result.OK, ok.Result.Status, ok.Result.Error)
		}
		if genericAssertions {
			if !strings.Contains(ok.Detail, "version=") || !strings.Contains(ok.Detail, "protocol=") {
				return failf("real-target slp detail missing version/protocol: %q", ok.Detail)
			}
			fmt.Printf("PASS probe-mc-slp: real game target %s answered: %s\n", addr, ok.Detail)
			return nil
		}
		for _, want := range []string{"version=mcslp-mock-1.0", "protocol=769", "players=3/20"} {
			if !strings.Contains(ok.Detail, want) {
				return failf("mock SLP detail drifted: %q missing %q", ok.Detail, want)
			}
		}
		silentAddr, stopSilent, silentErr := startSilentListener()
		if silentErr != nil {
			return fmt.Errorf("start silent listener: %w", silentErr)
		}
		defer stopSilent()
		silentHost, silentPortStr, _ := net.SplitHostPort(silentAddr)
		silentPort, _ := strconv.Atoi(silentPortStr)
		silent := ctl.Check(context.Background(), synconfig.Target{
			Name: "mc-silent", Plugin: "probe-echo", Timeout: 800 * time.Millisecond,
			PayloadJSON: fmt.Sprintf(`{"host":%q,"port":%d}`, silentHost, silentPort),
		})
		if silent.Cause != "" {
			return failf("silent non-SLP target must stay a business failure, got degradation cause %s", silent.Cause)
		}
		if silent.Result.OK {
			return failf("silent non-SLP target must not pass")
		}
		fmt.Printf("PASS probe-mc-slp: game-protocol pass ok=%v (%q); silent non-SLP failure ok=%v\n",
			ok.Result.OK, ok.Detail, silent.Result.OK)
		return nil

	case "probe-demo-gm":
		// Credentialed management-protocol probe (PROBE-001 DEMO track,
		// per the 2026-12-04 user direction): a username/password pair
		// rides secretEnv into the Check call, then the plugin logs in and
		// verifies an authenticated read-only endpoint — the shape of a
		// game studio's private management API. Without -target an
		// in-process mock asserts the exact contract (the mock credential
		// pair is per-run random, C-016); with -target <base-url> the
		// scenario drives the REAL demo stack, whose bootstrap credentials
		// come from DEMO_GM_USERNAME/DEMO_GM_PASSWORD in the driver
		// environment.
		secretEnv := []string{"DEMO_GM_USERNAME", "DEMO_GM_PASSWORD"}
		baseURL := strings.TrimSpace(gameTarget)
		if baseURL == "" {
			mockUser := "demo-admin"
			mockPass, err := resolveProbeSecret()
			if err != nil {
				return fmt.Errorf("resolve mock credential: %w", err)
			}
			mock := startMockDemoGM(mockUser, mockPass)
			defer mock.Close()
			baseURL = mock.URL

			if err := os.Setenv("DEMO_GM_USERNAME", mockUser); err != nil {
				return fmt.Errorf("set credential env: %w", err)
			}
			if err := os.Setenv("DEMO_GM_PASSWORD", mockPass); err != nil {
				return fmt.Errorf("set credential env: %w", err)
			}
			defer func() {
				_ = os.Unsetenv("DEMO_GM_USERNAME")
				_ = os.Unsetenv("DEMO_GM_PASSWORD")
			}()

			// Leg 1: good credentials pass; the password and the token
			// body must stay out of every mapped output field.
			ok := ctl.Check(context.Background(), synconfig.Target{
				Name: "demo-gm", Plugin: "probe-echo", Timeout: 5 * time.Second,
				PayloadJSON: fmt.Sprintf(`{"url":%q}`, baseURL), SecretEnv: secretEnv,
			})
			if ok.Cause != "" {
				return failf("credentialed check degraded with cause %s", ok.Cause)
			}
			if !ok.Result.OK || ok.Result.Status != 200 {
				return failf("demo-gm check: ok=%v status=%d error=%q", ok.Result.OK, ok.Result.Status, ok.Result.Error)
			}
			if !strings.Contains(ok.Detail, "verified /api/v1/games") {
				return failf("demo-gm detail missing the verify step: %q", ok.Detail)
			}
			if strings.Contains(ok.Detail, mockPass) {
				return failf("detail carried the raw password: %q", ok.Detail)
			}

			// Leg 2: wrong credentials stay a business failure (empty
			// cause) carrying neither the wrong nor the accepted secret.
			wrongPass, err := resolveProbeSecret()
			for err == nil && wrongPass == mockPass {
				wrongPass, err = resolveProbeSecret()
			}
			if err != nil {
				return fmt.Errorf("resolve wrong credential: %w", err)
			}
			if err := os.Setenv("DEMO_GM_PASSWORD", wrongPass); err != nil {
				return fmt.Errorf("set credential env: %w", err)
			}
			bad := ctl.Check(context.Background(), synconfig.Target{
				Name: "demo-gm-bad", Plugin: "probe-echo", Timeout: 5 * time.Second,
				PayloadJSON: fmt.Sprintf(`{"url":%q}`, baseURL), SecretEnv: secretEnv,
			})
			_ = os.Setenv("DEMO_GM_PASSWORD", mockPass) // restore for the missing-ref leg's env hygiene
			if bad.Cause != "" {
				return failf("wrong credentials must stay a business failure, got cause %s", bad.Cause)
			}
			if bad.Result.OK {
				return failf("wrong credentials must not pass")
			}
			if !strings.Contains(bad.Result.Error, "login status=401") {
				return failf("wrong-credential error missing login status: %q", bad.Result.Error)
			}
			for _, out := range []string{bad.Result.Error, bad.Detail, ok.Detail} {
				if strings.Contains(out, mockPass) || strings.Contains(out, wrongPass) {
					return failf("output carried a raw secret: %q", out)
				}
			}

			// Leg 3: a missing reference degrades before launch.
			missing := ctl.Check(context.Background(), synconfig.Target{
				Name: "demo-gm-missing", Plugin: "probe-echo", Timeout: 5 * time.Second,
				PayloadJSON: fmt.Sprintf(`{"url":%q}`, baseURL),
				SecretEnv:   []string{"DEMO_GM_USERNAME", "DEMO_GM_PASSWORD_MISSING"},
			})
			if !strings.HasPrefix(missing.Cause, pluginhost.CauseCredentialMissing) {
				return failf("missing reference: cause=%q", missing.Cause)
			}
			if missing.Result.OK {
				return failf("missing credential must not fabricate a result: %+v", missing.Result)
			}
			fmt.Printf("PASS probe-demo-gm: login ok=%v (%q); wrong-password business failure (%q); missing ref cause=%q\n",
				ok.Result.OK, ok.Detail, bad.Result.Error, missing.Cause)
			return nil
		}
		// Real demo stack: the bootstrap credentials must already be in
		// the driver environment (never a fixed literal in this binary).
		if os.Getenv("DEMO_GM_USERNAME") == "" || os.Getenv("DEMO_GM_PASSWORD") == "" {
			return failf("real target %s needs DEMO_GM_USERNAME and DEMO_GM_PASSWORD in the driver environment", baseURL)
		}
		ok := ctl.Check(context.Background(), synconfig.Target{
			Name: "demo-gm", Plugin: "probe-echo", Timeout: 10 * time.Second,
			PayloadJSON: fmt.Sprintf(`{"url":%q}`, baseURL), SecretEnv: secretEnv,
		})
		if ok.Cause != "" {
			return failf("credentialed check degraded with cause %s", ok.Cause)
		}
		if !ok.Result.OK || ok.Result.Status != 200 {
			return failf("real demo-gm check: ok=%v status=%d error=%q", ok.Result.OK, ok.Result.Status, ok.Result.Error)
		}
		if strings.Contains(ok.Detail, os.Getenv("DEMO_GM_PASSWORD")) {
			return failf("detail carried the raw password: %q", ok.Detail)
		}
		if !strings.Contains(ok.Detail, "verified") {
			return failf("real demo-gm detail missing the verify step: %q", ok.Detail)
		}
		fmt.Printf("PASS probe-demo-gm: real demo target %s answered: %s\n", baseURL, ok.Detail)
		return nil

	case "probe-icmp-capability":
		out := ctl.Check(context.Background(), synconfig.Target{
			Name:        "icmp-capability",
			Plugin:      "probe-echo",
			Timeout:     5 * time.Second,
			PayloadJSON: `{"host":"127.0.0.1","count":1,"force_capability_error":true}`,
		})
		if out.Cause != "" {
			return failf("capability check degraded with cause %s", out.Cause)
		}
		if out.Result.OK || !strings.Contains(out.Result.Error, "capability") {
			return failf("capability check: ok=%v error=%q detail=%q", out.Result.OK, out.Result.Error, out.Detail)
		}
		fmt.Printf("PASS probe-icmp-capability: explicit capability failure = %q\n", out.Result.Error)
		return nil

	case "probe-credentials":
		// The credential boundary (todo.md:36) end to end against the
		// real subprocess: references resolve from the host environment
		// and reach the plugin on the Check call; anything the plugin
		// echoes back is scrubbed; missing references degrade before
		// launch. The reference plugins (Go echoprobe / Python / JS
		// probe_echo) mirror the cred/leak target semantics. The probe
		// secret is injected via HOSTDRIVER_PROBE_SECRET (or generated
		// per run) so no fixed credential lives in the binary (C-016).
		secret, err := resolveProbeSecret()
		if err != nil {
			return fmt.Errorf("resolve probe secret: %w", err)
		}
		if err := os.Setenv("HOSTDRIVER_PROBE_TOKEN", secret); err != nil {
			return fmt.Errorf("set credential env: %w", err)
		}
		defer os.Unsetenv("HOSTDRIVER_PROBE_TOKEN")

		check := func(name string, env []string) pluginhost.CheckOutcome {
			return ctl.Check(context.Background(), synconfig.Target{
				Name: name, Plugin: "probe-echo", Timeout: 5 * time.Second, SecretEnv: env,
			})
		}

		delivered := check("cred-target", []string{"HOSTDRIVER_PROBE_TOKEN"})
		if delivered.Cause != "" {
			return failf("credentialed check degraded with cause %s", delivered.Cause)
		}
		if !strings.Contains(delivered.Detail, "1 credential(s)") {
			return failf("plugin did not receive the credential: detail=%q", delivered.Detail)
		}
		if strings.Contains(delivered.Detail, secret) {
			return failf("detail carried the raw secret: %q", delivered.Detail)
		}

		leaked := check("leak-target", []string{"HOSTDRIVER_PROBE_TOKEN"})
		if leaked.Cause != "" {
			return failf("a plugin-echoed secret must not degrade: %q", leaked.Cause)
		}
		if leaked.Result.OK {
			return failf("leak-target should be a business failure: %+v", leaked.Result)
		}
		if strings.Contains(leaked.Result.Error, secret) || strings.Contains(leaked.Detail, secret) {
			return failf("host mapped the raw secret through: error=%q detail=%q", leaked.Result.Error, leaked.Detail)
		}
		if !strings.Contains(leaked.Result.Error, "[redacted]") || !strings.Contains(leaked.Detail, "[redacted]") {
			return failf("expected scrubbed marker: error=%q detail=%q", leaked.Result.Error, leaked.Detail)
		}

		missing := check("cred-target", []string{"HOSTDRIVER_PROBE_TOKEN_MISSING"})
		if !strings.HasPrefix(missing.Cause, pluginhost.CauseCredentialMissing) || strings.Contains(missing.Cause, secret) {
			return failf("missing reference: cause=%q", missing.Cause)
		}
		if missing.Result.OK {
			return failf("missing credential must not fabricate a result: %+v", missing.Result)
		}
		fmt.Printf("PASS probe-credentials: delivered=%q redacted=%q missing=%q\n", delivered.Detail, leaked.Result.Error, missing.Cause)
		return nil

	default:
		return failf("unknown probe scenario %q", scenario)
	}
}

// mcMockStatus is the canned SLP status JSON the in-process mock serves.
const mcMockStatus = `{"version":{"name":"mcslp-mock-1.0","protocol":769},` +
	`"players":{"online":3,"max":20},"description":{"text":"hostdriver mock"}}`

// mockDemoGMToken is the token the mock demo-gm server hands out on a good
// login; the verify endpoint requires exactly this Bearer value. Mock-only
// fixture (the real stack issues its own JWTs).
const mockDemoGMToken = "mock-demo-token-0123456789"

// startMockDemoGM serves the authenticated operator-protocol surface the
// demo-gm probe speaks: POST /api/v1/auth/login accepting exactly one
// credential pair, and GET /api/v1/games requiring the Bearer token a good
// login returned (anything else 401/404 like the real stack).
func startMockDemoGM(user, pass string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Username == user && body.Password == pass {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"token":"` + mockDemoGMToken + `","user":{"username":"` + user + `","roles":["admin"]}}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/games":
			if r.Header.Get("Authorization") == "Bearer "+mockDemoGMToken {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"items":[],"total":0}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// startMockSLPServer serves two varint-framed reads (handshake, status
// request) then one canned status response frame, mirroring the protocol
// framing of core/healthprobe/games/minecraft.
func startMockSLPServer(statusJSON string) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				if _, _, err := slpReadFrame(c); err != nil {
					return
				}
				if _, _, err := slpReadFrame(c); err != nil {
					return
				}
				data := []byte{0x00}
				data = slpAppendVarInt(data, uint32(len(statusJSON)))
				data = append(data, statusJSON...)
				frame := slpAppendVarInt(nil, uint32(len(data)))
				frame = append(frame, data...)
				_, _ = c.Write(frame)
			}(conn)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }, nil
}

// startSilentListener accepts connections and never speaks: game-protocol
// reads must time out into a plugin business failure.
func startSilentListener() (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				time.Sleep(time.Minute)
				_ = c.Close()
			}(conn)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }, nil
}

func slpAppendVarInt(b []byte, v uint32) []byte {
	for {
		if v&^0x7F == 0 {
			return append(b, byte(v))
		}
		b = append(b, byte(v&0x7F)|0x80)
		v >>= 7
	}
}

func slpReadFrame(c net.Conn) (byte, []byte, error) {
	var lenBytes []byte
	one := make([]byte, 1)
	for i := 0; i < 5; i++ {
		if _, err := io.ReadFull(c, one); err != nil {
			return 0, nil, err
		}
		lenBytes = append(lenBytes, one[0])
		if one[0]&0x80 == 0 {
			break
		}
	}
	length, err := slpReadVarInt(bytes.NewReader(lenBytes))
	if err != nil {
		return 0, nil, err
	}
	if length == 0 || length > 64*1024 {
		return 0, nil, fmt.Errorf("bad frame length %d", length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c, payload); err != nil {
		return 0, nil, err
	}
	return payload[0], payload[1:], nil
}

func slpReadVarInt(r *bytes.Reader) (uint32, error) {
	var result uint32
	for i := 0; i < 5; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		result |= uint32(b&0x7F) << (7 * i)
		if b&0x80 == 0 {
			return result, nil
		}
	}
	return 0, io.ErrUnexpectedEOF
}

//go:build !no_go_plugin

// Command demogmprobe is the credentialed game-management-protocol probe
// plugin (todo PROBE-001, DEMO verification track per the 2026-12-04 user
// direction). It speaks an authenticated operator HTTP protocol — POST
// /api/v1/auth/login with a username/password pair, then an authenticated
// read-only GET — exactly the shape of a game studio's private management
// API. The Croupier demo stack (docker compose demo, bootstrap admin
// account) stands in for the studio-provided protocol+credentials pair
// that remains the user-gated part of PROBE-001.
//
// Build locally, then reference the binary from a synthetics-agent config
// via synthetics.plugins[].command:
//
//	go build ./agents/synthetics/pluginhost/examples/demogmprobe
//
// Host payload: {"url": "http://127.0.0.1:18780", "verifyPath":
// "/api/v1/games"} — verifyPath optional, defaulting to /api/v1/games.
//
// Credentials ride the Check call only (todo.md:36 boundary): the host
// resolves secretEnv references and delivers {username, password}; the
// plugin uses them in-process and never echoes them — detail reports the
// username (an identifier, not a secret) and the token's byte length, and
// error strings are status/transport facts only.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cuihairu/croupier/agents/synthetics/pluginhost"
)

type demoGMProbe struct{}

func (p *demoGMProbe) Describe(context.Context) (string, string, error) {
	return "probe-demo-gm", "1.0.0", nil
}

type demoGMPayload struct {
	URL        string `json:"url"`
	VerifyPath string `json:"verifyPath"`
}

func (p *demoGMProbe) Check(ctx context.Context, in pluginhost.CheckInput) (pluginhost.CheckOutput, error) {
	start := time.Now()
	now := func() time.Time { return time.Now() }
	fail := func(detail, format string, args ...any) pluginhost.CheckOutput {
		return pluginhost.CheckOutput{
			OK:      false,
			Latency: time.Since(start),
			Detail:  detail,
			Error:   fmt.Sprintf(format, args...),
			At:      now(),
		}
	}

	var payload demoGMPayload
	if err := json.Unmarshal([]byte(in.PayloadJSON), &payload); err != nil {
		return fail("probe-demo-gm payload parse",
			"configuration: payload must be JSON with url (verifyPath optional, default /api/v1/games)"), nil
	}
	base := strings.TrimRight(strings.TrimSpace(payload.URL), "/")
	if base == "" {
		return fail("probe-demo-gm payload parse",
			"configuration: payload must contain url (verifyPath optional, default /api/v1/games)"), nil
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fail("probe-demo-gm payload parse",
			"configuration: url must be an absolute http(s) address"), nil
	}
	verifyPath := payload.VerifyPath
	if strings.TrimSpace(verifyPath) == "" {
		verifyPath = "/api/v1/games"
	}
	if !strings.HasPrefix(verifyPath, "/") {
		return fail("probe-demo-gm payload parse",
			"configuration: verifyPath must start with /"), nil
	}

	// Credential keys are the secretEnv reference names the host resolved
	// (controller.resolveCredentials keys the map by env var name).
	username, password := in.Credentials["DEMO_GM_USERNAME"], in.Credentials["DEMO_GM_PASSWORD"]
	if username == "" || password == "" {
		return fail("probe-demo-gm credentials",
			"configuration: credentials must provide DEMO_GM_USERNAME and DEMO_GM_PASSWORD (secretEnv references)"), nil
	}

	// Internal budget is 80% of the host deadline so the plugin answers
	// before the host-side degradation races it (mcslpprobe precedent).
	budget := in.Timeout * 4 / 5
	if budget < 50*time.Millisecond {
		budget = in.Timeout
	}
	client := &http.Client{Timeout: budget}

	// Step 1: credential login. The request body carries the password, so
	// transport errors are reported without it.
	loginBody, _ := json.Marshal(map[string]string{"username": username, "password": password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/auth/login", bytes.NewReader(loginBody))
	if err != nil {
		return fail("probe-demo-gm login", "login request: %v", err), nil
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fail("probe-demo-gm login", "login transport: %v", err), nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail("probe-demo-gm login", "login status=%d", resp.StatusCode), nil
	}
	var loginOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &loginOut); err != nil || loginOut.Token == "" {
		return fail("probe-demo-gm login", "login response missing token"), nil
	}

	// Step 2: authenticated read-only GM verification. The Bearer token
	// stays in the request header only; detail reports its size, not it.
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, base+verifyPath, nil)
	if err != nil {
		return fail("probe-demo-gm verify", "verify request: %v", err), nil
	}
	req2.Header.Set("Authorization", "Bearer "+loginOut.Token)
	resp2, err := client.Do(req2)
	if err != nil {
		return fail("probe-demo-gm verify", "verify transport: %v", err), nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp2.Body, 1<<20))
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		return fail("probe-demo-gm verify", "verify status=%d", resp2.StatusCode), nil
	}

	// Detail carries no credential material: the username would only be
	// scrubbed to [redacted] by the host anyway, so it is omitted; the
	// token appears as its byte length.
	detail := fmt.Sprintf("probe-demo-gm login ok verified %s status=200 token=%dB",
		verifyPath, len(loginOut.Token))
	return pluginhost.CheckOutput{
		OK:      true,
		Status:  200,
		Latency: time.Since(start),
		Detail:  detail,
		At:      now(),
	}, nil
}

func main() { pluginhost.Serve(&demoGMProbe{}) }

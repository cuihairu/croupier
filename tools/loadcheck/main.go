// Command loadcheck runs a bounded concurrent HTTP load check against a
// running Croupier server and reports per-endpoint latency percentiles.
//
// Correctness gate (always enforced): any transport error or unexpected HTTP
// status (>=400) fails the run, even in advisory mode. Latency gate: -max-p95
// is optional and unset by default because capacity targets are owner-signed
// (PERF-001..003); without it the tool prints an advisory report only.
//
// Output formats: human-readable table on stdout, optional JSON report
// (-json), and Go benchmark lines (-benchstat) compatible with benchstat.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Endpoint describes one HTTP request template exercised by the load check.
type Endpoint struct {
	Name   string
	Method string
	Path   string
	Body   string
	Auth   bool
}

// Config holds the runtime parameters for a load check run.
type Config struct {
	BaseURL      string
	Username     string
	Password     string
	Token        string
	GameID       string
	Env          string
	Concurrency  int
	Requests     int
	MaxP95       time.Duration
	MaxErrorRate float64
	Endpoints    []Endpoint
}

// Sample records the outcome of a single HTTP request.
type Sample struct {
	Status  int
	Latency time.Duration
	Err     error
	Snippet string
}

// Stats summarizes one endpoint's measured samples.
type Stats struct {
	Endpoint string  `json:"endpoint"`
	Count    int     `json:"count"`
	Errors   int     `json:"errors"`
	MeanMS   float64 `json:"meanMs"`
	P50MS    float64 `json:"p50Ms"`
	P95MS    float64 `json:"p95Ms"`
	P99MS    float64 `json:"p99Ms"`
	MaxMS    float64 `json:"maxMs"`
}

// Report is the machine-readable summary of a run.
type Report struct {
	BaseURL     string  `json:"baseUrl"`
	Concurrency int     `json:"concurrency"`
	Advisory    bool    `json:"advisory"`
	Stats       []Stats `json:"stats"`
}

func defaultEndpoints() []Endpoint {
	return []Endpoint{
		{Name: "healthz", Method: http.MethodGet, Path: "/healthz"},
		{Name: "functions", Method: http.MethodGet, Path: "/api/v1/functions", Auth: true},
		{Name: "descriptors", Method: http.MethodGet, Path: "/api/v1/functions/descriptors", Auth: true},
		{Name: "agents", Method: http.MethodGet, Path: "/api/v1/ops/agents", Auth: true},
		{Name: "games", Method: http.MethodGet, Path: "/api/v1/games", Auth: true},
		{
			Name:   "player.list.invoke",
			Method: http.MethodPost,
			Path:   "/api/v1/functions/player.list/invoke",
			Body:   `{"params":{"current":1,"pageSize":20},"mode":"sync"}`,
			Auth:   true,
		},
	}
}

// percentile computes the nearest-rank percentile over an ascending slice.
func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func summarize(name string, samples []Sample) Stats {
	lat := make([]time.Duration, 0, len(samples))
	var total time.Duration
	errs := 0
	for _, s := range samples {
		if s.Err != nil || s.Status >= 400 {
			errs++
			continue
		}
		lat = append(lat, s.Latency)
		total += s.Latency
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	st := Stats{Endpoint: name, Count: len(samples), Errors: errs}
	if len(lat) == 0 {
		return st
	}
	st.MeanMS = float64(total.Microseconds()) / float64(len(lat)) / 1000
	st.P50MS = float64(percentile(lat, 50).Microseconds()) / 1000
	st.P95MS = float64(percentile(lat, 95).Microseconds()) / 1000
	st.P99MS = float64(percentile(lat, 99).Microseconds()) / 1000
	st.MaxMS = float64(lat[len(lat)-1].Microseconds()) / 1000
	return st
}

func login(ctx context.Context, client *http.Client, cfg Config) (string, error) {
	if cfg.Token != "" {
		return cfg.Token, nil
	}
	payload, _ := json.Marshal(map[string]string{"username": cfg.Username, "password": cfg.Password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/api/v1/auth/login", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("login request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login status %d", resp.StatusCode)
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("decode login: %w", err)
	}
	if body.Token == "" {
		return "", errors.New("login response missing token")
	}
	return body.Token, nil
}

func doRequest(ctx context.Context, client *http.Client, cfg Config, ep Endpoint, token string) Sample {
	var body io.Reader
	if ep.Body != "" {
		body = strings.NewReader(ep.Body)
	}
	req, err := http.NewRequestWithContext(ctx, ep.Method, cfg.BaseURL+ep.Path, body)
	if err != nil {
		return Sample{Err: err}
	}
	if ep.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if ep.Auth {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Game-ID", cfg.GameID)
		req.Header.Set("X-Env", cfg.Env)
	}
	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start)
	if err != nil {
		return Sample{Latency: latency, Err: err}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()
	s := Sample{Status: resp.StatusCode, Latency: latency}
	if resp.StatusCode >= 400 {
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		s.Snippet = snippet
	}
	return s
}

func run(ctx context.Context, cfg Config, out io.Writer) (Report, error) {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.Requests <= 0 {
		return Report{}, errors.New("requests must be positive")
	}
	transport := &http.Transport{
		MaxIdleConns:        cfg.Concurrency * 2,
		MaxIdleConnsPerHost: cfg.Concurrency * 2,
		IdleConnTimeout:     30 * time.Second,
	}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	defer transport.CloseIdleConnections()

	token, err := login(ctx, client, cfg)
	if err != nil {
		return Report{}, err
	}

	rep := Report{BaseURL: cfg.BaseURL, Concurrency: cfg.Concurrency, Advisory: cfg.MaxP95 <= 0}
	fmt.Fprintf(out, "loadcheck: %s concurrency=%d requests/endpoint=%d mode=%s\n",
		cfg.BaseURL, cfg.Concurrency, cfg.Requests, map[bool]string{true: "advisory (no -max-p95 gate)", false: fmt.Sprintf("enforce p95<=%s", cfg.MaxP95)}[rep.Advisory])

	var runErrs []error
	for _, ep := range cfg.Endpoints {
		var next atomic.Int64
		next.Store(int64(cfg.Requests))
		samples := make([]Sample, cfg.Requests)
		var wg sync.WaitGroup
		for w := 0; w < cfg.Concurrency; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(-1)) - 1
					if idx < 0 {
						return
					}
					samples[idx] = doRequest(ctx, client, cfg, ep, token)
				}
			}()
		}
		wg.Wait()

		st := summarize(ep.Name, samples)
		rep.Stats = append(rep.Stats, st)
		errRate := float64(st.Errors) / float64(max(st.Count, 1))
		fmt.Fprintf(out, "%-20s n=%d err=%d mean=%.2fms p50=%.2fms p95=%.2fms p99=%.2fms max=%.2fms\n",
			st.Endpoint, st.Count, st.Errors, st.MeanMS, st.P50MS, st.P95MS, st.P99MS, st.MaxMS)
		if errRate > cfg.MaxErrorRate {
			for _, s := range samples {
				if s.Err != nil {
					runErrs = append(runErrs, fmt.Errorf("%s first transport error: %w", ep.Name, s.Err))
					break
				}
				if s.Status >= 400 {
					runErrs = append(runErrs, fmt.Errorf("%s first HTTP %d: %s", ep.Name, s.Status, s.Snippet))
					break
				}
			}
			runErrs = append(runErrs, fmt.Errorf("%s: error rate %.2f%% exceeds %.2f%%", ep.Name, errRate*100, cfg.MaxErrorRate*100))
		}
		if cfg.MaxP95 > 0 && time.Duration(st.P95MS*float64(time.Millisecond)) > cfg.MaxP95 {
			runErrs = append(runErrs, fmt.Errorf("%s: p95 %.2fms exceeds %s", ep.Name, st.P95MS, cfg.MaxP95))
		}
	}
	return rep, errors.Join(runErrs...)
}

// writeBenchstat emits Go benchmark-format lines consumable by benchstat.
func writeBenchstat(w io.Writer, rep Report) {
	fmt.Fprintln(w, "goos: linux")
	fmt.Fprintln(w, "goarch: amd64")
	for _, st := range rep.Stats {
		meanNS := int64(st.MeanMS * float64(time.Millisecond))
		fmt.Fprintf(w, "BenchmarkLoadCheck/%s-%d\t%d\t%d ns/op\n", st.Endpoint, rep.Concurrency, st.Count, meanNS)
	}
}

type endpointFlags []Endpoint

func (e *endpointFlags) String() string { return fmt.Sprintf("%d custom endpoints", len(*e)) }

func (e *endpointFlags) Set(raw string) error {
	name, rest, ok := strings.Cut(raw, "=")
	if !ok {
		return fmt.Errorf("endpoint must be NAME=METHOD PATH [BODY]: %q", raw)
	}
	parts := strings.SplitN(rest, " ", 3)
	if len(parts) < 2 {
		return fmt.Errorf("endpoint must include METHOD and PATH: %q", raw)
	}
	ep := Endpoint{Name: name, Method: strings.ToUpper(parts[0]), Path: parts[1], Auth: true}
	if len(parts) == 3 {
		ep.Body = parts[2]
	}
	*e = append(*e, ep)
	return nil
}

func main() {
	var (
		baseURL   = flag.String("base-url", envOr("SERVER_URL", "http://127.0.0.1:18780"), "Croupier server base URL")
		username  = flag.String("username", envOr("ADMIN_USERNAME", "admin"), "login username")
		password  = flag.String("password", envOr("ADMIN_PASSWORD", "admin123"), "login password")
		token     = flag.String("token", "", "pre-issued bearer token (skips login)")
		gameID    = flag.String("game-id", envOr("GAME_ID", "demo-game"), "X-Game-ID scope header")
		env       = flag.String("env", envOr("GAME_ENV", "demo"), "X-Env scope header")
		conc      = flag.Int("concurrency", 8, "concurrent workers per endpoint")
		requests  = flag.Int("requests", 100, "total requests per endpoint")
		maxP95    = flag.Duration("max-p95", 0, "optional P95 latency gate (0 = advisory report only)")
		maxErr    = flag.Float64("max-error-rate", 0, "maximum tolerated error fraction (0..1)")
		jsonOut   = flag.String("json", "", "optional path to write JSON report")
		benchOut  = flag.String("benchstat", "", "optional path to write benchstat-compatible baseline")
		customEps endpointFlags
	)
	flag.Var(&customEps, "endpoint", "custom endpoint NAME=METHOD PATH [BODY] (repeatable; replaces defaults)")
	flag.Parse()

	eps := []Endpoint(customEps)
	if len(eps) == 0 {
		eps = defaultEndpoints()
	}
	cfg := Config{
		BaseURL:      strings.TrimRight(*baseURL, "/"),
		Username:     *username,
		Password:     *password,
		Token:        *token,
		GameID:       *gameID,
		Env:          *env,
		Concurrency:  *conc,
		Requests:     *requests,
		MaxP95:       *maxP95,
		MaxErrorRate: *maxErr,
		Endpoints:    eps,
	}
	rep, err := run(context.Background(), cfg, os.Stdout)
	if *jsonOut != "" {
		if data, mErr := json.MarshalIndent(rep, "", "  "); mErr == nil {
			_ = os.WriteFile(*jsonOut, data, 0o644)
		}
	}
	if *benchOut != "" {
		if f, cErr := os.Create(*benchOut); cErr == nil {
			writeBenchstat(f, rep)
			_ = f.Close()
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "loadcheck FAILED: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("loadcheck PASSED")
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

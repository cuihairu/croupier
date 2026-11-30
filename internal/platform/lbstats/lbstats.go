// Package lbstats provides a read-only proxy for LB monitoring: it forwards
// a restricted set of PromQL queries to the configured Prometheus
// (ops.prometheusUrl / CROUPIER_LB_PROMETHEUS_URL).
// The allowlist limits queries to LB monitoring metric prefixes
// (docs/operations/load-balancing.md, "LB monitoring" section); platform
// RBAC authorization happens in the upper handler; the whole feature is
// hidden when no Prometheus is configured.
package lbstats

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Metric prefixes allowed for proxied queries (LB monitoring domain, guards
// against arbitrary PromQL/SSRF abuse).
var allowedMetricPrefixes = []string{
	"haproxy_",
}

// LBStatsService proxies restricted PromQL instant queries.
type LBStatsService struct {
	promURL string
	client  *http.Client
}

func NewLBStatsService(promURL string) *LBStatsService {
	return &LBStatsService{
		promURL: strings.TrimRight(strings.TrimSpace(promURL), "/"),
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

// Enabled reports whether LB monitoring is configured (the frontend hides
// /ops/lb when it is not).
func (s *LBStatsService) Enabled() bool { return s != nil && s.promURL != "" }

// QueryResult is the minimal response shape of Prometheus /api/v1/query.
type QueryResult struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []interface{}     `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// Query executes an instant query within the allowlist and returns the
// trimmed result.
func (s *LBStatsService) Query(ctx context.Context, query string) (*QueryResult, error) {
	if s == nil || s.promURL == "" {
		return nil, fmt.Errorf("prometheus url not configured")
	}
	query = strings.TrimSpace(query)
	if !allowedQuery(query) {
		return nil, fmt.Errorf("query not allowed: only %v metrics", allowedMetricPrefixes)
	}
	q := url.Values{"query": []string{query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.promURL+"/api/v1/query?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus query: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus query failed: status %s", resp.Status)
	}
	var out QueryResult
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("prometheus response: %w", err)
	}
	return &out, nil
}

// metricNameRe extracts bare metric names from PromQL (skipping
// aggregation/function keywords, labels, numbers).
// stringLiteralRe strips string literals (label values), rangeRe strips range
// durations (e.g. [5m]) — their inner tokens are not identifiers.
var stringLiteralRe = regexp.MustCompile(`"[^"]*"`)
var rangeRe = regexp.MustCompile(`\[[0-9]+[smhdwy]`)
var metricNameRe = regexp.MustCompile(`[a-zA-Z_:][a-zA-Z0-9_:]*`)

// promQLFuncs is the set of allowed aggregation/function keywords (allowlist
// semantics, not metrics).
var promQLFuncs = map[string]struct{}{
	"sum": {}, "min": {}, "max": {}, "avg": {}, "count": {}, "count_values": {},
	"bottomk": {}, "topk": {}, "quantile": {}, "stddev": {}, "stdvar": {},
	"rate": {}, "irate": {}, "increase": {}, "delta": {}, "idelta": {},
	"by": {}, "without": {}, "on": {}, "ignoring": {}, "group_left": {},
	"group_right": {}, "offset": {}, "bool": {}, "and": {}, "or": {}, "unless": {},
}

// allowedLabelKeys are the known label keys of allowlisted metrics (legal in
// by/on grouping and inside selectors) — a closed set: haproxy exporter
// labels + Prometheus-injected labels.
var allowedLabelKeys = map[string]struct{}{
	"proxy": {}, "server": {}, "backend": {}, "state": {}, "type": {},
	"instance": {}, "job": {}, "name": {}, "addr": {}, "iid": {},
}

// allowedQuery validates against the allowlist: every identifier appearing
// in the query body must belong to one of allowlisted metric prefixes /
// aggregation function keywords / known label keys — expressions like
// `sum by (backend) (haproxy_backend_current_sessions)` are supported;
// any other identifier (go_goroutines, up and other internal metrics) is
// rejected.
func allowedQuery(q string) bool {
	// strip string literals (label values) and range durations (the 5m in
	// [5m]); they are not identifiers
	q = stringLiteralRe.ReplaceAllString(q, "")
	q = rangeRe.ReplaceAllString(q, "[")
	found := false
	for _, tok := range metricNameRe.FindAllString(q, -1) {
		if _, isFunc := promQLFuncs[tok]; isFunc {
			continue
		}
		if _, isLabel := allowedLabelKeys[tok]; isLabel {
			continue
		}
		matched := false
		for _, prefix := range allowedMetricPrefixes {
			if strings.HasPrefix(tok, prefix) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
		found = true
	}
	return found
}

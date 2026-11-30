package lbstats

import "testing"

func TestAllowedQuery(t *testing.T) {
	ok := []string{
		"haproxy_server_status",
		"sum by (backend) (haproxy_backend_current_sessions)",
		"sum by (backend) (rate(haproxy_backend_errors_total[5m]))",
		"topk(5, haproxy_backend_current_sessions)",
		"haproxy_server_status{proxy=\"croupier_agent_lb\"}",
	}
	for _, q := range ok {
		if !allowedQuery(q) {
			t.Errorf("allowedQuery(%q) = false, want true", q)
		}
	}

	bad := []string{
		"",              // empty query
		"sum(1)",        // no metric name
		"go_goroutines", // non-whitelisted metric
		"sum(haproxy_backend_current_sessions) + go_goroutines", // mixes internal metric
		"up", // generic metric (guards against probing backend topology)
	}
	for _, q := range bad {
		if allowedQuery(q) {
			t.Errorf("allowedQuery(%q) = true, want false", q)
		}
	}
}

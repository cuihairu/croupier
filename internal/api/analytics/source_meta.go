package analytics

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/cuihairu/croupier/internal/analytics/contract"
)

// resolveBusinessTimezone mirrors the worker's D4 timezone resolution for
// read-side metadata (ANALYTICS_BUSINESS_TIMEZONES + ANALYTICS_DEFAULT_TIMEZONE).
func resolveBusinessTimezone(gameID, env string) string {
	if raw := strings.TrimSpace(os.Getenv("ANALYTICS_BUSINESS_TIMEZONES")); raw != "" {
		var m map[string]string
		if err := json.Unmarshal([]byte(raw), &m); err == nil {
			for _, key := range []string{gameID + "/" + env, gameID + "/*"} {
				if tz, ok := m[key]; ok && strings.TrimSpace(tz) != "" {
					if loc, err := contract.ResolveLocation(tz); err == nil {
						return loc.String()
					}
				}
			}
		}
	}
	if loc, err := contract.ResolveLocation(os.Getenv("ANALYTICS_DEFAULT_TIMEZONE")); err == nil {
		return loc.String()
	}
	return contract.DefaultTimezone
}

func warehouseMeta(table, approx, scopeKey, tz string, rows int) MetricSourceMeta {
	state := contract.StateOK
	if rows == 0 {
		state = contract.StateNoData
	}
	return MetricSourceMeta{
		Source:             contract.SourceClickHouse,
		AuthoritativeTable: table,
		Authoritative:      true,
		Scope:              scopeKey,
		Timezone:           tz,
		Approximation:      approx,
		State:              state,
	}
}

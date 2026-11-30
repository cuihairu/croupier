package serverstatus

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// restSource is the shared engine for REST-shaped status sources (the common
// implementation of the atlas / http adapters, extracted in batch S4):
// GET {baseURL}{statusPath} ({id} placeholder = path parameter substitution,
// otherwise a query parameter identifies the target) → JSON array/single
// object → Fields maps onto the unified contract. Transport/parse failures
// are always returned through the closed error set ErrProviderUnavailable/
// ErrNoMapping; the gate handles them fail-open (report and annotate, never
// silently). The adapters differ only in default options and single-object
// acceptance; see their constructors.
type restSource struct {
	baseURL string
	token   string
	client  *http.Client
	opts    AtlasOptions
	// source is the ServerStatus.Source label and the error-message subject
	// (registry key).
	source string
	// acceptUnmatchedSingle accepts a single-object response wholesale when
	// it lacks the match-key field (the http source's "URL is the identity"
	// stance — a single-server status endpoint need not echo its own id);
	// atlas disables this (discovery responses must carry the id; no match =
	// no mapping).
	acceptUnmatchedSingle bool
}

// newRestSource builds the shared engine (opts.Atlas defaults are resolved
// by the caller first).
func newRestSource(opts Options, a AtlasOptions, source string) *restSource {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &restSource{
		baseURL: strings.TrimRight(opts.BaseURL, "/"),
		token:   opts.Token,
		client:  &http.Client{Timeout: timeout},
		opts:    a,
		source:  source,
	}
}

// getServerStatus queries the target server status: GET the assembled URL
// and map the matching row to ServerStatus. Any transport/parse/mapping
// failure is returned as an error (unknown → gate fail-open).
func (s *restSource) getServerStatus(ctx context.Context, ref ServerRef) (ServerStatus, error) {
	if s.baseURL == "" {
		return ServerStatus{}, fmt.Errorf("%w: %s baseURL not configured", ErrProviderUnavailable, s.source)
	}
	match, key, ok := s.matchValue(ref)
	if !ok {
		return ServerStatus{}, fmt.Errorf("%w: no %s in ref", ErrNoMapping, key)
	}
	body, err := s.fetch(ctx, s.queryURL(s.opts.StatusPath, key, match))
	if err != nil {
		return ServerStatus{}, err
	}
	return s.mapResponse(body, key, match)
}

// listServers pulls the status source's known server list (no match
// filtering; failures return errors, never swallowed).
func (s *restSource) listServers(ctx context.Context) ([]ServerSummary, error) {
	if s.baseURL == "" {
		return nil, fmt.Errorf("%w: %s baseURL not configured", ErrProviderUnavailable, s.source)
	}
	body, err := s.fetch(ctx, s.baseURL+listPath(s.opts.StatusPath))
	if err != nil {
		return nil, err
	}
	return s.mapList(body)
}

// fetch issues a GET (optional Bearer token header); non-200 and read
// failures normalize to ErrProviderUnavailable; the response body is capped
// at 1MB (status JSON should not be large).
func (s *restSource) fetch(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProviderUnavailable, err)
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProviderUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s http %d", ErrProviderUnavailable, s.source, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProviderUnavailable, err)
	}
	return body, nil
}

// queryURL assembles the status query URL: a {id} placeholder in
// StatusPath means path-parameter substitution (the atlas-native shape
// /v1/discovery/servers/{id}, no admin auth needed; path segments use
// PathEscape — QueryEscape turns spaces into +, but a literal + in a path is
// not a space); otherwise a query parameter ?{matchKey}={match} is appended
// (joined with & when baseUrl already carries a fixed query).
func (s *restSource) queryURL(statusPath, key, match string) string {
	if strings.Contains(statusPath, "{id}") {
		return s.baseURL + strings.ReplaceAll(statusPath, "{id}", url.PathEscape(match))
	}
	sep := "?"
	if strings.Contains(s.baseURL+statusPath, "?") {
		sep = "&"
	}
	return s.baseURL + statusPath + sep + key + "=" + url.QueryEscape(match)
}

// listPath is the list-query path: the {id} placeholder in StatusPath is
// truncated (/v1/discovery/servers/{id} → /v1/discovery/servers; trailing
// slashes removed too, otherwise the atlas ServeMux answers with a 301
// redirect detour).
func listPath(statusPath string) string {
	if i := strings.Index(statusPath, "{"); i >= 0 {
		if trimmed := strings.TrimRight(statusPath[:i], "/"); trimmed != "" {
			return trimmed
		}
	}
	return statusPath
}

// matchValue picks the locating value from ref per MatchKey (one of
// agentId/host/ip; empty MatchKey = agentId).
func (s *restSource) matchValue(ref ServerRef) (string, string, bool) {
	switch s.opts.MatchKey {
	case "host":
		return ref.Host, "host", ref.Host != ""
	case "ip":
		return ref.IP, "ip", ref.IP != ""
	default:
		return ref.AgentID, "agentId", ref.AgentID != ""
	}
}

// mapResponse parses a single-server response: accepts an array (first row
// whose locating field matches) or a single object. The match field follows
// MatchKey (agentId/host/ip each map to their own JSON key names). With
// acceptUnmatchedSingle (http source), a single object lacking the match-key
// field means "URL is the identity" and is accepted wholesale; if the field
// is present but the value differs, it is still no mapping.
func (s *restSource) mapResponse(body []byte, matchKey, match string) (ServerStatus, error) {
	trimmed := strings.TrimSpace(string(body))
	var rows []map[string]interface{}
	single := false
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(body, &rows); err != nil {
			return ServerStatus{}, fmt.Errorf("%w: decode: %v", ErrProviderUnavailable, err)
		}
	} else {
		var one map[string]interface{}
		if err := json.Unmarshal(body, &one); err != nil {
			return ServerStatus{}, fmt.Errorf("%w: decode: %v", ErrProviderUnavailable, err)
		}
		rows = []map[string]interface{}{one}
		single = true
	}
	matchField := s.field(matchKey)
	for _, row := range rows {
		if v, _ := row[matchField].(string); v == match {
			return s.toStatus(row), nil
		}
	}
	if single && s.acceptUnmatchedSingle {
		if _, present := rows[0][matchField]; !present {
			return s.toStatus(rows[0]), nil
		}
	}
	return ServerStatus{}, fmt.Errorf("%w: no %s=%s row", ErrNoMapping, matchField, match)
}

// mapList parses a server list: an array or a {servers|items} wrapper (a
// single-server status object carries no list semantics; an empty parsed
// list is not an error).
func (s *restSource) mapList(body []byte) ([]ServerSummary, error) {
	trimmed := strings.TrimSpace(string(body))
	var rows []map[string]interface{}
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, fmt.Errorf("%w: decode: %v", ErrProviderUnavailable, err)
		}
	} else {
		var wrapper struct {
			Servers []map[string]interface{} `json:"servers"`
			Items   []map[string]interface{} `json:"items"`
		}
		if err := json.Unmarshal(body, &wrapper); err != nil {
			return nil, fmt.Errorf("%w: decode: %v", ErrProviderUnavailable, err)
		}
		rows = wrapper.Servers
		if len(rows) == 0 {
			rows = wrapper.Items
		}
	}
	out := make([]ServerSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, ServerSummary{
			AgentID:       strOf(row[s.field("agentId")]),
			Host:          strOf(row[s.field("host")]),
			Healthy:       boolOf(row[s.field("healthy")]),
			InMaintenance: s.inMaintenance(row),
		})
	}
	return out, nil
}

// toStatus maps a status row onto the unified contract; the Window is
// omitted when all three window fields are empty. inMaintenance accepts two
// shapes: bool (the generic stance) or a string status enum compared against
// InMaintenanceStatus (atlas status field semantics: "maintenance" = under
// maintenance; "draining"/"suspect"/"offline" do not suppress — maintenance
// is an explicit ops declaration and the maintenance window is the only
// alert-noise suppressor; the simple http source defaults to the literal
// boolean string "true").
func (s *restSource) toStatus(row map[string]interface{}) ServerStatus {
	st := ServerStatus{
		Healthy:       boolOf(row[s.field("healthy")]),
		InMaintenance: s.inMaintenance(row),
		Source:        s.source,
	}
	start, sok := row[s.field("windowStart")].(string)
	end, eok := row[s.field("windowEnd")].(string)
	note, _ := row[s.field("windowNote")].(string)
	if sok || eok {
		w := &MaintenanceWindow{Note: note}
		if sok {
			w.Start = parseTimeOrZero(start)
		}
		if eok {
			w.End = parseTimeOrZero(end)
		}
		st.Window = w
	}
	return st
}

// inMaintenance decides: a bool mapped field is taken directly; a string is
// compared against InMaintenanceStatus; other shapes default to the zero
// value (not in maintenance).
func (s *restSource) inMaintenance(row map[string]interface{}) bool {
	v, ok := row[s.field("inMaintenance")]
	if !ok {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	if str, ok := v.(string); ok {
		return str == s.opts.InMaintenanceStatus
	}
	return false
}

// field resolves the contract field name → status source JSON key mapping
// (unconfigured fields use the contract default name).
func (s *restSource) field(contract string) string {
	if v, ok := s.opts.Fields[contract]; ok && v != "" {
		return v
	}
	return contract
}

// atOr falls back to the default on empty values (partial config override
// semantics).
func atOr(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

func strOf(v interface{}) string {
	s, _ := v.(string)
	return s
}

func boolOf(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

func parseTimeOrZero(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

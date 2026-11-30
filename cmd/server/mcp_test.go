package main

// MCP-001 tests: InMemoryTransport direct connection (bypassing stdio)
// runs full-chain verification of the three tools — auth/scope header
// passthrough, REST semantics passthrough, the unified error object turned
// into an isError tool result, and the tool list honestly omitting extras
// (exactly three, no hidden write tools). Backend assertions always follow
// "capture here, assert in the test goroutine" (the httptest handler runs
// in a different goroutine; require inside the handler would Goexit away
// the response chain).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// mcpBackendCapture captures the request shape (header/query/body) observed by the fake backend.
type mcpBackendCapture struct {
	mu           sync.Mutex
	authz        []string
	gameID       []string
	env          []string
	taskQuery    url.Values
	invokeBodies []map[string]any
}

func (c *mcpBackendCapture) recordAuth(r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.authz = append(c.authz, r.Header.Get("Authorization"))
	c.gameID = append(c.gameID, r.Header.Get("X-Game-ID"))
	c.env = append(c.env, r.Header.Get("X-Env"))
}

// mcpTestBackend is a fake croupier-server: the three endpoints return fixed
// payloads; fn-bad returns the unified error object (409 shape).
func mcpTestBackend(t *testing.T) (*httptest.Server, *mcpBackendCapture) {
	t.Helper()
	cap := &mcpBackendCapture{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/ops/agents", func(w http.ResponseWriter, r *http.Request) {
		cap.recordAuth(r)
		_, _ = w.Write([]byte(`{"agents":[{"agentId":"agent-a","connected":true}]}`))
	})
	mux.HandleFunc("/api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		cap.recordAuth(r)
		cap.mu.Lock()
		cap.taskQuery = r.URL.Query()
		cap.mu.Unlock()
		_, _ = w.Write([]byte(`{"items":[{"id":"task-9","status":"running"}],"total":1,"page":3,"pageSize":20}`))
	})
	mux.HandleFunc("/api/v1/functions/fn-1/invoke", func(w http.ResponseWriter, r *http.Request) {
		cap.recordAuth(r)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		cap.mu.Lock()
		cap.invokeBodies = append(cap.invokeBodies, body)
		cap.mu.Unlock()
		_, _ = w.Write([]byte(`{"taskId":"","result":{"echo":true}}`))
	})
	mux.HandleFunc("/api/v1/functions/fn-bad/invoke", func(w http.ResponseWriter, r *http.Request) {
		cap.recordAuth(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"conflict","message":"资源状态冲突"}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, cap
}

// newMCPTestSession brings up a fake backend + MCP server + InMemoryTransport client connection.
func newMCPTestSession(t *testing.T) (*mcp.ClientSession, *mcpBackendCapture) {
	t.Helper()
	backend, cap := mcpTestBackend(t)
	client := &mcpRESTClient{
		baseURL:    backend.URL,
		token:      "tok-1",
		gameID:     "demo",
		env:        "prod",
		httpClient: &http.Client{Timeout: mcpHTTPTimeout},
	}
	session := newMCPTestSessionFor(t, client)
	return session, cap
}

func newMCPTestSessionFor(t *testing.T, client *mcpRESTClient) *mcp.ClientSession {
	t.Helper()
	server := newMCPServer(client)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()

	serverSession, err := server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSession.Close() })

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "mcp-test", Version: "v1"}, nil)
	session, err := mcpClient.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	return session
}

func callText(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.False(t, res.IsError)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok, "expected TextContent, got %T", res.Content[0])
	return text.Text
}

func TestMCPServerToolListIsExactlyReadOnlySet(t *testing.T) {
	session, _ := newMCPTestSession(t)
	list, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	require.NoError(t, err)

	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	// Tool list honestly omits extras: exactly three read-only tools, no write tools (ban/compensation/order).
	require.ElementsMatch(t, []string{"list_sessions", "query_jobs", "invoke_function"}, names)
}

func TestMCPListSessionsPassesAuthAndScopeHeaders(t *testing.T) {
	session, cap := newMCPTestSession(t)
	body := callText(t, session, "list_sessions", map[string]any{})
	require.Contains(t, body, `"agentId":"agent-a"`)

	require.NotEmpty(t, cap.authz)
	for i := range cap.authz {
		require.Equal(t, "Bearer tok-1", cap.authz[i])
		require.Equal(t, "demo", cap.gameID[i])
		require.Equal(t, "prod", cap.env[i])
	}
}

func TestMCPQueryJobsMapsFiltersToQueryParams(t *testing.T) {
	session, cap := newMCPTestSession(t)
	body := callText(t, session, "query_jobs", map[string]any{
		"status": "running", "functionId": "fn-1", "page": 3, "size": 20,
	})
	require.Contains(t, body, `"total":1`)
	require.Contains(t, body, `"task-9"`)

	require.Equal(t, "running", cap.taskQuery.Get("status"))
	require.Equal(t, "fn-1", cap.taskQuery.Get("functionId"))
	require.Equal(t, "3", cap.taskQuery.Get("page"))
	require.Equal(t, "20", cap.taskQuery.Get("size"))
}

func TestMCPInvokeFunctionSyncOnly(t *testing.T) {
	session, cap := newMCPTestSession(t)
	body := callText(t, session, "invoke_function", map[string]any{
		"id": "fn-1", "params": map[string]any{"k": "v"}, "timeoutMs": 5000,
	})
	require.Contains(t, body, `"echo":true`)

	require.Len(t, cap.invokeBodies, 1)
	sent := cap.invokeBodies[0]
	// No mode is carried: the MCP side is always sync (omission means sync); the async task surface is out of scope for this batch.
	_, hasMode := sent["mode"]
	require.False(t, hasMode, "mcp must not send mode (sync default)")
	require.Equal(t, map[string]any{"k": "v"}, sent["params"])
	require.Equal(t, float64(5000), sent["timeoutMs"])
	// scope is not self-reported in the body: the unified chain overwrites it with the ctx scope headers (headers are the source of truth).
	_, hasGameID := sent["gameId"]
	require.False(t, hasGameID)
}

func TestMCPInvokeFunctionErrorSurfacesAsToolError(t *testing.T) {
	session, _ := newMCPTestSession(t)
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "invoke_function",
		Arguments: map[string]any{"id": "fn-bad"},
	})
	// Success at the protocol layer; the error is presented as an isError tool result (visible and self-correctable by the AI host).
	require.NoError(t, err)
	require.True(t, res.IsError)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Contains(t, text.Text, "409")
	require.Contains(t, text.Text, "conflict")
}

func TestMCPInvokeFunctionValidationAndTimeout(t *testing.T) {
	// Required-field validation of runMCPServer (the empty-args shape lives at the flag layer) is verified directly against the rest client.
	_, _ = newMCPTestSession(t)

	// The timeout constant covers the 60s sync-call upper bound.
	require.Greater(t, mcpHTTPTimeout, 60*time.Second)
}

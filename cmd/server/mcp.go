package main

// The mcp subcommand (MCP-001): a stdio MCP server exposing three read-only
// tools — list_sessions / query_jobs / invoke_function — all forwarded to the
// running croupier-server REST API (Bearer JWT plus X-Game-ID/X-Env scope
// headers). Tool semantics are REST semantics; this process never touches the
// DB directly and never stands up a second source of truth.
//
// Honest boundary: game-side write operations (bans/compensation/orders, etc.)
// are not part of this batch — they arrive once the GAME-009/010 credential
// protocol is finalized; the tool list honestly omits them rather than
// padding with fake tools. invoke_function is fixed to sync mode (synchronous
// result read directly; async task creation belongs to the task surface and
// is not a tool in this batch).
//
// Deployment shape: the AI host spawns `croupier-server mcp --server-url ...
// --token ...`; the MCP protocol runs over stdin/stdout, while logs and
// errors go to stderr (the stdio protocol tolerates no stdout pollution).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "运行只读 MCP stdio server（list_sessions / query_jobs / invoke_function）",
	Long: `运行 Model Context Protocol stdio server，向 AI 宿主暴露只读运维工具。

工具清单（本批全量，无隐藏工具）：
  - list_sessions：列出已注册 agent 会话（连接状态/版本/承载函数）
  - query_jobs：分页查询任务（可按状态/函数过滤）
  - invoke_function：同步调用已注册函数（走既有注册调用链；游戏侧可能有副作用）

游戏侧写操作（封禁/补偿/订单）不在本批：等 GAME-009/010 凭据协议定稿后再
引入，不以假工具占位。

连接参数：
  --server-url   croupier-server 基地址（必填）
  --token        操作者 Bearer JWT（必填）
  --game-id      X-Game-ID scope 头（工具全部走此 scope）
  --env          X-Env scope 头`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runMCPServer()
	},
}

var (
	mcpServerURL string
	mcpToken     string
	mcpGameID    string
	mcpEnvName   string
)

func init() {
	// Defaults come from environment variables: AI hosts' MCP configs
	// typically only set command + env.
	mcpCmd.Flags().StringVar(&mcpServerURL, "server-url", os.Getenv("CROUPIER_MCP_SERVER_URL"),
		"croupier-server 基地址，如 http://127.0.0.1:18780（env: CROUPIER_MCP_SERVER_URL）")
	mcpCmd.Flags().StringVar(&mcpToken, "token", os.Getenv("CROUPIER_MCP_TOKEN"),
		"操作者 Bearer JWT（env: CROUPIER_MCP_TOKEN）")
	mcpCmd.Flags().StringVar(&mcpGameID, "game-id", os.Getenv("CROUPIER_MCP_GAME_ID"),
		"X-Game-ID scope 头；工具调用全部落此 scope（env: CROUPIER_MCP_GAME_ID）")
	mcpCmd.Flags().StringVar(&mcpEnvName, "env", os.Getenv("CROUPIER_MCP_ENV"),
		"X-Env scope 头（env: CROUPIER_MCP_ENV）")
	rootCmd.AddCommand(mcpCmd)
}

func runMCPServer() error {
	baseURL := strings.TrimRight(strings.TrimSpace(mcpServerURL), "/")
	if baseURL == "" {
		return fmt.Errorf("--server-url（或 CROUPIER_MCP_SERVER_URL）必填")
	}
	token := strings.TrimSpace(mcpToken)
	if token == "" {
		return fmt.Errorf("--token（或 CROUPIER_MCP_TOKEN）必填")
	}

	client := &mcpRESTClient{
		baseURL: baseURL,
		token:   token,
		gameID:  strings.TrimSpace(mcpGameID),
		env:     strings.TrimSpace(mcpEnvName),
		// 65s covers the 60s sync-call ceiling (the timeoutMs clamp upper
		// bound) plus forwarding overhead.
		httpClient: &http.Client{Timeout: mcpHTTPTimeout},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return newMCPServer(client).Run(ctx, &mcp.StdioTransport{})
}

// newMCPServer wires up the three read-only tools. Reused by tests:
// InMemoryTransport connects directly, bypassing stdio.
func newMCPServer(client *mcpRESTClient) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "croupier-server-mcp",
		Version: Version,
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_sessions",
		Description: "List registered agent sessions (connection status, version, served functions) for the configured game scope. Read-only passthrough of GET /api/v1/ops/agents.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ mcpListSessionsArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.do(ctx, http.MethodGet, "/api/v1/ops/agents", nil, nil)
		if err != nil {
			return nil, nil, err
		}
		return mcpTextResult(raw), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "query_jobs",
		Description: "Page through task records (id, status, progress, function, agent, timings) with optional status/functionId filters. Read-only passthrough of GET /api/v1/tasks.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args mcpQueryJobsArgs) (*mcp.CallToolResult, any, error) {
		raw, err := client.do(ctx, http.MethodGet, "/api/v1/tasks", args.query(), nil)
		if err != nil {
			return nil, nil, err
		}
		return mcpTextResult(raw), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "invoke_function",
		Description: "Invoke a registered game function synchronously through the existing registry dispatch chain (POST /api/v1/functions/{id}/invoke, mode=sync only). NOTE: this executes the function on the game side and may cause game-side effects; async task creation is intentionally not exposed.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args mcpInvokeFunctionArgs) (*mcp.CallToolResult, any, error) {
		body := map[string]any{}
		if args.Params != nil {
			body["params"] = args.Params
		}
		if args.TimeoutMs > 0 {
			body["timeoutMs"] = args.TimeoutMs
		}
		raw, err := client.do(ctx, http.MethodPost,
			"/api/v1/functions/"+url.PathEscape(args.ID)+"/invoke", nil, body)
		if err != nil {
			return nil, nil, err
		}
		return mcpTextResult(raw), nil, nil
	})

	return server
}

// ---- Tool arguments (jsonschema tags are the field descriptions; the SDK
// generates the input schema automatically) ----

// mcpListSessionsArgs takes no arguments: the scope comes from the connection
// parameters (the AI host cannot skip scope).
type mcpListSessionsArgs struct{}

type mcpQueryJobsArgs struct {
	Status     string `json:"status,omitempty" jsonschema:"filter by task status (e.g. running, succeeded, failed); empty = all"`
	FunctionID string `json:"functionId,omitempty" jsonschema:"filter by function contract id; empty = all"`
	Page       int    `json:"page,omitempty" jsonschema:"1-based page number; default 1"`
	Size       int    `json:"size,omitempty" jsonschema:"page size; default 20"`
}

func (a mcpQueryJobsArgs) query() url.Values {
	q := url.Values{}
	if v := strings.TrimSpace(a.Status); v != "" {
		q.Set("status", v)
	}
	if v := strings.TrimSpace(a.FunctionID); v != "" {
		q.Set("functionId", v)
	}
	if a.Page > 0 {
		q.Set("page", fmt.Sprintf("%d", a.Page))
	}
	if a.Size > 0 {
		q.Set("size", fmt.Sprintf("%d", a.Size))
	}
	return q
}

type mcpInvokeFunctionArgs struct {
	ID        string         `json:"id" jsonschema:"registered function contract id"`
	Params    map[string]any `json:"params,omitempty" jsonschema:"function input params object; validated server-side against the function input schema"`
	TimeoutMs int            `json:"timeoutMs,omitempty" jsonschema:"sync call timeout budget in ms, clamped to [1000,60000]"`
}

// ---- Thin REST client ----

const mcpHTTPTimeout = 65 * time.Second

// mcpRESTClient is the forwarding client for the croupier-server REST API:
// auth headers + scope headers + unified error-object parsing. It does not
// remodel response fields — tool output is the REST payload verbatim (JSON
// text content), preventing the MCP side from drifting into a second
// contract.
type mcpRESTClient struct {
	baseURL    string
	token      string
	gameID     string
	env        string
	httpClient *http.Client
}

// mcpAPIError is the REST unified error object (API Response Contract).
type mcpAPIError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func (c *mcpRESTClient) do(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, error) {
	var reqBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
		reqBody = strings.NewReader(string(encoded))
	}

	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reqBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if c.gameID != "" {
		req.Header.Set("X-Game-ID", c.gameID)
	}
	if c.env != "" {
		req.Header.Set("X-Env", c.env)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("croupier REST request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read croupier REST response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mcpRESTError(resp.StatusCode, raw)
	}
	return json.RawMessage(raw), nil
}

// mcpRESTError converts the unified error object into an error (the SDK
// lands it as an isError tool result, visible and self-correctable by the AI
// host).
func mcpRESTError(status int, raw []byte) error {
	apiErr := &mcpAPIError{}
	if err := json.Unmarshal(raw, apiErr); err == nil && apiErr.Error != "" {
		return fmt.Errorf("croupier REST %d: %s (code=%s)", status, apiErr.Message, apiErr.Error)
	}
	return fmt.Errorf("croupier REST %d: %s", status, strings.TrimSpace(string(raw)))
}

// mcpTextResult puts the REST payload verbatim into text content (no
// re-modeling).
func mcpTextResult(raw json.RawMessage) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
	}
}

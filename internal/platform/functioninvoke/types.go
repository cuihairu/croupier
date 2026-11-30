// Package functioninvoke is the single production execution chain for function calls. Scoping, disabling,
// assignment, policy approval, auditing, and execution tracing are all settled in Invoke at once; the HTTP
// entry point (internal/api/function) and the logic-side thin shell (internal/logic/function) only adapt
// their own DTOs before forwarding here, and must not maintain separate bypass execution implementations.
package functioninvoke

import "encoding/json"

// Request is the input to the unified execution chain. Both entry points map their own DTOs to this
// struct before forwarding.
type Request struct {
	ID              string          `json:"id"`
	Params          json.RawMessage `json:"params,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	GameID          string          `json:"gameId"`
	Env             string          `json:"env"`
	Mode            string          `json:"mode"`
	Route           string          `json:"route"`
	TargetServiceID string          `json:"targetServiceId"`
	HashKey         string          `json:"hashKey"`
	// TimeoutMs declares the timeout budget for this synchronous call in milliseconds, clamped to
	// [1000,60000]. It only applies in sync mode; async tasks have their own lifecycle.
	TimeoutMs int               `json:"timeoutMs,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	// OperationID is the GAME-009 D1 business operation identifier: meaningful only for functions
	// declaring the x-durable-idempotency capability. Empty = the platform generates a new intent;
	// explicitly set = a same-parameter replay after a lost response (fingerprint mismatch yields 409, R5).
	OperationID string `json:"operationId,omitempty"`
}

// Response is the output of the unified execution chain.
type Response struct {
	TaskId           string          `json:"taskId"`
	Result           json.RawMessage `json:"result,omitempty"`
	ApprovalID       string          `json:"approvalId,omitempty"`
	ApprovalRequired bool            `json:"approvalRequired,omitempty"`
	ApprovalWorkflow string          `json:"approvalWorkflow,omitempty"`
	// TraceID identifies the OTel trace of this invocation so dashboards can
	// jump to Jaeger/Grafana for the full request path.
	TraceID string `json:"traceId,omitempty"`
	// OperationID / Outcome are the durable idempotency credential surface (GAME-009 D3/D4): non-empty
	// only when the function declares x-durable-idempotency. Outcome takes a model.BizOpOutcome* value —
	// pending means side effects are not settled, unknown means the result is unknown (only query
	// convergence is allowed, it never means failure); callers must persist operationId to support replay
	// and queries.
	OperationID string `json:"operationId,omitempty"`
	Outcome     string `json:"outcome,omitempty"`
	// ExecutionMetadata is server-internal dispatch context for audit/tracing.
	// It is intentionally not serialized to API clients.
	ExecutionMetadata map[string]string `json:"-"`
	// Broadcast carries per-agent outcomes when route=broadcast. Empty when
	// the call did not use broadcast routing.
	Broadcast *BroadcastResult `json:"broadcast,omitempty"`
}

// BroadcastResult aggregates per-agent outcomes from a broadcast invocation.
type BroadcastResult struct {
	Total   int                  `json:"total"`
	Success int                  `json:"success"`
	Failure int                  `json:"failure"`
	Results []BroadcastAgentItem `json:"results,omitempty"`
}

// BroadcastAgentItem captures one agent's outcome in a broadcast invocation.
type BroadcastAgentItem struct {
	AgentID string          `json:"agentId"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   string          `json:"error,omitempty"`
}

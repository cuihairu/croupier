// Package execlog provides unified execution auditing (agent-core K3, shared with
// healthprobe across the same three agents). Every execution leaves an audit record:
// the local rotating file is truth (offline-safe), Uploader reports to server audit
// storage best-effort; commands use an audit-first gate - no record, no run (section 6.2).
package execlog

import "encoding/json"

// Status is the execution result status. admitted is the audit-first gate's
// admission proof (persisted before execution); success/failure record the outcome after.
type Status string

const (
	StatusAdmitted Status = "admitted"
	StatusSuccess  Status = "success"
	StatusFailure  Status = "failure"
)

// Record is the audit record for one execution (section 6.2, eleven fields).
// JSON keys are the platform contract (lowerCamelCase); params is the full input, with sensitive fields following the caller's masking rules.
type Record struct {
	TaskID        string          `json:"taskId,omitempty"`
	Operator      string          `json:"operator"`
	AgentType     string          `json:"agentType"`
	AgentInstance string          `json:"agentInstance"`
	Action        string          `json:"action"`
	Params        json.RawMessage `json:"params,omitempty"`
	Status        Status          `json:"status"`
	Summary       string          `json:"summary,omitempty"`
	DurationMs    int64           `json:"durationMs"`
	TsUnixMs      int64           `json:"tsUnixMs"`
	GameID        string          `json:"gameId"`
	Env           string          `json:"env"`
}

// ScopeRequired reports that the record lacks a required scope (game_id+env consistent with registration tags).
func (r *Record) ScopeRequired() bool { return r.GameID != "" && r.Env != "" }

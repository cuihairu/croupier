// Package store implements the demo-game persistent game state.
//
// Package layout: records.go holds the plain domain records (identical JSON
// shapes to examples/gameops-demo), store.go holds the in-memory Store with
// transactional write-through, backend.go/sql.go/memory.go hold the durable
// backends, idempotency.go the exactly-once protocol, seed.go the
// deterministic seeding, migrate.go the DSN/driver switch.
//
// The demo game is a SIMULATED integrator: it exercises the platform side of
// the game-integration acceptance flows. It is not a real game server.
package store

// Server is a static game-server shard. Servers have no mutation contract;
// the trio is re-seeded on every load (documented boundary).
type Server struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Player mirrors gameOpsPlayer (JSON field names must stay aligned with the
// E1 web seed and the playerSchema contract). RoleID and AccountID carry the
// identity mapping dataset (DGR-004): RoleID is the game-side role number —
// only unique within one server, so two servers can host the same number as
// two different people — and AccountID groups one person's characters across
// servers. The base playerSchema (contracts.go) stays verbatim with
// gameops-demo; these additive keys are documented by the extension schemas
// (contracts_dgr.go).
type Player struct {
	ID          string `json:"id"`
	Nickname    string `json:"nickname"`
	Character   string `json:"character"`
	ServerID    string `json:"serverId"`
	RoleID      string `json:"roleId"`
	AccountID   string `json:"accountId"`
	Level       int    `json:"level"`
	VIP         int    `json:"vip"`
	Status      string `json:"status"`
	BalanceGold int64  `json:"balanceGold"`
	LastLoginAt string `json:"lastLoginAt"`
	CreatedAt   string `json:"createdAt"`
}

// IdentityRedirect is one server-merge redirect row (demo_identity_redirects,
// DGR-004): the pre-merge identity (OldServerID, OldRoleID) resolves to the
// post-merge player. MergeVersion numbers the merge wave; Fingerprint pins
// the original identity so the platform TargetRef chain (GAME-008) can tell a
// merged ref apart from a live one. Rows are seed-authored and never mutated.
type IdentityRedirect struct {
	ID           string `json:"id"` // <oldServerId>:<oldRoleId>
	OldServerID  string `json:"oldServerId"`
	OldRoleID    string `json:"oldRoleId"`
	NewPlayerID  string `json:"newPlayerId"`
	MergeVersion int    `json:"mergeVersion"`
	Fingerprint  string `json:"fingerprint"`
	MergedAt     string `json:"mergedAt"`
}

// Task mirrors gameOpsTask (mail_task.* contract).
type Task struct {
	ID              string   `json:"id"`
	Type            string   `json:"type"`
	Title           string   `json:"title"`
	Detail          string   `json:"detail"`
	ReceiverRange   string   `json:"receiverRange"`
	TargetServerID  *string  `json:"targetServerId"`
	TargetPlayerID  *string  `json:"targetPlayerId"`
	TargetPlayerIDs []string `json:"targetPlayerIds"`
	TargetOrderNo   *string  `json:"targetOrderNo"`
	TargetCount     int      `json:"targetCount"`
	PerAmount       *int64   `json:"perAmount"`
	TotalAmount     *int64   `json:"totalAmount"`
	Currency        *string  `json:"currency"`
	Status          string   `json:"status"`
	SentCount       int      `json:"sentCount"`
	FailedCount     int      `json:"failedCount"`
	Operator        string   `json:"operator"`
	ApprovalID      *string  `json:"approvalId"`
	CreatedAt       string   `json:"createdAt"`
}

// Ban mirrors gameOpsBan (ban.* contract).
type Ban struct {
	ID            string `json:"id"`
	PlayerID      string `json:"playerId"`
	Nickname      string `json:"nickname"`
	ServerID      string `json:"serverId"`
	ApprovalID    string `json:"approvalId"`
	Reason        string `json:"reason"`
	DurationHours int    `json:"durationHours"`
	BannedAt      string `json:"bannedAt"`
	ExpiresAt     string `json:"expiresAt"`
	Status        string `json:"status"`
	Operator      string `json:"operator"`
	Approver      string `json:"approver"`
}

// Order mirrors gameOpsOrder (order.* contract; keyed by OrderNo).
// Refunds carries the exactly-once refund credentials (DGR-002): one entry
// per successful order.refund execution, keyed by the write chain's
// operationId — retries with the same operationId replay the receipt instead
// of appending a second credential.
type Order struct {
	OrderNo        string             `json:"orderNo"`
	PlayerID       string             `json:"playerId"`
	Nickname       string             `json:"nickname"`
	Amount         int64              `json:"amount"`
	Currency       string             `json:"currency"`
	Channel        string             `json:"channel"`
	Status         string             `json:"status"`
	GameCredit     string             `json:"gameCredit"`
	Reconciliation string             `json:"reconciliation"`
	PayTransaction string             `json:"payTransactionId"`
	GameCreditRef  *string            `json:"gameCreditRef"`
	PaidAt         string             `json:"paidAt"`
	CreditedAt     *string            `json:"creditedAt"`
	Refunds        []RefundCredential `json:"refundCredentials,omitempty"`
}

// RefundCredential is one completed refund execution on an order.
// OperationID links the credential to the write chain operation that
// produced it (DGR-006 oplog join); rows written before the field existed
// simply omit it.
type RefundCredential struct {
	RefundID    string `json:"refundId"`
	Amount      int64  `json:"amount"`
	Reason      string `json:"reason,omitempty"`
	RefundedAt  string `json:"refundedAt"`
	OperationID string `json:"operationId,omitempty"`
}

// OpLogEntry is one committed write operation in the operation log
// (demo_oplog, DGR-006): the caller-facing operation record keyed by the
// resolved operationId (client-supplied or auto-generated). One entry per
// committed execution — replays return the committed receipt and append
// nothing. InputSummary is the compact input JSON without the operationId
// key itself (it is the entry's key); audit records produced by the same
// execution carry the operationId in their OperationID field, so the
// ops.query view can join entries, audit rows and credential rows into one
// timeline.
type OpLogEntry struct {
	EntryID      string `json:"id"` // <op>:<operationId>, unique
	Op           string `json:"op"` // function id, e.g. "player.recharge"
	OperationID  string `json:"operationId"`
	Operator     string `json:"operator"`
	Target       string `json:"target"`
	Result       string `json:"result"`
	InputSummary string `json:"inputSummary"`
	At           string `json:"at"`
}

// ActivityVersion is one published config revision of an activity. Version
// rows are kept forever (rollback audit), UNIQUE per (activity, version).
type ActivityVersion struct {
	Version     int    `json:"version"`
	Note        string `json:"note"`
	PublishedAt string `json:"publishedAt"`
	Operator    string `json:"operator"`
}

// Activity mirrors gameOpsActivity (activity.* contract).
type Activity struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Timezone       string            `json:"timezone"`
	StartAt        string            `json:"startAt"`
	EndAt          string            `json:"endAt"`
	Status         string            `json:"status"`
	CurrentVersion int               `json:"currentVersion"`
	Versions       []ActivityVersion `json:"versions"`
}

// OpRecord is one append-only audit entry (demo_audit_log).
type OpRecord struct {
	ID          string  `json:"id"`
	At          string  `json:"at"`
	Operator    string  `json:"operator"`
	Action      string  `json:"action"`
	Target      string  `json:"target"`
	Result      string  `json:"result"`
	OperationID string  `json:"operationId"`
	ApprovalID  *string `json:"approvalId"`
}

// BalanceEntry is one append-only balance ledger row (demo_balance_ledger).
// Every gold mutation (seed opening, recharge, batch recharge) appends one
// row, so a player's current BalanceGold equals SUM(Change) over its rows —
// the reconciliation basis for DATA-004 drills. Entries are never mutated.
type BalanceEntry struct {
	ID           string `json:"id"` // bal-<operationId>-<playerId>, unique
	PlayerID     string `json:"playerId"`
	ServerID     string `json:"serverId"`
	Currency     string `json:"currency"` // always "gold" today
	Change       int64  `json:"change"`   // signed: credits positive, debits negative
	BalanceAfter int64  `json:"balanceAfter"`
	Reason       string `json:"reason"` // function id or "seed.opening"
	OperationID  string `json:"operationId"`
	CreatedAt    string `json:"createdAt"`
}

// MailRecipient is one per-recipient mail delivery credential
// (demo_mail_recipients). One row per (task, player): pending until a send
// attempt resolves it to delivered or failed. A delivered row is final —
// retries and re-sends are dedup-intercepted, so no player is ever mailed
// twice for one task (DGR-005).
type MailRecipient struct {
	ID          string `json:"id"` // mr-<taskId>-<playerId>
	TaskID      string `json:"taskId"`
	PlayerID    string `json:"playerId"`
	ServerID    string `json:"serverId"`
	Status      string `json:"status"` // pending | delivered | failed
	OperationID string `json:"operationId"`
	FailReason  string `json:"failReason,omitempty"`
	SentAt      string `json:"sentAt,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// MetaState is the single demo_meta row: seed marker + report run counter.
type MetaState struct {
	SeedN        int  `json:"seedN"`
	ReportRunSeq int  `json:"reportRunSeq"`
	Seeded       bool `json:"seeded"`
}

// snapshot is a deep copy of all mutable state, taken at Begin (rollback
// source) and diffed against current state at Commit (delete detection).
type snapshot struct {
	players           []Player
	tasks             []Task
	bans              []Ban
	orders            []Order
	activities        []Activity
	opRecords         []OpRecord
	mailRecipients    []MailRecipient
	ledger            []BalanceEntry
	identityRedirects []IdentityRedirect
	opLog             []OpLogEntry
	opSeq             int
}

// WriteSet is the unit a backend applies atomically: every table is written
// as "upsert all current rows, delete rows missing from the current set"
// (the snapshot diff supplies delete detection); audit and ledger rows are
// insert-missing (append-only); meta is upserted.
type WriteSet struct {
	Players           []Player
	Tasks             []Task
	Bans              []Ban
	Orders            []Order
	Activities        []Activity
	Audit             []OpRecord
	MailRecipients    []MailRecipient
	Ledger            []BalanceEntry
	IdentityRedirects []IdentityRedirect
	OpLog             []OpLogEntry
	Meta              MetaState
}

// LoadedState is the full committed state a backend restores at
// construction. LoadAll returns it as one value so adding tables does not
// grow an ever-longer positional return list.
type LoadedState struct {
	Players           []Player
	Tasks             []Task
	Bans              []Ban
	Orders            []Order
	Activities        []Activity
	Audit             []OpRecord
	MailRecipients    []MailRecipient
	Ledger            []BalanceEntry
	IdentityRedirects []IdentityRedirect
	OpLog             []OpLogEntry
	Meta              MetaState
}

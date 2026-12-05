// DGR extension contracts: functions demo-game serves beyond the drift-locked
// 34-function base surface (see contracts.go / contracts_drift_test.go).
//
// The three-way drift lock parses contracts.go only, so the base surface
// stays byte-comparable with gameops-demo; extensions live here and are
// locked by TestDGRExtensionSurface in contracts_dgr_drift_test.go. The
// descriptors below keep the same single-line shape as the base file so the
// shared descriptorID regex parses them. Every extension is demo-game-specific
// acceptance machinery (DGR series) — real game integrations keep their own
// domain contracts, templates never bind these IDs.
package main

import (
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
	"github.com/cuihairu/croupier/sdks/go/pkg/croupier"
)

// dgrExtensionIDs lists the extension contract IDs; contracts_test.go asserts
// registration completeness against this list, the drift test locks the file
// surface to it.
var dgrExtensionIDs = []string{
	"order.refund",            // DGR-002
	"order.reconcile",         // DGR-002
	"player.balance_history",  // DGR-003
	"mail_task.send",          // DGR-005
	"mail_task.recipients",    // DGR-005
	"player.roles_by_account", // DGR-004
	"player.resolve_role",     // DGR-004
	"oplog.list",              // DGR-006
	"ops.query",               // DGR-006
}

// refundCredentialSchema is one exactly-once refund receipt.
const refundCredentialSchema = `{"type":"object","properties":{"refundId":{"type":"string"},"amount":{"type":"integer"},"reason":{"type":"string"},"refundedAt":{"type":"string","format":"date-time"}},"required":["refundId","amount","refundedAt"]}`

// refundReceiptSchema is the order.refund output.
const refundReceiptSchema = `{"type":"object","properties":{"success":{"type":"boolean"},"orderNo":{"type":"string"},"refundId":{"type":"string"},"amount":{"type":"integer"},"refundedTotal":{"type":"integer"},"remaining":{"type":"integer"},"status":{"type":"string"}},"required":["success","orderNo","refundId","amount"]}`

// orderReconcileSchema is the order.reconcile output: order row + credit
// receipt + refund credentials + summary.
const orderReconcileSchema = `{"type":"object","properties":{"order":{"type":"object"},"refunds":{"type":"array","items":` + refundCredentialSchema + `},"credit":{"type":"object","properties":{"gameCredit":{"type":"string"},"gameCreditRef":{"type":"string"},"creditedAt":{"type":"string","format":"date-time"}}},"summary":{"type":"object","properties":{"orderAmount":{"type":"integer"},"refundedTotal":{"type":"integer"},"remaining":{"type":"integer"},"refundCount":{"type":"integer"},"reconciliation":{"type":"string"},"refundable":{"type":"boolean"}},"required":["orderAmount","refundedTotal","remaining","refundCount"]}},"required":["order","refunds","credit","summary"]}`

// balanceEntrySchema is one append-only ledger row: a signed gold movement
// with the post-change balance, so SUM(change) replays the player's wallet.
const balanceEntrySchema = `{"type":"object","properties":{"id":{"type":"string"},"playerId":{"type":"string"},"serverId":{"type":"string"},"currency":{"type":"string"},"change":{"type":"integer"},"balanceAfter":{"type":"integer"},"reason":{"type":"string"},"operationId":{"type":"string"},"createdAt":{"type":"string","format":"date-time"}},"required":["id","playerId","currency","change","balanceAfter"]}`

// mailRecipientSchema is one per-recipient delivery credential row: status
// pending until a send resolves it to delivered or failed; a delivered row is
// final (retry dedup intercepts).
const mailRecipientSchema = `{"type":"object","properties":{"id":{"type":"string"},"taskId":{"type":"string"},"playerId":{"type":"string"},"serverId":{"type":"string"},"status":{"type":"string","enum":["pending","delivered","failed"]},"operationId":{"type":"string"},"failReason":{"type":"string"},"sentAt":{"type":"string"},"createdAt":{"type":"string"}},"required":["id","taskId","playerId","status"]}`

// mailSendReceiptSchema is the mail_task.send / retry output.
const mailSendReceiptSchema = `{"type":"object","properties":{"success":{"type":"boolean"},"taskId":{"type":"string"},"attempted":{"type":"integer"},"delivered":{"type":"integer"},"failed":{"type":"integer"},"failedIds":{"type":"array","items":{"type":"string"}}},"required":["success","taskId","delivered","failed"]}`

// identityPlayerSchema is one player row with the identity mapping fields
// (DGR-004): roleId is the game-side role number — only unique within one
// server — and accountId groups one person's characters across servers. The
// base playerSchema stays verbatim with gameops-demo; these additive keys
// are documented here.
const identityPlayerSchema = `{"type":"object","properties":{"id":{"type":"string"},"nickname":{"type":"string"},"character":{"type":"string"},"serverId":{"type":"string"},"roleId":{"type":"string"},"accountId":{"type":"string"},"level":{"type":"integer"},"vip":{"type":"integer"},"status":{"type":"string"},"balanceGold":{"type":"integer"},"lastLoginAt":{"type":"string","format":"date-time"},"createdAt":{"type":"string","format":"date-time"}},"required":["id","serverId","roleId"]}`

// identityRedirectSchema is one server-merge redirect row: the pre-merge
// (server, role number) identity mapped to the post-merge player, with the
// original fingerprint and the merge wave that produced it.
const identityRedirectSchema = `{"type":"object","properties":{"id":{"type":"string"},"oldServerId":{"type":"string"},"oldRoleId":{"type":"string"},"newPlayerId":{"type":"string"},"mergeVersion":{"type":"integer"},"fingerprint":{"type":"string"},"mergedAt":{"type":"string","format":"date-time"}},"required":["oldServerId","oldRoleId","newPlayerId","mergeVersion"]}`

// identityResolveSchema is the player.resolve_role output: exactly one
// resolution state per (roleId, optional serverId) query.
const identityResolveSchema = `{"type":"object","properties":{"resolution":{"type":"string","enum":["current","merged","ambiguous","not_found"]},"players":{"type":"array","items":` + identityPlayerSchema + `},"redirect":{"type":["object","null"]}},"required":["resolution","players"]}`

// opLogEntrySchema is one committed write operation in the operation log
// (DGR-006): keyed by the resolved operationId, one entry per committed
// execution — replays append nothing.
const opLogEntrySchema = `{"type":"object","properties":{"id":{"type":"string"},"op":{"type":"string"},"operationId":{"type":"string"},"operator":{"type":"string"},"target":{"type":"string"},"result":{"type":"string"},"inputSummary":{"type":"string"},"at":{"type":"string","format":"date-time"}},"required":["id","op","operationId","at"]}`

// opsQueryViewSchema is the ops.query output: the operation's oplog entries
// joined with its audit rows and credential rows (ledger / mail recipients /
// refund credentials) into one timeline.
const opsQueryViewSchema = `{"type":"object","properties":{"operationId":{"type":"string"},"entries":{"type":"array","items":` + opLogEntrySchema + `},"audit":{"type":"array","items":{"type":"object"}},"credentials":{"type":"object","properties":{"ledger":{"type":"array","items":` + balanceEntrySchema + `},"mailRecipients":{"type":"array","items":` + mailRecipientSchema + `},"refunds":{"type":"array","items":` + refundCredentialSchema + `}}}},"required":["operationId","entries","audit","credentials"]}`

// dgrFunctionDefinitions returns the extension surface.
func dgrFunctionDefinitions(st *store.Store) []gameDefinition {
	return []gameDefinition{
		// order.refund refunds credited orders (full by default, partial by
		// amount). Each execution appends one exactly-once refund credential
		// keyed by the operationId input (undeclared — additionalProperties
		// stays permissive like every write contract).
		{croupier.FunctionDescriptor{ID: "order.refund", Version: "1.0.0", Resource: "order", Operation: "refund", Capability: "action", Execution: "sync", Risk: "high", Enabled: true, InputSchema: `{"type":"object","properties":{"orderNo":{"type":"string"},"amount":{"type":"integer","minimum":0},"reason":{"type":"string"}},"required":["orderNo"]}`, OutputSchema: refundReceiptSchema}, st.OrderRefund},
		// order.reconcile reads back the authoritative order picture: row,
		// credit receipt, refund credentials, summary. The GAME-010 audit
		// chain compares platform credentials against this view.
		{croupier.FunctionDescriptor{ID: "order.reconcile", Version: "1.0.0", Resource: "order", Operation: "reconcile", Capability: "item_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: `{"type":"object","properties":{"orderNo":{"type":"string"}},"required":["orderNo"]}`, OutputSchema: orderReconcileSchema}, st.OrderReconcile},
		// player.balance_history pages a player's ledger rows newest-first
		// (DGR-003). Filters are optional so a zero-object request scans the
		// whole ledger — the DATA-004 reconciliation drill walks every row.
		{croupier.FunctionDescriptor{ID: "player.balance_history", Version: "1.0.0", Resource: "player", Operation: "balance_history", Capability: "collection_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: listInputSchema(`"playerId":{"type":"string"},"currency":{"type":"string"}`), OutputSchema: collectionSchema(balanceEntrySchema)}, st.BalanceHistory},
		// mail_task.send delivers a task to its resolved recipients with
		// per-recipient credential rows (DGR-005). Fault drills on this id
		// turn selected candidates into failed rows; retry_failed then
		// redelivers exactly those.
		{croupier.FunctionDescriptor{ID: "mail_task.send", Version: "1.0.0", Resource: "mail_task", Operation: "send", Capability: "action", Execution: "sync", Risk: "warning", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, OutputSchema: mailSendReceiptSchema}, st.MailTaskSend},
		// mail_task.recipients reads a task's credential rows back (DGR-005):
		// the GAME-003/012 acceptance proof compares these rows against the
		// task's aggregate counters.
		{croupier.FunctionDescriptor{ID: "mail_task.recipients", Version: "1.0.0", Resource: "mail_task", Operation: "recipients", Capability: "collection_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: listInputSchema(`"taskId":{"type":"string"},"status":{"type":"string"}`), OutputSchema: collectionSchema(mailRecipientSchema)}, st.MailTaskRecipients},
		// player.roles_by_account lists one account's characters across every
		// server (DGR-004) — the cross-server full set the GAME-008 TargetRef
		// drill starts from.
		{croupier.FunctionDescriptor{ID: "player.roles_by_account", Version: "1.0.0", Resource: "player", Operation: "roles_by_account", Capability: "collection_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: listInputSchema(`"accountId":{"type":"string"}`), OutputSchema: collectionSchema(identityPlayerSchema)}, st.RolesByAccount},
		// player.resolve_role resolves one role number to exactly one of
		// current / merged / ambiguous / not_found (DGR-004); the redirect
		// view carries the original fingerprint and merge version so the
		// GAME-008 TargetRef chain can drill all three states.
		{croupier.FunctionDescriptor{ID: "player.resolve_role", Version: "1.0.0", Resource: "player", Operation: "resolve_role", Capability: "item_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: `{"type":"object","properties":{"roleId":{"type":"string"},"serverId":{"type":"string"}},"required":["roleId"]}`, OutputSchema: identityResolveSchema}, st.ResolveRole},
		// oplog.list pages the operation log newest-first (DGR-006): one
		// entry per committed write execution, filters on op and operationId.
		{croupier.FunctionDescriptor{ID: "oplog.list", Version: "1.0.0", Resource: "oplog", Operation: "list", Capability: "collection_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: listInputSchema(`"op":{"type":"string"},"operationId":{"type":"string"}`), OutputSchema: collectionSchema(opLogEntrySchema)}, st.OpLogList},
		// ops.query is the authoritative per-operation timeline (DGR-006):
		// oplog entry + audit rows + credential rows sharing the operationId,
		// the GAME-010 audit chain's game-side comparison view.
		{croupier.FunctionDescriptor{ID: "ops.query", Version: "1.0.0", Resource: "ops", Operation: "query", Capability: "item_query", Execution: "sync", Risk: "safe", Enabled: true, InputSchema: `{"type":"object","properties":{"operationId":{"type":"string"}},"required":["operationId"]}`, OutputSchema: opsQueryViewSchema}, st.OpsQuery},
	}
}

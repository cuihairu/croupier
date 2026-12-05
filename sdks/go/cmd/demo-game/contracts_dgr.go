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
	"order.refund",    // DGR-002
	"order.reconcile", // DGR-002
}

// refundCredentialSchema is one exactly-once refund receipt.
const refundCredentialSchema = `{"type":"object","properties":{"refundId":{"type":"string"},"amount":{"type":"integer"},"reason":{"type":"string"},"refundedAt":{"type":"string","format":"date-time"}},"required":["refundId","amount","refundedAt"]}`

// refundReceiptSchema is the order.refund output.
const refundReceiptSchema = `{"type":"object","properties":{"success":{"type":"boolean"},"orderNo":{"type":"string"},"refundId":{"type":"string"},"amount":{"type":"integer"},"refundedTotal":{"type":"integer"},"remaining":{"type":"integer"},"status":{"type":"string"}},"required":["success","orderNo","refundId","amount"]}`

// orderReconcileSchema is the order.reconcile output: order row + credit
// receipt + refund credentials + summary.
const orderReconcileSchema = `{"type":"object","properties":{"order":{"type":"object"},"refunds":{"type":"array","items":` + refundCredentialSchema + `},"credit":{"type":"object","properties":{"gameCredit":{"type":"string"},"gameCreditRef":{"type":"string"},"creditedAt":{"type":"string","format":"date-time"}}},"summary":{"type":"object","properties":{"orderAmount":{"type":"integer"},"refundedTotal":{"type":"integer"},"remaining":{"type":"integer"},"refundCount":{"type":"integer"},"reconciliation":{"type":"string"},"refundable":{"type":"boolean"}},"required":["orderAmount","refundedTotal","remaining","refundCount"]}},"required":["order","refunds","credit","summary"]}`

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
	}
}

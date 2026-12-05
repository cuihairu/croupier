package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-002: order domain state machine — refund credentials, partial refund
// remainder, reconcile read-back. Seeded orders are deterministic: orderNo
// "2026102301" (seq 1) is credited and refundable; "2026102308" (seq 8) is
// paid with gameCredit "missing" and must refuse refunds.

func seededStore(t *testing.T) *store.Store {
	t.Helper()
	mb, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", mb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatalf("seed: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func invokeOrder(t *testing.T, s *store.Store, fn func(context.Context, []byte) ([]byte, error), payload map[string]any) (map[string]any, error) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := fn(context.Background(), raw)
	if err != nil {
		return nil, err
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode response: %v (%s)", err, out)
	}
	return got, nil
}

func reconcileOrder(t *testing.T, s *store.Store, orderNo string) map[string]any {
	t.Helper()
	got, err := invokeOrder(t, s, s.OrderReconcile, map[string]any{"orderNo": orderNo})
	if err != nil {
		t.Fatalf("order.reconcile: %v", err)
	}
	return got
}

func summaryInt(t *testing.T, reconciled map[string]any, key string) int {
	t.Helper()
	summary, ok := reconciled["summary"].(map[string]any)
	if !ok {
		t.Fatalf("reconcile response lacks summary: %v", reconciled)
	}
	return asInt(t, summary, key)
}

func TestOrderRefundFullIdempotent(t *testing.T) {
	s := seededStore(t)
	orderNo := "2026102301"

	// The credit receipt from the seed is visible in the reconcile view.
	reconciled := reconcileOrder(t, s, orderNo)
	credit, ok := reconciled["credit"].(map[string]any)
	if !ok || credit["gameCredit"] != "credited" || credit["gameCreditRef"] == "" {
		t.Fatalf("credit receipt missing from reconcile: %v", reconciled["credit"])
	}

	// Full refund (amount omitted → whole order).
	receipt, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "operationId": "op-refund-full"})
	if err != nil {
		t.Fatalf("order.refund: %v", err)
	}
	if receipt["refundId"] != "refund-"+orderNo+"-1" || receipt["status"] != "refunded" {
		t.Fatalf("full refund receipt wrong: %v", receipt)
	}
	if asInt(t, receipt, "remaining") != 0 {
		t.Fatalf("full refund must leave zero remaining: %v", receipt)
	}

	// Same operationId + same payload replays the committed receipt verbatim.
	replay, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "operationId": "op-refund-full"})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replay["refundId"] != receipt["refundId"] || asInt(t, replay, "amount") != asInt(t, receipt, "amount") {
		t.Fatalf("replay must return the identical receipt: %v vs %v", replay, receipt)
	}

	// Exactly one credential, reconcile matches the refund.
	reconciled = reconcileOrder(t, s, orderNo)
	if summaryInt(t, reconciled, "refundCount") != 1 || summaryInt(t, reconciled, "refundedTotal") != summaryInt(t, reconciled, "orderAmount") {
		t.Fatalf("reconcile summary wrong: %v", reconciled["summary"])
	}
	refunds, ok := reconciled["refunds"].([]any)
	if !ok || len(refunds) != 1 {
		t.Fatalf("reconcile must list exactly one credential: %v", reconciled["refunds"])
	}

	// Nothing left: a fresh refund attempt is refused.
	if _, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "operationId": "op-refund-again"}); err == nil {
		t.Fatal("fully refunded order must refuse further refunds")
	}
}

func TestOrderRefundPartialThenRemainder(t *testing.T) {
	s := seededStore(t)
	orderNo := "2026102302"

	full, err := invokeOrder(t, s, s.OrderReconcile, map[string]any{"orderNo": orderNo})
	if err != nil {
		t.Fatal(err)
	}
	orderAmount := summaryInt(t, full, "orderAmount")
	if orderAmount < 2 {
		t.Fatalf("seed order amount too small for a partial drill: %d", orderAmount)
	}

	// Partial refund: explicit amount.
	receipt, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "amount": 1, "reason": "goodwill", "operationId": "op-part-1"})
	if err != nil {
		t.Fatalf("partial refund: %v", err)
	}
	if receipt["status"] != "partial_refund" || asInt(t, receipt, "remaining") != orderAmount-1 {
		t.Fatalf("partial receipt wrong: %v", receipt)
	}

	// Over-refund is rejected.
	if _, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "amount": orderAmount + 1, "operationId": "op-over"}); err == nil {
		t.Fatal("over-refund must be rejected")
	}
	// Negative amount is rejected.
	if _, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "amount": -5, "operationId": "op-neg"}); err == nil {
		t.Fatal("negative amount must be rejected")
	}

	// Remainder refund completes the order.
	receipt, err = invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": orderNo, "operationId": "op-part-2"})
	if err != nil {
		t.Fatalf("remainder refund: %v", err)
	}
	if receipt["status"] != "refunded" || receipt["refundId"] != "refund-"+orderNo+"-2" {
		t.Fatalf("remainder receipt wrong: %v", receipt)
	}

	reconciled := reconcileOrder(t, s, orderNo)
	if summaryInt(t, reconciled, "refundCount") != 2 || summaryInt(t, reconciled, "remaining") != 0 {
		t.Fatalf("final summary wrong: %v", reconciled["summary"])
	}
	if summaryInt(t, reconciled, "refundedTotal") != orderAmount {
		t.Fatalf("refunded total must equal order amount: %v", reconciled["summary"])
	}
	if reconciled["summary"].(map[string]any)["refundable"] != false {
		t.Fatalf("completed refund must not be refundable: %v", reconciled["summary"])
	}
}

func TestOrderRefundGuards(t *testing.T) {
	s := seededStore(t)

	// paid + missing credit: nothing to refund.
	if _, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": "2026102308", "operationId": "op-paid"}); err == nil {
		t.Fatal("paid order must refuse refunds")
	}
	// Unknown order.
	if _, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": "no-such-order", "operationId": "op-unknown"}); err == nil {
		t.Fatal("unknown order must be refused")
	}
	// Reconcile of an unknown order returns null (read contract): the JSON
	// body "null" decodes to a nil map.
	out, err := invokeOrder(t, s, s.OrderReconcile, map[string]any{"orderNo": "no-such-order"})
	if err != nil {
		t.Fatalf("reconcile unknown: %v", err)
	}
	if out != nil && len(out) != 0 {
		t.Fatalf("unknown order reconcile must be null/empty, got %v", out)
	}
}

func TestOrderRefundCredentialsSurviveRestart(t *testing.T) {
	path := t.TempDir() + "/refund-demo.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := invokeOrder(t, s, s.OrderRefund, map[string]any{"orderNo": "2026102301", "amount": 3, "operationId": "op-restart"}); err != nil {
		t.Fatalf("refund: %v", err)
	}
	_ = s.Close()

	// Reopen: the credential column round-trips through demo_orders.
	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	reconciled := reconcileOrder(t, s2, "2026102301")
	if summaryInt(t, reconciled, "refundCount") != 1 {
		t.Fatalf("credential lost across restart: %v", reconciled["summary"])
	}
	refunds, ok := reconciled["refunds"].([]any)
	if !ok || len(refunds) != 1 {
		t.Fatalf("credential list lost across restart: %v", reconciled["refunds"])
	}
	first, _ := refunds[0].(map[string]any)
	if first["refundId"] != "refund-2026102301-1" || asInt(t, first, "amount") != 3 {
		t.Fatalf("credential fields wrong: %v", first)
	}
}

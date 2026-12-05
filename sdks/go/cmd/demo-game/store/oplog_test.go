package store_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-006: authoritative read-back consistency. Every write function must
// leave its read functions seeing the new value immediately after the invoke
// returns (the write chain commits synchronously), including after a DGR-001
// timeout injection that committed while the caller saw a failure. The
// operation log (oplog) makes every committed execution queryable by its
// operationId: entry + audit rows + credential rows in one timeline.

func mustInvoke(t *testing.T, s *store.Store, fn func(context.Context, []byte) ([]byte, error), payload map[string]any) map[string]any {
	t.Helper()
	got, err := invokeOrder(t, s, fn, payload)
	if err != nil {
		t.Fatalf("invoke failed: %v (%v)", err, payload)
	}
	return got
}

func mustReadBack(t *testing.T, s *store.Store, fn func(context.Context, []byte) ([]byte, error), payload map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := fn(context.Background(), raw)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var view map[string]any
	if err := json.Unmarshal(out, &view); err != nil {
		t.Fatalf("decode read back: %v (%s)", err, out)
	}
	return view
}

func opsQueryOf(t *testing.T, s *store.Store, operationID string) map[string]any {
	t.Helper()
	return mustReadBack(t, s, s.OpsQuery, map[string]any{"operationId": operationID})
}

func opsCredentials(t *testing.T, view map[string]any) map[string][]map[string]any {
	t.Helper()
	raw, ok := view["credentials"].(map[string]any)
	if !ok {
		t.Fatalf("ops.query view lacks credentials: %v", view)
	}
	out := map[string][]map[string]any{}
	for _, key := range []string{"ledger", "mailRecipients", "refunds"} {
		items, _ := raw[key].([]any)
		for _, it := range items {
			out[key] = append(out[key], it.(map[string]any))
		}
	}
	return out
}

func TestWriteAfterReadEveryWriteFunction(t *testing.T) {
	s := seededStore(t)

	// player.create → player.get
	created := mustInvoke(t, s, s.PlayerCreate, map[string]any{"nickname": "回读靶场"})
	newID, _ := created["id"].(string)
	if row := mustReadBack(t, s, s.PlayerGet, map[string]any{"id": newID}); row["nickname"] != "回读靶场" {
		t.Fatalf("player.create read back wrong: %v", row)
	}

	// player.update → player.get
	mustInvoke(t, s, s.PlayerUpdate, map[string]any{"id": "20001", "level": 66})
	if row := mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20001"}); asInt(t, row, "level") != 66 {
		t.Fatalf("player.update read back wrong: %v", row["level"])
	}

	// player.delete → player.get (gone)
	mustInvoke(t, s, s.PlayerDelete, map[string]any{"id": newID})
	if row := mustReadBack(t, s, s.PlayerGet, map[string]any{"id": newID}); row["id"] != nil {
		t.Fatalf("player.delete read back must be empty: %v", row)
	}

	// player.ban → player.get
	mustInvoke(t, s, s.PlayerBan, map[string]any{"playerId": "20002"})
	if row := mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20002"}); row["status"] != "banned" {
		t.Fatalf("player.ban read back wrong: %v", row["status"])
	}

	// player.recharge → player.get + player.balance_history (ledger row lands with the write)
	before := asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20003"}), "balanceGold")
	histBefore := asInt(t, mustReadBack(t, s, s.BalanceHistory, map[string]any{"playerId": "20003"}), "total")
	mustInvoke(t, s, s.PlayerRecharge, map[string]any{"playerId": "20003", "amount": 100, "operationId": "op-war-1"})
	after := asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20003"}), "balanceGold")
	if after != before+100 {
		t.Fatalf("player.recharge read back: %d → %d, want +%d", before, after, 100)
	}
	if histAfter := asInt(t, mustReadBack(t, s, s.BalanceHistory, map[string]any{"playerId": "20003"}), "total"); histAfter != histBefore+1 {
		t.Fatalf("balance_history must see exactly one new row: %d → %d", histBefore, histAfter)
	}

	// player.batchrecharge → player.get (both targets)
	mustInvoke(t, s, s.PlayerBatchRecharge, map[string]any{"playerIds": []string{"20004", "20005"}, "amount": 50, "operationId": "op-war-2"})
	for _, id := range []string{"20004", "20005"} {
		if asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": id}), "balanceGold") == 0 {
			t.Fatalf("batchrecharge read back empty balance for %s", id)
		}
	}

	// player.mail → ops.query entry
	mustInvoke(t, s, s.PlayerMail, map[string]any{"playerId": "20006", "title": "hello", "operationId": "op-war-3"})
	if view := opsQueryOf(t, s, "op-war-3"); len(view["entries"].([]any)) != 1 {
		t.Fatalf("player.mail must leave one oplog entry: %v", view)
	}

	// player.batchban / player.batchunban → player.get
	mustInvoke(t, s, s.PlayerBatchBan, map[string]any{"playerIds": []string{"20007"}})
	if row := mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20007"}); row["status"] != "banned" {
		t.Fatalf("batchban read back wrong: %v", row["status"])
	}
	mustInvoke(t, s, s.PlayerBatchUnban, map[string]any{"playerIds": []string{"20007"}})
	if row := mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20007"}); row["status"] != "active" {
		t.Fatalf("batchunban read back wrong: %v", row["status"])
	}

	// mail_task.create → mail_task.get; update → get; send → recipients
	task := mustInvoke(t, s, s.MailTaskCreate, map[string]any{
		"type": "compensation", "receiverRange": "players", "targetPlayerIds": []string{"20008"},
		"perAmount": 100, "title": "read-back drill",
	})
	taskID, _ := task["id"].(string)
	if got := mustReadBack(t, s, s.MailTaskGet, map[string]any{"id": taskID}); got["title"] != "read-back drill" {
		t.Fatalf("mail_task.create read back wrong: %v", got["title"])
	}
	mustInvoke(t, s, s.MailTaskUpdate, map[string]any{"id": taskID, "title": "read-back drill v2"})
	if got := mustReadBack(t, s, s.MailTaskGet, map[string]any{"id": taskID}); got["title"] != "read-back drill v2" {
		t.Fatalf("mail_task.update read back wrong: %v", got["title"])
	}
	mustInvoke(t, s, s.MailTaskSend, map[string]any{"id": taskID, "operationId": "op-war-4"})
	if rows := mailRecipientsOf(t, s, map[string]any{"taskId": taskID}); len(rows) != 1 || rows[0]["status"] != "delivered" {
		t.Fatalf("mail_task.send read back wrong: %v", rows)
	}

	// mail_task.retry_failed → recipients (fail the only row on send, then clear)
	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "war", FunctionID: "mail_task.send",
		Mode: fault.ModePartialSuccess, ItemEveryN: 1, ErrorCode: "drill_fail",
	}}); err != nil {
		t.Fatal(err)
	}
	task2 := mustInvoke(t, s, s.MailTaskCreate, map[string]any{
		"type": "compensation", "receiverRange": "players", "targetPlayerIds": []string{"20009"},
		"perAmount": 100, "title": "retry drill",
	})
	taskID2, _ := task2["id"].(string)
	mustInvoke(t, s, s.MailTaskSend, map[string]any{"id": taskID2, "operationId": "op-war-5"})
	ctrl.Clear()
	mustInvoke(t, s, s.MailTaskRetryFailed, map[string]any{"id": taskID2, "operationId": "op-war-6"})
	rows := mailRecipientsOf(t, s, map[string]any{"taskId": taskID2})
	if len(rows) != 1 || rows[0]["status"] != "delivered" || rows[0]["operationId"] != "op-war-6" {
		t.Fatalf("mail_task.retry_failed read back wrong: %v", rows)
	}

	// mail_task.cancel → mail_task.get
	task3 := mustInvoke(t, s, s.MailTaskCreate, map[string]any{
		"type": "compensation", "receiverRange": "players", "targetPlayerIds": []string{"20010"},
		"perAmount": 100, "title": "cancel drill",
	})
	taskID3, _ := task3["id"].(string)
	mustInvoke(t, s, s.MailTaskCancel, map[string]any{"id": taskID3})
	if got := mustReadBack(t, s, s.MailTaskGet, map[string]any{"id": taskID3}); got["status"] != "cancelled" {
		t.Fatalf("mail_task.cancel read back wrong: %v", got["status"])
	}

	// ban.create → ban.get; unban → get; extend → get; batch_unban → get
	ban := mustInvoke(t, s, s.BanCreate, map[string]any{"playerId": "20011", "durationHours": 24})
	banID, _ := ban["id"].(string)
	if got := mustReadBack(t, s, s.BanGet, map[string]any{"id": banID}); got["status"] != "active" {
		t.Fatalf("ban.create read back wrong: %v", got["status"])
	}
	mustInvoke(t, s, s.BanExtend, map[string]any{"id": banID, "extraHours": 24})
	if got := mustReadBack(t, s, s.BanGet, map[string]any{"id": banID}); asInt(t, got, "durationHours") != 48 {
		t.Fatalf("ban.extend read back wrong: %v", got["durationHours"])
	}
	ban2 := mustInvoke(t, s, s.BanCreate, map[string]any{"playerId": "20012", "durationHours": 24})
	banID2, _ := ban2["id"].(string)
	mustInvoke(t, s, s.BanUnban, map[string]any{"id": banID})
	if got := mustReadBack(t, s, s.BanGet, map[string]any{"id": banID}); got["status"] != "lifted" {
		t.Fatalf("ban.unban read back wrong: %v", got["status"])
	}
	mustInvoke(t, s, s.BanBatchUnban, map[string]any{"ids": []string{banID2}})
	if got := mustReadBack(t, s, s.BanGet, map[string]any{"id": banID2}); got["status"] != "lifted" {
		t.Fatalf("ban.batch_unban read back wrong: %v", got["status"])
	}

	// order.recredit → order.get
	mustInvoke(t, s, s.OrderRecredit, map[string]any{"orderNo": "2026102308", "operationId": "op-war-7"})
	if got := mustReadBack(t, s, s.OrderGet, map[string]any{"orderNo": "2026102308"}); got["gameCredit"] != "credited" {
		t.Fatalf("order.recredit read back wrong: %v", got["gameCredit"])
	}

	// order.refund → order.get + order.reconcile
	mustInvoke(t, s, s.OrderRefund, map[string]any{"orderNo": "2026102301", "operationId": "op-war-8"})
	got := mustReadBack(t, s, s.OrderGet, map[string]any{"orderNo": "2026102301"})
	refunds, _ := got["refundCredentials"].([]any)
	if len(refunds) != 1 {
		t.Fatalf("order.refund read back wrong: %v", got["refundCredentials"])
	}
	reconciled := reconcileOrder(t, s, "2026102301")
	if summaryInt(t, reconciled, "refundCount") != 1 {
		t.Fatalf("order.reconcile read back wrong: %v", reconciled)
	}

	// activity create → publish → activate → end → rollback, each read back
	act := mustInvoke(t, s, s.ActivityCreate, map[string]any{"name": "回读活动"})
	actID, _ := act["id"].(string)
	if got := mustReadBack(t, s, s.ActivityGet, map[string]any{"id": actID}); got["status"] != "draft" {
		t.Fatalf("activity.create read back wrong: %v", got["status"])
	}
	mustInvoke(t, s, s.ActivityPublish, map[string]any{"id": actID, "note": "v2"})
	if got := mustReadBack(t, s, s.ActivityGet, map[string]any{"id": actID}); got["status"] != "published" || asInt(t, got, "currentVersion") != 2 {
		t.Fatalf("activity.publish read back wrong: %v / %v", got["status"], got["currentVersion"])
	}
	mustInvoke(t, s, s.ActivityActivate, map[string]any{"id": actID})
	if got := mustReadBack(t, s, s.ActivityGet, map[string]any{"id": actID}); got["status"] != "active" {
		t.Fatalf("activity.activate read back wrong: %v", got["status"])
	}
	mustInvoke(t, s, s.ActivityEnd, map[string]any{"id": actID})
	if got := mustReadBack(t, s, s.ActivityGet, map[string]any{"id": actID}); got["status"] != "ended" {
		t.Fatalf("activity.end read back wrong: %v", got["status"])
	}
	mustInvoke(t, s, s.ActivityRollback, map[string]any{"id": actID, "targetVersion": 2})
	if got := mustReadBack(t, s, s.ActivityGet, map[string]any{"id": actID}); got["status"] != "rolled_back" || asInt(t, got, "currentVersion") != 2 {
		t.Fatalf("activity.rollback read back wrong: %v / %v", got["status"], got["currentVersion"])
	}
}

func TestOpsQueryTimelineByOperationId(t *testing.T) {
	s := seededStore(t)

	// Recharge: oplog entry + ledger credential under one operationId.
	if _, err := invokeOrder(t, s, s.OpsQuery, map[string]any{}); err == nil {
		t.Fatal("ops.query without operationId must fail")
	}

	mustInvoke(t, s, s.PlayerRecharge, map[string]any{"playerId": "20001", "amount": 648, "operationId": "op-tl-1"})
	view := opsQueryOf(t, s, "op-tl-1")
	if view["operationId"] != "op-tl-1" {
		t.Fatalf("ops.query echo wrong: %v", view["operationId"])
	}
	entries, _ := view["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("one oplog entry expected: %v", view["entries"])
	}
	entry := entries[0].(map[string]any)
	if entry["op"] != "player.recharge" || entry["operationId"] != "op-tl-1" || entry["result"] != "success" {
		t.Fatalf("oplog entry wrong: %v", entry)
	}
	if !strings.Contains(entry["inputSummary"].(string), "20001") || strings.Contains(entry["inputSummary"].(string), "operationId") {
		t.Fatalf("input summary must carry the input without the key: %v", entry["inputSummary"])
	}
	creds := opsCredentials(t, view)
	if len(creds["ledger"]) != 1 || creds["ledger"][0]["operationId"] != "op-tl-1" {
		t.Fatalf("ledger credentials must join by operationId: %v", creds["ledger"])
	}

	// Replay: the committed receipt returns and the oplog stays exactly-once.
	mustInvoke(t, s, s.PlayerRecharge, map[string]any{"playerId": "20001", "amount": 648, "operationId": "op-tl-1"})
	if view = opsQueryOf(t, s, "op-tl-1"); len(view["entries"].([]any)) != 1 || len(opsCredentials(t, view)["ledger"]) != 1 {
		t.Fatalf("replay must not duplicate oplog rows: %v", view)
	}

	// Mail send: recipient credentials + the audit row join the timeline.
	taskID, ids := mustTenRecipients(t, s)
	mustInvoke(t, s, s.MailTaskSend, map[string]any{"id": taskID, "operationId": "op-tl-2"})
	view = opsQueryOf(t, s, "op-tl-2")
	creds = opsCredentials(t, view)
	if len(creds["mailRecipients"]) != 10 {
		t.Fatalf("mail credentials must join: %d", len(creds["mailRecipients"]))
	}
	audit, _ := view["audit"].([]any)
	if len(audit) != 1 {
		t.Fatalf("audit rows must join the timeline: %v", view["audit"])
	}
	if a := audit[0].(map[string]any); a["action"] != "mail_task.send" || a["operationId"] != "op-tl-2" {
		t.Fatalf("audit row must reference the operation: %v", a)
	}
	_ = ids

	// Refund: credential row carries the operationId.
	mustInvoke(t, s, s.OrderRefund, map[string]any{"orderNo": "2026102301", "operationId": "op-tl-3"})
	view = opsQueryOf(t, s, "op-tl-3")
	creds = opsCredentials(t, view)
	if len(creds["refunds"]) != 1 || creds["refunds"][0]["operationId"] != "op-tl-3" {
		t.Fatalf("refund credential must join: %v", creds["refunds"])
	}

	// Unknown operationId: empty sections, no error.
	view = opsQueryOf(t, s, "op-never-happened")
	if len(view["entries"].([]any)) != 0 || len(view["audit"].([]any)) != 0 || len(opsCredentials(t, view)["ledger"]) != 0 {
		t.Fatalf("unknown operationId must return empty sections: %v", view)
	}
}

func TestOpLogListFiltersAndEnvelope(t *testing.T) {
	s := seededStore(t)
	mustInvoke(t, s, s.PlayerRecharge, map[string]any{"playerId": "20001", "amount": 10, "operationId": "op-ls-1"})
	mustInvoke(t, s, s.PlayerRecharge, map[string]any{"playerId": "20002", "amount": 20, "operationId": "op-ls-2"})
	mustInvoke(t, s, s.OrderRecredit, map[string]any{"orderNo": "2026102308", "operationId": "op-ls-3"})

	rows := func(extra map[string]any) []map[string]any {
		payload := map[string]any{"current": 1, "pageSize": 50}
		for k, v := range extra {
			payload[k] = v
		}
		raw, _ := json.Marshal(payload)
		out, err := s.OpLogList(context.Background(), raw)
		if err != nil {
			t.Fatalf("oplog.list: %v", err)
		}
		var page map[string]any
		if err := json.Unmarshal(out, &page); err != nil {
			t.Fatal(err)
		}
		items, _ := page["items"].([]any)
		rows := make([]map[string]any, 0, len(items))
		for _, it := range items {
			rows = append(rows, it.(map[string]any))
		}
		return rows
	}

	all := rows(nil)
	if len(all) != 3 {
		t.Fatalf("three writes must leave three entries, got %d", len(all))
	}
	// Newest first: op-ls-3 (order.recredit) is the latest write.
	if all[0]["operationId"] != "op-ls-3" || all[2]["operationId"] != "op-ls-1" {
		t.Fatalf("oplog.list order wrong: %v / %v", all[0]["operationId"], all[2]["operationId"])
	}
	if only := rows(map[string]any{"op": "order.recredit"}); len(only) != 1 || only[0]["op"] != "order.recredit" {
		t.Fatalf("op filter wrong: %v", only)
	}
	if only := rows(map[string]any{"operationId": "op-ls-2"}); len(only) != 1 || only[0]["target"] != "20002" {
		t.Fatalf("operationId filter wrong (receipt-derived target expected): %v", only)
	}

	// Envelope: pageSize caps the page.
	raw, _ := json.Marshal(map[string]any{"current": 2, "pageSize": 2})
	out, err := s.OpLogList(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	if page["total"].(float64) != 3 || len(page["items"].([]any)) != 1 || page["page"].(float64) != 2 {
		t.Fatalf("oplog envelope wrong: %v", page)
	}
}

func TestOpLogTimeoutRecoveryAndRestart(t *testing.T) {
	path := t.TempDir() + "/oplog-demo.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(7, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}

	// DGR-001 timeout: the caller's deadline fires while the game side has
	// already committed. In production the transport surfaces the deadline as
	// a timeout error to the invoker; in-process, ctx.Err() marks that moment
	// and the wrapped handler still returns the committed receipt.
	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "t", FunctionID: "player.recharge", Mode: fault.ModeTimeout, DelayMs: 30000,
	}}); err != nil {
		t.Fatal(err)
	}
	before := asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20001"}), "balanceGold")
	raw, err := json.Marshal(map[string]any{"playerId": "20001", "amount": 77, "operationId": "op-to-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	deadline := ctx.Err() == nil // production caller had an open deadline
	wrapped := ctrl.Wrap("player.recharge", fault.Handler(s.PlayerRecharge))
	start := time.Now()
	_, err = wrapped(ctx, raw)
	cancel()
	if err != nil {
		t.Fatalf("wrapped call must return the committed receipt: %v", err)
	}
	if !deadline || time.Since(start) < 45*time.Millisecond || ctx.Err() == nil {
		t.Fatalf("caller deadline must fire (the timeout the invoker sees): deadline=%v elapsed=%v ctxErr=%v", deadline, time.Since(start), ctx.Err())
	}
	ctrl.Clear()
	if after := asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": "20001"}), "balanceGold"); after != before+77 {
		t.Fatalf("post-timeout read back: %d → %d, want +%d (already committed)", before, after, 77)
	}
	view := opsQueryOf(t, s, "op-to-1")
	if len(view["entries"].([]any)) != 1 || len(opsCredentials(t, view)["ledger"]) != 1 {
		t.Fatalf("committed-timeout operation must be queryable: %v", view)
	}
	_ = s.Close()

	// Restart on the same DSN: the oplog and its joins survive.
	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	view = opsQueryOf(t, s2, "op-to-1")
	entries, _ := view["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("oplog entry lost across restart: %v", view)
	}
	if e := entries[0].(map[string]any); e["op"] != "player.recharge" || e["inputSummary"] == "" {
		t.Fatalf("oplog entry shape wrong across restart: %v", e)
	}
	if len(opsCredentials(t, view)["ledger"]) != 1 {
		t.Fatalf("ledger join lost across restart: %v", view)
	}
	rows := opLogRowsOf(t, s2, nil)
	if len(rows) != 1 || rows[0]["operationId"] != "op-to-1" {
		t.Fatalf("oplog.list across restart wrong: %v", rows)
	}
}

func opLogRowsOf(t *testing.T, s *store.Store, extra map[string]any) []map[string]any {
	t.Helper()
	payload := map[string]any{"current": 1, "pageSize": 100}
	for k, v := range extra {
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.OpLogList(context.Background(), raw)
	if err != nil {
		t.Fatalf("oplog.list: %v", err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	items, _ := page["items"].([]any)
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		rows = append(rows, it.(map[string]any))
	}
	return rows
}

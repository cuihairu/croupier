package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier"
	"github.com/xeipuuv/gojsonschema"
)

func TestGameOpsContractsAreComplete(t *testing.T) {
	store := newGameOpsStore()
	defs := gameOpsFunctionDefinitions(store)
	if len(defs) != 34 {
		t.Fatalf("definitions = %d, want 34", len(defs))
	}
	seen := map[string]bool{}
	for _, def := range defs {
		desc := def.desc
		if seen[desc.ID] {
			t.Fatalf("duplicate function %s", desc.ID)
		}
		seen[desc.ID] = true
		if err := validateGameOpsDescriptor(desc); err != nil {
			t.Fatalf("%s invalid descriptor: %v", desc.ID, err)
		}
		if desc.Risk != "safe" && desc.Risk != "warning" && desc.Risk != "high" && desc.Risk != "danger" {
			t.Fatalf("%s unsupported risk %q", desc.ID, desc.Risk)
		}
		if desc.Capability == "" || (desc.Execution != "sync" && desc.Execution != "task") {
			t.Fatalf("%s incomplete execution: capability=%q execution=%q", desc.ID, desc.Capability, desc.Execution)
		}
		if !desc.Enabled {
			t.Fatalf("%s must be enabled", desc.ID)
		}
		// Capability column must be multi-select compatible.
		if _, err := gojsonschema.Validate(gojsonschema.NewStringLoader(desc.InputSchema), gojsonschema.NewGoLoader(map[string]any{})); err != nil {
			t.Fatalf("%s input schema rejects empty request: %v", desc.ID, err)
		}
	}
	// Exactly one task-mode contract exists and it carries the task capability:
	// report.generate reproduces the E2 async/delay/failure/idempotency scenarios.
	taskFuncs := 0
	for _, def := range defs {
		if def.desc.Execution == "task" {
			taskFuncs++
			if def.desc.ID != "report.generate" || def.desc.Capability != "task" {
				t.Fatalf("task-mode function %s must be report.generate with capability task", def.desc.ID)
			}
		}
	}
	if taskFuncs != 1 {
		t.Fatalf("task-mode definitions = %d, want 1 (report.generate)", taskFuncs)
	}
}

func TestGameOpsLifecycleWriteThenRead(t *testing.T) {
	store := newGameOpsStore()

	created := invokeHandler(t, store, "player.create", map[string]any{"nickname": "契约玩家", "level": 42})
	id := created["id"].(string)
	got := invokeHandler(t, store, "player.get", map[string]any{"id": id})
	if got["nickname"] != "契约玩家" || got["level"].(float64) != 42 {
		t.Fatalf("player.get mismatch: %+v", got)
	}

	// Missing shipment → re-credit (reconciliation converges to match)
	order8Raw, _ := store.orderGet(contextTODO(), mustJSON(t, map[string]any{"orderNo": "2026102308"}))
	var order8 map[string]any
	_ = json.Unmarshal(order8Raw, &order8)
	if order8["gameCredit"] != "missing" {
		t.Fatalf("order-8 gameCredit=%v, want missing", order8["gameCredit"])
	}
	invokeHandler(t, store, "order.recredit", map[string]any{"orderNo": "2026102308", "reason": "缺发货"})
	order8Raw, _ = store.orderGet(contextTODO(), mustJSON(t, map[string]any{"orderNo": "2026102308"}))
	var after map[string]any
	_ = json.Unmarshal(order8Raw, &after)
	if after["reconciliation"] != "match" || after["gameCredit"] != "credited" {
		t.Fatalf("order-8 after recredit: %+v", after)
	}

	// Re-credit idempotency: crediting an already-credited order must be
	// explicitly rejected.
	if err := invokeHandlerErr(t, store, "order.recredit", map[string]any{"orderNo": "2026102308", "reason": "重复"}); err == nil || !strings.Contains(err.Error(), "already_credited") {
		t.Fatalf("re-credit should reject idempotently, got %v", err)
	}

	// Ban → unban (read back from the ban table).
	createdBan := invokeHandler(t, store, "ban.create", map[string]any{"playerId": "20001", "durationHours": 24, "reason": "cheating"})
	banID := createdBan["id"].(string)
	banRaw, _ := store.banGet(contextTODO(), mustJSON(t, map[string]any{"id": banID}))
	ban := map[string]any{}
	_ = json.Unmarshal(banRaw, &ban)
	if ban["status"] != "active" {
		t.Fatalf("created ban status=%v", ban["status"])
	}
	invokeHandler(t, store, "ban.unban", map[string]any{"id": banID, "reason": "复核无误"})
	banRaw, _ = store.banGet(contextTODO(), mustJSON(t, map[string]any{"id": banID}))
	ban = map[string]any{}
	_ = json.Unmarshal(banRaw, &ban)
	if ban["status"] != "lifted" {
		t.Fatalf("ban after unban status=%v", ban["status"])
	}

	// Retrying partial failures only clears the failed count and is readable
	// back after `sent`.
	invokeHandler(t, store, "mail_task.retry_failed", map[string]any{"id": "task-mail-1002"})
	task := store.taskByIDLocked("task-mail-1002")
	if task.FailedCount != 0 || task.SentCount != 9 || task.Status != "sent" {
		t.Fatalf("retry result: %+v", task)
	}
	if err := invokeHandlerErr(t, store, "mail_task.retry_failed", map[string]any{"id": "task-mail-1002"}); err == nil {
		t.Fatal("retry with no failed targets must be rejected")
	}

	// Publishing a new activity version → the detail version history gains a
	// v3 record.
	invokeHandler(t, store, "activity.publish_version", map[string]any{"id": "act-4002", "note": "v4 walkthrough"})
	act := store.activityByIDLocked("act-4002")
	if act.CurrentVersion != 4 || act.Status != "published" {
		t.Fatalf("activity after publish: +%+v", act)
	}
	detailRaw, _ := store.activityGet(contextTODO(), mustJSON(t, map[string]any{"id": "act-4002"}))
	var detail map[string]any
	_ = json.Unmarshal(detailRaw, &detail)
	if !strings.Contains(detail["versionHistory"].(string), "v4 walkthrough") {
		t.Fatalf("version history missing v2: %v", detail["versionHistory"])
	}
}

func TestRegisterGameOpsFunctions_Registration(t *testing.T) {
	client := &fakeGameOpsClient{}
	if err := registerGameOpsFunctions(client, newGameOpsStore()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if len(client.registered) != 34 {
		t.Fatalf("registered = %d, want 34", len(client.registered))
	}
	for _, desc := range client.registered {
		if desc.Tags == nil || desc.Summary == "" || desc.Description == "" {
			t.Fatalf("descriptor %s not enriched", desc.ID)
		}
	}
}

func TestRegisterGameOpsFunctions_ClientRejects(t *testing.T) {
	client := &fakeGameOpsClient{failOn: "player.get"}
	err := registerGameOpsFunctions(client, newGameOpsStore())
	if err == nil || !strings.Contains(err.Error(), "register player.get failed") {
		t.Fatalf("want wrapped registration error, got %v", err)
	}
}

func TestGameOpsDescriptorCanonicalIDsAccepted(t *testing.T) {
	// The registration chain normalizes function_id into lowercase stable
	// keys; the template PageSpec and the demo contract must use the same set
	// of lowercase IDs (player.batchban / player.batchunban / player.batchrecharge),
	// otherwise publish validation fails on the exact functions match.
	store := newGameOpsStore()
	for _, def := range gameOpsFunctionDefinitions(store) {
		if def.desc.ID == "player.batchban" || def.desc.ID == "player.batchunban" || def.desc.ID == "player.batchrecharge" {
			if err := validateGameOpsDescriptor(def.desc); err != nil {
				t.Fatalf("%s rejected: %v", def.desc.ID, err)
			}
			continue
		}
	}
}

type fakeGameOpsClient struct {
	registered []croupier.FunctionDescriptor
	failOn     string
}

func (f *fakeGameOpsClient) RegisterFunction(desc croupier.FunctionDescriptor, _ croupier.FunctionHandler) error {
	if desc.ID == f.failOn {
		return errors.New("registration rejected")
	}
	f.registered = append(f.registered, desc)
	return nil
}
func (f *fakeGameOpsClient) Connect(ctx context.Context) error { return nil }
func (f *fakeGameOpsClient) Serve(ctx context.Context) error   { return nil }
func (f *fakeGameOpsClient) Stop() error                       { return nil }
func (f *fakeGameOpsClient) Close() error                      { return nil }

// TestGameOpsMailTaskCreateMultiTargetCompensation covers the D2 batch
// compensation scenario: the demo contract accepts a targetPlayerIds array,
// snapshots the unique target count, and computes perAmount × count.
func TestGameOpsMailTaskCreateMultiTargetCompensation(t *testing.T) {
	store := newGameOpsStore()
	out := invokeHandler(t, store, "mail_task.create", map[string]any{
		"type": "compensation", "title": "批量补偿",
		"receiverRange":   "players",
		"targetPlayerIds": []any{"20001", "20002", "20003", "20002"}, // duplicate should collapse
		"perAmount":       100,
	})
	if out["approvalId"] == nil {
		t.Fatalf("multi-target compensation must enter approval: %+v", out)
	}
	task := store.taskByIDLocked(out["id"].(string))
	if task == nil {
		t.Fatalf("created task not found")
	}
	if task.TargetCount != 3 {
		t.Fatalf("TargetCount = %d, want 3 (unique targets)", task.TargetCount)
	}
	if len(task.TargetPlayerIDs) != 3 {
		t.Fatalf("TargetPlayerIDs = %v, want 3 unique", task.TargetPlayerIDs)
	}
	if task.TotalAmount == nil || *task.TotalAmount != 300 {
		t.Fatalf("TotalAmount = %v, want 300", task.TotalAmount)
	}
	// Read back through the wire contract.
	raw, err := store.mailTaskGet(contextTODO(), mustJSON(t, map[string]any{"id": task.ID}))
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	ids, _ := got["targetPlayerIds"].([]any)
	if len(ids) != 3 {
		t.Fatalf("wire targetPlayerIds = %v, want 3", got["targetPlayerIds"])
	}
	if got["targetCount"].(float64) != 3 || got["totalAmount"].(float64) != 300 {
		t.Fatalf("wire count/total = %v/%v", got["targetCount"], got["totalAmount"])
	}
}

// TestGameOpsMailTaskCreateSingleTargetCompat keeps the legacy single
// targetPlayerId path working for the existing one-player compensation seed.
func TestGameOpsMailTaskCreateSingleTargetCompat(t *testing.T) {
	store := newGameOpsStore()
	out := invokeHandler(t, store, "mail_task.create", map[string]any{
		"type": "compensation", "title": "单人补偿",
		"receiverRange": "players", "targetPlayerId": "20005", "perAmount": 50,
	})
	task := store.taskByIDLocked(out["id"].(string))
	if task.TargetCount != 1 || task.TotalAmount == nil || *task.TotalAmount != 50 {
		t.Fatalf("single target compat: count=%d total=%v", task.TargetCount, task.TotalAmount)
	}
}

// TestGameOpsMailTaskCreatePlayersWithoutIDsRejected covers the audit finding:
// a compensation scoped to players must fail closed when neither the batch
// array nor the legacy single id supplies a target snapshot.
func TestGameOpsMailTaskCreatePlayersWithoutIDsRejected(t *testing.T) {
	store := newGameOpsStore()
	err := invokeHandlerErr(t, store, "mail_task.create", map[string]any{
		"type": "compensation", "title": "无目标补偿",
		"receiverRange": "players", "perAmount": 100,
	})
	if err == nil || !strings.Contains(err.Error(), "指定玩家补偿必须选择至少一名玩家") {
		t.Fatalf("players without ids: err=%v, want explicit target requirement", err)
	}
	if len(store.tasks) > 0 {
		for _, task := range store.tasks {
			if task.Type == "compensation" && task.Title == "无目标补偿" {
				t.Fatalf("players without ids must not persist a task: %+v", task)
			}
		}
	}
}

// TestGameOpsMailTaskCreateCompensationDefaultTargetCount pins the audit fix:
// compensation tasks that are not an explicit multi-player batch default to a
// single target (the web demo's per-target baseline) instead of inheriting the
// mail all-server default of 26, which inflated targetCount and totalAmount.
// players range is NOT in this loop: without a target id it now fail-closes
// (see TestGameOpsMailTaskCreatePlayersWithoutIDsRejected) rather than
// persisting a 1-target task with an empty target snapshot.
func TestGameOpsMailTaskCreateCompensationDefaultTargetCount(t *testing.T) {
	store := newGameOpsStore()
	for _, rangeName := range []string{"all", "server"} {
		payload := map[string]any{
			"type": "compensation", "title": "默认口径", "perAmount": 100,
			"receiverRange": rangeName,
		}
		if rangeName == "server" {
			payload["targetServerId"] = "s1"
		}
		out := invokeHandler(t, store, "mail_task.create", payload)
		task := store.taskByIDLocked(out["id"].(string))
		if task.TargetCount != 1 {
			t.Fatalf("compensation %s: TargetCount = %d, want 1 (web demo baseline)", rangeName, task.TargetCount)
		}
		if task.TotalAmount == nil || *task.TotalAmount != 100 {
			t.Fatalf("compensation %s: TotalAmount = %v, want 100 (perAmount × 1)", rangeName, task.TotalAmount)
		}
	}
}

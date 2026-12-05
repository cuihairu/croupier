package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
)

// DGR-001: the -fault-rules file loader and the registration wrap must
// behave as one surface — file rules install into the controller, wrapped
// handlers fault at the SDK boundary, and stores without a controller pass
// through untouched.

func TestLoadFaultRulesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	doc := `{"rules":[
		{"id":"r1","functionId":"player.recharge","mode":"error","errorCode":"drill_stop","everyN":2},
		{"id":"r2","functionId":"*","mode":"timeout","delayMs":5000},
		{"id":"r3","functionId":"player.batchrecharge","mode":"partial_success","itemRatio":0.3},
		{"id":"broken","functionId":"","mode":"nonsense"}
	]}`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	ctrl := fault.NewController()
	err := loadFaultRules(path, ctrl)
	if err == nil || !strings.Contains(err.Error(), "rules[3]") {
		t.Fatalf("invalid rule must fail with index context, got %v", err)
	}
	if len(ctrl.Statuses()) != 0 {
		t.Fatalf("failed load must keep the previous (empty) set: %+v", ctrl.Statuses())
	}

	// Drop the broken rule: the rest installs.
	good := `{"rules":[
		{"id":"r1","functionId":"player.recharge","mode":"error","errorCode":"drill_stop","everyN":2},
		{"id":"r2","functionId":"*","mode":"timeout","delayMs":5000},
		{"id":"r3","functionId":"player.batchrecharge","mode":"partial_success","itemRatio":0.3}
	]}`
	if err := os.WriteFile(path, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadFaultRules(path, ctrl); err != nil {
		t.Fatalf("valid rules must load: %v", err)
	}
	st := ctrl.Statuses()
	if len(st) != 3 || st[0].ID != "r1" || st[1].Mode != fault.ModeTimeout || st[2].ErrorCode != fault.DefaultErrorCode {
		t.Fatalf("installed rules wrong: %+v", st)
	}

	// Missing file.
	if err := loadFaultRules(filepath.Join(dir, "absent.json"), ctrl); err == nil {
		t.Fatal("missing file must error")
	}
	// Malformed JSON.
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte("{oops"), 0o600)
	if err := loadFaultRules(bad, ctrl); err == nil {
		t.Fatal("malformed file must error")
	}
}

func TestWrapFaultsRoutesThroughController(t *testing.T) {
	st := newTestStore(t)

	// No controller attached: handlers register unchanged.
	st.SetFaults(nil)
	stub := func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil }
	got := wrapFaults(st, "player.recharge", stub)
	if got == nil {
		t.Fatal("wrap must never return nil")
	}
	// The returned func must be the same behavior (can't compare funcs, so
	// call it: no controller means no injection either way).
	if out, err := got(context.Background(), []byte(`{}`)); err != nil || string(out) != `{}` {
		t.Fatalf("passthrough broken: %s %v", out, err)
	}

	// Attach a controller with an error rule: the wrapped handler faults.
	ctrl := fault.NewController()
	st.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{FunctionID: "player.recharge", Mode: fault.ModeError, ErrorCode: "drill"}}); err != nil {
		t.Fatal(err)
	}
	wrapped := wrapFaults(st, "player.recharge", stub)
	if _, err := wrapped(context.Background(), []byte(`{}`)); err == nil || err.Error() != "drill" {
		t.Fatalf("wrapped handler must fault with drill, got %v", err)
	}
	// A different function is untouched.
	if _, err := wrapFaults(st, "player.get", stub)(context.Background(), []byte(`{}`)); err != nil {
		t.Fatalf("other function must pass: %v", err)
	}
}

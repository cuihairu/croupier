package rbac

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeCasbinFixture writes a model/policy file pair into a temp dir and returns the paths.
func writeCasbinFixture(t *testing.T, model, policy string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	modelPath := filepath.Join(dir, "model.conf")
	policyPath := filepath.Join(dir, "policy.csv")
	if err := os.WriteFile(modelPath, []byte(model), 0o600); err != nil {
		t.Fatalf("write model: %v", err)
	}
	if err := os.WriteFile(policyPath, []byte(policy), 0o600); err != nil {
		t.Fatalf("write policy: %v", err)
	}
	return modelPath, policyPath
}

// TestCasbinPolicy_KeyMatch2ArityError calls keyMatch2 with a single argument in the matcher,
// triggering the arity validation error of casbin's built-in KeyMatch2Func, and covers the
// continue branch in Can() when Enforce returns an error.
//
// Note: the custom keyMatch2 closure registered in NewCasbinPolicy is never called --
// casbin v2.135.0's FunctionMap.AddFunction uses sync.Map.LoadOrStore,
// and "keyMatch2" is pre-registered by the built-in function table, so the custom version is silently dropped.
func TestCasbinPolicy_KeyMatch2ArityError(t *testing.T) {
	modelPath, policyPath := writeCasbinFixture(t, `
[request_definition]
r = sub, obj, act

[policy_definition]
p = sub, obj, act

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = keyMatch2(r.obj, p.obj) && keyMatch2(r.obj) && r.sub == p.sub && (p.act == "*" || r.act == p.act)
`, "p, user:alice, /api/v1/roles, GET\n")

	cp, err := NewCasbinPolicy(modelPath, policyPath)
	if err != nil {
		t.Fatalf("NewCasbinPolicy: %v", err)
	}

	// Single-arg keyMatch2 makes the built-in function report an arity error => Enforce errors => Can should DENY.
	if cp.Can("alice", "roles:read") {
		t.Error("expected DENY when matcher function reports arity error")
	}

	obj, act := cp.parsePermission("roles:read")
	if _, err := cp.enforcer.Enforce("user:alice", obj, act); err == nil {
		t.Error("expected arity error from single-arg keyMatch2 call")
	}
}

// TestCasbinPolicy_Can_EnforceError uses a model with 4 request tokens to trigger
// the casbin "invalid request size" error, covering the continue branch in Can() when Enforce errors.
func TestCasbinPolicy_Can_EnforceError(t *testing.T) {
	modelPath, policyPath := writeCasbinFixture(t, `
[request_definition]
r = sub, dom, obj, act

[policy_definition]
p = sub, obj, act

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = r.sub == p.sub && r.obj == p.obj && r.act == p.act
`, "p, user:alice, /api/v1/roles, GET\n")

	cp, err := NewCasbinPolicy(modelPath, policyPath)
	if err != nil {
		t.Fatalf("NewCasbinPolicy: %v", err)
	}

	// Can passes only 3 values while the model requires 4 => both user formats fail enforce => DENY.
	if cp.Can("alice", "roles:read") {
		t.Error("expected DENY when enforcer errors on request size mismatch")
	}
}

// TestEnhancedEvaluator_UnreachableViaEvaluateTerm calls internal functions directly,
// covering fallback branches unreachable via EvaluateAllowIf.
func TestEnhancedEvaluator_InternalFallbacks(t *testing.T) {
	evaluator := NewEnhancedEvaluator(NewPolicy())
	ctx := context.Background()
	authCtx := &AuthContext{User: "u1", Now: time.Now()}

	t.Run("evaluateFunction without paren", func(t *testing.T) {
		// evaluateTerm guarantees "(" is present before entering evaluateFunction,
		// so calling directly with paren-free input covers the openParen == -1 fallback.
		if evaluator.evaluateFunction(ctx, authCtx, "no_paren_term") {
			t.Error("term without paren must evaluate false")
		}
	})

	t.Run("evaluateComparison without operator", func(t *testing.T) {
		// containsComparisonOperator already filtered terms containing operators,
		// so calling directly with operator-free input covers the return false after the loop ends.
		if evaluator.evaluateComparison(ctx, authCtx, "plainTerm") {
			t.Error("term without comparison operator must evaluate false")
		}
	})

	t.Run("compareValues with unknown operator", func(t *testing.T) {
		if evaluator.compareValues(1.0, 2.0, "~=") {
			t.Error("unknown operator must evaluate false")
		}
	})
}

// TestEnhancedEvaluator_TimeWindowSplitMismatch covers evaluateTimeWindow:
// the term matches the time-window regex but splitting by "-" yields not 2 parts (and no day match), so it returns false.
func TestEnhancedEvaluator_TimeWindowSplitMismatch(t *testing.T) {
	evaluator := NewEnhancedEvaluator(NewPolicy())
	authCtx := &AuthContext{User: "u1", Now: time.Now()}

	if evaluator.EvaluateAllowIf(context.Background(), authCtx, "09:00-17:00-x") {
		t.Error("time window with 3 dash parts and no day match must evaluate false")
	}
}

// TestUnifiedPolicyEngine_ValidateApprovals_Empty covers validateApprovals'
// fast-fail branch when approvals is empty.
func TestUnifiedPolicyEngine_ValidateApprovals_Empty(t *testing.T) {
	engine := NewUnifiedPolicyEngine(NewPolicy())

	if engine.validateApprovals(context.Background(), &TwoPersonRulePolicy{Threshold: 1}, nil, time.Now()) {
		t.Error("empty approvals must fail validation")
	}
}

// TestUnifiedPolicyEngine_ParseExpiryTime_Invalid covers parseExpiryTime's
// branch returning nil when the duration parses to 0.
func TestUnifiedPolicyEngine_ParseExpiryTime_Invalid(t *testing.T) {
	engine := NewUnifiedPolicyEngine(NewPolicy())

	if got := engine.parseExpiryTime("not-a-duration", time.Now()); got != nil {
		t.Errorf("invalid expiry time must yield nil, got %v", got)
	}
}

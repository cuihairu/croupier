package declare

// Additional tests for declare.go: full shape table for ParseFunctionOwner (non-plugin prefix / empty
// trailing segment / no dot separator / normal extraction), hyphen and boundary-length closed set for
// ValidatePluginName, plugin-name validation passthrough in Validate, non-object top-level JSON in
// validateObjectSchema (accepted by json.Valid, rejected by structured decoding), validation passthrough /
// default low risk / version fallback in Metadata, and the risk-to-FunctionSecurity enum and four-level
// behaviorMode mapping (all asserted end-to-end through Metadata).
//
// Honest skips: none - this package is a pure-function contract surface with all arms reachable.

import (
	"strings"
	"testing"

	functionv1 "github.com/cuihairu/croupier/pkg/pb/croupier/function/v1"
)

func TestParseFunctionOwnerShapes(t *testing.T) {
	for _, pair := range []struct {
		in, want string
	}{
		{"game.item.get", ""},   // non-plugin prefix
		{"pluginology.x.y", ""}, // prefix is not a full segment (CutPrefix matches a raw string prefix)
		{"plugin.", ""},         // empty rest
		{"plugin.shop", ""},     // no dot separator
		{"plugin..x", ""},       // empty segment name
		{"plugin.shop.item.get", "shop"},
	} {
		if got := ParseFunctionOwner(pair.in); got != pair.want {
			t.Fatalf("ParseFunctionOwner(%q) = %q, want %q", pair.in, got, pair.want)
		}
	}
}

func TestValidatePluginNameBoundaries(t *testing.T) {
	for _, name := range []string{"ab", "9lives", "shop-api", strings.Repeat("a", 64)} {
		if err := ValidatePluginName(name); err != nil {
			t.Fatalf("ValidatePluginName(%q) = %v", name, err)
		}
	}
	for _, name := range []string{
		"a",                     // too short
		strings.Repeat("a", 65), // too long
		"Ab",                    // uppercase
		"-ab",                   // leading hyphen
		"shop_api",              // underscore is outside the character set
		"sh op",                 // space
	} {
		if err := ValidatePluginName(name); err == nil {
			t.Fatalf("ValidatePluginName(%q) accepted", name)
		}
	}
}

func TestValidatePropagatesPluginNameCheck(t *testing.T) {
	// valid descriptor + invalid plugin name -> plugin-name check rejects first
	if err := Validate("AB", validDescriptor()); err == nil ||
		!strings.Contains(err.Error(), "must match [a-z0-9][a-z0-9-]*") {
		t.Fatalf("validate plugin name = %v", err)
	}
}

func TestValidateObjectSchemaRejectsNonObjectJSON(t *testing.T) {
	// array literal accepted by json.Valid: rejected by structured decoding at the type header
	d := validDescriptor()
	d.ParamSchema = "[]"
	if err := Validate("httpget", d); err == nil ||
		!strings.Contains(err.Error(), "param_schema: json") {
		t.Fatalf("array param schema = %v", err)
	}
}

func TestMetadataPropagatesValidationFailure(t *testing.T) {
	d := validDescriptor()
	d.ID = "game.item.get" // outside the plugin namespace
	if _, err := Metadata("httpget", "1.0.0", d); err == nil ||
		!strings.Contains(err.Error(), "plugin.httpget.") {
		t.Fatalf("metadata validate passthrough = %v", err)
	}
}

func TestMetadataDefaultsRiskAndVersion(t *testing.T) {
	d := validDescriptor()
	d.RiskLevel = ""
	md, err := Metadata("httpget", "", d)
	if err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if md.Security.RiskLevel != functionv1.FunctionSecurity_RISK_LEVEL_LOW {
		t.Fatalf("default risk = %v", md.Security.RiskLevel)
	}
	if md.Behavior.Mode != functionv1.FunctionBehavior_MODE_QUERY || !md.Behavior.Idempotent {
		t.Fatalf("low risk behavior = %v/%v", md.Behavior.Mode, md.Behavior.Idempotent)
	}
	if md.Version != "0.0.0" {
		t.Fatalf("default version = %q", md.Version)
	}
	if !md.Security.AuditLog {
		t.Fatal("plugin functions must always be audit-logged")
	}
}

func TestMetadataMapsRiskLevelsEndToEnd(t *testing.T) {
	for _, pair := range []struct {
		risk string
		want functionv1.FunctionSecurity_RiskLevel
	}{
		{RiskMedium, functionv1.FunctionSecurity_RISK_LEVEL_MEDIUM},
		{RiskHigh, functionv1.FunctionSecurity_RISK_LEVEL_HIGH},
		{RiskDanger, functionv1.FunctionSecurity_RISK_LEVEL_DANGER},
	} {
		d := validDescriptor()
		d.RiskLevel = pair.risk
		md, err := Metadata("httpget", "1.0.0", d)
		if err != nil {
			t.Fatalf("metadata(%s): %v", pair.risk, err)
		}
		if md.Security.RiskLevel != pair.want {
			t.Fatalf("risk %s mapped to %v, want %v", pair.risk, md.Security.RiskLevel, pair.want)
		}
		// non-low risk -> non-idempotent command (conservative default until descriptors gain an explicit behavior field)
		if md.Behavior.Mode != functionv1.FunctionBehavior_MODE_COMMAND || md.Behavior.Idempotent {
			t.Fatalf("risk %s behavior = %v/%v", pair.risk, md.Behavior.Mode, md.Behavior.Idempotent)
		}
	}
}

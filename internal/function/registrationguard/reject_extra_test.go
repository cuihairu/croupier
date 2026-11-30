package registrationguard

import (
	"testing"
)

// ForbiddenPresentationField: empty/whitespace-only key returns early.
func TestForbiddenPresentationFieldEmptyKey(t *testing.T) {
	field, forbidden := ForbiddenPresentationField("   ")
	if forbidden || field != "" {
		t.Fatalf("empty key should not be forbidden, got %q %v", field, forbidden)
	}
	field, forbidden = ForbiddenPresentationField("DISPLAY-NAME")
	if !forbidden || field != "display-name" {
		t.Fatalf("case-insensitive match failed: %q %v", field, forbidden)
	}
}

// outputSchema hit / returns false when both schemas are clean.
func TestFindPresentationViolationOutputSchemaAndClean(t *testing.T) {
	violation, found := FindPresentationViolation(nil, ``, `{"type":"object","x-menu":"Reports"}`)
	if !found {
		t.Fatal("outputSchema violation should be found")
	}
	if violation.Field != "x-menu" || violation.Location != "outputSchema.x-menu" {
		t.Fatalf("unexpected violation %+v", violation)
	}

	if _, found := FindPresentationViolation(nil, `{"type":"object"}`, `{"type":"object"}`); found {
		t.Fatal("clean schemas should report no violation")
	}
}

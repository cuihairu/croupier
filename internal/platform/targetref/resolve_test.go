package targetref_test

import (
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/targetref"
)

func mustSource(t *testing.T, mappings []targetref.Mapping) *targetref.StaticMappingSource {
	t.Helper()
	s, err := targetref.NewStaticMappingSource(mappings)
	if err != nil {
		t.Fatalf("build mapping source: %v", err)
	}
	return s
}

func TestResolveCurrentRefSingle(t *testing.T) {
	ref := roleRef("demo-game", "demo", "s2", "10001")
	s := mustSource(t, []targetref.Mapping{{Current: ref}})
	res, err := targetref.ResolveCurrentRef(s, ref)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != targetref.ResolutionCurrent {
		t.Fatalf("status = %q, want current", res.Status)
	}
	if !targetref.FingerprintMatches(res.Current, targetref.IdentityFingerprint(ref)) {
		t.Fatal("resolved current identity mismatch")
	}
}

func TestResolveCurrentRefAmbiguousRefuses(t *testing.T) {
	ref := roleRef("demo-game", "demo", "s2", "10001")
	// Two current mappings claim the same identity: the source may not pick.
	s := mustSource(t, []targetref.Mapping{
		{Current: roleRef("demo-game", "demo", "s2", "10001")},
		{Current: roleRef("demo-game", "demo", "s2", "10001")},
	})
	_, err := targetref.ResolveCurrentRef(s, ref)
	if !errors.Is(err, targetref.ErrAmbiguousTarget) {
		t.Fatalf("want ambiguous_target, got %v", err)
	}
}

func TestResolveCurrentRefMissingIsUnresolved(t *testing.T) {
	s := mustSource(t, nil)
	_, err := targetref.ResolveCurrentRef(s, roleRef("demo-game", "demo", "s2", "ghost"))
	if !errors.Is(err, targetref.ErrUnresolvedTarget) {
		t.Fatalf("want unresolved_target, got %v", err)
	}
}

func TestMergedOldRefResolvesReadOnlyWithProvenance(t *testing.T) {
	// Server merge: old server s1 folded into s2. The old reference resolves
	// through the mapping, records original fingerprint + merge version, and
	// is never rewritten (the resolution reports merged, both sides kept).
	oldRef := roleRef("demo-game", "demo", "s1", "10001")
	current := roleRef("demo-game", "demo", "s2", "10001")
	originalFp := targetref.IdentityFingerprint(oldRef)
	s := mustSource(t, []targetref.Mapping{{
		Current:             current,
		OriginalFingerprint: originalFp,
		MergeVersion:        "merge-2026-12-01",
	}})
	res, err := targetref.ResolveCurrentRef(s, oldRef)
	if err != nil {
		t.Fatalf("resolve merged: %v", err)
	}
	if res.Status != targetref.ResolutionMerged {
		t.Fatalf("status = %q, want merged", res.Status)
	}
	if res.OriginalFingerprint != originalFp {
		t.Fatalf("original fingerprint not preserved: %q", res.OriginalFingerprint)
	}
	if res.MergeVersion != "merge-2026-12-01" {
		t.Fatalf("merge version not preserved: %q", res.MergeVersion)
	}
	if res.Current.ServerID != "s2" {
		t.Fatalf("resolved server = %q, want s2", res.Current.ServerID)
	}
}

func TestRedirectWithoutProvenanceIsRejected(t *testing.T) {
	// A mapping that redirects identity but records no original fingerprint
	// would silently rewrite references — rejected (read-only rule).
	ref := roleRef("demo-game", "demo", "s2", "10001")
	redirected := roleRef("demo-game", "demo", "s2", "10001-alias")
	s := mustSource(t, []targetref.Mapping{{Current: redirected}})
	_, err := targetref.ResolveCurrentRef(s, ref)
	if err == nil {
		t.Fatal("redirect without provenance must be rejected")
	}
}

func TestResolveRejectsInvalidRef(t *testing.T) {
	s := mustSource(t, nil)
	_, err := targetref.ResolveCurrentRef(s, targetref.Ref{Scope: targetref.Scope{GameID: "g", Env: "e"}})
	if err == nil {
		t.Fatal("invalid ref must be rejected before lookup")
	}
}

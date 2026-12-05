package targetref

import (
	"fmt"
	"strings"
)

// Mapping is one current-target mapping supplied by the game authority
// service (ADR 0002 decision 5 draft semantics: mappings come from the game,
// never derived by the platform from display names or search results).
type Mapping struct {
	// Current is the present target the reference resolves to. Exactly the
	// stable fields are significant; Display is informational.
	Current Ref
	// MergedFrom is optional provenance: when this mapping exists because a
	// server merge redirected an old reference, OriginalFingerprint identifies
	// the pre-merge reference and the resolution records both sides.
	OriginalFingerprint string
	MergeVersion        string
}

// MappingSource abstracts the per-game identity-mapping capability the game
// authority declares. Implementations return the candidate current targets
// for a reference; the resolver applies the 0-or-1 rule itself, so a source
// that would return several matches surfaces as ambiguity rather than a
// silent pick.
type MappingSource interface {
	// LookupCurrent returns the candidate current targets for ref within its
	// own scope. Implementations must not cross scopes and must not derive
	// matches from Display.
	LookupCurrent(ref Ref) ([]Mapping, error)
}

// Resolution is the read-only result of resolving a reference. Merged
// resolutions carry both the original fingerprint and the resolved reference;
// nothing is ever rewritten (ADR 0002 decision 4 draft semantics).
type Resolution struct {
	// Status is "current" or "merged".
	Status string
	// Current is the resolved reference (targeting the current target).
	Current Ref
	// OriginalFingerprint is set for merged resolutions: the pre-merge
	// reference identity, kept for audit trail.
	OriginalFingerprint string
	MergeVersion        string
}

const (
	ResolutionCurrent = "current"
	ResolutionMerged  = "merged"
)

// ResolveCurrentRef applies the ambiguity-blocking rule to a mapping lookup:
// exactly one current target resolves, zero fails unresolved, more than one
// fails ambiguous. Ref scope must equal the requested scope — resolution is
// never asked to search across games.
func ResolveCurrentRef(source MappingSource, ref Ref) (Resolution, error) {
	if err := Validate(ref); err != nil {
		return Resolution{}, err
	}
	mappings, err := source.LookupCurrent(ref)
	if err != nil {
		return Resolution{}, fmt.Errorf("mapping lookup failed: %w", err)
	}
	switch len(mappings) {
	case 0:
		return Resolution{}, ErrUnresolvedTarget
	case 1:
		m := mappings[0]
		if err := Validate(m.Current); err != nil {
			return Resolution{}, fmt.Errorf("mapping source returned an invalid current ref: %w", err)
		}
		if !sameIdentity(ref, m.Current) && m.OriginalFingerprint == "" {
			return Resolution{}, fmt.Errorf("%w: mapping redirects identity but records no original fingerprint",
				ErrInvalidRef)
		}
		status := ResolutionCurrent
		if m.OriginalFingerprint != "" {
			status = ResolutionMerged
		}
		return Resolution{
			Status:              status,
			Current:             m.Current,
			OriginalFingerprint: m.OriginalFingerprint,
			MergeVersion:        m.MergeVersion,
		}, nil
	default:
		return Resolution{}, ErrAmbiguousTarget
	}
}

// sameIdentity compares the stable identity fields of two references
// (fingerprint equality).
func sameIdentity(a, b Ref) bool {
	return IdentityFingerprint(a) == IdentityFingerprint(b)
}

// StaticMappingSource is an in-memory MappingSource for tests and local
// tools. Matching is by stable identity only: a lookup matches when the
// candidate mapping's original identity equals the requested identity (same
// fingerprint), or — for non-redirecting entries — when the mapping's current
// identity equals it.
type StaticMappingSource struct {
	mappings []Mapping
	// byOriginal indexes redirecting mappings by original fingerprint.
	byOriginal map[string][]Mapping
	// byCurrent indexes non-redirecting mappings by current fingerprint.
	byCurrent map[string][]Mapping
}

// NewStaticMappingSource builds a source over the given mappings. Redirecting
// entries (OriginalFingerprint set) are indexed by that fingerprint;
// plain entries are indexed by their current identity.
func NewStaticMappingSource(mappings []Mapping) (*StaticMappingSource, error) {
	s := &StaticMappingSource{
		mappings:   mappings,
		byOriginal: map[string][]Mapping{},
		byCurrent:  map[string][]Mapping{},
	}
	for _, m := range mappings {
		if err := Validate(m.Current); err != nil {
			return nil, fmt.Errorf("invalid mapping current ref: %w", err)
		}
		if ofp := strings.TrimSpace(m.OriginalFingerprint); ofp != "" {
			s.byOriginal[ofp] = append(s.byOriginal[ofp], m)
			continue
		}
		s.byCurrent[IdentityFingerprint(m.Current)] = append(s.byCurrent[IdentityFingerprint(m.Current)], m)
	}
	return s, nil
}

// LookupCurrent implements MappingSource.
func (s *StaticMappingSource) LookupCurrent(ref Ref) ([]Mapping, error) {
	fp := IdentityFingerprint(ref)
	out := make([]Mapping, 0, 2)
	out = append(out, s.byCurrent[fp]...)
	// A redirecting lookup key: the caller asks for the pre-merge identity.
	out = append(out, s.byOriginal[fp]...)
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

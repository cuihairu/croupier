// Package targetref implements the mechanism half of the unified game target
// reference (todo GAME-008, narrowed by the 2026-12-05 user order to target
// resolution under multi-game registration): the Ref shape, identity
// fingerprints, ambiguity/refusal rules, and a registration-surface resolver
// that maps a business target to exactly one live execution target.
//
// Draft boundary: ADR 0002 (docs/architecture/adr/0002-game-authority-target-ref.md)
// is still Proposed. This package deliberately stays mechanism-only — nothing
// here is wired into pages, approvals, tasks, audit persistence, or the local
// Player tables, and no schema is created. The Ref shape and the
// resolution/ambiguity rules follow the identity-model design the ADR
// restates; when GAME-007 flips the ADR to Accepted the approved half (wiring
// + mapping-source integrations + persistence) lands on top of these types
// without reshaping them.
//
// Ambiguity blocking is the core rule: resolution returns 0 or 1 current
// targets. Multiple matches or missing mappings refuse execution with
// ambiguous_target / unresolved_target — no sort-order picks, no fuzzy
// auto-selection, and never a fallback to gameId/env or a host address as a
// business server.
package targetref

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// TargetType enumerates the business target kinds the identity model defines.
type TargetType string

const (
	// TargetPlayerRole is a role on one business server (uniqueness at least
	// (scope, serverId, roleId)).
	TargetPlayerRole TargetType = "player_role"
	// TargetPlayerAccount is an account that may span servers.
	TargetPlayerAccount TargetType = "player_account"
	// TargetServer is one business server (game zone/server, not a host).
	TargetServer TargetType = "server"
	// TargetPlayerCohort is a named player cohort (a set, not a single role).
	TargetPlayerCohort TargetType = "player_cohort"
)

// Scope is the game/environment namespace a reference lives in.
type Scope struct {
	GameID string `json:"gameId"`
	Env    string `json:"env"`
}

// Ref is the unified cross-layer target reference. Pages, approvals, tasks,
// function invocations, and audit store this one shape — no per-layer
// abbreviations (ADR 0002 decision 3, draft semantics). Wire keys are
// lowerCamelCase per the contract naming rule.
type Ref struct {
	TargetType TargetType `json:"targetType"`
	Scope      Scope      `json:"scope"`
	// RoleID/AccountID/ServerID/CohortID are the stable business identifiers.
	// Which of them are required depends on TargetType (see Validate).
	RoleID    string `json:"roleId,omitempty"`
	AccountID string `json:"accountId,omitempty"`
	ServerID  string `json:"serverId,omitempty"`
	CohortID  string `json:"cohortId,omitempty"`
	// Display is a search/rendering aid only — never identity, never a
	// mapping source. It is excluded from the fingerprint.
	Display string `json:"display,omitempty"`
	// ResolvedAt records when the reference was last resolved. It is excluded
	// from the fingerprint.
	ResolvedAt string `json:"resolvedAt,omitempty"`
	// IdentityFingerprint is IdentityFingerprint(ref) as set by the producer;
	// consumers recompute and compare instead of trusting the field.
	IdentityFingerprint string `json:"identityFingerprint,omitempty"`
}

// Errors returned by resolution. The code strings are the stable machine
// identifiers surfaces render or branch on.
var (
	// ErrAmbiguousTarget: the reference matches more than one current target.
	// Execution must be refused, never narrowed by ordering.
	ErrAmbiguousTarget = errors.New("ambiguous_target")
	// ErrUnresolvedTarget: no current target matches the reference.
	ErrUnresolvedTarget = errors.New("unresolved_target")
	// ErrCrossScopeRefusal: the reference belongs to a different game/env
	// scope than the one resolution was asked for. Refused, never re-scoped.
	ErrCrossScopeRefusal = errors.New("cross_scope_refusal")
	// ErrInvalidRef: the reference fails structural validation.
	ErrInvalidRef = errors.New("invalid_target_ref")
)

func requiredIDs(t TargetType) (role, account, server, cohort bool) {
	switch t {
	case TargetPlayerRole:
		return true, false, true, false
	case TargetPlayerAccount:
		return false, true, false, false
	case TargetServer:
		return false, false, true, false
	case TargetPlayerCohort:
		return false, false, false, true
	}
	return false, false, false, false
}

// Validate checks the structural contract: known TargetType, non-empty scope,
// and the stable identifiers the type requires. Display is never sufficient.
func Validate(ref Ref) error {
	if ref.TargetType == "" {
		return fmt.Errorf("%w: targetType is required", ErrInvalidRef)
	}
	role, account, server, cohort := requiredIDs(ref.TargetType)
	if !role && !account && !server && !cohort {
		return fmt.Errorf("%w: unknown targetType %q", ErrInvalidRef, string(ref.TargetType))
	}
	if strings.TrimSpace(ref.Scope.GameID) == "" || strings.TrimSpace(ref.Scope.Env) == "" {
		return fmt.Errorf("%w: scope.gameId and scope.env are required", ErrInvalidRef)
	}
	if role && strings.TrimSpace(ref.RoleID) == "" {
		return fmt.Errorf("%w: player_role requires roleId", ErrInvalidRef)
	}
	if role && strings.TrimSpace(ref.ServerID) == "" {
		return fmt.Errorf("%w: player_role requires serverId (uniqueness is at least scope+serverId+roleId)", ErrInvalidRef)
	}
	if account && strings.TrimSpace(ref.AccountID) == "" {
		return fmt.Errorf("%w: player_account requires accountId", ErrInvalidRef)
	}
	if server && strings.TrimSpace(ref.ServerID) == "" {
		return fmt.Errorf("%w: server target requires serverId", ErrInvalidRef)
	}
	if cohort && strings.TrimSpace(ref.CohortID) == "" {
		return fmt.Errorf("%w: player_cohort requires cohortId", ErrInvalidRef)
	}
	return nil
}

// fingerprintInput is the canonical fingerprint preimage: scope + type +
// stable IDs only. Display, ResolvedAt, and the fingerprint itself are
// excluded per the identity model (they are search/rendering aids).
type fingerprintInput struct {
	TargetType TargetType `json:"targetType"`
	Scope      Scope      `json:"scope"`
	RoleID     string     `json:"roleId,omitempty"`
	AccountID  string     `json:"accountId,omitempty"`
	ServerID   string     `json:"serverId,omitempty"`
	CohortID   string     `json:"cohortId,omitempty"`
}

// IdentityFingerprint computes the canonical identity fingerprint: SHA-256
// over the deterministic JSON encoding of the stable identity fields. It is
// stable across display renames and resolution time.
//
// serverId participates in the fingerprint only where the identity model
// places it inside the unique key: player_role (scope+serverId+roleId) and
// server (serverId is the identity). For player_account and player_cohort the
// server is current location resolved through mappings, never identity — the
// fingerprint of "account X" is the same wherever X currently lives, so a
// caller that asks the authority where X is can match its mapping without
// knowing the answer in advance.
func IdentityFingerprint(ref Ref) string {
	in := fingerprintInput{
		TargetType: ref.TargetType,
		Scope:      ref.Scope,
		RoleID:     ref.RoleID,
		AccountID:  ref.AccountID,
		CohortID:   ref.CohortID,
	}
	role, _, server, _ := requiredIDs(ref.TargetType)
	if role || server {
		in.ServerID = ref.ServerID
	}
	b, err := json.Marshal(in)
	if err != nil {
		// fingerprintInput is a plain struct of strings; marshal cannot fail.
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// FingerprintMatches recomputes the fingerprint of a reference and compares
// it with the claimed value. An empty claimed value fails closed.
func FingerprintMatches(ref Ref, claimed string) bool {
	if strings.TrimSpace(claimed) == "" {
		return false
	}
	return IdentityFingerprint(ref) == claimed
}

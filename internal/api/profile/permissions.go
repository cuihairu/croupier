package profile

import (
	"context"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/security/rbac"
)

// Permission resolution: turns the list of permission ids a user holds into a
// front-end-renderable resource → action structure, plus an access level.
//
// Background (docs/BUGS.md BUG-018 / BUG-019): both endpoints used to fabricate
// data —
//   - GET /profile/games hardcoded `Permissions` to `[]string{}`, always empty
//     for every user and every game (not a missed query filter — a literal), so
//     an admin's "game access permissions" stayed blank forever;
//   - GET /profile/permissions returned `permissions[]` as one entry per role,
//     resource always the literal "role", with the role name stuffed into
//     actions — not a permission list at all.
//
// Yet the real permission ids had **already been queried** (`permissionIDs`);
// the code just stopped there. Worse, role names leaked into `permissionIDs`
// (`appendPermission(role)`), so when the front end diffed it against the
// permission catalog, "admin" showed up as a nonexistent permission.
// This wires the real data through and keeps role names and permission ids
// fully apart.
//
// Semantics: RBAC hangs off roles and is **not split along the game
// dimension**. A single user's permission set is identical across all games;
// what is actually split per game is "visible games / visible envs"
// (admin_game_env_scopes, already used by GetUserGames to filter). Therefore
// per-game permissions are either "all permissions" (holding a wildcard) or
// that one shared permission set — there is no "only this operation on this
// game" semantic.

// accessFull / accessScoped / accessNone are the access levels.
const (
	// accessFull holds a wildcard permission (* / admin:all / admin role),
	// equivalent to all permissions.
	accessFull = "full"
	// accessScoped holds an explicit permission set (possibly empty: role names
	// only, with no permissions attached).
	accessScoped = "scoped"
	// accessNoAccess has no explicit permissions and no wildcard.
	accessNoAccess = "none"
)

// accessScopeRole documents the grant dimension of permissions and is sent
// down with the response for front-end display, so users do not assume "each
// game can be authorized separately".
const accessScopeRole = "role"

// resolvedPermissions is the resolution result.
type resolvedPermissions struct {
	// IDs are the **permission ids** the user actually holds (whitespace
	// trimmed, deduplicated, sorted). Role names are not included.
	IDs []string
	// Groups is resource → actions, stably sorted lexicographically.
	Groups []ProfilePermission
	// FullAccess reports that the user holds a wildcard permission (* or
	// admin:all).
	FullAccess bool
	// AccessLevel is one of accessFull / accessScoped / accessNone.
	AccessLevel string
}

// resolvePermissions resolves held permission ids into resource → action
// groups.
//
// The resource axis comes from the **prefix of the permission id**
// (`pages:write` → resource=pages), not the permissions table's `resource`
// column: that column stores the module (e.g. dashboard), which would collapse
// the 38 catalog entries into 7 values, leaving the rendered tree with just 7
// nodes that do not line up with the ids.
func resolvePermissions(owned []string) resolvedPermissions {
	ids := dedupeSorted(owned)

	fullAccess := false
	actionsByResource := make(map[string]map[string]struct{})
	for _, id := range ids {
		resource, action := rbac.SplitLogicalPermission(id)
		// Deciding "global full access" requires **both dimensions wildcard**.
		//
		// Looking at only one is wrong: `user:*` is merely "all actions on the
		// user resource", with no access to any other resource; counting it as
		// fullAccess would make the front end render every entry as "granted" —
		// yet another fake state (exactly what this change exists to eliminate).
		// Only resource and action both being `*` (ids "" / "*" / "admin:all")
		// is truly equivalent to all permissions.
		if resource == "*" && action == "*" {
			fullAccess = true
		}
		if resource == "" || resource == "*" {
			// Global wildcard entries do not land in a concrete resource group —
			// otherwise a fake "*" resource node would be rendered.
			continue
		}
		set := actionsByResource[resource]
		if set == nil {
			set = make(map[string]struct{})
			actionsByResource[resource] = set
		}
		set[action] = struct{}{}
	}

	groups := make([]ProfilePermission, 0, len(actionsByResource))
	for res, set := range actionsByResource {
		actions := make([]string, 0, len(set))
		for a := range set {
			actions = append(actions, a)
		}
		sort.Strings(actions)
		groups = append(groups, ProfilePermission{Resource: res, Actions: actions})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Resource < groups[j].Resource })

	level := accessNoAccess
	switch {
	case fullAccess:
		level = accessFull
	case len(ids) > 0:
		level = accessScoped
	}

	return resolvedPermissions{IDs: ids, Groups: groups, FullAccess: fullAccess, AccessLevel: level}
}

// userPermissionSet is the resolved "roles + permissions" of a user.
type userPermissionSet struct {
	// RoleGrants holds per-role permission grant details (used by the role →
	// resource → action tree).
	RoleGrants []RolePermissionGrant
	// Roles are the role names (deduplicated, sorted).
	Roles []string
	// PermissionIDs are the real permission ids (deduplicated, sorted),
	// **excluding role names**.
	PermissionIDs []string
	// IsAdmin reports a hit on the admin / super_admin role.
	IsAdmin bool
	// Resolved is the group structure parsed from PermissionIDs.
	Resolved resolvedPermissions
}

// collectUserPermissionSet aggregates a user's roles and the permissions
// attached to those roles.
//
// Key fix (BUG-019): role names **no longer** leak into PermissionIDs. The old
// implementation called appendPermission(role) for every role, so an admin's
// permissionIDs contained ["*", "admin", "user:read", ...] all at once; when
// the front end diffed permissionIDs against the permission catalog to render
// "granted/not granted", "admin" became a phantom permission that could never
// be found.
func collectUserPermissionSet(ctx context.Context, s *Service, roleModels []model.Role) userPermissionSet {
	roles := make([]string, 0, len(roleModels))
	isAdmin := false
	roleIDs := make([]uint, 0, len(roleModels))
	seenRole := make(map[string]struct{}, len(roleModels))

	for _, role := range roleModels {
		name := strings.TrimSpace(role.Name)
		if name == "" {
			continue
		}
		roleIDs = append(roleIDs, role.ID)
		if _, dup := seenRole[name]; dup {
			continue
		}
		seenRole[name] = struct{}{}
		roles = append(roles, name)
		if isPrivilegedRoleName(name) {
			isAdmin = true
		}
	}
	sort.Strings(roles)

	// Only real permission ids enter here; wildcards are one kind of permission
	// id (configs/permissions.json lists both "*" and "admin:all"), so adding a
	// wildcard for the admin role is legitimate.
	owned := make([]string, 0, len(roleModels)*4+2)
	if isAdmin {
		owned = append(owned, "admin:all", "*")
	}

	// Per-role detail: answers "which role granted this action". Role names map
	// one-to-one onto roleIDs, so both are built in the same pass, avoiding a
	// repeat of the "role name vs permission mismatch".
	grants := make([]RolePermissionGrant, 0, len(roleModels))
	if s.roleModel != nil && len(roleIDs) > 0 {
		if rolePermMap, err := s.roleModel.GetRolesPermissionIDs(ctx, roleIDs); err == nil {
			byID := make(map[uint]string, len(roleModels))
			for _, role := range roleModels {
				if n := strings.TrimSpace(role.Name); n != "" {
					byID[role.ID] = n
				}
			}
			seenGrant := make(map[string]struct{}, len(roleModels))
			for _, role := range roleModels {
				name := byID[role.ID]
				if name == "" {
					continue
				}
				if _, dup := seenGrant[name]; dup {
					continue
				}
				seenGrant[name] = struct{}{}
				// Keep the entry even when the role has no permissions, otherwise
				// that role's node would be missing from the tree
				grants = append(grants, RolePermissionGrant{
					Role:          name,
					PermissionIDs: dedupeSorted(rolePermMap[role.ID]),
				})
				owned = append(owned, rolePermMap[role.ID]...)
			}
			sort.Slice(grants, func(i, j int) bool { return grants[i].Role < grants[j].Role })
		}
	}

	resolved := resolvePermissions(owned)
	return userPermissionSet{
		RoleGrants:    grants,
		Roles:         roles,
		PermissionIDs: resolved.IDs,
		IsAdmin:       isAdmin,
		Resolved:      resolved,
	}
}

// isPrivilegedRoleName reports whether a role is equivalent to an admin.
func isPrivilegedRoleName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "admin", "super_admin":
		return true
	default:
		return false
	}
}

// perGamePermissions returns the permission labels to display for a game.
//
// Because RBAC is not split by game, the same user's permission set is
// identical across all visible games:
//   - holding a wildcard → returns ["*"], rendered by the front end as "all
//     permissions";
//   - otherwise → returns the real held permission ids (possibly an empty
//     array, in which case the front end must state "no explicit permissions"
//     explicitly rather than leave it blank).
//
// What this adds over the old implementation (always []string{} for every user
// and every game) is exactly the admin case: this field used to stay empty
// for admins forever.
func perGamePermissions(resolved resolvedPermissions) []string {
	if resolved.FullAccess {
		return []string{"*"}
	}
	// Copy so callers cannot mutate the underlying slice
	return append([]string(nil), resolved.IDs...)
}

// dedupeSorted trims whitespace, deduplicates, and sorts.
func dedupeSorted(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		t := strings.TrimSpace(v)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

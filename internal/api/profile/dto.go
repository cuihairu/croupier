package profile

// ProfileGame is a game profile entry.
type ProfileGame struct {
	GameId      string      `json:"gameId"`
	GameName    string      `json:"gameName"`
	Color       string      `json:"color"`
	Envs        []string    `json:"envs"`
	EnvMeta     interface{} `json:"envMeta"`
	Permissions []string    `json:"permissions"`
	// AccessLevel is the access level: full (holds the wildcard, equivalent to
	// all permissions) / scoped (has an explicit permission set) / none (no
	// explicit permissions at all).
	//
	// Previously Permissions was the literal []string{} for every user on every
	// game, so admin's "game access permissions" were always empty and
	// unexplainable (docs/BUGS.md BUG-018). With AccessLevel the frontend can
	// distinguish "all permissions", "some permissions", and "no explicit
	// permissions".
	AccessLevel string `json:"accessLevel,omitempty"`
	// PermissionScope describes the dimension permissions are granted on,
	// always "role".
	//
	// RBAC attaches to roles and is not split per game; what is split per
	// game/env is "visible games and visible envs" (GetUserGames already
	// filters by admin_game_env_scopes). Surfacing this fact to the frontend
	// avoids users assuming each game can be authorized individually and
	// treating the empty list as a bug.
	PermissionScope string `json:"permissionScope,omitempty"`
}

// ProfileGamesRequest is the get-my-games request.
type ProfileGamesRequest struct {
}

// ProfileGamesResponse is the get-my-games response.
type ProfileGamesResponse struct {
	Games []ProfileGame `json:"games"`
}

// ProfileGetRequest is the get-profile request.
type ProfileGetRequest struct {
}

// ProfileGetResponse is the get-profile response.
type ProfileGetResponse struct {
	ProfileInfo
}

// ProfileInfo is the profile information.
type ProfileInfo struct {
	Id          int64    `json:"id"`
	Username    string   `json:"username"`
	Nickname    string   `json:"nickname"`
	Email       string   `json:"email"`
	Phone       string   `json:"phone"`
	Active      bool     `json:"active"`
	Roles       []string `json:"roles"`
	Avatar      string   `json:"avatar"`
	CreatedAt   string   `json:"createdAt"`
	UpdatedAt   string   `json:"updatedAt"`
	LastLoginAt string   `json:"lastLoginAt,omitempty"`
}

// ProfilePasswordRequest is the change-password request.
type ProfilePasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

// ProfilePermission is one permission.
type ProfilePermission struct {
	Resource string   `json:"resource"`
	Actions  []string `json:"actions"`
	GameId   string   `json:"gameId,omitempty"`
	Env      string   `json:"env,omitempty"`
}

// ProfilePermissionsRequest is the list-permissions request.
type ProfilePermissionsRequest struct {
	GameId string `form:"gameId"`
	Env    string `form:"env"`
}

// ProfilePermissionsResponse is the list-permissions response.
type ProfilePermissionsResponse struct {
	// Permissions is the real resource → action grouping (sorted
	// lexicographically).
	//
	// Previously this was fabricated data — one entry per role with resource
	// always the literal "role" and actions filled with role names — not a
	// permission list at all (docs/BUGS.md BUG-019).
	Permissions []ProfilePermission `json:"permissions"`
	Admin       bool                `json:"admin"`
	Roles       []string            `json:"roles"`
	// PermissionIDs are the permission ids the user actually holds, **not role
	// names** (same as BUG-019). The frontend diffs it against the permission
	// catalog to render the "granted / not granted" states.
	PermissionIDs []string `json:"permissionIDs,omitempty"`
	// AccessLevel access level: full / scoped / none.
	AccessLevel string `json:"accessLevel,omitempty"`
	// PermissionScope grant dimension, always "role" (RBAC is not split per
	// game).
	PermissionScope string `json:"permissionScope,omitempty"`
	// FullAccess holds the wildcard permission (* / admin:all). When true the
	// frontend must not read any "not granted" entry as "this action is really
	// unavailable".
	FullAccess bool `json:"fullAccess,omitempty"`
	// RolePermissions maps which role granted which permission ids, used to
	// render the role → resource → action permission tree.
	//
	// Before, only the union (PermissionIDs) existed and there was no way to
	// answer "which role granted this action" — the tree degenerated into a
	// flat list. Roles with no permissions also appear (empty arrays);
	// otherwise accounts "with roles but zero permissions" would not show any
	// of their roles in the tree at all.
	RolePermissions []RolePermissionGrant `json:"rolePermissions,omitempty"`
}

// RolePermissionGrant is one role's permission grant details.
type RolePermissionGrant struct {
	// Role is the role name (for display, original casing preserved).
	Role string `json:"role"`
	// PermissionIDs are the permission ids attached to this role
	// (deduplicated, sorted).
	PermissionIDs []string `json:"permissionIds"`
}

// ProfileUpdateRequest is the update-profile request.
//
// Everything uses pointers + omitempty: a nil pointer means "the request did
// not carry this field" and the stored value must be kept. Previously, with
// bare strings Go's JSON binding decoded missing fields into empty strings,
// which the service then wrote unconditionally — "only change the nickname"
// would wipe avatar/email/phone, and "only change the avatar" would wipe
// nickname/email/phone (docs/BUGS.md BUG-012). docs/api/profile.md had long
// described this endpoint with partial-update semantics; the code just never
// implemented it.
type ProfileUpdateRequest struct {
	Nickname *string `json:"nickname"`
	Email    *string `json:"email"`
	Phone    *string `json:"phone"`
	Avatar   *string `json:"avatar"`
}

// ProfileUpdateResponse is the update-profile response.
type ProfileUpdateResponse struct {
	Ok bool `json:"ok"`
}

// ChangePasswordRequest is the change-password request.
type ChangePasswordRequest struct {
	OldPassword string `json:"oldPassword" binding:"required"`
	NewPassword string `json:"newPassword" binding:"required,min=6"`
}

// ChangePasswordResponse is the change-password response.
type ChangePasswordResponse struct {
	Ok bool `json:"ok"`
}

// GameInfo is a game info entry.
type GameInfo struct {
	GameID   string `json:"gameId"`
	GameName string `json:"gameName"`
}

// ScopeUpdateRequest is the update-current-game/env-selection request.
type ScopeUpdateRequest struct {
	GameID string `json:"gameId" binding:"required"`
	Env    string `json:"env" binding:"required"`
}

// ScopeUpdateResponse is the update-current-game/env-selection response.
type ScopeUpdateResponse struct {
	Ok bool `json:"ok"`
}

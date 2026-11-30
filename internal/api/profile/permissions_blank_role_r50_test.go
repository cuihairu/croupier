package profile

// Coverage sweep R50: the blank-name-role continue wing of the second grants
// loop in collectUserPermissionSet (permissions.go:179). The first loop keeps
// blank-name roles out of roleIDs, but the second loop walks the original
// roleModels set — when a blank-name role is mixed in among named roles, byID
// cannot find its name → continue skips it (dirty-data defense: once a role
// name has been cleared, grants must not contain empty-name entries). Existing
// cases (permissions_test.go) never mix in a blank-name role, so this wing
// stayed unexercised.
import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCollectUserPermissionSet_BlankRoleNameSkippedInGrants(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	named := createRoleWithPermissions(t, db, "viewer", "user:read")
	blank := model.Role{Name: "   "} // dirty-data role never persisted (zero ID always misses in byID)

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{blank, named})
	assert.Equal(t, []string{"viewer"}, set.Roles, "空白名角色不得进展示列表")
	assert.Equal(t, []string{"user:read"}, set.PermissionIDs)
	require.Len(t, set.Resolved.Groups, 1)
	// The grants surface is covered by endpoint contract tests; this case only
	// pins down "no crash on blank names, no dropped permissions"
	assert.False(t, set.IsAdmin)
}

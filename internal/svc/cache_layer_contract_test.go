// Regression for the design-debt fix: GetAdminByUsernameCached now has a
// symmetric contract for an empty username. Previously an empty/whitespace-only
// username silently returned (nil, nil), which was asymmetric with the
// "return an error on lookup failure" contract — callers could not distinguish
// "invalid argument" from "successful lookup with no data". Now an empty
// username returns an explicit error; the normal path for non-empty usernames is unchanged.
package svc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAdminByUsernameCached_EmptyUsernameReturnsError(t *testing.T) {
	svcCtx := setupTestServiceContext(t)
	ctx := context.Background()

	for _, username := range []string{"", "   ", "\t"} {
		admin, err := svcCtx.GetAdminByUsernameCached(ctx, username)
		assert.Error(t, err, "空 username（%q）必须返回 error", username)
		assert.Nil(t, admin, "error 时不得返回非 nil admin")
		assert.Contains(t, err.Error(), "username", "错误信息应指明 username 为空")
	}

	// A non-empty username still follows the normal lookup path: an unknown user makes FindByUsername return an error.
	_, err := svcCtx.GetAdminByUsernameCached(ctx, "no-such-user")
	require.Error(t, err)
}

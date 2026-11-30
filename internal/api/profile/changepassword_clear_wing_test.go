// Coverage sweep round 19 (wt-api): closing out the trailing Update error
// wing (400-401) of service.go ChangePassword — storage failures while
// clearing must_change_password / recomputing password_expires_at after a
// successful password change must propagate. Injection: reuse the package's
// registerFailUpdateCallback, which only intercepts map writes on the
// must_change_password column (UpdatePassword/BumpTokenVersion both write by
// column name and are unaffected).
package profile

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestService_ChangePassword_ClearPolicyUpdateError(t *testing.T) {
	db := setupTestDB(t)
	service := newRealService(t)
	createPlainAdmin(t, db, "clearpolicyfailuser")

	registerFailUpdateCallback(t, db, "test_r19_fail_must_change", "must_change_password")

	_, err := service.ChangePassword(context.Background(), "clearpolicyfailuser", &ChangePasswordRequest{
		OldPassword: "password123",
		NewPassword: "newpassword456",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "修改密码失败")
}

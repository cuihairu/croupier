package utils

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// initPolicySettings builds a real Layered singleton (the production read path of settings.Current())
// and writes the policy keys through the L3 store — policy validation and the settings page share the same data plane.
func initPolicySettings(t *testing.T, overrides map[string]string) {
	t.Helper()
	dsn := "file:" + t.TempDir() + "/policy.db?_pragma=synchronous(OFF)"
	db, err := gorm.Open(gsqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, model.AutoMigrate(db))
	store := model.NewPlatformSettingModel(db)
	settings.InitLayered(context.Background(), &settings.ConfigInput{}, store)
	for key, raw := range overrides {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	}
	settings.Current().Reload(context.Background(), store)
	t.Cleanup(settings.ResetForTest)
}

func TestValidatePassword_PolicyOffKeepsBuiltInBaseline(t *testing.T) {
	initPolicySettings(t, nil)

	// built-in baseline: 8 chars + 2 classes is enough to pass (lowercase + digits only)
	_, err := ValidatePassword("abcd1234")
	assert.NoError(t, err)
	// the weak-password list and length checks still apply
	_, err = ValidatePassword("password")
	assert.Error(t, err)
	_, err = ValidatePassword("ab1")
	assert.Error(t, err)
}

func TestValidatePassword_PolicyTightens(t *testing.T) {
	initPolicySettings(t, map[string]string{
		"security.passwordMinLength":        "12",
		"security.passwordRequireUppercase": "true",
		"security.passwordRequireSpecial":   "true",
	})

	// passes the built-in rules but not the policy: 10 chars without uppercase and without special chars
	_, err := ValidatePassword("abcd123456")
	require.Error(t, err)
	forbidden, ok := err.(*errorx.CodeError)
	require.True(t, ok)
	assert.Contains(t, forbidden.Message, "账号安全策略")

	// meets the length requirement but lacks uppercase
	_, err = ValidatePassword("abcd1234efg!@#")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "大写字母")

	// missing special character
	_, err = ValidatePassword("Abcd1234efgh")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "特殊字符")

	// meets every requirement
	_, err = ValidatePassword("Abcd1234!efg")
	assert.NoError(t, err)
}

func TestValidatePassword_PolicyMinLengthOnlyTightens(t *testing.T) {
	// policy value below the built-in 8: no loosening (a 3-char password is still rejected per the built-in baseline)
	initPolicySettings(t, map[string]string{"security.passwordMinLength": "4"})
	_, err := ValidatePassword("ab1")
	assert.Error(t, err)
	_, err = ValidatePassword("abcd1234")
	assert.NoError(t, err)
}

func TestPasswordExpiresAtFromPolicy(t *testing.T) {
	initPolicySettings(t, nil)
	assert.Nil(t, PasswordExpiresAtFromPolicy(), "策略关闭 = 永不过期")

	initPolicySettings(t, map[string]string{"security.passwordMaxAgeDays": "30"})
	expiresAt := PasswordExpiresAtFromPolicy()
	require.NotNil(t, expiresAt)
	// expiry moment is about 30 days later (±1 minute tolerance)
	assert.WithinDuration(t, time.Now().UTC().Add(30*24*time.Hour), *expiresAt, time.Minute)
}

func TestSecurityPolicyMFARequiredReadsThroughCurrent(t *testing.T) {
	// the settings read surface of mfaSetupRequired/mfaGate: Current() takes effect hot via L3
	initPolicySettings(t, map[string]string{"security.mfaRequired": "true"})
	assert.True(t, settings.Current().SecurityPolicy().MFARequired)
}

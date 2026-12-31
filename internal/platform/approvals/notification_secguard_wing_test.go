// Coverage sweep round 20 (wt-api): closing out the outbound security guard
// interception wing (760-761) of notification.go defaultPostJSONWithHeaders —
// with sec.* keys enabled, a non-allowlisted port is rejected at CheckURL
// (no real connection is made). The injected key is sec.allowPorts (the port
// decision happens before DNS resolution, avoiding the local-resolver
// pitfall of hijacking short hostnames; see the round 9 ledger).
// settings singleton manipulation is confined to sequential test cases (this
// package has no t.Parallel, verified).
package approvals

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDefaultPostJSONWithHeaders_SecguardPortBlocked(t *testing.T) {
	settings.ResetForTest()
	t.Cleanup(settings.ResetForTest)

	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/notif_secguard.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.PlatformSetting{}))
	store := model.NewPlatformSettingModel(db)
	ctx := context.Background()
	settings.InitLayered(ctx, &settings.ConfigInput{}, store)

	require.NoError(t, store.Set(ctx, settings.KeySecAllowPorts, json.RawMessage(`"80"`), "tester"))
	settings.Current().Reload(ctx, store)

	err = defaultPostJSONWithHeaders(ctx, "http://203.0.113.9:9999/hook", []byte(`{}`), nil)
	require.Error(t, err, "非白名单端口的出站须被 secguard 拦截")
	assert.Contains(t, err.Error(), "端口", "拦截原因应为端口不在允许清单")
}

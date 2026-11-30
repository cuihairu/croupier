// Coverage targets: dispatchExternal per-channel delivery failures (server 500 →
// sender error logged only) and dispatchInApp in-app message write failure (database closed) logged only, no panic.
package notify_test

import (
	"context"
	"net/http"
	"testing"

	gsqlite "github.com/glebarez/sqlite"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	notifyservice "github.com/cuihairu/croupier/internal/service/notify"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// All three channels (WeCom/Feishu/generic webhook) return 500: the sender
// reports failure, Dispatch only logs, and the in-app message main flow is unaffected.
func TestDispatchExternalChannelFailuresV9(t *testing.T) {
	svc, db := setupNotify(t)
	cs := newCapturedServer(http.StatusInternalServerError)
	defer cs.srv.Close()

	setNotifySetting(t, db, settings.KeyNotifyWecomURL, `"`+cs.srv.URL+`/wecom"`)
	setNotifySetting(t, db, settings.KeyNotifyFeishuURL, `"`+cs.srv.URL+`/feishu"`)
	setNotifySetting(t, db, settings.KeyNotifyFeishuSecret, `"s"`)
	setNotifySetting(t, db, settings.KeyNotifyWebhookURL, `"`+cs.srv.URL+`/hook"`)
	setNotifySetting(t, db, settings.KeyNotifyWebhookSecret, `"whsec"`)

	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{
			Title:      "审批待处理",
			Message:    "玩家查询等待审批",
			Recipients: []string{"alice"},
			Priority:   "high",
		})
	})

	// Each of the three channels receives one delivery request (server 500, but the request was sent).
	assert.Len(t, cs.body("/wecom"), 1)
	assert.Len(t, cs.body("/feishu"), 1)
	assert.Len(t, cs.body("/hook"), 1)

	// In-app messages are unaffected by external channel failures.
	var count int64
	require.NoError(t, db.Model(&model.Message{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

// In-app message write failure (connection pool closed): only a Warn log, no panic.
func TestDispatchInAppCreateFailureV9(t *testing.T) {
	settings.ResetForTest()
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/notify-v9.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	// layered is nil: external channels are skipped, only the in-app message path is active.
	svc := notifyservice.New(nil, model.NewMessageModel(db))
	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{
			Type:       "approval.created",
			Title:      "t",
			Message:    "m",
			Recipients: []string{"alice", "bob"},
		})
	})
}

// Coverage targets: dispatchExternal wiring for the three channels
// (DingTalk / generic webhook / email), Dispatch with a nil receiver,
// dispatchInApp's EncodeData failure degradation, and joinRecipients'
// comma-joining branch.
package notify_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	notifyservice "github.com/cuihairu/croupier/internal/service/notify"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setNotifySetting(t *testing.T, db *gorm.DB, key, rawValue string) {
	t.Helper()
	m := model.NewPlatformSettingModel(db)
	require.NoError(t, m.Set(context.Background(), key, json.RawMessage(rawValue), "tester"))
	settings.Current().Reload(context.Background(), m)
}

// capturedServer records received requests (the handler runs in the server
// goroutine, so locking is required).
type capturedServer struct {
	mu     sync.Mutex
	bodies map[string][]string
	srv    *httptest.Server
}

func newCapturedServer(status int) *capturedServer {
	cs := &capturedServer{bodies: map[string][]string{}}
	cs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf, _ := io.ReadAll(r.Body)
		cs.mu.Lock()
		cs.bodies[r.URL.Path] = append(cs.bodies[r.URL.Path], string(buf))
		cs.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	return cs
}

func (cs *capturedServer) body(path string) []string {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.bodies[path]
}

func TestDispatch_NilReceiver(t *testing.T) {
	var svc *notifyservice.Service
	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{Title: "t"})
	})
}

func TestDispatch_DingTalkAndWebhook(t *testing.T) {
	svc, db := setupNotify(t)
	cs := newCapturedServer(http.StatusOK)
	defer cs.srv.Close()

	setNotifySetting(t, db, settings.KeyNotifyDingtalkURL, `"`+cs.srv.URL+`/ding"`)
	setNotifySetting(t, db, settings.KeyNotifyWebhookURL, `"`+cs.srv.URL+`/hook"`)
	setNotifySetting(t, db, settings.KeyNotifyWebhookSecret, `"whsec"`)

	svc.Dispatch(context.Background(), notifyservice.Event{
		Type:       "approval.created",
		Title:      "审批待处理",
		Message:    "玩家查询等待审批",
		Recipients: []string{"alice", "bob"},
		Priority:   "high",
	})

	// DingTalk group bot: one markdown delivery whose body contains the title.
	ding := cs.body("/ding")
	require.Len(t, ding, 1)
	assert.Contains(t, ding[0], "审批待处理")
	assert.Contains(t, ding[0], "markdown")

	// Generic webhook: recipients joined with commas (all joinRecipients branches),
	// carrying the audience.
	hook := cs.body("/hook")
	require.Len(t, hook, 1)
	assert.Contains(t, hook[0], `"recipient":"alice,bob"`)
	assert.Contains(t, hook[0], `"audience":"croupier"`)

	// In-app messages are unaffected by external channel configuration.
	var count int64
	require.NoError(t, db.Model(&model.Message{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)
}

// Review finding: BudgetEvaluator parsed the budget NotifyChannels and dropped
// it, so Dispatch did not route by channel. Regression: when Event.Channels is
// non-empty, only the listed channels are sent.
func TestDispatch_ChannelRoutingFilter(t *testing.T) {
	svc, db := setupNotify(t)
	cs := newCapturedServer(http.StatusOK)
	defer cs.srv.Close()

	setNotifySetting(t, db, settings.KeyNotifyDingtalkURL, `"`+cs.srv.URL+`/ding"`)
	setNotifySetting(t, db, settings.KeyNotifyWebhookURL, `"`+cs.srv.URL+`/hook"`)

	// DingTalk only: the webhook must not receive it, DingTalk must; in-app
	// messages (the in_app alias) are still sent.
	svc.Dispatch(context.Background(), notifyservice.Event{
		Type:       "cost.budget",
		Title:      "[预算告警]",
		Message:    "本月已超",
		Recipients: []string{"alice"},
		Priority:   "warning",
		Channels:   []string{"dingtalk", "in_app"},
	})

	assert.Len(t, cs.body("/ding"), 1, "钉钉应收到预算告警")
	assert.Len(t, cs.body("/hook"), 0, "未选 webhook 渠道不应收到")
	var count int64
	require.NoError(t, db.Model(&model.Message{}).Count(&count).Error)
	assert.Equal(t, int64(1), count, "站内信（in_app）仍应送达")
}

func TestDispatch_ExternalSendFailureLogsOnly(t *testing.T) {
	svc, db := setupNotify(t)
	// Server returns 500: the DingTalk sender treats it as a failure, and Dispatch
	// only logs it without panicking.
	cs := newCapturedServer(http.StatusInternalServerError)
	defer cs.srv.Close()
	setNotifySetting(t, db, settings.KeyNotifyDingtalkURL, `"`+cs.srv.URL+`/ding"`)

	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{Title: "t", Recipients: []string{"alice"}})
	})
	// The main flow (in-app message) is unaffected by the notification failure.
	var count int64
	require.NoError(t, db.Model(&model.Message{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestDispatch_EmailChannel(t *testing.T) {
	svc, db := setupNotify(t)
	// emailEnabled but no host configured: email sending is skipped without an error.
	setNotifySetting(t, db, settings.KeyNotifyEmailEnabled, "true")
	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{Title: "t", Recipients: []string{"alice"}})
	})

	// host=127.0.0.1 with a kept port: the dial is refused and the failure is only logged.
	setNotifySetting(t, db, settings.KeyNotifySMTPHost, `"127.0.0.1"`)
	setNotifySetting(t, db, settings.KeyNotifySMTPPort, "1")
	setNotifySetting(t, db, settings.KeyNotifySMTPFrom, `"gm@example.com"`)
	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{Title: "t", Recipients: []string{"alice@example.com"}})
	})
	var count int64
	require.NoError(t, db.Model(&model.Message{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)
}

func TestDispatch_InAppDataEncodeFailure(t *testing.T) {
	svc, db := setupNotify(t)
	// Data contains a non-serializable value: EncodeData failure degrades to nil
	// and the message is still written.
	svc.Dispatch(context.Background(), notifyservice.Event{
		Title:      "t",
		Recipients: []string{"alice"},
		Data:       map[string]interface{}{"ch": make(chan int)},
	})
	var msg model.Message
	require.NoError(t, db.First(&msg).Error)
	assert.Equal(t, "alice", msg.To)
	assert.Empty(t, msg.Data)
}

func TestDispatch_OnlyLayeredNoMessageModel(t *testing.T) {
	// layered present but no messageModel: external channels only; in-app is
	// safely skipped.
	_, db := setupNotify(t)
	settings.ResetForTest()
	layered := settings.InitLayered(context.Background(), &settings.ConfigInput{}, model.NewPlatformSettingModel(db))
	svc := notifyservice.New(layered, nil)
	assert.NotPanics(t, func() {
		svc.Dispatch(context.Background(), notifyservice.Event{Title: "t", Recipients: []string{"a"}})
	})
}

// WeCom/Feishu channel wiring: after the URLs are configured, dispatchExternal
// delivers to both channels.
func TestDispatchExternal_WecomAndFeishu(t *testing.T) {
	var wecomBody, feishuBody []byte
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wecomBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	defer wecomSrv.Close()
	feishuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feishuBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	defer feishuSrv.Close()

	settings.ResetForTest()
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/notify-wf.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, model.AutoMigrate(db))
	settingStore := model.NewPlatformSettingModel(db)
	layered := settings.InitLayered(context.Background(), &settings.ConfigInput{}, settingStore)
	setStr := func(key, val string) {
		require.NoError(t, settingStore.Set(context.Background(), key, json.RawMessage(`"`+val+`"`), "test"))
		layered.Reload(context.Background(), settingStore)
	}
	setStr("notification.wecomUrl", wecomSrv.URL)
	setStr("notification.feishuUrl", feishuSrv.URL)
	setStr("notification.feishuSecret", "s")

	svc := notifyservice.New(layered, nil)
	svc.Dispatch(context.Background(), notifyservice.Event{
		Type: "approval_required", Title: "T", Message: "M",
	})

	require.NotEmpty(t, wecomBody, "wecom 应收到投递")
	assert.Contains(t, string(wecomBody), `"msgtype":"markdown"`)
	assert.Contains(t, string(wecomBody), "T")

	require.NotEmpty(t, feishuBody, "feishu 应收到投递")
	assert.Contains(t, string(feishuBody), `"msg_type":"text"`)
}

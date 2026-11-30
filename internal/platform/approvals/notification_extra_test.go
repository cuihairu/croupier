package approvals

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmailSender_SendBranches(t *testing.T) {
	t.Run("no host is a no-op", func(t *testing.T) {
		sender := NewEmailSender("", 0, "", "", "")
		require.NoError(t, sender.Send(context.Background(), "user@example.com", NotificationEvent{Title: "hi"}))
	})

	t.Run("empty recipient is rejected", func(t *testing.T) {
		sender := NewEmailSender("smtp.example.com", 587, "", "", "from@example.com")
		err := sender.Send(context.Background(), "", NotificationEvent{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "recipient is required")
	})

	t.Run("injected transport error", func(t *testing.T) {
		sender := NewEmailSender("smtp.example.com", 587, "", "", "from@example.com")
		sender.sendMail = func(ctx context.Context, msg *emailMessage) error { return errors.New("smtp offline") }
		err := sender.Send(context.Background(), "user@example.com", NotificationEvent{Title: "hi"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "smtp offline")
	})

	t.Run("channel is email", func(t *testing.T) {
		assert.Equal(t, ChannelEmail, NewEmailSender("", 0, "", "", "").Channel())
	})
}

func TestEmailSender_DefaultSendMail(t *testing.T) {
	t.Run("cancelled context", func(t *testing.T) {
		sender := NewEmailSender("smtp.example.com", 587, "", "", "from@example.com")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := sender.defaultSendMail(ctx, &emailMessage{})
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("plain dial failure", func(t *testing.T) {
		// Port 1 on loopback is guaranteed to refuse connections.
		sender := NewEmailSender("127.0.0.1", 1, "", "", "from@example.com")
		err := sender.defaultSendMail(context.Background(), &emailMessage{To: "user@example.com"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "dial smtp")
	})

	t.Run("implicit TLS dial failure", func(t *testing.T) {
		sender := NewEmailSender("127.0.0.1", 465, "", "", "from@example.com")
		err := sender.defaultSendMail(context.Background(), &emailMessage{To: "user@example.com"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "dial smtp")
	})
}

func TestBuildEmailMessageAndBody(t *testing.T) {
	msg := &emailMessage{From: "from@example.com", To: "to@example.com", Subject: "Approval <needed>", Body: "<b>hi</b>"}
	raw := buildEmailMessage(msg)
	assert.Contains(t, string(raw), "From: from@example.com")
	assert.Contains(t, string(raw), "MIME-Version: 1.0")

	body := buildEmailBody(NotificationEvent{
		Title:   "Payment & Refund",
		Message: "<script>alert(1)</script>",
		Data:    map[string]interface{}{"amount": 42},
	})
	assert.Contains(t, body, "Payment &amp; Refund")
	assert.Contains(t, body, "&lt;script&gt;")
	assert.Contains(t, body, "<td>42</td>")

	assert.Equal(t, `a&quot;b&#39;c&lt;d&gt;&amp;`, htmlEscape(`a"b'c<d>&`))
}

// failingNotificationStore records errors for the in-app notifier.
type failingNotificationStore struct {
	err error
}

func (s *failingNotificationStore) RecordNotification(string, NotificationChannel, NotificationEvent) error {
	return s.err
}
func (s *failingNotificationStore) GetNotificationCount(string, NotificationChannel, time.Duration) (int, error) {
	return 0, nil
}
func (s *failingNotificationStore) GetNotifications(string, int) ([]*NotificationRecord, error) {
	return nil, nil
}
func (s *failingNotificationStore) MarkAsRead(string) error { return nil }

func TestInAppNotifier_SendBranches(t *testing.T) {
	t.Run("store failure surfaces", func(t *testing.T) {
		notifier := NewInAppNotifier(&failingNotificationStore{err: errors.New("disk full")}, nil)
		err := notifier.Send(context.Background(), "user-1", NotificationEvent{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "disk full")
	})

	t.Run("nil store and hub succeed", func(t *testing.T) {
		notifier := NewInAppNotifier(nil, nil)
		require.NoError(t, notifier.Send(context.Background(), "user-1", NotificationEvent{}))
		assert.Equal(t, ChannelInApp, notifier.Channel())
	})

	t.Run("pushes via websocket hub", func(t *testing.T) {
		hub := NewWebSocketHub()
		go hub.Run()
		notifier := NewInAppNotifier(nil, hub)

		client := &WebSocketClient{UserID: "user-1", Send: make(chan []byte, 4)}
		hub.Register(client)

		require.NoError(t, notifier.Send(context.Background(), "user-1", NotificationEvent{Title: "hi"}))

		select {
		case raw := <-client.Send:
			assert.Contains(t, string(raw), "notification")
		case <-time.After(time.Second):
			t.Fatal("hub never delivered the notification")
		}
	})
}

func TestWebSocketHub_Run(t *testing.T) {
	hub := NewWebSocketHub()
	go hub.Run()

	clientA := &WebSocketClient{UserID: "user-a", Send: make(chan []byte, 1)}
	hub.Register(clientA)

	// Marshal failure is skipped without breaking the loop.
	hub.SendToUser("user-a", make(chan int))
	hub.SendToUser("user-a", map[string]string{"ok": "yes"})

	select {
	case raw := <-clientA.Send:
		assert.Contains(t, string(raw), `"ok":"yes"`)
	case <-time.After(time.Second):
		t.Fatal("hub never delivered the message")
	}

	hub.Unregister(clientA)

	// After unregistering, no further delivery happens.
	hub.SendToUser("user-a", map[string]string{"late": "true"})
	select {
	case <-clientA.Send:
		t.Fatal("unregistered client should not receive messages")
	default:
	}
}

// stubNotificationSender is a configurable NotificationSender.
type stubNotificationSender struct {
	channel   NotificationChannel
	err       error
	sentTo    []string
	allowSend func(recipient string) bool
}

func (s *stubNotificationSender) Send(ctx context.Context, recipient string, event NotificationEvent) error {
	if s.allowSend != nil && !s.allowSend(recipient) {
		return nil
	}
	s.sentTo = append(s.sentTo, recipient)
	return s.err
}

func (s *stubNotificationSender) Channel() NotificationChannel { return s.channel }

// countingNotificationStore tracks recorded notifications for rate limiting.
type countingNotificationStore struct {
	count    int
	recorded int
}

func (s *countingNotificationStore) RecordNotification(string, NotificationChannel, NotificationEvent) error {
	s.recorded++
	return nil
}
func (s *countingNotificationStore) GetNotificationCount(string, NotificationChannel, time.Duration) (int, error) {
	return s.count, nil
}
func (s *countingNotificationStore) GetNotifications(string, int) ([]*NotificationRecord, error) {
	return nil, nil
}
func (s *countingNotificationStore) MarkAsRead(string) error { return nil }

func TestMultiChannelNotifier(t *testing.T) {
	t.Run("no enabled channels is a no-op", func(t *testing.T) {
		notifier := NewMultiChannelNotifier(nil)
		require.NoError(t, notifier.Notify(context.Background(), []string{"u"}, NotificationEvent{}))
	})

	t.Run("delivers through enabled sender", func(t *testing.T) {
		notifier := NewMultiChannelNotifier(nil)
		sender := &stubNotificationSender{channel: ChannelEmail}
		notifier.RegisterSender(sender)
		notifier.SetConfig(ChannelEmail, &NotificationConfig{Enabled: true})

		require.NoError(t, notifier.Notify(context.Background(), []string{"a@example.com", "b@example.com"}, NotificationEvent{}))
		assert.Equal(t, []string{"a@example.com", "b@example.com"}, sender.sentTo)
	})

	t.Run("disabled channel is skipped", func(t *testing.T) {
		notifier := NewMultiChannelNotifier(nil)
		sender := &stubNotificationSender{channel: ChannelWebhook}
		notifier.RegisterSender(sender)
		notifier.SetConfig(ChannelWebhook, &NotificationConfig{Enabled: false})

		require.NoError(t, notifier.NotifyWithChannels(context.Background(), []string{"u"}, NotificationEvent{}, []NotificationChannel{ChannelWebhook}))
		assert.Empty(t, sender.sentTo)
	})

	t.Run("missing sender is skipped", func(t *testing.T) {
		notifier := NewMultiChannelNotifier(nil)
		notifier.SetConfig(ChannelSMS, &NotificationConfig{Enabled: true})
		require.NoError(t, notifier.NotifyWithChannels(context.Background(), []string{"u"}, NotificationEvent{}, []NotificationChannel{ChannelSMS}))
	})

	t.Run("send errors are aggregated", func(t *testing.T) {
		notifier := NewMultiChannelNotifier(nil)
		notifier.RegisterSender(&stubNotificationSender{channel: ChannelEmail, err: errors.New("smtp down")})
		notifier.SetConfig(ChannelEmail, &NotificationConfig{Enabled: true})

		err := notifier.Notify(context.Background(), []string{"a@example.com"}, NotificationEvent{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "channel email")
		assert.Contains(t, err.Error(), "smtp down")
	})

	t.Run("rate limit skips recipient", func(t *testing.T) {
		store := &countingNotificationStore{count: 10}
		notifier := NewMultiChannelNotifier(store)
		sender := &stubNotificationSender{channel: ChannelInApp}
		notifier.RegisterSender(sender)
		notifier.SetConfig(ChannelInApp, &NotificationConfig{Enabled: true, RateLimit: 5})

		require.NoError(t, notifier.Notify(context.Background(), []string{"u"}, NotificationEvent{}))
		assert.Empty(t, sender.sentTo)
		assert.Zero(t, store.recorded)
	})

	t.Run("records successful deliveries", func(t *testing.T) {
		store := &countingNotificationStore{}
		notifier := NewMultiChannelNotifier(store)
		sender := &stubNotificationSender{channel: ChannelInApp}
		notifier.RegisterSender(sender)
		notifier.SetConfig(ChannelInApp, &NotificationConfig{Enabled: true})

		require.NoError(t, notifier.Notify(context.Background(), []string{"u"}, NotificationEvent{}))
		assert.Equal(t, 1, store.recorded)
	})
}

func TestTemplateRenderer_Substitution(t *testing.T) {
	renderer := NewTemplateRenderer()
	renderer.AddTemplate(&NotificationTemplate{
		ID:      "welcome",
		Type:    "info",
		Subject: "Hello {{name}}",
		Body:    "Welcome, {{name}}! Level {{level}}",
	})

	event, err := renderer.Render("welcome", map[string]string{"name": "Ada", "level": "5"})
	require.NoError(t, err)
	assert.Equal(t, "Hello Ada", event.Title)
	assert.Equal(t, "Welcome, Ada! Level 5", event.Message)

	_, err = renderer.Render("missing", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "template not found")
}

func TestWebhookAndDingTalkSenders(t *testing.T) {
	var gotPath, gotBody string
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotHeaders = r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	webhook := NewWebhookSender(srv.URL+"/hook", "secret", "aud")
	require.NoError(t, webhook.Send(context.Background(), "u", NotificationEvent{Title: "t"}))
	assert.Equal(t, ChannelWebhook, webhook.Channel())
	assert.Equal(t, "/hook", gotPath)
	assert.Contains(t, gotBody, `"recipient":"u"`)
	assert.Equal(t, "sha256=", gotHeaders.Get("X-Croupier-Signature")[:7])

	dingtalk := NewDingTalkSender(srv.URL+"/ding?access_token=x", "secret")
	require.NoError(t, dingtalk.Send(context.Background(), "u", NotificationEvent{Title: "t", Message: "m"}))
	assert.Equal(t, ChannelDingTalk, dingtalk.Channel())
	assert.Equal(t, "/ding", gotPath)
	assert.Contains(t, gotBody, `"msgtype":"markdown"`)

	// Unconfigured (empty URL): no-op.
	assert.NoError(t, NewWebhookSender("", "s", "").Send(context.Background(), "u", NotificationEvent{}))
	assert.NoError(t, NewDingTalkSender("", "s").Send(context.Background(), "u", NotificationEvent{}))

	// Target returns 5xx: error.
	srv5xx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv5xx.Close()
	err := NewWebhookSender(srv5xx.URL, "", "").Send(context.Background(), "u", NotificationEvent{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}

func TestDingTalkSender_SignedURL(t *testing.T) {
	// No secret: returned as-is.
	d := NewDingTalkSender("https://oapi.dingtalk.com/robot/send?access_token=t", "")
	assert.Equal(t, "https://oapi.dingtalk.com/robot/send?access_token=t", d.signedURL())

	// With a secret: timestamp and sign are appended.
	d = NewDingTalkSender("https://oapi.dingtalk.com/robot/send?access_token=t", "SECx")
	u := d.signedURL()
	assert.Contains(t, u, "&timestamp=")
	assert.Contains(t, u, "&sign=")

	// When the URL has no query, use ? as the separator.
	d = NewDingTalkSender("https://oapi.dingtalk.com/robot/send", "SECx")
	assert.Contains(t, d.signedURL(), "?timestamp=")
}

func TestReplaceAll_MultiOccurrence(t *testing.T) {
	assert.Equal(t, "a-b-c", replaceAll("aXbXc", "X", "-"))
}

func TestValidateEmailAddress_Injection(t *testing.T) {
	// Valid addresses.
	got, err := validateEmailAddress("user@example.com")
	require.NoError(t, err)
	assert.Equal(t, "user@example.com", got)
	got, err = validateEmailAddress("a.b+c@sub.example.com")
	require.NoError(t, err)
	assert.Equal(t, "a.b+c@sub.example.com", got)

	// SMTP command injection attempts: CR/LF/spaces/list separators are all rejected.
	for _, bad := range []string{
		"user@example.com\r\nRCPT TO:<attacker@evil.com>",
		"user@example.com\nBCC:attacker@evil.com",
		"user example@example.com",
		"a@b@example.com,c@d@example.com",
		"",
		"@example.com",
		"user@",
	} {
		_, err := validateEmailAddress(bad)
		require.Error(t, err, bad)
	}
}

func TestEmailSender_SendRejectsInjectedRecipient(t *testing.T) {
	sender := NewEmailSender("smtp.example.com", 587, "", "", "from@example.com")
	err := sender.Send(context.Background(), "user@example.com\r\nRCPT TO:<x@evil.com>", NotificationEvent{Title: "hi"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid email recipient")
}

// WeCom: markdown payload, no signing, URL passed through as-is.
func TestWecomSender_Payload(t *testing.T) {
	var gotURL string
	var gotBody []byte
	w := NewWecomSender("https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k1")
	w.postJSON = func(ctx context.Context, url string, payload []byte) error {
		gotURL, gotBody = url, payload
		return nil
	}
	require.NoError(t, w.Send(context.Background(), "", NotificationEvent{
		Title: "审批待办", Message: "订单退款需要审批",
	}))
	assert.Equal(t, "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k1", gotURL)
	assert.Contains(t, string(gotBody), `"msgtype":"markdown"`)
	assert.Contains(t, string(gotBody), "审批待办")
	assert.Equal(t, ChannelWecom, w.Channel())

	// Unconfigured URL: no-op
	idle := NewWecomSender("")
	assert.NoError(t, idle.Send(context.Background(), "", NotificationEvent{Title: "x"}))
}

// Feishu: text payload + signing (timestamp/sign as top-level fields, signature verified reproducibly).
func TestFeishuSender_PayloadAndSign(t *testing.T) {
	var gotURL string
	var gotBody []byte
	f := NewFeishuSender("https://open.feishu.cn/open-apis/bot/v2/hook/h1", "sec-1")
	f.postJSON = func(ctx context.Context, url string, payload []byte) error {
		gotURL, gotBody = url, payload
		return nil
	}
	require.NoError(t, f.Send(context.Background(), "", NotificationEvent{
		Title: "告警", Message: "agent 离线",
	}))
	assert.Equal(t, "https://open.feishu.cn/open-apis/bot/v2/hook/h1", gotURL)

	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(gotBody, &payload))
	assert.Equal(t, "text", payload["msg_type"])
	content := payload["content"].(map[string]interface{})
	assert.Contains(t, content["text"], "告警")
	assert.Contains(t, content["text"], "agent 离线")

	// Signature is reproducible: timestamp + sign match the locally computed HMAC
	ts, ok := payload["timestamp"].(string)
	require.True(t, ok)
	sign, ok := payload["sign"].(string)
	require.True(t, ok)
	mac := hmac.New(sha256.New, []byte(ts+"\nsec-1"))
	expect := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	assert.Equal(t, expect, sign)
	assert.Equal(t, ChannelFeishu, f.Channel())

	// No secret: no timestamp/sign attached
	noSign := NewFeishuSender("https://open.feishu.cn/hook/h2", "")
	noSign.postJSON = func(ctx context.Context, url string, payload []byte) error {
		var p map[string]interface{}
		require.NoError(t, json.Unmarshal(payload, &p))
		assert.NotContains(t, p, "sign")
		assert.NotContains(t, p, "timestamp")
		return nil
	}
	require.NoError(t, noSign.Send(context.Background(), "", NotificationEvent{Title: "x"}))
}

package approvals

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// FeishuSender sends Feishu group bot notifications.
//
// webhookURL is the custom bot webhook (https://open.feishu.cn/open-apis/bot/v2/hook/…).
// secret is the optional signing secret: the official verification computes
// sign = base64(hmac_sha256(key=timestamp+"\n"+secret, data="")), and the
// payload top level carries timestamp (seconds) and sign.
type FeishuSender struct {
	webhookURL string
	secret     string

	postJSON func(ctx context.Context, url string, payload []byte) error
}

// NewFeishuSender creates a new Feishu sender.
func NewFeishuSender(webhookURL, secret string) *FeishuSender {
	return &FeishuSender{webhookURL: webhookURL, secret: secret}
}

// Send posts a text message to the group bot.
func (f *FeishuSender) Send(ctx context.Context, recipient string, event NotificationEvent) error {
	if f.webhookURL == "" {
		return nil
	}
	payload := map[string]interface{}{
		"msg_type": "text",
		"content": map[string]string{
			"text": fmt.Sprintf("%s\n%s", event.Title, event.Message),
		},
	}
	if f.secret != "" {
		ts := time.Now().Unix()
		mac := hmac.New(sha256.New, []byte(fmt.Sprintf("%d\n%s", ts, f.secret)))
		payload["timestamp"] = fmt.Sprintf("%d", ts)
		payload["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	// payload contains only string literals and HMAC/base64-derived strings,
	// so Marshal always succeeds; the err branch was dead code and has been removed.
	body, _ := json.Marshal(payload)
	postJSON := f.postJSON
	if postJSON == nil {
		postJSON = defaultPostJSON
	}
	return postJSON(ctx, f.webhookURL, body)
}

// Channel returns the channel type.
func (f *FeishuSender) Channel() NotificationChannel {
	return ChannelFeishu
}

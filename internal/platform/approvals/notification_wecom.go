package approvals

import (
	"context"
	"encoding/json"
	"fmt"
)

// WecomSender sends WeCom (WeChat Work) group-bot notifications.
//
// webhookURL is the group bot webhook
// (https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…).
// WeCom bots have no signing mechanism; the key is carried in the URL. An empty
// URL counts as unconfigured, and Send is a no-op.
type WecomSender struct {
	webhookURL string

	// postJSON is the same test injection point as DingTalkSender.
	postJSON func(ctx context.Context, url string, payload []byte) error
}

// NewWecomSender creates a new WeCom sender.
func NewWecomSender(webhookURL string) *WecomSender {
	return &WecomSender{webhookURL: webhookURL}
}

// Send posts a markdown message to the group bot.
func (w *WecomSender) Send(ctx context.Context, recipient string, event NotificationEvent) error {
	if w.webhookURL == "" {
		return nil
	}
	payload := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": fmt.Sprintf("### %s\n\n%s", event.Title, event.Message),
		},
	}
	// payload is a nested map of plain strings built from literals, so Marshal
	// always succeeds; the err branch was dead code and has been removed.
	body, _ := json.Marshal(payload)
	postJSON := w.postJSON
	if postJSON == nil {
		postJSON = defaultPostJSON
	}
	return postJSON(ctx, w.webhookURL, body)
}

// Channel returns the channel type.
func (w *WecomSender) Channel() NotificationChannel {
	return ChannelWecom
}

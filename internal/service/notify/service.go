// Package notify dispatches approval/alert events to the configured notification channels.
//
// Channel matrix (docs/architecture/config-layering.md notification.*):
//   - In-app messages (enabled by default): write to the messages table + SSE push, reusing the message module
//   - DingTalk group robot: enabled once notification.dingtalkUrl/Secret is configured
//   - WeCom (Enterprise WeChat) group robot: enabled once notification.wecomUrl is configured (no signing; the key is in the URL)
//   - Feishu (Lark) group robot: enabled once notification.feishuUrl/Secret is configured (signing optional)
//   - Generic webhook: enabled once notification.webhookUrl/Secret is configured
//   - Email: enabled once notification.emailEnabled + smtp.* are configured
//
// With no channel configured, delivery is silently skipped (no-op); notification failures are only
// logged and never block business — availability of the approval/invocation main flow outranks notification delivery.
package notify

import (
	"context"
	"log/slog"
	"strings"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/platform/settings"
)

// Service dispatches notification events.
type Service struct {
	layered      *settings.Layered
	messageModel *model.MessageModel
}

// New creates a notify service. layered/messageModel may both be nil (tests or an
// uninitialized environment); then only external channels work / everything is skipped.
func New(layered *settings.Layered, messageModel *model.MessageModel) *Service {
	return &Service{layered: layered, messageModel: messageModel}
}

// Event is the platform-level shape of a notification event (simplified entry of approvals.NotificationEvent).
type Event struct {
	Type    string
	Title   string
	Message string
	// Recipients are the in-app message recipients (list of usernames); external channels do not route per person.
	Recipients []string
	Priority   string
	Data       map[string]interface{}
	// Channels is the caller-specified event-to-channel routing whitelist (channel identifiers, see
	// channelAllowed). Empty means unrestricted (send to all enabled channels); when non-empty, only
	// channels in the list that are also configured and enabled receive the event. Used to pick channels per event, e.g. budget alerts.
	Channels []string
}

// Dispatch sends the event to all enabled channels. Errors are only logged.
func (s *Service) Dispatch(ctx context.Context, ev Event) {
	if s == nil {
		return
	}
	s.dispatchInApp(ctx, ev)
	s.dispatchExternal(ctx, ev)
}

// channelAllowed reports whether a channel identifier is on the event's whitelist. Empty list = unrestricted.
// Aliases are supported: in_app / dingtalk/ding / wecom / feishu / webhook / email, plus the matching
// native names used by the dispatchExternal calls.
func channelAllowed(channels []string, names ...string) bool {
	if len(channels) == 0 {
		return true
	}
	for _, want := range channels {
		w := strings.ToLower(strings.TrimSpace(want))
		for _, n := range names {
			if w == n {
				return true
			}
		}
	}
	return false
}

func (s *Service) dispatchInApp(ctx context.Context, ev Event) {
	if s.messageModel == nil {
		return
	}
	if !channelAllowed(ev.Channels, "in_app", "站内") {
		return
	}
	if s.layered != nil && !s.layered.GetBool(settings.KeyNotifyInAppEnabled, true) {
		return
	}
	sent := make(map[string]struct{}, len(ev.Recipients))
	for _, to := range ev.Recipients {
		if to == "" {
			continue
		}
		if _, ok := sent[to]; ok {
			continue
		}
		sent[to] = struct{}{}
		dataJSON, err := model.EncodeData(ev.Data)
		if err != nil {
			dataJSON = nil
		}
		msg := &model.Message{
			To:      to,
			Type:    msgType(ev),
			Title:   ev.Title,
			Content: ev.Message,
			Data:    dataJSON,
			Status:  dbenum.MessageStatusUnread,
		}
		if err := s.messageModel.Create(ctx, msg); err != nil {
			slog.WarnContext(ctx, "notify: in-app message create failed", "to", to, "error", err)
		}
	}
}

func (s *Service) dispatchExternal(ctx context.Context, ev Event) {
	if s.layered == nil {
		return
	}
	ch := s.layered.NotifyChannels()
	approvalEvent := approvals.NotificationEvent{
		Type:     ev.Type,
		Title:    ev.Title,
		Message:  ev.Message,
		Priority: ev.Priority,
		Data:     ev.Data,
	}

	if ch.DingtalkURL != "" && channelAllowed(ev.Channels, "dingtalk", "ding") {
		sender := approvals.NewDingTalkSender(ch.DingtalkURL, ch.DingtalkSecret)
		if err := sender.Send(ctx, "", approvalEvent); err != nil {
			slog.WarnContext(ctx, "notify: dingtalk send failed", "error", err)
		}
	}
	if ch.WecomURL != "" && channelAllowed(ev.Channels, "wecom", "企业微信") {
		sender := approvals.NewWecomSender(ch.WecomURL)
		if err := sender.Send(ctx, "", approvalEvent); err != nil {
			slog.WarnContext(ctx, "notify: wecom send failed", "error", err)
		}
	}
	if ch.FeishuURL != "" && channelAllowed(ev.Channels, "feishu", "飞书") {
		sender := approvals.NewFeishuSender(ch.FeishuURL, ch.FeishuSecret)
		if err := sender.Send(ctx, "", approvalEvent); err != nil {
			slog.WarnContext(ctx, "notify: feishu send failed", "error", err)
		}
	}
	if ch.WebhookURL != "" && channelAllowed(ev.Channels, "webhook") {
		sender := approvals.NewWebhookSender(ch.WebhookURL, ch.WebhookSecret, "croupier")
		if err := sender.Send(ctx, joinRecipients(ev.Recipients), approvalEvent); err != nil {
			slog.WarnContext(ctx, "notify: webhook send failed", "error", err)
		}
	}
	if ch.EmailEnabled && channelAllowed(ev.Channels, "email", "邮件") {
		if smtp := s.layered.NotifySMTP(); smtp.Host != "" {
			sender := approvals.NewEmailSender(smtp.Host, smtp.Port, smtp.User, smtp.Password, smtp.From).
				WithTransport(smtp.Encryption, smtp.AuthType, smtp.InsecureSkipVerify)
			for _, to := range ev.Recipients {
				// Email is sent per person (when recipients carry email addresses).
				if err := sender.Send(ctx, to, approvalEvent); err != nil {
					slog.WarnContext(ctx, "notify: email send failed", "to", to, "error", err)
				}
			}
		}
	}
}

// msgType normalizes the event type into a message type.
func msgType(ev Event) string {
	if ev.Type != "" {
		return ev.Type
	}
	return "system"
}

func joinRecipients(rs []string) string {
	out := ""
	for i, r := range rs {
		if i > 0 {
			out += ","
		}
		out += r
	}
	return out
}

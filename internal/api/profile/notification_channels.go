package profile

import (
	"context"

	"github.com/cuihairu/croupier/internal/platform/approvals"
	settings "github.com/cuihairu/croupier/internal/platform/settings"
)

// NotificationChannelState describes whether a notification channel is
// **really usable** for the current user.
//
// The only reason this contract exists is to eliminate fake state: previously
// "login notification" always showed "enabled" when the user had a phone
// number on file, while the repo has no SMS provider at all (docs/BUGS.md
// BUG-016). available must come from the backend's judgment of "whether a
// send-capable provider is actually wired in"; the frontend must no longer
// infer it from irrelevant signals like "the user filled in a phone number".
type NotificationChannelState struct {
	// Key is the channel identifier: in_app / email / sms.
	Key string `json:"key"`
	// Available is true only when the channel has a send-capable
	// implementation and complete configuration.
	Available bool `json:"available"`
	// UserEnabled reflects whether the user opted in to receiving
	// notifications on this channel.
	//
	// It is an independent dimension from available: the channel may be
	// unavailable overall (available=false) while the user's opt-in remains
	// the user's own choice; the UI should present it truthfully and disable
	// the toggle when the channel is unavailable.
	UserEnabled bool `json:"userEnabled"`
	// Reason gives a displayable reason when !available (localized or a
	// stable English phrase).
	Reason string `json:"reason,omitempty"`
	// RequiresTarget indicates the channel needs the user's phone
	// number/email to deliver anything.
	RequiresTarget bool `json:"requiresTarget"`
	// HasTarget reports whether the user has filled in the target this
	// channel needs (phone number/email).
	HasTarget bool `json:"hasTarget"`
	// Info is provider info (returned only when wired in), used to display
	// "wired in: <provider>".
	Info *approvals.SMSProviderInfo `json:"info,omitempty"`
}

// NotificationChannelsResponse is the /api/v1/profile/notification-channels
// response.
type NotificationChannelsResponse struct {
	Channels []NotificationChannelState `json:"channels"`
}

// NotificationBaseStatus is the source of truth for platform-side (SMS
// unrelated) channels.
//
// Extracting a struct + function seam has two reasons:
//   - the real state of in_app / email lives in the platform settings
//     singleton; if the profile package read the singleton directly, tests
//     could not construct the "SMTP configured" state;
//   - it gives the "availability only comes from backend judgment" invariant a
//     single, replaceable read point.
type NotificationBaseStatus struct {
	// InAppEnabled whether in-app messaging is enabled (default true, works
	// with zero config).
	InAppEnabled bool
	// EmailEnabled whether the user enabled email notifications.
	EmailEnabled bool
	// SMTPConfigured whether SMTP host/port are complete. When EmailSender is
	// not configured it is a no-op, and claiming email availability then is a
	// fake state.
	SMTPConfigured bool
}

// readBaseStatus is the production implementation: read the platform settings
// singleton.
func readBaseStatus() NotificationBaseStatus {
	layered := settings.Current()
	smtp := layered.NotifySMTP()
	return NotificationBaseStatus{
		InAppEnabled:   layered.GetBool(settings.KeyNotifyInAppEnabled, true),
		EmailEnabled:   layered.GetBool(settings.KeyNotifyEmailEnabled, false),
		SMTPConfigured: smtp.Host != "" && smtp.Port > 0,
	}
}

// GetNotificationChannels reports each channel's real availability and user
// opt-in.
//
// Three sources of truth, none inferred by the frontend:
//   - in_app / email: the platform settings L3 override layer (in-app works
//     with zero config; email needs SMTP host and other configuration);
//   - sms: whether an SMSRegistry has a provider with credentials registered.
func (s *Service) GetNotificationChannels(ctx context.Context, username string) *NotificationChannelsResponse {
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil || admin == nil {
		return &NotificationChannelsResponse{Channels: []NotificationChannelState{}}
	}

	base := s.baseStatus()

	// In-app: available as long as the message model is ready; platform
	// settings can turn it off.
	inApp := NotificationChannelState{
		Key:         string(approvals.ChannelInApp),
		Available:   true,
		UserEnabled: base.InAppEnabled,
	}
	if !base.InAppEnabled {
		inApp.Reason = "in_app_disabled"
	}

	// Email: when SMTP is not configured EmailSender is a no-op, so it must
	// not claim availability.
	email := NotificationChannelState{
		Key:            string(approvals.ChannelEmail),
		Available:      base.SMTPConfigured,
		UserEnabled:    base.EmailEnabled,
		RequiresTarget: true,
		HasTarget:      admin.Email != "",
	}
	if !base.SMTPConfigured {
		email.Reason = "smtp_not_configured"
	}

	// SMS: only checks whether a usable provider is registered; without one,
	// report not wired in honestly.
	smsStatus := s.smsRegistry().Status()
	sms := NotificationChannelState{
		Key:            string(approvals.ChannelSMS),
		Available:      smsStatus.Available,
		Reason:         smsStatus.Reason,
		Info:           smsStatus.Info,
		RequiresTarget: true,
		HasTarget:      admin.Phone != "",
	}

	return &NotificationChannelsResponse{
		Channels: []NotificationChannelState{inApp, email, sms},
	}
}

// smsRegistry returns the SMS provider registry; when none is injected it
// constructs a "not wired in" instance so status is always unavailable
// instead of panicking.
func (s *Service) smsRegistry() *approvals.SMSRegistry {
	if s.sms != nil {
		return s.sms
	}
	return approvals.NewSMSRegistry()
}

// baseStatus returns the platform-side channel source of truth; when not
// injected it reads the settings singleton.
func (s *Service) baseStatus() NotificationBaseStatus {
	if s.notifyBase != nil {
		return s.notifyBase()
	}
	return readBaseStatus()
}

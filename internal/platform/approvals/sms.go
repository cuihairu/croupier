package approvals

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ---------------------------------------------------------------------------
// SMS channel integration point
// ---------------------------------------------------------------------------
//
// Background: this repository previously showed "user has a phone number" as
// "login SMS notification is enabled", but the repo had **no SMS provider
// implementation** (`ChannelSMS` is just an unused enum constant, with no
// sender, no configuration, and no UI entry). The UI therefore showed an
// "enabled" state that was always true — a forbidden fake state
// (docs/BUGS.md BUG-016).
//
// This file pins the integration point down:
//
//   - `SMSProvider` is the only interface that needs implementing (3 methods);
//   - `ErrSMSNotConfigured` is the stable "not integrated" error the upper
//     layers use to decide status;
//   - the default instance `unconfiguredSMSProvider` always returns that
//     error, so any send attempt fails explicitly while unintegrated instead
//     of silently succeeding (silent success is exactly the root of the
//     "fake enabled" state).
//
// Integration steps (any HTTP API vendor works; no SDK needed):
//  1. Implement SMSProvider.Send: call the vendor's HTTP endpoint to deliver;
//  2. At the internal/service/notify wiring point (see
//     NotifyChannelsResolved), read the notification.sms* configuration and
//     call RegisterSMSProvider;
//  3. The frontend /api/v1/me/notification-channels will automatically set
//     sms.available to true.
//
// Real sendable implementations shipped in this package: EmailSender /
// DingTalkSender / FeishuSender / WecomSender / WebhookSender — SMS
// integration should mirror them.

// ErrSMSNotConfigured reports that the SMS channel has no provider wired in.
var ErrSMSNotConfigured = errors.New("sms: notification provider is not configured")

// SMSProvider is the SMS channel integration interface.
//
// Unlike NotificationSender: SMS requires a **template** and a **signature**
// (mandated by every vendor; the body cannot be sent verbatim as the
// message), and the send result must distinguish "not integrated" from
// "send failed".
type SMSProvider interface {
	// Send delivers one SMS. recipient is a phone number (E.164 or the
	// vendor-required local format; normalization is the implementation's
	// responsibility). Must return ErrSMSNotConfigured when unintegrated.
	Send(ctx context.Context, recipient, template string, params map[string]string) error

	// Configured reports whether this implementation has sendable credentials.
	Configured() bool

	// Describe returns integration info (vendor name/template ID etc.), for
	// display and audit only.
	Describe() SMSProviderInfo
}

// SMSProviderInfo describes the integrated SMS vendor.
type SMSProviderInfo struct {
	Provider  string `json:"provider"`
	Signature string `json:"signature,omitempty"`
	Template  string `json:"template,omitempty"`
}

// SMSRegistry holds the currently active SMS provider.
//
// Concurrency-safe: saving SMS settings in the settings page must hot-swap
// the provider while send paths may be running concurrently.
type SMSRegistry struct {
	mu       sync.RWMutex
	provider SMSProvider
}

// NewSMSRegistry builds an unintegrated registry.
func NewSMSRegistry() *SMSRegistry { return &SMSRegistry{} }

// RegisterSMSProvider installs (or replaces) the provider; nil falls back to
// "not integrated".
func (r *SMSRegistry) RegisterSMSProvider(p SMSProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.provider = p
}

// Provider returns the current provider, or unconfiguredSMSProvider when
// unintegrated.
func (r *SMSRegistry) Provider() SMSProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.provider == nil {
		return unconfiguredSMSProvider{}
	}
	return r.provider
}

// Status reports whether the SMS channel is actually usable right now.
type SMSStatus struct {
	Available bool             `json:"available"`
	Reason    string           `json:"reason"`
	Info      *SMSProviderInfo `json:"info,omitempty"`
}

// Status returns the real status, directly deliverable to the frontend.
//
// available is true only when a provider is registered AND the provider
// itself claims complete credentials — it neither relies on irrelevant
// signals like "the user filled in a phone number" nor is hardcoded.
func (r *SMSRegistry) Status() SMSStatus {
	p := r.Provider()
	if !p.Configured() {
		return SMSStatus{
			Available: false,
			Reason:    "sms provider not configured",
		}
	}
	info := p.Describe()
	return SMSStatus{Available: true, Info: &info}
}

// Send delivers through the current provider.
func (r *SMSRegistry) Send(ctx context.Context, recipient, template string, params map[string]string) error {
	rec := strings.TrimSpace(recipient)
	if rec == "" {
		return errors.New("sms: recipient is empty")
	}
	return r.Provider().Send(ctx, rec, template, params)
}

// unconfiguredSMSProvider is the default implementation: always "not
// integrated".
type unconfiguredSMSProvider struct{}

func (unconfiguredSMSProvider) Send(context.Context, string, string, map[string]string) error {
	return ErrSMSNotConfigured
}
func (unconfiguredSMSProvider) Configured() bool { return false }
func (unconfiguredSMSProvider) Describe() SMSProviderInfo {
	return SMSProviderInfo{}
}

var _ SMSProvider = unconfiguredSMSProvider{}

// httpSMSProvider is a reference skeleton for the integration point: TODOs
// are left in "credentials complete" and "actual send" so integrators can
// fill them in against their vendor's docs. Production never constructs it
// (NewSMSRegistry defaults to the unintegrated implementation); it exists so
// the integration point has a concrete shape to copy.
type httpSMSProvider struct {
	provider  string
	signature string
	template  string
	endpoint  string
	apiKey    string
}

func (p *httpSMSProvider) Configured() bool {
	return p.endpoint != "" && p.apiKey != "" && p.template != ""
}

func (p *httpSMSProvider) Describe() SMSProviderInfo {
	return SMSProviderInfo{Provider: p.provider, Signature: p.signature, Template: p.template}
}

func (p *httpSMSProvider) Send(_ context.Context, recipient, template string, params map[string]string) error {
	if !p.Configured() {
		return ErrSMSNotConfigured
	}
	if template == "" {
		template = p.template
	}
	// TODO(integration point): assemble and deliver the request per the
	// chosen vendor's HTTP protocol (Alibaba Cloud dysmsapi / Tencent Cloud
	// sms / Twilio all use HTTPS + JSON or form data). Handle per-record
	// status codes returned by the vendor here; do not rely on HTTP 200
	// alone.
	return fmt.Errorf("sms: %s sender not implemented yet (recipient=%s template=%s params=%v)",
		p.provider, recipient, template, params)
}

var _ SMSProvider = (*httpSMSProvider)(nil)

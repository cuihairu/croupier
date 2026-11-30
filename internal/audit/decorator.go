package audit

import (
	"context"
)

// Unified three states for sensitive write-path audit trail (AUD-049).
const (
	StateSuccess = "success"
	StateFailure = "failure"
	StateDenied  = "denied"
)

// LogWrite is the unified audit entry point for sensitive write paths: success/failure/denied
// share the same event type and field shape, differing only in outcome.
//
// Caller contract (consistent with ARCH-008 D4): the business action has already (or will) happen,
// and an audit write failure must not turn the business result into 5xx; so this function swallows
// Log's returned error and reports the gap via ReportWriteGap.
//
// actor is resolved by the caller from the request context and passed in (the audit package must not
// import the business-side actor resolver, which would cycle logic/utils -> svc -> audit); leave it
// empty when unresolved, the record still carries event type/outcome/details and can be looked up by eventType + details.
func LogWrite(s *AuditService, ctx context.Context, event AuditEventType, state, actor, resourceType, resourceID string, details map[string]interface{}) {
	if s == nil || ctx == nil {
		return
	}
	opts := []AuditOption{WithOutcome(state, "")}
	if resourceType != "" {
		opts = append(opts, WithResourceID(resourceType, resourceID))
	}
	if len(details) > 0 {
		opts = append(opts, WithDetails(details))
	}
	if actor != "" {
		opts = append(opts, WithActorID(actor, "user", actor))
	}
	if _, err := s.Log(ctx, event, opts...); err != nil {
		s.ReportWriteGap(ctx, event, err)
	}
}

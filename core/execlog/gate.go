package execlog

import "fmt"

// Gate is the audit-first gate (section 6.2): command executions (writes -
// devops deploys, capture allowlist/exemption changes, etc.) must persist an audit
// record before admission; no record, no execution. Polls are ungated (performance).
//
// Usage:
//
//	rec := &execlog.Record{Operator: ..., Action: ..., Params: ..., ...}
//	if err := gate.Admit(rec); err != nil {
//	    return err // audit not persisted, refuse execution
//	}
//	out := doAction()
//	_ = logger.Record(&execlog.Record{..., Status: out.status, Summary: out.summary})
type Gate struct {
	l *Logger
}

// Admit writes an admitted proof record and persists it synchronously. Only nil
// allows execution; an error means the audit was not persisted, so the caller must refuse.
func (g *Gate) Admit(rec *Record) error {
	if g == nil || g.l == nil {
		return fmt.Errorf("execlog: gate is closed")
	}
	rec.Status = StatusAdmitted
	rec.Summary = ""
	rec.DurationMs = 0
	return g.l.Record(rec)
}

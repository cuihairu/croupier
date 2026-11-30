package model

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

// IncidentReport is a periodic report snapshot (docs/design/incident-reports.md §2.4): the complete payload
// persisted after the server-local report generator runs; PushStatus records per-category
// distribution results. Stored in the meta DB (reports aggregate across games, same DB as incidents).
type IncidentReport struct {
	gorm.Model
	// PeriodType+PeriodStart jointly unique: only one row per tier and period; the overwrite semantics on repeated generation
	// are guaranteed by scheduler idempotency (run-log slot), with this constraint as a backstop against concurrent double writes.
	PeriodType  string `gorm:"size:16;uniqueIndex:uidx_incident_reports_period,priority:1"` // week|month|quarter|year
	PeriodStart string `gorm:"size:16;uniqueIndex:uidx_incident_reports_period,priority:2"` // 2026-W41 | 2026-10 | 2026-Q4 | 2026
	ReportKind  string `gorm:"size:16"`                                                     // summary|responsibility|leaderboard|trend
	Payload     JSON   `gorm:"type:json"`                                                   // complete report payload (§5 metrics + comparison + matrix)
	GeneratedAt time.Time
	PushStatus  JSON `gorm:"type:json"` // [{slug,leader,channel,pushedAt,eventId,ok,error}]
}

func (IncidentReport) TableName() string { return "incident_reports" }

// Report tier and kind constants (consistent with web-side PeriodType semantics).
const (
	ReportPeriodWeek    = "week"
	ReportPeriodMonth   = "month"
	ReportPeriodQuarter = "quarter"
	ReportPeriodYear    = "year"

	ReportKindSummary        = "summary"
	ReportKindResponsibility = "responsibility"
	ReportKindLeaderboard    = "leaderboard"
	ReportKindTrend          = "trend"
)

// ExternalToken is a token for external REST API calls (§9): the sha256 hash is stored, and the plaintext is
// returned only once in the creation response; scope limits the visible surface (empty categories = all), with GET filtering and
// webhook event pushes sharing the same narrowing semantics. GameAllowlist/EnvAllowlist are the game/env allowlists added by AUD-036:
// null/empty array = unrestricted (same semantics as empty categories = all);
// when non-empty, both issuance (write) and queries (read) are forced within the allowlist.
type ExternalToken struct {
	gorm.Model
	Name string `gorm:"size:64;not null;uniqueIndex"` // caller identifier (audit/rate-limit dimension)
	// TokenHash is sha256(token) in hex (fixed 64 chars); uniqueIndex supports hash lookup verification.
	TokenHash     string `gorm:"size:64;not null;uniqueIndex"`
	Scope         JSON   `gorm:"type:json"` // {categories:[slug...]}; null=all
	GameAllowlist JSON   `gorm:"type:json"` // ["game-a","game-b"]; null/empty=all
	EnvAllowlist  JSON   `gorm:"type:json"` // ["prod","staging"]; null/empty=all
	Enabled       bool   `gorm:"default:true"`
	LastUsedAt    *time.Time
	CreatedBy     string `gorm:"size:64"`
}

func (ExternalToken) TableName() string { return "external_tokens" }

// Seeded report schedules (docs/design/incident-reports.md §6): weekly report every Monday 09:00,
// monthly report on the 1st of each month at 09:00; GameID/Env="*" means cross-scope; FunctionID is fixed to
// "incident-report" (when Kind=incident_report the scheduler does not enter the function dispatch chain).
const (
	ScheduleNameIncidentWeek  = "incident-report-week"
	ScheduleNameIncidentMonth = "incident-report-month"
	FunctionIDIncidentReport  = "incident-report"
)

// SeedIncidentReportSchedules idempotently seeds periodic report schedules (skip when a name already exists),
// computes next_triggered_at immediately after creation via the nextAfter callback (a ListDue scan condition,
// otherwise the schedule never fires). Returns the number of newly seeded rows. HasTable guard is built in (in multiGame mode the meta
// DB has no task_schedules table, so skip silently). nextAfter is injected by the caller (svc side via
// scheduler.ParseCron - model does not import scheduler, to avoid an import cycle).
func SeedIncidentReportSchedules(ctx context.Context, m *TaskScheduleModel, nextAfter func(cronExpr string) (time.Time, bool)) (int, error) {
	if m == nil || m.db == nil || !m.db.Migrator().HasTable(&TaskSchedule{}) {
		return 0, nil
	}
	seeds := []struct {
		Name     string
		CronExpr string
		Payload  JSON
	}{
		{Name: ScheduleNameIncidentWeek, CronExpr: "0 9 * * 1", Payload: JSON(`{"period":"week"}`)},
		{Name: ScheduleNameIncidentMonth, CronExpr: "0 9 1 * *", Payload: JSON(`{"period":"month"}`)},
	}
	count := 0
	for _, sd := range seeds {
		var existing TaskSchedule
		err := m.db.WithContext(ctx).Where("name = ?", sd.Name).First(&existing).Error
		if err == nil {
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return count, err
		}
		created, err := m.Create(ctx, CreateScheduleInput{
			Name:       sd.Name,
			CronExpr:   sd.CronExpr,
			GameID:     "*",
			Env:        "*",
			FunctionID: FunctionIDIncidentReport,
			Payload:    sd.Payload,
			Kind:       ScheduleKindIncidentReport,
			Actor:      "system",
		})
		if err != nil {
			return count, err
		}
		if nextAfter != nil {
			if next, ok := nextAfter(sd.CronExpr); ok {
				if uerr := m.UpdateSchedule(ctx, created.ID, map[string]interface{}{"next_triggered_at": next}); uerr != nil {
					slog.WarnContext(ctx, "seed incident report schedule: set next trigger failed", "schedule", sd.Name, "error", uerr)
				}
			}
		}
		count++
	}
	return count, nil
}

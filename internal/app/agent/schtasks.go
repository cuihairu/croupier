//go:build !js

package agent

import (
	"bytes"
	"encoding/csv"
	"strings"
)

// #24: schtasks CSV parsing for Windows scheduled task collection.
//
// This file has no windows build tag: parsing is a pure function that linux CI must also regression-test;
// the exec.Command("schtasks", ...) caller lives in sysinfo_windows.go (compiled only on windows).
//
// The first line of schtasks /query /fo csv /v output holds localized column names (English systems as below, fixed order):
//
//	HostName,TaskName,Next Run Time,Status,Logon Mode,Last Run Time,Last Result,
//	Author,Task To Run,Start In,Comment,Scheduled Task State,Idle Time,Power
//	Management,Run As User,Delete Task If Not Rescheduled,Stop Task If Runs X Hours
//	and X Mins,Schedule Type,Start Time,Date,Days,Months,Repeat: Every,...
//
// Non-English systems have translated column names that cannot be matched by name — fall back to fixed indices (order is stable across locales);
// status values are localized too ("Disabled"/localized equivalents), so the Enabled check uses a disabled-word heuristic.

// English schtasks column name -> fixed-index fallback table (/v output order, stable across locales)
const (
	schtasksIdxTaskName           = 1
	schtasksIdxStatus             = 3
	schtasksIdxTaskToRun          = 8
	schtasksIdxScheduledTaskState = 11
	schtasksIdxRunAsUser          = 14
	schtasksIdxScheduleType       = 17
	schtasksIdxStartTime          = 18
	schtasksIdxDays               = 20
)

// schtasksDisabledMarkers: matching any fragment marks the task disabled (covers English and common Chinese output)
var schtasksDisabledMarkers = []string{"disabl", "禁用"}

// schtasksColumnIndex finds the column index from the header row; returns -1 when not found (non-English locale)
func schtasksColumnIndex(header []string, name string) int {
	for i := range header {
		if strings.EqualFold(strings.TrimSpace(header[i]), name) {
			return i
		}
	}
	return -1
}

// schtasksCell reads a value by column index; returns an empty string when the index is out of range (malformed row)
func schtasksCell(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

// schtasksScheduleText joins Schedule Type/Days/Start Time into a human-readable schedule text
// (Windows has no native cron expression; the display semantics align with the CronJob.Schedule "schedule description" slot)
func schtasksScheduleText(typ, days, startTime string) string {
	parts := make([]string, 0, 3)
	if typ != "" {
		parts = append(parts, typ)
	}
	if days != "" {
		parts = append(parts, days)
	}
	if startTime != "" {
		parts = append(parts, startTime)
	}
	return strings.Join(parts, " ")
}

// schtasksEnabled determines whether a task is enabled: prefers the Scheduled Task State column;
// under non-English locales that value is localized, so a disabled-word heuristic is used
func schtasksEnabled(stateValue string) bool {
	lower := strings.ToLower(stateValue)
	for _, marker := range schtasksDisabledMarkers {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	return true
}

// ParseSchtasksCSV parses `schtasks /query /fo csv /v` output (including the header row).
// Dirty rows that fail to parse are skipped (without aborting the whole table); returned tasks keep the output order.
func ParseSchtasksCSV(output []byte) []CronJob {
	reader := csv.NewReader(bytes.NewReader(output))
	// Column count is variable: dirty rows (missing columns) are parsed leniently by actual column count, missing columns become empty strings,
	// and an individual bad row does not discard the whole table (read-only ops display surface; prefer missing over broken)
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil || len(records) < 2 {
		return nil
	}
	header := records[0]
	idxTaskName := schtasksColumnIndex(header, "TaskName")
	idxState := schtasksColumnIndex(header, "Scheduled Task State")
	idxRun := schtasksColumnIndex(header, "Task To Run")
	idxUser := schtasksColumnIndex(header, "Run As User")
	idxType := schtasksColumnIndex(header, "Schedule Type")
	idxStart := schtasksColumnIndex(header, "Start Time")
	idxDays := schtasksColumnIndex(header, "Days")
	if idxTaskName < 0 {
		// Non-English locale: column names do not match, fall back to fixed indices
		idxTaskName = schtasksIdxTaskName
		idxState = schtasksIdxScheduledTaskState
		idxRun = schtasksIdxTaskToRun
		idxUser = schtasksIdxRunAsUser
		idxType = schtasksIdxScheduleType
		idxStart = schtasksIdxStartTime
		idxDays = schtasksIdxDays
	}

	jobs := make([]CronJob, 0, len(records)-1)
	for _, row := range records[1:] {
		if len(row) <= idxTaskName || schtasksCell(row, idxTaskName) == "" {
			continue
		}
		jobs = append(jobs, CronJob{
			Schedule: schtasksScheduleText(
				schtasksCell(row, idxType),
				schtasksCell(row, idxDays),
				schtasksCell(row, idxStart),
			),
			Command:    schtasksCell(row, idxRun),
			User:       schtasksCell(row, idxUser),
			SourceFile: schtasksCell(row, idxTaskName),
			Enabled:    schtasksEnabled(schtasksCell(row, idxState)),
		})
	}
	return jobs
}

// FilterSchtasksSystemJobs removes built-in Windows scheduled tasks (the \Microsoft\ prefix).
// Built-in tasks number in the hundreds and are not GM concerns; collection-side trimming is documented in comments and the "known boundaries" docs.
func FilterSchtasksSystemJobs(jobs []CronJob) []CronJob {
	kept := make([]CronJob, 0, len(jobs))
	for _, j := range jobs {
		if strings.HasPrefix(strings.ToLower(j.SourceFile), `\microsoft\`) {
			continue
		}
		kept = append(kept, j)
	}
	return kept
}

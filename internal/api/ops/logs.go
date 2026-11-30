package ops

import (
	"context"

	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// LogsSettingsView holds log.* L3 override values plus per-key sources (OPEN-ISSUES #54).
type LogsSettingsView struct {
	RetentionDays int               `json:"retentionDays"` // 0 = follow the config file
	Sources       map[string]string `json:"sources"`
}

// LogsEffectiveView is the actually effective retention (an L3 override >0
// wins over the config file value; when the config file is unset,
// executionLog/taskLog each default to 7 days). Both trails share the same
// value under an L3 override.
type LogsEffectiveView struct {
	ExecutionLogDays int `json:"executionLogDays"` // 0 = keep forever
	TaskLogDays      int `json:"taskLogDays"`
}

// ServerLogView is a read-only view of the server's own log file (lumberjack
// rotation). Rotation parameters are config-file level (the logger is created
// at process start; hot changes require a restart) — this batch is read-only.
type ServerLogView struct {
	Output     string `json:"output"`     // stdout|stderr|file
	File       string `json:"file"`       // log file path (empty for non-file output)
	Directory  string `json:"directory"`  // log directory (directory part of File)
	MaxSizeMB  int    `json:"maxSizeMB"`  // per-file size cap (MB)
	MaxBackups int    `json:"maxBackups"` // number of old files kept (0 = current file only)
	MaxAgeDays int    `json:"maxAgeDays"` // retention days (0 = no age-based cleanup)
	Compress   bool   `json:"compress"`   // whether old files are compressed
	FileCount  int    `json:"fileCount"`  // same-prefix log files in the directory (0 if the directory cannot be read)
}

// LogTableView is a size snapshot of one log table.
type LogTableView struct {
	Table    string `json:"table"`    // execution_logs | task_runs | task_events
	Rows     int64  `json:"rows"`     // current row count (-1 when the query fails or the DB is unreachable)
	OldestAt string `json:"oldestAt"` // oldest record created_at (RFC3339, empty string for an empty table)
}

// LogsSnapshotResponse is the GET /ops/logs response.
type LogsSnapshotResponse struct {
	Settings  LogsSettingsView  `json:"settings"`
	Effective LogsEffectiveView `json:"effective"`
	ServerLog ServerLogView     `json:"serverLog"`
	Tables    []LogTableView    `json:"tables"`
}

// LogsGet GET /api/v1/ops/logs — log maintenance snapshot: L3 override values
// + effective retention + server log file (read-only) + log table sizes.
//
// Boundaries (honest, OPEN-ISSUES #54): log.cleanupCron / log.copierDir /
// log.copierKeep are declared placeholder keys, not wired in this batch
// (cleanup runs once per hour on a fixed cadence; server log rotation
// directory/count are shown read-only — changes go through the config file
// plus a restart).
func (h *Handler) LogsGet(c *gin.Context) {
	response.Success(c, buildLogsSnapshot(h.service.svcCtx))
}

// LogsUpdate writes the L3 override, hot-reloads, and returns the updated
// snapshot. Only the log.retentionDays key is accepted (cleanupCron/
// copierDir/copierKeep are not wired; writes are rejected to avoid fake
// switches).
func (s *Service) LogsUpdate(ctx context.Context, req map[string]jsonNumber, updatedBy string) (LogsSnapshotResponse, error) {
	if s == nil || s.svcCtx == nil || s.svcCtx.PlatformSettingModel == nil {
		return LogsSnapshotResponse{}, errors.New("settings store unavailable")
	}
	for key, num := range req {
		if key != settings.KeyLogRetentionDays {
			return LogsSnapshotResponse{}, &errorx.CodeError{
				Code:       http.StatusBadRequest,
				Message:    fmt.Sprintf("未知或不可写的日志参数键：%s", key),
				StableCode: "invalid_setting_key",
			}
		}
		if num.Int64() < 0 || num.Int64() > 36500 {
			return LogsSnapshotResponse{}, &errorx.CodeError{
				Code:       http.StatusBadRequest,
				Message:    fmt.Sprintf("%s 取值 0-36500（0 = 跟随配置文件）", key),
				StableCode: "validation_failed",
			}
		}
	}
	store := s.svcCtx.PlatformSettingModel
	for key, num := range req {
		if err := store.Set(ctx, key, num.Raw(), updatedBy); err != nil {
			return LogsSnapshotResponse{}, err
		}
	}
	settings.Current().Reload(ctx, store)
	return buildLogsSnapshot(s.svcCtx), nil
}

// LogsPut PUT /api/v1/ops/logs — writes log.* L3 overrides key by key.
func (h *Handler) LogsPut(c *gin.Context) {
	var req map[string]jsonNumber
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	snap, err := h.service.LogsUpdate(c.Request.Context(), req, perfUsername(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, snap)
}

// logsCleanupScopes lists the valid scopes for manual cleanup.
var logsCleanupScopes = map[string]bool{"execution": true, "task": true, "all": true}

// LogsCleanupRequest is the POST /ops/logs/cleanup request body.
type LogsCleanupRequest struct {
	// Scope is the cleanup range: execution | task | all
	Scope string `json:"scope"`
	// BeforeHours deletes records older than that many hours (e.g. 24 / 168 /
	// 720; cap 87600 = 10 years)
	BeforeHours int `json:"beforeHours"`
}

// LogsCleanupResponse is the POST /ops/logs/cleanup response.
type LogsCleanupResponse struct {
	Scope                string `json:"scope"`
	Cutoff               string `json:"cutoff"` // RFC3339
	ExecutionLogsDeleted int64  `json:"executionLogsDeleted"`
	TaskRunsDeleted      int64  `json:"taskRunsDeleted"`
	TaskEventsDeleted    int64  `json:"taskEventsDeleted"`
}

// LogsCleanupPost POST /api/v1/ops/logs/cleanup — manual time-based cleanup of
// log trails (any hour count: 24 hours ago / 7 days ago / 30 days ago etc.).
// audit_records (hash-chain audit) is never cleaned.
func (h *Handler) LogsCleanupPost(c *gin.Context) {
	var req LogsCleanupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, err)
		return
	}
	result, err := h.service.LogsCleanup(c.Request.Context(), req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, result)
}

// LogsCleanup performs manual cleanup: it prefers LogRetention (which fans out
// per DB in multiGame mode with the same cadence); when ExecutionLog is off
// (LogRetention nil) it falls back to deleting directly in the meta DB.
func (s *Service) LogsCleanup(ctx context.Context, req LogsCleanupRequest) (LogsCleanupResponse, error) {
	if !logsCleanupScopes[req.Scope] {
		return LogsCleanupResponse{}, &errorx.CodeError{
			Code:       http.StatusBadRequest,
			Message:    "scope 仅支持 execution / task / all",
			StableCode: "validation_failed",
		}
	}
	if req.BeforeHours <= 0 || req.BeforeHours > 87600 {
		return LogsCleanupResponse{}, &errorx.CodeError{
			Code:       http.StatusBadRequest,
			Message:    "beforeHours 取值 1-87600（小时；24/168/720 即 24 小时 / 7 天 / 30 天前）",
			StableCode: "validation_failed",
		}
	}
	if s == nil || s.svcCtx == nil {
		return LogsCleanupResponse{}, errors.New("service context unavailable")
	}
	cutoff := time.Now().UTC().Add(-time.Duration(req.BeforeHours) * time.Hour)
	result := LogsCleanupResponse{Scope: req.Scope, Cutoff: cutoff.Format(time.RFC3339)}

	if s.svcCtx.LogRetention != nil {
		summary, err := s.svcCtx.LogRetention.PurgeBefore(ctx, cutoff, req.Scope)
		if err != nil {
			return result, err
		}
		result.ExecutionLogsDeleted = summary.ExecutionLogsDeleted
		result.TaskRunsDeleted = summary.TaskRunsDeleted
		result.TaskEventsDeleted = summary.TaskEventsDeleted
		return result, nil
	}
	// Fallback: when the trail cleaner is not running (ExecutionLog off),
	// delete directly in the meta/single DB
	db := s.svcCtx.DB
	if db == nil {
		return result, errors.New("database unavailable")
	}
	var err error
	if req.Scope == "execution" || req.Scope == "all" {
		result.ExecutionLogsDeleted, err = model.NewExecutionLogModel(db).DeleteBefore(ctx, cutoff, 1000)
		if err != nil {
			return result, err
		}
	}
	if req.Scope == "task" || req.Scope == "all" {
		result.TaskRunsDeleted, err = model.NewTaskRunModel(db).DeleteBefore(ctx, cutoff, 1000)
		if err != nil {
			return result, err
		}
		result.TaskEventsDeleted, err = model.NewTaskEventModel(db).DeleteBefore(ctx, cutoff, 1000)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

// buildLogsSnapshot assembles the log maintenance snapshot.
func buildLogsSnapshot(svcCtx *svc.ServiceContext) LogsSnapshotResponse {
	l3 := settings.Current().LogsSettings()
	snap := LogsSnapshotResponse{
		Settings: LogsSettingsView{
			RetentionDays: l3.RetentionDays,
			Sources:       l3.Sources,
		},
	}
	// Effective retention: an L3 override >0 wins over both trails; otherwise
	// each follows its own config-file value
	if svcCtx != nil {
		if l3.RetentionDays > 0 {
			snap.Effective = LogsEffectiveView{ExecutionLogDays: l3.RetentionDays, TaskLogDays: l3.RetentionDays}
		} else {
			snap.Effective = LogsEffectiveView{
				ExecutionLogDays: svcCtx.Config.ExecutionLog.EffectiveRetentionDays(),
				TaskLogDays:      svcCtx.Config.TaskLog.EffectiveRetentionDays(),
			}
		}
	}
	snap.ServerLog = buildServerLogView(svcCtx)
	snap.Tables = buildLogTableViews(svcCtx)
	return snap
}

// buildServerLogView is a read-only view of the server log file (FileCount is
// always 0 when svcCtx is nil or output is not file).
func buildServerLogView(svcCtx *svc.ServiceContext) ServerLogView {
	view := ServerLogView{Output: "stdout"}
	if svcCtx == nil {
		return view
	}
	logCfg := svcCtx.Config.Logging
	if logCfg.Output != "" {
		view.Output = logCfg.Output
	}
	view.File = logCfg.File
	view.MaxSizeMB = logCfg.MaxSize
	view.MaxBackups = logCfg.MaxBackups
	view.MaxAgeDays = logCfg.MaxAge
	view.Compress = logCfg.Compress
	if logCfg.File != "" {
		view.Directory = filepath.Dir(logCfg.File)
		view.FileCount = countRotationFiles(logCfg.File)
	}
	return view
}

// countRotationFiles counts the rotated files in the log directory (current
// file + lumberjack backups; degrades to 0 when the directory cannot be read).
// lumberjack backup names strip the extension:
// `croupier.log` → backup `croupier-<timestamp>.log`.
func countRotationFiles(logFile string) int {
	dir := filepath.Dir(logFile)
	base := filepath.Base(logFile)
	prefix := strings.TrimSuffix(base, filepath.Ext(base)) + "-"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == base {
			continue
		}
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".log") {
			count++
		}
	}
	return count + 1 // current file
}

// buildLogTableViews gathers row counts + oldest record for the three log
// tables (missing table / failed query degrades to Rows=-1 without blocking
// the snapshot).
func buildLogTableViews(svcCtx *svc.ServiceContext) []LogTableView {
	tables := []string{"execution_logs", "task_runs", "task_events"}
	views := make([]LogTableView, 0, len(tables))
	var db *gorm.DB
	if svcCtx != nil {
		db = svcCtx.DB
	}
	for _, table := range tables {
		view := LogTableView{Table: table, Rows: -1}
		if db != nil {
			var rows int64
			if err := db.Table(table).Count(&rows).Error; err == nil {
				view.Rows = rows
				// Use a model-shaped scan instead of a MIN() aggregate: the sqlite
				// driver returns aggregates as string, which NullTime scanning does
				// not support; Order+Limit is handed to gorm for conversion
				var row struct {
					CreatedAt time.Time
				}
				if err := db.Table(table).Select("created_at").Order("created_at ASC").Limit(1).Scan(&row).Error; err == nil && !row.CreatedAt.IsZero() {
					view.OldestAt = row.CreatedAt.UTC().Format(time.RFC3339)
				}
			}
		}
		views = append(views, view)
	}
	return views
}

// agentLogSearch queries persisted agent application log entries (OPS-005).
// The agent must be in the caller's scope; the query is scoped to that agent.
func agentLogSearch(ctx context.Context, svcCtx *svc.ServiceContext, req *AgentLogSearchRequest) (*AgentLogSearchResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.LogStore == nil {
		return &AgentLogSearchResponse{AgentID: req.AgentID}, nil
	}
	q := reg.LogSearchQuery{AgentID: req.AgentID, File: req.File, Level: req.Level, Limit: req.Limit, Offset: req.Offset}
	if req.Since != "" {
		if t, err := time.Parse(time.RFC3339, req.Since); err == nil {
			q.Since = t
		}
	}
	if req.Until != "" {
		if t, err := time.Parse(time.RFC3339, req.Until); err == nil {
			q.Until = t
		}
	}
	rows, err := svcCtx.LogStore.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	resp := &AgentLogSearchResponse{AgentID: req.AgentID, Items: make([]AgentLogEntryView, len(rows))}
	for i, r := range rows {
		resp.Items[i] = AgentLogEntryView{
			File:       r.File,
			Level:      r.Level,
			Message:    r.Message,
			TsUnixMs:   r.TsUnixMs,
			ReceivedAt: r.ReceivedAt.UTC().Format(time.RFC3339),
			Seq:        r.Seq,
		}
	}
	return resp, nil
}

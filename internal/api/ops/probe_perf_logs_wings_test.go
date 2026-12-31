package ops

// Coverage sweep round 10 (wt-api): closes out 26 remaining blocks in
// api/ops — 9 blocks in probe.go (wecom/feishu channels, SMTP configured probe
// main chain), 5 in performance.go (both binding-error wings including
// jsonNumber non-numeric unmarshal failure, store write failure, StartTime
// reachable branch), and 12 in logs.go (nil guards ×2, write failure, binding
// errors ×2, PurgeBefore and direct three-table cleanup error wings, nil
// snapshot early return, unreadable rotation directory degradation).
// Another session's in-flight v10 sitesettings file (landed at 06:14) was
// avoided; this file touches only the ops domain and does not overlap any
// in-flight ?? file directories.

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// opsReadonlyDB makes the connection read-only (PRAGMA applies per
// connection; pool size 1 forces reuse of the same connection).
func opsReadonlyDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec("PRAGMA query_only = ON").Error)
}

// ---------- probe.go: wecom / feishu channels + SMTP configured main chain ----------

func TestThirdPartyProbe_WecomFeishuChannels(t *testing.T) {
	r := setupProbeRouter(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, tc := range []struct{ channel, key string }{
		{"wecom", settings.KeyNotifyWecomURL},
		{"feishu", settings.KeyNotifyFeishuURL},
	} {
		seedProbeSetting(t, tc.key, srv.URL)
		code, body := postProbe(r, tc.channel)
		require.Equal(t, http.StatusOK, code, tc.channel)
		assert.Contains(t, body, `"configured":true`, tc.channel)
		assert.Contains(t, body, `"ok":true`, tc.channel)
		assert.Contains(t, body, `"status":200,`, tc.channel)
	}
}

// TestThirdPartyProbe_SMTPConfigured covers the TCP+EHLO probe main chain
// when SMTP is configured. ProbeSMTP's Hello stage blocks waiting for the
// 220 greeting (the connection has no read deadline), so the fake target must
// be a real SMTP-shaped server — an HTTP fake that never sends a line hangs
// the test (observed in the first round: a 600s package-level timeout). A
// bare loopback listener here sends the greeting and a per-line 250 reply.
func TestThirdPartyProbe_SMTPConfigured(t *testing.T) {
	r := setupProbeRouter(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				_, _ = fmt.Fprint(c, "220 fake ESMTP ready\r\n")
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					_, _ = fmt.Fprint(c, "250 ok\r\n")
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })

	seedProbeSetting(t, settings.KeyNotifySMTPHost, "127.0.0.1")
	// int keys are written as strings (GetInt falls back to parsing strings)
	seedProbeSetting(t, settings.KeyNotifySMTPPort, strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))

	code, body := postProbe(r, "smtp")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"configured":true`)
	assert.Contains(t, body, `"channel":"smtp"`)
	assert.Contains(t, body, `"ok":true`, "220 问候 + EHLO/NOOP 的 250 应答链探活成功")
}

// ---------- performance.go: binding / unmarshal errors / write failure / StartTime ----------

func TestPerformancePut_BindAndValueErrors(t *testing.T) {
	initPerfSettings(t)
	r, _ := setupPerformanceRouter(t)

	cases := []struct {
		name string
		body string
	}{
		// Non-numeric value: jsonNumber.UnmarshalJSON errors (float unmarshal
		// failure wing)
		{"string_value", `{"perf.maxCpuPct":"abc"}`},
		// Whole request body is invalid JSON (ShouldBindJSON fails directly)
		{"truncated", `{"perf.maxCpuPct":`},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/ops/performance", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code, tc.name)
	}
}

// TestPerformanceUpdate_StoreWriteBlocked covers the 500 wing where
// validation passes but the L3 write is rejected.
func TestPerformanceUpdate_StoreWriteBlocked(t *testing.T) {
	initPerfSettings(t)
	db := newPerfDB(t)
	opsReadonlyDB(t, db)
	svcCtx := &svc.ServiceContext{PlatformSettingModel: model.NewPlatformSettingModel(db)}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewHandler(NewService(svcCtx))
	r.PUT("/ops/performance", func(c *gin.Context) {
		c.Set("username", "tester")
		h.PerformancePut(c)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/ops/performance", strings.NewReader(`{"perf.maxCpuPct":50}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// TestBuildPerformanceSnapshot_StartTimeReachable verifies that when
// svcCtx.StartTime is reachable, uptime comes from it (not from the package-
// level perfStartedAt fallback).
func TestBuildPerformanceSnapshot_StartTimeReachable(t *testing.T) {
	initPerfSettings(t)
	started := time.Now().Add(-90 * time.Second)
	snap := buildPerformanceSnapshot(&svc.ServiceContext{StartTime: started})
	assert.GreaterOrEqual(t, snap.Runtime.UptimeSeconds, int64(89))
	assert.LessOrEqual(t, snap.Runtime.UptimeSeconds, int64(92))
}

// ---------- logs.go: guards / write failure / binding / cleanup error wings / snapshot degradation ----------

func TestLogsPut_NilStore_WriteBlocked_BindError(t *testing.T) {
	initLogsSettings(t)

	// svcCtx exists but the settings store is not wired → guard 500
	r, _ := setupLogsRouter(t, func(s *svc.ServiceContext) { s.PlatformSettingModel = nil })
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/ops/logs", strings.NewReader(`{"log.retentionDays":14}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	// store present, connection rejects writes (validation passes, Set denied)
	r2, svcCtx2 := setupLogsRouter(t, nil)
	opsReadonlyDB(t, svcCtx2.DB)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/ops/logs", strings.NewReader(`{"log.retentionDays":14}`))
	req.Header.Set("Content-Type", "application/json")
	r2.ServeHTTP(w, req)
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	// Whole request body is invalid JSON
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/ops/logs", strings.NewReader(`{"log.retentionDays":`))
	req.Header.Set("Content-Type", "application/json")
	r2.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestLogsCleanupPost_BindError(t *testing.T) {
	initLogsSettings(t)
	r, _ := setupLogsRouter(t, nil)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ops/logs/cleanup", strings.NewReader(`{"scope":`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// TestLogsCleanup_NilServiceContext: scope/beforeHours validation runs before
// the guard — a valid request with a nil service is what reaches "service
// context unavailable".
func TestLogsCleanup_NilServiceContext(t *testing.T) {
	_, err := NewService(nil).LogsCleanup(context.Background(), LogsCleanupRequest{Scope: "all", BeforeHours: 24})
	require.ErrorContains(t, err, "service context unavailable")
}

// TestLogsCleanup_ErrorWings covers four error wings of the cleanup chain:
// fanout PurgeBefore failure, missing DB in the fallback state, and each of
// the three directly cleaned tables missing in turn.
func TestLogsCleanup_ErrorWings(t *testing.T) {
	initLogsSettings(t)

	post := func(r *gin.Engine, body string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/ops/logs/cleanup", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w.Code
	}

	t.Run("fanout_purge_error", func(t *testing.T) {
		// Retention on a bare DB with no tables: PurgeBefore directly cleans
		// tables and errors on the missing table
		raw, err := gorm.Open(gsqlite.Open(t.TempDir()+"/empty_retention.db"), &gorm.Config{})
		require.NoError(t, err)
		testdb.CloseOnCleanup(t, raw)
		r, _ := setupLogsRouter(t, func(s *svc.ServiceContext) {
			s.LogRetention = executionlog.NewRetention(raw, executionlog.RetentionConfig{})
		})
		assert.Equal(t, http.StatusInternalServerError, post(r, `{"scope":"all","beforeHours":24}`))
	})

	t.Run("fallback_db_nil", func(t *testing.T) {
		r, _ := setupLogsRouter(t, func(s *svc.ServiceContext) { s.DB = nil })
		assert.Equal(t, http.StatusInternalServerError, post(r, `{"scope":"all","beforeHours":24}`))
	})

	t.Run("direct_execution_table_missing", func(t *testing.T) {
		r, _ := setupLogsRouter(t, func(s *svc.ServiceContext) {
			require.NoError(t, s.DB.Migrator().DropTable("execution_logs"))
		})
		assert.Equal(t, http.StatusInternalServerError, post(r, `{"scope":"execution","beforeHours":24}`))
	})

	t.Run("direct_task_runs_missing", func(t *testing.T) {
		r, _ := setupLogsRouter(t, func(s *svc.ServiceContext) {
			require.NoError(t, s.DB.Migrator().DropTable("task_runs"))
		})
		assert.Equal(t, http.StatusInternalServerError, post(r, `{"scope":"task","beforeHours":24}`))
	})

	t.Run("direct_task_events_missing", func(t *testing.T) {
		// task_runs intact, events missing: runs are deleted successfully first,
		// then events errors
		r, _ := setupLogsRouter(t, func(s *svc.ServiceContext) {
			require.NoError(t, s.DB.Migrator().DropTable("task_events"))
		})
		assert.Equal(t, http.StatusInternalServerError, post(r, `{"scope":"task","beforeHours":24}`))
	})
}

// TestBuildLogsSnapshot_NilContext: svcCtx is nil — the server log view takes
// the stdout early return, the three tables degrade to Rows=-1, and the
// snapshot does not panic.
func TestBuildLogsSnapshot_NilContext(t *testing.T) {
	initLogsSettings(t)
	snap := buildLogsSnapshot(nil)
	assert.Equal(t, "stdout", snap.ServerLog.Output)
	assert.Empty(t, snap.ServerLog.File)
	require.Len(t, snap.Tables, 3)
	for _, tv := range snap.Tables {
		assert.Equal(t, int64(-1), tv.Rows)
		assert.Empty(t, tv.OldestAt)
	}
}

// TestBuildServerLogView_UnreadableDirectory: the log directory does not
// exist — the rotation count degrades to 0 on directory-read failure (the
// current file is not counted either) and the view is not blocked.
func TestBuildServerLogView_UnreadableDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone", "croupier.log")
	svcCtx := &svc.ServiceContext{Config: config.Config{}}
	svcCtx.Config.Logging.Output = "file"
	svcCtx.Config.Logging.File = missing

	view := buildServerLogView(svcCtx)
	assert.Equal(t, "file", view.Output)
	assert.Equal(t, missing, view.File)
	assert.Equal(t, filepath.Dir(missing), view.Directory)
	assert.Zero(t, view.FileCount, "读目录失败降级为 0")
}

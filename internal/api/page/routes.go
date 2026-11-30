package page

import (
	"context"
	"time"

	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
)

// RegisterDraftRoutes mounts the canonical PageSpec draft API on group.
// Both server entry points use this function so their HTTP contracts cannot
// drift apart.
func RegisterDraftRoutes(group *gin.RouterGroup, svcCtx *svc.ServiceContext) {
	pageSvc := NewService(svcCtx)
	handler := NewHandler(pageSvc)
	group.GET("", handler.ListDrafts)
	group.GET("/", handler.ListDrafts)
	// #13: pages aggregate related resources (filter dropdown options), so the
	// static segment must be registered before /:pageKey.
	group.GET("/resources", handler.Resources)
	group.GET("/:pageKey", handler.GetDraft)
	group.PUT("/:pageKey", handler.SaveDraft)
	group.PUT("/:pageKey/menu", handler.SetMenu)
	group.POST("/proposals/rebuild", handler.RebuildProposals)
	group.POST("/:pageKey/regenerate", handler.RegenerateDraft)
	group.POST("/:pageKey/sync-selectors", handler.SyncSelectors)
	group.POST("/:pageKey/validate", handler.Validate)
	group.POST("/:pageKey/preview", handler.Preview)
	group.POST("/:pageKey/publish", handler.Publish)
	group.POST("/:pageKey/unpublish", handler.Unpublish)
	group.POST("/bulk-publish", handler.BulkPublish)
	group.POST("/bulk-unpublish", handler.BulkUnpublish)
	group.POST("/bulk-republish", handler.BulkRepublish)
	group.POST("/bulk-sync-selectors", handler.BulkSyncSelectors)
	group.POST("/seed-demo", handler.SeedDemoData)
	group.GET("/:pageKey/versions", handler.Versions)
	group.GET("/:pageKey/versions/:versionId", handler.VersionDetail)
	group.POST("/:pageKey/rollback", handler.Rollback)

	// Stale auto-heal loop after contract drift (closed out by automation in
	// 2026-09): pages that can auto-adapt are recovered by system sync +
	// publish; the unfixable ones stay as editor warnings. Multi-instance
	// concurrency is backstopped by draft optimistic locking and idempotency
	// guards (no DB write when nothing changed).
	// bare-background-ok: process-level startup loop whose lifecycle matches
	// the server process; there is no request ctx to derive from
	// (CR-FIX-22 exemption list).
	go NewService(svcCtx).StartStaleHealLoop(context.Background(), 5*time.Minute, healStaleOptions{})
}

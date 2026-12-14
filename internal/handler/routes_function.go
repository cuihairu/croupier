package handler

import (
	"github.com/cuihairu/croupier/internal/api/function"
	"github.com/cuihairu/croupier/internal/api/functioncall"
	"github.com/cuihairu/croupier/internal/api/game"
	"github.com/cuihairu/croupier/internal/api/player"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Function route registration
// ============================================================================
func registerFunctionRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	functionSvc := function.NewService(ctx)
	functionHandler := function.NewHandler(functionSvc)

	// Basic CRUD
	g.GET("", functionHandler.List)
	g.GET("/", functionHandler.List)
	g.GET("/:id", functionHandler.Detail)
	g.DELETE("/:id", functionHandler.Delete)

	// Function operations
	g.POST("/:id/enable", functionHandler.Enable)
	g.POST("/:id/disable", functionHandler.Disable)
	g.POST("/:id/copy", functionHandler.Copy)
	g.POST("/:id/invoke", functionHandler.Invoke)
	g.POST("/:id/publish", functionHandler.Publish)

	// Function instances
	g.GET("/:id/instances", functionHandler.Instances)
	g.GET("/instances", functionHandler.InstancesAll)

	// Permission management
	g.GET("/:id/permissions", functionHandler.Permissions)
	g.PUT("/:id/permissions", functionHandler.PermissionsUpdate)

	// History and analytics
	g.GET("/:id/history", functionHandler.History)
	g.GET("/:id/analytics", functionHandler.Analytics)

	// Descriptors
	g.GET("/descriptors", functionHandler.Descriptors)

	// B2: contract change history (version snapshot stream)
	g.GET("/:id/versions", functionHandler.ContractVersions)
	g.GET("/:id/versions/diff", functionHandler.ContractVersionDiff)
	g.GET("/:id/versions/:seq", functionHandler.ContractVersionDetail)

	// Function-level minimum SDK version floor (providers registering below this value do not materialize the function)
	g.GET("/:id/version-floor", functionHandler.VersionFloorGet)
	g.PUT("/:id/version-floor", functionHandler.VersionFloorPut)
	g.DELETE("/:id/version-floor", functionHandler.VersionFloorDelete)
	g.GET("/version-floors", functionHandler.VersionFloorsList)
	g.GET("/version-history", functionHandler.VersionHistoryIndex)
	g.POST("/version-floor/batch", functionHandler.VersionFloorBatch)

	// Pending
	g.GET("/pending", functionHandler.Pending)

	// Batch operations
	g.POST("/batch-update", functionHandler.BatchUpdate)
	g.POST("/batch-copy", functionHandler.BatchCopy)
	g.POST("/batch-delete", functionHandler.BatchDelete)
	g.GET("/warnings", functionHandler.Warnings)
	// #34: warning filter dropdown aggregation options (static segment, coexists with /warnings/:key)
	g.GET("/warnings/filter-options", functionHandler.WarningFilterOptions)
	g.DELETE("/warnings/:key", functionHandler.WarningDelete)
	g.POST("/warnings/read/:key", functionHandler.WarningMarkRead)
	g.POST("/warnings/read-all", functionHandler.WarningMarkAllRead)
	g.DELETE("/warnings", functionHandler.WarningDeleteAll)
}

func registerFunctionCallRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	functionCallSvc := functioncall.NewService(ctx)
	functionCallHandler := functioncall.NewHandler(functionCallSvc)
	g.GET("", functionCallHandler.List)
	g.GET("/", functionCallHandler.List)
	g.GET("/stats", functionCallHandler.Stats)
	g.GET("/:id", functionCallHandler.Detail)
	g.POST("/:id/rerun", functionCallHandler.Rerun)
	g.POST("/:id/cancel", functionCallHandler.Cancel)
}

// ============================================================================
// Game route registration
// ============================================================================
func registerGameRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	gameSvc := game.NewService(ctx)
	gameHandler := game.NewHandler(gameSvc)

	// Basic CRUD
	g.GET("", gameHandler.List)
	g.GET("/", gameHandler.List)
	g.POST("", gameHandler.Create)
	g.POST("/", gameHandler.Create)
	g.GET("/:id", gameHandler.Detail)
	g.PUT("/:id", gameHandler.Update)
	g.DELETE("/:id", gameHandler.Delete)

	// Icon upload: registered as a static segment alongside /:id (gin matches static routes first). Mounted under /games to
	// reuse the auth group; the games:write permission is checked at the service layer (same as Create/Update).
	g.POST("/icons", gameHandler.UploadIcon)

	// Environment management
	g.GET("/:id/envs", gameHandler.EnvsList)
	g.POST("/:id/envs", gameHandler.EnvAdd)
	g.PUT("/:id/envs/:envId", gameHandler.EnvUpdate)
	g.DELETE("/:id/envs/:envId", gameHandler.EnvDelete)

	// AUD-041: player-support-token secret registry (write-only)
	g.PUT("/:id/support-secret", gameHandler.SetSupportSecret)
	g.GET("/:id/support-secret", gameHandler.SupportSecretStatus)
}

// ============================================================================
// Player route registration
// ============================================================================
func registerPlayerRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	playerSvc := player.NewService(ctx)
	playerHandler := player.NewHandler(playerSvc)
	g.GET("", playerHandler.List)
	g.GET("/", playerHandler.List)
	g.POST("", playerHandler.Create)
	g.POST("/", playerHandler.Create)
	g.GET("/:id", playerHandler.Detail)
	g.PUT("/:id", playerHandler.Update)
	g.DELETE("/:id", playerHandler.Delete)
	g.POST("/:id/balance", playerHandler.Balance)
}

// ============================================================================
// Static serving for locally uploaded files (file driver)
// ============================================================================

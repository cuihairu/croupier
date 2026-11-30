package handler

import (
	"github.com/cuihairu/croupier/internal/api/audit"
	"github.com/cuihairu/croupier/internal/api/openapi"
	"github.com/cuihairu/croupier/internal/api/ops"
	apiregistry "github.com/cuihairu/croupier/internal/api/registry"
	"github.com/cuihairu/croupier/internal/api/storage"
	functionapi "github.com/cuihairu/croupier/internal/function/api"
	"github.com/cuihairu/croupier/internal/function/registry"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Storage route registration
// ============================================================================
func registerStorageRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	storageSvc := storage.NewService(ctx)
	storageHandler := storage.NewHandler(storageSvc)
	g.GET("/signed-url", storageHandler.SignedURL)
	g.GET("/objects", storageHandler.ListObjects)
	g.POST("/objects", storageHandler.UploadObject)
	g.DELETE("/objects", storageHandler.DeleteObject)
	g.POST("/objects/batch-delete", storageHandler.BatchDeleteObjects)
	g.POST("/directories", storageHandler.CreateDirectory)
	g.POST("/directories/rename", storageHandler.RenameDirectory)
}

// ============================================================================
// Registry route registration (public read-only catalog, no authentication required; threat model see
// docs/operations/access-control.md "public endpoint allowlist" -- aligned with AUD-055:
// the service layer no longer performs conditional permission checks, anonymous and authenticated callers see the same catalog)
// ============================================================================
func registerRegistryRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	registrySvc := apiregistry.NewService(ctx)
	registryHandler := apiregistry.NewHandler(registrySvc)
	g.GET("/", registryHandler.GetRegistry)
}

// ============================================================================
// Audit route registration (public access, at the v1 root path)
// ============================================================================
func registerAuditRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	auditSvc := audit.NewService(ctx)
	auditHandler := audit.NewHandler(auditSvc)
	g.GET("/audit", auditHandler.GetAuditLogs)  // Supports GET (frontend compatibility)
	g.POST("/audit", auditHandler.GetAuditLogs) // Supports POST (original interface)
	g.GET("/audit/export", auditHandler.Export) // SIEM/archive export (json/csv)
	g.GET("/audit/chain/verify", auditHandler.VerifyChain)
}

// ============================================================================
// OpenAPI route registration (public access, at the v1 root path)
// ============================================================================
func registerOpenAPIReadRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	openapiSvc := openapi.NewService(ctx)
	openapiHandler := openapi.NewHandler(openapiSvc)
	g.GET("/functions/:id/openapi", openapiHandler.GetSpec)
	g.POST("/functions/_openapi-batch", openapiHandler.BatchGetSpec)
	g.GET("/openapi/spec", openapiHandler.GetDocument)
}

func registerOpenAPISourceRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	openapiSvc := openapi.NewService(ctx)
	openapiHandler := openapi.NewHandler(openapiSvc)
	g.GET("/sources", openapiHandler.ListSources)
	g.GET("/runtime-sources", openapiHandler.RuntimeSources)
	g.POST("/sources", openapiHandler.CreateSource)
	g.GET("/sources/:sourceId", openapiHandler.GetSource)
	g.PUT("/sources/:sourceId", openapiHandler.UpdateSource)
	g.GET("/sources/:sourceId/diagnostics", openapiHandler.SourceDiagnostics)
	g.POST("/sources/:sourceId/bindings", openapiHandler.CreateBinding)
	g.DELETE("/sources/:sourceId/bindings/:bindingId", openapiHandler.DeleteBinding)
}

// ============================================================================
// Shortcut routes for frontend compatibility
// ============================================================================
func registerRegistryShortcutRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	opsSvc := ops.NewService(ctx)
	opsHandler := ops.NewHandler(opsSvc)
	g.GET("/registry/services", opsHandler.Services)
}

// ============================================================================
// Function Metadata route registration (based on the new FunctionMetadata protobuf)
// ============================================================================
func registerFunctionMetadataRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	// Create a shared registry store for function metadata
	store := registry.NewStore()
	service := functionapi.NewService(store)
	handler := functionapi.NewHandler(service)

	functions := g.Group("/functions")
	{
		functions.GET("", handler.ListFunctions)
		functions.POST("", handler.RegisterFunction)
		functions.GET("/:id", handler.GetFunction)
		functions.PUT("/:id", handler.UpdateFunction)
		functions.DELETE("/:id", handler.DeleteFunction)
		functions.GET("/resources", handler.GetResources)
		functions.GET("/tags", handler.GetTags)
	}
}

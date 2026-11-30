package page

import "github.com/cuihairu/croupier/internal/dashboard/spec"

// PageDraftListRequest is the query binding of GET /api/v1/pages
// (OPEN-ISSUES #30): filtering and pagination run entirely server-side; the
// front end must not pull the full set and compute by itself.
// form tags must be explicitly lowerCamelCase (#5 lesson: drift means silent
// failure).
type PageDraftListRequest struct {
	ResourceKey string `form:"resourceKey"`
	Status      string `form:"status"`
	// Keyword matches pageKey/titles/associated resources as a case-insensitive
	// substring (filtered over the in-scope candidate set).
	Keyword string `form:"keyword"`
	// Page starts at 1; missing/invalid values fall back to 1.
	Page int `form:"page"`
	// PageSize defaults to 20 with an upper bound of 200 (in-scope page counts
	// are in the tens; explicit pagination rather than implicit full dumps).
	PageSize int `form:"pageSize"`
}

const (
	defaultPageDraftPageSize = 20
	maxPageDraftPageSize     = 200
)

type PageDraftListResponse struct {
	Items []spec.PageSpecDraftSummary `json:"items"`
	// Total is the filtered, pre-pagination hit count (the front-end pager
	// computes page count from it).
	Total int `json:"total"`
	// Page/PageSize echo the pagination window actually applied server-side.
	Page     int `json:"page"`
	PageSize int `json:"pageSize"`
}

// PageResourceOption is one item of GET /api/v1/pages/resources: a resource
// touched by in-scope pages plus its page count (the option source for the #13
// filter dropdown — aggregated server-side; the front end must not derive it
// from the current list).
type PageResourceOption struct {
	ResourceKey string `json:"resourceKey"`
	PageCount   int    `json:"pageCount"`
}

type PageResourcesResponse struct {
	Items []PageResourceOption `json:"items"`
}

type PageDraftRequest struct {
	PageKey string `uri:"pageKey" binding:"required"`
}

type PageDraftResponse struct {
	spec.PageSpec
	GameID           string                            `json:"gameId,omitempty"`
	Env              string                            `json:"env,omitempty"`
	Status           string                            `json:"status"`
	DraftRevision    int                               `json:"draftRevision"`
	PublishedVersion int                               `json:"publishedVersion,omitempty"`
	MenuID           *int64                            `json:"menuId,omitempty"`
	Diagnostics      []spec.Diagnostic                 `json:"diagnostics,omitempty"`
	BindingFreshness []spec.BindingFreshnessDiagnostic `json:"bindingFreshness,omitempty"`
	UpdatedAt        string                            `json:"updatedAt"`
	UpdatedBy        string                            `json:"updatedBy,omitempty"`
}

// PageMenuUpdateRequest is the payload of PUT /api/v1/pages/:pageKey/menu:
// menuId null or 0 means unmount; non-zero must be an existing menu in the same
// scope.
type PageMenuUpdateRequest struct {
	PageKey string `uri:"pageKey" binding:"required"`
	MenuID  *int64 `json:"menuId"`
}

// PageMenuResponse echoes the mount result.
type PageMenuResponse struct {
	PageKey string `json:"pageKey"`
	MenuID  *int64 `json:"menuId"`
}

type PageSaveRequest struct {
	PageKey       string                     `uri:"pageKey" binding:"required"`
	DraftRevision *int                       `json:"draftRevision"`
	Type          spec.PageType              `json:"type"`
	ResourceKey   string                     `json:"resourceKey,omitempty"`
	Title         map[string]string          `json:"title"`
	Description   map[string]string          `json:"description,omitempty"`
	Category      spec.PageCategorySpec      `json:"category"`
	Order         int                        `json:"order,omitempty"`
	Icon          string                     `json:"icon,omitempty"`
	Navigation    *spec.NavigationSpec       `json:"navigation,omitempty"`
	Resource      *spec.ResourcePageSpec     `json:"resource,omitempty"`
	Operation     *spec.OperationPageSpec    `json:"operation,omitempty"`
	Task          *spec.TaskPageSpec         `json:"task,omitempty"`
	Report        *spec.ReportPageSpec       `json:"report,omitempty"`
	Bindings      []spec.PageFunctionBinding `json:"bindings"`
}

type PageSaveResponse struct {
	PageKey       string `json:"pageKey"`
	DraftRevision int    `json:"draftRevision"`
}

type PageRegenerateRequest struct {
	PageKey       string `uri:"pageKey" binding:"required"`
	DraftRevision *int   `json:"draftRevision"`
}

type PageRegenerateResponse struct {
	PageKey       string                    `json:"pageKey"`
	DraftRevision int                       `json:"draftRevision"`
	Page          spec.PageSpec             `json:"page"`
	Diagnostics   []spec.Diagnostic         `json:"diagnostics,omitempty"`
	Quality       spec.GeneratedPageQuality `json:"quality"`
}

// PageSyncSelectorsRequest syncs stale selectors in one click: dryRun=true
// only produces a report without persisting; non-empty bindingIds restricts
// the sync to those bindings (default: all). draftRevision is the optimistic
// lock — a 409 when the draft was modified concurrently, preventing one
// caller from wiping another's customization.
type PageSyncSelectorsRequest struct {
	PageKey       string   `uri:"pageKey" binding:"required"`
	DraftRevision *int     `json:"draftRevision"`
	DryRun        bool     `json:"dryRun"`
	BindingIDs    []string `json:"bindingIds,omitempty"`
}

type PageSyncSelectorsResponse struct {
	PageKey        string                           `json:"pageKey"`
	DryRun         bool                             `json:"dryRun"`
	Applied        bool                             `json:"applied"`
	DraftRevision  int                              `json:"draftRevision"`
	SyncedBindings []spec.BindingSelectorSyncReport `json:"syncedBindings"`
	// RemainingDiagnostics holds the publish-level validation results of the
	// synced draft. A sync does not guarantee publishability
	// (manual_required items still need human handling); errors stay here for
	// the caller to present and do not block the save.
	RemainingDiagnostics []spec.Diagnostic `json:"remainingDiagnostics,omitempty"`
	// Automation closeout (2026-09): after a sync, if no manual items remain
	// and the page is published, publishing continues automatically to refresh
	// the contract snapshot (no second user action needed). Without publish
	// permission or when publishing fails, AutoPublishError explains why and
	// the draft stays synced.
	AutoPublished    bool   `json:"autoPublished"`
	AutoPublishError string `json:"autoPublishError,omitempty"`
}

// PageProposalsRebuildResponse reports the scope covered by a bulk proposal
// rebuild. Per-page results are observable through the proposal list API.
type PageProposalsRebuildResponse struct {
	GameID string `json:"gameId"`
	Env    string `json:"env"`
}

type PageValidateRequest struct {
	PageKey string `uri:"pageKey" binding:"required"`
}

type PageValidateResponse struct {
	Valid       bool              `json:"valid"`
	Diagnostics []spec.Diagnostic `json:"diagnostics"`
}

type PagePreviewRequest struct {
	PageKey string `uri:"pageKey" binding:"required"`
}

type PagePreviewResponse struct {
	Page spec.PageSpec `json:"page"`
}

type PagePublishRequest struct {
	PageKey       string `uri:"pageKey" binding:"required"`
	DraftRevision *int   `json:"draftRevision"`
}

type PagePublishResponse struct {
	PageKey          string `json:"pageKey"`
	Published        bool   `json:"published"`
	PublishedVersion int    `json:"publishedVersion"`
}

type PageUnpublishRequest struct {
	PageKey string `uri:"pageKey" binding:"required"`
}

type PageUnpublishResponse struct {
	PageKey   string `json:"pageKey"`
	Published bool   `json:"published"`
}

type PageVersionsRequest struct {
	PageKey string `uri:"pageKey" binding:"required"`
	// Limit caps the page size (default 5, max 100); 0 uses the default.
	Limit int `form:"limit"`
	// Offset skips older versions; newest-first ordering is preserved.
	Offset int `form:"offset"`
}

type PageVersionsResponse struct {
	CurrentDraftRevision    int                    `json:"currentDraftRevision"`
	CurrentPublishedVersion int                    `json:"currentPublishedVersion,omitempty"`
	Total                   int64                  `json:"total"`
	Items                   []spec.PageVersionItem `json:"items"`
}

type PageVersionDetailRequest struct {
	PageKey   string `uri:"pageKey" binding:"required"`
	VersionID string `uri:"versionId" binding:"required"`
}

type PageVersionDetailResponse struct {
	Version   int           `json:"version"`
	Status    string        `json:"status"`
	Message   string        `json:"message,omitempty"`
	CreatedAt string        `json:"createdAt"`
	CreatedBy string        `json:"createdBy,omitempty"`
	Page      spec.PageSpec `json:"page"`
}

type PageRollbackRequest struct {
	PageKey               string `uri:"pageKey" binding:"required"`
	VersionID             string `json:"versionId"`
	ExpectedDraftRevision *int   `json:"expectedDraftRevision"`
}

type PageRollbackResponse struct {
	PageKey       string `json:"pageKey"`
	DraftRevision int    `json:"draftRevision"`
}

// PageBulkRequest is the one-click publish/unpublish request (filter
// parameters reserved).
type PageBulkRequest struct{}

// PageBulkRepublishRequest is the one-click republish request: when pageKeys
// is empty, every published in-scope page with contract drift is processed
// (evaluated by the same source as the contract-change queue).
type PageBulkRepublishRequest struct {
	PageKeys []string `json:"pageKeys,omitempty"`
}

// PageBulkResult is the one-click publish/unpublish/republish result.
type PageBulkResult struct {
	Total       int                 `json:"total"`
	Published   []string            `json:"published,omitempty"`
	Unpublished []string            `json:"unpublished,omitempty"`
	Skipped     []string            `json:"skipped,omitempty"`
	Failed      []map[string]string `json:"failed,omitempty"`
}

// PageBulkSyncSelectorsRequest is the bulk selector sync request: when
// pageKeys is empty, every in-scope page with contract changes is processed
// (evaluated by the same source as the contract-change queue).
type PageBulkSyncSelectorsRequest struct {
	PageKeys []string `json:"pageKeys,omitempty"`
}

// PageBulkSyncSelectorsSkipped is a page skipped during bulk sync: when Manual
// is non-empty (drift like governance/version that selector sync cannot fix),
// the whole page is skipped and the diagnostics are handed to a human.
type PageBulkSyncSelectorsSkipped struct {
	PageKey string            `json:"pageKey"`
	Reason  string            `json:"reason"`
	Manual  []spec.Diagnostic `json:"manual,omitempty"`
}

// PageBulkSyncSelectorsResult is the bulk selector sync result. A sync only
// writes the draft; going live still requires bulk-republish (no auto
// publish).
type PageBulkSyncSelectorsResult struct {
	Total   int                            `json:"total"`
	Synced  []string                       `json:"synced,omitempty"`
	Skipped []PageBulkSyncSelectorsSkipped `json:"skipped,omitempty"`
	Failed  []map[string]string            `json:"failed,omitempty"`
}

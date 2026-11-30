package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/freshness"
	"github.com/cuihairu/croupier/internal/dashboard/generator"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	contractsvc "github.com/cuihairu/croupier/internal/service"
	"gorm.io/gorm"
)

// pageInvolvedResources computes the set of resources involved in a page
// (OPEN-ISSUES #30): the resourceKey column unioned with the resourceKey of
// each binding's function contract, deduplicated and sorted ascending. The
// association is computed on read from SpecJSON rather than persisted in a
// column — page_specs holds only tens of rows per scope, and adding a column
// requires a numbered goose migration (see the migration contract in
// CLAUDE.md), so the benefit does not justify the risk; if SpecJSON parsing
// fails, fall back to the resourceKey column alone (never block the list).
func (s *Service) pageInvolvedResources(p model.PageSpec, functionResources map[string]string) []string {
	seen := map[string]struct{}{}
	add := func(key string) {
		if key = strings.TrimSpace(key); key != "" {
			seen[key] = struct{}{}
		}
	}
	add(p.ResourceKey)
	var pageSpec spec.PageSpec
	if err := json.Unmarshal([]byte(p.SpecJSON), &pageSpec); err == nil {
		for _, binding := range pageSpec.Bindings {
			add(functionResources[strings.TrimSpace(binding.FunctionID)])
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for key := range seen {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// functionResourceIndex builds a functionID → resourceKey map (empty resource
// keys are skipped). Function contracts are read once per scope and reused by
// association computations.
func (s *Service) functionResourceIndex(ctx context.Context, gameID, env string) map[string]string {
	index := map[string]string{}
	if s == nil || s.svcCtx == nil || s.svcCtx.DB == nil {
		return index
	}
	contracts, err := model.NewFunctionContractModel(s.svcCtx.DB).ListByScope(ctx, gameID, env)
	if err != nil {
		return index
	}
	for _, contract := range contracts {
		if key := strings.TrimSpace(contract.ResourceKey); key != "" {
			index[contract.FunctionID] = key
		}
	}
	return index
}

func (s *Service) ListDrafts(ctx context.Context, req *PageDraftListRequest) (*PageDraftListResponse, error) {
	if err := s.requirePageRead(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}

	// Predicate pushdown: status goes straight to SQL (ListByScopeAndStatus);
	// resource association and keyword filtering depend on SpecJSON/function
	// contracts and run over the scope's candidate set (OPEN-ISSUES #30).
	var pages []model.PageSpec
	if strings.TrimSpace(req.Status) != "" {
		pages, err = s.svcCtx.PageSpecModel.ListByScopeAndStatus(ctx, gameID, env, strings.TrimSpace(req.Status))
	} else {
		pages, err = s.svcCtx.PageSpecModel.ListByScope(ctx, gameID, env)
	}
	if err != nil {
		return nil, err
	}

	resourceFilter := strings.TrimSpace(req.ResourceKey)
	keyword := strings.ToLower(strings.TrimSpace(req.Keyword))
	functionResources := s.functionResourceIndex(ctx, gameID, env)

	items := make([]spec.PageSpecDraftSummary, 0, len(pages))
	for _, p := range pages {
		resources := s.pageInvolvedResources(p, functionResources)
		if resourceFilter != "" && !containsString(resources, resourceFilter) {
			continue
		}
		if keyword != "" && !draftMatchesKeyword(p, resources, keyword) {
			continue
		}
		items = append(items, spec.PageSpecDraftSummary{
			GameID:      p.GameID,
			Env:         p.Env,
			PageKey:     p.PageKey,
			Type:        spec.PageType(p.Type),
			ResourceKey: p.ResourceKey,
			Resources:   resources,
			Title:       p.GetTitle(),
			Category: spec.PageCategorySpec{
				Key:   p.CategoryKey,
				Order: p.CategoryOrder,
			},
			MenuID:           menuIDToDTO(p.MenuID),
			Status:           spec.PageDraftStatus(p.Status),
			DraftRevision:    p.DraftRevision,
			PublishedVersion: p.PublishedVersion,
			UpdatedAt:        p.UpdatedAt.Format(time.RFC3339),
			UpdatedBy:        p.UpdatedBy,
		})
	}

	total := len(items)
	page, pageSize := normalizePageDraftPaging(req.Page, req.PageSize)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return &PageDraftListResponse{
		Items:    items[start:end],
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// normalizePageDraftPaging clamps invalid paging params: page<1 → 1; pageSize
// defaults to 20 with a cap of 200. Invalid values are clamped instead of
// rejected with 400 — filtering semantics are unaffected, only window size.
func normalizePageDraftPaging(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	switch {
	case pageSize <= 0:
		pageSize = defaultPageDraftPageSize
	case pageSize > maxPageDraftPageSize:
		pageSize = maxPageDraftPageSize
	}
	return page, pageSize
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// draftMatchesKeyword matches pageKey / per-locale titles / involved resources
// with case-insensitive substring matching.
func draftMatchesKeyword(p model.PageSpec, resources []string, keyword string) bool {
	if strings.Contains(strings.ToLower(p.PageKey), keyword) {
		return true
	}
	for _, title := range p.GetTitle() {
		if strings.Contains(strings.ToLower(title), keyword) {
			return true
		}
	}
	for _, resource := range resources {
		if strings.Contains(strings.ToLower(resource), keyword) {
			return true
		}
	}
	return false
}

// Resources aggregates the resources involved in the scope's pages
// (GET /api/v1/pages/resources). Options must come from the server: deriving
// them from the current (possibly filtered) list collapses choices — same
// failure mode as resource-catalog categories (OPEN-ISSUES #14/#13).
func (s *Service) Resources(ctx context.Context) (*PageResourcesResponse, error) {
	if err := s.requirePageRead(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}

	pages, err := s.svcCtx.PageSpecModel.ListByScope(ctx, gameID, env)
	if err != nil {
		return nil, err
	}

	// The aggregation uses the same source as the list filter (#30): count by
	// expanding each page into its involved resources — a multi-resource page
	// counts once under each involved resource (one page with several resources
	// is the norm), while pages with no association produce no entry.
	functionResources := s.functionResourceIndex(ctx, gameID, env)
	counts := make(map[string]int)
	for i := range pages {
		for _, key := range s.pageInvolvedResources(pages[i], functionResources) {
			counts[key]++
		}
	}
	items := make([]PageResourceOption, 0, len(counts))
	for key, count := range counts {
		items = append(items, PageResourceOption{ResourceKey: key, PageCount: count})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ResourceKey < items[j].ResourceKey })
	return &PageResourcesResponse{Items: items}, nil
}

func (s *Service) GetDraft(ctx context.Context, req *PageDraftRequest) (*PageDraftResponse, error) {
	if err := s.requirePageRead(ctx); err != nil {
		return nil, err
	}
	p, err := s.findDraft(ctx, req.PageKey)
	if err != nil {
		return nil, err
	}
	resp, err := pageDraftResponseFromModel(p)
	if err != nil {
		return nil, err
	}
	resp.BindingFreshness = s.bindingFreshnessForPublishedDraft(ctx, p)
	return resp, nil
}

// SetPageMenu mounts/unmounts a page under a menu (PUT /pages/:pageKey/menu).
// menuId nil or 0 unmounts; otherwise the menu must exist in the same scope.
func (s *Service) SetPageMenu(ctx context.Context, req *PageMenuUpdateRequest) (*PageMenuResponse, error) {
	if err := s.requirePageEdit(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}

	var menuID *uint
	if req.MenuID != nil && *req.MenuID != 0 {
		if s.svcCtx.MenuModel == nil {
			return nil, errorx.NewInternalError("菜单模型未初始化")
		}
		menu, err := s.svcCtx.MenuModel.FindByID(ctx, gameID, env, uint(*req.MenuID))
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errorx.NewNotFound("菜单不存在")
			}
			return nil, err
		}
		menuID = &menu.ID
	}

	p, err := s.findDraft(ctx, req.PageKey)
	if err != nil {
		return nil, err
	}
	if err := s.svcCtx.PageSpecModel.UpdateMenuID(ctx, gameID, env, p.PageKey, menuID); err != nil {
		return nil, err
	}
	return &PageMenuResponse{
		PageKey: req.PageKey,
		MenuID:  menuIDToDTO(menuID),
	}, nil
}

func (s *Service) SaveDraft(ctx context.Context, req *PageSaveRequest) (*PageSaveResponse, error) {
	if err := s.requirePageEdit(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	actor, err := currentUsername(ctx)
	if err != nil {
		return nil, err
	}
	if req.DraftRevision == nil {
		return nil, errorx.NewBadRequest("draftRevision is required")
	}
	if strings.TrimSpace(req.PageKey) == "" {
		return nil, errorx.NewBadRequest("pageKey is required")
	}
	pageSpec := spec.PageSpec{
		PageKey:     strings.TrimSpace(req.PageKey),
		Type:        req.Type,
		ResourceKey: strings.TrimSpace(req.ResourceKey),
		Navigation:  req.Navigation,
		Resource:    req.Resource,
		Operation:   req.Operation,
		Task:        req.Task,
		Report:      req.Report,
		Bindings:    req.Bindings,
	}
	if !isValidPageType(req.Type) {
		return nil, errorx.NewBadRequest("type must be resource, operation, task, or report")
	}
	categoryKey := strings.TrimSpace(req.Category.Key)
	if categoryKey == "" {
		return nil, errorx.NewBadRequest("category.key is required")
	}

	title := normalizeLocaleKeys(req.Title)
	if !hasDefaultLocale(title) {
		return nil, errorx.NewBadRequest("title must include a non-empty value in at least one locale")
	}
	pageSpec.Title = title
	pageSpec.Description = normalizeLocaleKeys(req.Description)
	// Category labels (category.labels) are now owned by the menu system
	// (T-M8): labels in the request are dropped entirely; only category.key is
	// kept as the grouping locator key.
	pageSpec.Category = spec.PageCategorySpec{
		Key:   categoryKey,
		Order: req.Category.Order,
	}
	pageSpec.Order = req.Order
	pageSpec.Icon = strings.TrimSpace(req.Icon)

	specJSON, err := marshalPageSpec(pageSpec)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	var nextRevision int
	err = s.withPageTransaction(ctx, func(txCtx context.Context, pageModel *model.PageSpecModel, _ *model.PublishedPageSpecModel, versionModel *model.PageVersionModel) error {
		existing, err := pageModel.FindByScopeAndPageKey(txCtx, gameID, env, req.PageKey)
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		if existing == nil && *req.DraftRevision != 0 {
			return errorx.NewConflictWithDetails("草稿版本冲突：页面已被其他修改更新，请刷新草稿后重试", map[string]any{
				"expected": 0,
				"current":  0,
			})
		}
		if existing != nil && existing.DraftRevision != *req.DraftRevision {
			return errorx.NewConflictWithDetails("草稿版本冲突：页面已被其他修改更新，请刷新草稿后重试", map[string]any{
				"expected": existing.DraftRevision,
				"current":  existing.DraftRevision,
				"provided": *req.DraftRevision,
			})
		}

		ps := &model.PageSpec{
			GameID:        gameID,
			Env:           env,
			PageKey:       strings.TrimSpace(req.PageKey),
			Type:          string(req.Type),
			ResourceKey:   strings.TrimSpace(req.ResourceKey),
			CategoryKey:   categoryKey,
			CategoryOrder: req.Category.Order,
			Order:         req.Order,
			Icon:          strings.TrimSpace(req.Icon),
			SpecJSON:      specJSON,
			Status:        "draft",
			UpdatedBy:     actor,
			UpdatedAt:     now,
		}
		// SetTitle always returns nil (the model layer is implemented as
		// `b, _ := json.Marshal(map[string]string)` with no error path), so the
		// err check has been removed.
		_ = ps.SetTitle(title)

		if existing != nil {
			ps.ID = existing.ID
			ps.CreatedAt = existing.CreatedAt
			ps.PublishedVersion = existing.PublishedVersion
			ps.PublishedActive = existing.PublishedActive
			ps.BaseProposalKey = existing.BaseProposalKey
			ps.BaseProposalVersion = existing.BaseProposalVersion
			ps.DraftRevision = existing.DraftRevision + 1
			// Menu attachment is an operational property maintained by a
			// separate API; a full-column SaveDraft overwrite must preserve it
			// as-is, otherwise every save would silently detach the page's
			// menu association.
			ps.MenuID = existing.MenuID
		} else {
			ps.CreatedAt = now
			ps.DraftRevision = 1
		}
		nextRevision = ps.DraftRevision

		if err := pageModel.Upsert(txCtx, ps); err != nil {
			return fmt.Errorf("save page draft: %w", err)
		}
		return versionModel.UpsertByScopePageKeyVersion(txCtx, &model.PageVersion{
			GameID:    gameID,
			Env:       env,
			PageKey:   ps.PageKey,
			Version:   ps.DraftRevision,
			SpecJSON:  specJSON,
			Status:    "draft",
			Message:   "save draft",
			CreatedBy: ps.UpdatedBy,
			CreatedAt: now,
		})
	})
	if err != nil {
		return nil, err
	}
	s.auditPageEvent(ctx, audit.EventPageDraftSave, gameID, env, req.PageKey, map[string]interface{}{
		"draft_revision": nextRevision,
		"type":           string(req.Type),
		"resource_key":   strings.TrimSpace(req.ResourceKey),
		"category_key":   categoryKey,
		"binding_count":  len(req.Bindings),
	})
	return &PageSaveResponse{PageKey: req.PageKey, DraftRevision: nextRevision}, nil
}

func (s *Service) RegenerateDraft(ctx context.Context, req *PageRegenerateRequest) (*PageRegenerateResponse, error) {
	if err := s.requirePageEdit(ctx); err != nil {
		return nil, err
	}
	return s.regenerateDraft(ctx, req)
}

// regenerateDraft is the core logic behind RegenerateDraft and performs no
// permission check itself — the single-page entry already validated
// pages:edit; the bulk entry (BulkRepublish) covers the whole operation with
// its own pages:publish gate (same precedent as
// BulkPublish→AcceptAndPublishProposal).
func (s *Service) regenerateDraft(ctx context.Context, req *PageRegenerateRequest) (*PageRegenerateResponse, error) {
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	actor, err := currentUsername(ctx)
	if err != nil {
		return nil, err
	}
	if req.DraftRevision == nil {
		return nil, errorx.NewBadRequest("draftRevision is required")
	}

	p, err := s.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, gameID, env, req.PageKey)
	if err != nil {
		return nil, ErrPageNotFound(req.PageKey)
	}
	if p.DraftRevision != *req.DraftRevision {
		return nil, errorx.NewConflictWithDetails("草稿版本冲突：页面已被其他修改更新，请刷新草稿后重试", map[string]any{
			"expected": p.DraftRevision,
			"current":  p.DraftRevision,
			"provided": *req.DraftRevision,
		})
	}

	replacement, err := s.proposalReplacementForDraft(ctx, gameID, env, p)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	if err := applyPageSpecToModel(p, replacement.PageSpec); err != nil {
		return nil, err
	}
	p.GameID = gameID
	p.Env = env
	p.Status = "draft"
	p.UpdatedBy = actor
	p.UpdatedAt = now
	p.DraftRevision++
	p.BaseProposalKey = replacement.ProposalKey
	p.BaseProposalVersion = replacement.ProposalVersion

	specJSON, err := buildPageSpecJSONFn(p)
	if err != nil {
		return nil, err
	}
	err = s.withPageTransaction(ctx, func(txCtx context.Context, pageModel *model.PageSpecModel, _ *model.PublishedPageSpecModel, versionModel *model.PageVersionModel) error {
		if err := pageModel.Upsert(txCtx, p); err != nil {
			return err
		}
		return versionModel.UpsertByScopePageKeyVersion(txCtx, &model.PageVersion{
			GameID:    gameID,
			Env:       env,
			PageKey:   p.PageKey,
			Version:   p.DraftRevision,
			SpecJSON:  specJSON,
			Status:    "draft",
			Message:   "regenerate default page from latest function contracts",
			CreatedBy: actor,
			CreatedAt: now,
		})
	})
	if err != nil {
		return nil, err
	}

	s.auditPageEvent(ctx, audit.EventPageDraftSave, gameID, env, req.PageKey, map[string]interface{}{
		"action":            "regenerate_default",
		"source":            "page_proposal",
		"draft_revision":    p.DraftRevision,
		"previous_revision": *req.DraftRevision,
		"quality":           string(replacement.Quality),
		"diagnostic_count":  len(replacement.Diagnostics),
		"diagnostic_errors": countErrors(replacement.Diagnostics),
		"binding_count":     len(replacement.Bindings),
		"resource_key":      replacement.ResourceKey,
		"proposal_key":      replacement.ProposalKey,
		"proposal_version":  replacement.ProposalVersion,
		"proposal_page_key": replacement.PageKey,
	})

	pageSpec, err := pageSpecFromModelFn(p)
	if err != nil {
		return nil, err
	}
	return &PageRegenerateResponse{
		PageKey:       p.PageKey,
		DraftRevision: p.DraftRevision,
		Page:          pageSpec,
		Diagnostics:   replacement.Diagnostics,
		Quality:       replacement.Quality,
	}, nil
}

// identityFieldLookup returns a lookup closure mapping resourceKey → identity
// field name (S2: the semantic-hit data source backing the required-assignment
// completion in sync-selectors, cached once per page). Query failures and
// missing records are always tolerated as a miss — a missing semantic only
// means falling back to the existing same-name form path and must not block
// the sync.
func (s *Service) identityFieldLookup(ctx context.Context, gameID, env string) func(string) (string, bool) {
	cache := map[string]string{}
	return func(resourceKey string) (string, bool) {
		resourceKey = strings.TrimSpace(resourceKey)
		if resourceKey == "" {
			return "", false
		}
		if field, cached := cache[resourceKey]; cached {
			return field, field != ""
		}
		field := ""
		if sem, err := model.NewCapabilitySemanticsModel(s.svcCtx.DB).
			FindByScopeAndResourceKey(ctx, gameID, env, resourceKey); err == nil && sem != nil {
			field = strings.TrimSpace(sem.IdentityField)
		}
		cache[resourceKey] = field
		return field, field != ""
	}
}

// SyncSelectors syncs stale selectors in one shot: it runs
// spec.PlanBindingSelectorSync per binding on the draft (dry-run and apply
// share the same planner), fixing only affected assignments while keeping all
// unaffected customizations. With dryRun=true it only produces a report and
// never writes; apply uses the same optimistic lock as SaveDraft (revision
// re-read inside the transaction) plus a PageVersion entry. Sync does not
// auto-publish (pages:publish permission and approval semantics stay
// separate); the post-sync publish-level validation results are surfaced to
// the caller via remainingDiagnostics.
func (s *Service) SyncSelectors(ctx context.Context, req *PageSyncSelectorsRequest) (*PageSyncSelectorsResponse, error) {
	if err := s.requirePageEdit(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	actor, err := currentUsername(ctx)
	if err != nil {
		return nil, err
	}
	if req.DraftRevision == nil {
		return nil, errorx.NewBadRequest("draftRevision is required")
	}

	p, err := s.findDraft(ctx, req.PageKey)
	if err != nil {
		return nil, err
	}
	if p.DraftRevision != *req.DraftRevision {
		return nil, errorx.NewConflictWithDetails("草稿版本冲突：页面已被其他修改更新，请刷新草稿后重试", map[string]any{
			"expected": p.DraftRevision,
			"current":  p.DraftRevision,
			"provided": *req.DraftRevision,
		})
	}
	resp, err := s.syncSelectorsCore(ctx, gameID, env, actor, p, req.BindingIDs, req.DryRun, *req.DraftRevision)
	if err == nil && !req.DryRun {
		s.autoPublishAfterSync(ctx, resp, gameID, env, actor, int(p.PublishedVersion), resp.DraftRevision)
	}
	return resp, err
}

// syncSelectorsCore is the core of single-page selector sync (planner loop +
// publish-level validation + apply transaction). The shell (permission/scope/
// optimistic-lock pre-checks) is the caller's responsibility: single-page
// SyncSelectors requires the caller to supply draftRevision; BulkSyncSelectors
// is invoked after the server reads the current draft revision (concurrent
// conflicts re-check inside the core transaction and surface as 409; the
// caller counts failures per page and continues).
func (s *Service) syncSelectorsCore(ctx context.Context, gameID, env, actor string, p *model.PageSpec, bindingIDs []string, dryRun bool, providedRevision int) (*PageSyncSelectorsResponse, error) {
	plan, err := s.planSelectorSync(ctx, gameID, env, p, bindingIDs)
	if err != nil {
		return nil, err
	}
	synced := plan.synced
	reports := plan.reports
	remaining := plan.remaining

	if dryRun {
		return &PageSyncSelectorsResponse{
			PageKey:              p.PageKey,
			DryRun:               true,
			Applied:              false,
			DraftRevision:        p.DraftRevision,
			SyncedBindings:       reports,
			RemainingDiagnostics: remaining,
		}, nil
	}

	// Idempotence guard (heal loop only): with no selector fixes and no manual
	// entries, skip persisting the draft — the background loop runs every 5
	// minutes and must not repeatedly bump the revision of unchanged pages.
	// User/bulk paths keep the legacy "sync always persists the draft"
	// contract (overwrite-write semantics and error paths unchanged).
	if actor == staleHealActor && countChangedBindings(reports) == 0 && countManualEntries(reports) == 0 {
		return &PageSyncSelectorsResponse{
			PageKey:        p.PageKey,
			DryRun:         dryRun,
			Applied:        false,
			DraftRevision:  p.DraftRevision,
			SyncedBindings: reports,
		}, nil
	}

	now := time.Now()
	if err := applyPageSpecToModel(p, synced); err != nil {
		return nil, err
	}
	p.GameID = gameID
	p.Env = env
	p.Status = "draft"
	p.UpdatedBy = actor
	p.UpdatedAt = now
	p.DraftRevision++
	specJSON, err := buildPageSpecJSONFn(p)
	if err != nil {
		return nil, err
	}
	err = s.withPageTransaction(ctx, func(txCtx context.Context, pageModel *model.PageSpecModel, _ *model.PublishedPageSpecModel, versionModel *model.PageVersionModel) error {
		// Re-read the revision inside the transaction (same optimistic lock as
		// SaveDraft): the draft may be saved concurrently while the planner
		// runs, and writing through blindly would silently clobber someone
		// else's customizations.
		current, err := pageModel.FindByScopeAndPageKey(txCtx, gameID, env, p.PageKey)
		if err != nil {
			return err
		}
		if current.DraftRevision != providedRevision {
			return errorx.NewConflictWithDetails("草稿版本冲突：页面已被其他修改更新，请刷新草稿后重试", map[string]any{
				"expected": current.DraftRevision,
				"current":  current.DraftRevision,
				"provided": providedRevision,
			})
		}
		if err := pageModel.Upsert(txCtx, p); err != nil {
			return err
		}
		return versionModel.UpsertByScopePageKeyVersion(txCtx, &model.PageVersion{
			GameID:    gameID,
			Env:       env,
			PageKey:   p.PageKey,
			Version:   p.DraftRevision,
			SpecJSON:  specJSON,
			Status:    "draft",
			Message:   "sync selectors from latest function contracts",
			CreatedBy: actor,
			CreatedAt: now,
		})
	})
	if err != nil {
		return nil, err
	}

	s.auditPageEvent(ctx, audit.EventPageDraftSave, gameID, env, p.PageKey, map[string]interface{}{
		"action":            "sync_selectors",
		"draft_revision":    p.DraftRevision,
		"previous_revision": providedRevision,
		"binding_count":     len(reports),
		"changed_bindings":  countChangedBindings(reports),
		"manual_count":      countManualEntries(reports),
	})

	return &PageSyncSelectorsResponse{
		PageKey:              p.PageKey,
		DryRun:               false,
		Applied:              true,
		DraftRevision:        p.DraftRevision,
		SyncedBindings:       reports,
		RemainingDiagnostics: remaining,
	}, nil
}

// planSelectorSync only plans and never writes, so dry-run, draft sync and the
// heal loop share the same selector/governance decisions, preventing divergent
// fix semantics across entry points.
func (s *Service) planSelectorSync(ctx context.Context, gameID, env string, p *model.PageSpec, bindingIDs []string) (*selectorSyncPlan, error) {
	pageSpec, err := pageSpecFromModel(p)
	if err != nil {
		return nil, err
	}
	functions := s.functionsForScope(ctx, gameID, env)
	contracts := s.publishedContractsForSync(ctx, p)
	onlyBindings := map[string]struct{}{}
	for _, id := range bindingIDs {
		if id = strings.TrimSpace(id); id != "" {
			onlyBindings[id] = struct{}{}
		}
	}

	synced := pageSpec
	reports := make([]spec.BindingSelectorSyncReport, 0, len(pageSpec.Bindings))
	syncOpts := spec.SelectorSyncOptions{
		RecomputeDefaults: generator.RecomputeDefaultOutputs,
		IdentityOf:        s.identityFieldLookup(ctx, gameID, env),
	}
	for i, binding := range pageSpec.Bindings {
		if len(onlyBindings) > 0 {
			if _, ok := onlyBindings[strings.TrimSpace(binding.ID)]; !ok {
				continue
			}
		}
		fn, ok := functions[strings.TrimSpace(binding.FunctionID)]
		if !ok {
			reports = append(reports, spec.BindingSelectorSyncReport{
				BindingID:  binding.ID,
				FunctionID: binding.FunctionID,
				Manual: []spec.Diagnostic{diagnostic(
					"binding_function_missing",
					spec.SeverityError,
					"bound function no longer exists; remove or rebind it before publishing",
					"bindings."+binding.ID,
				)},
			})
			continue
		}
		contract, hasContract := contracts[strings.TrimSpace(binding.ID)]
		if hasContract {
			syncOpts.PrevTrusted = contract.InputSchemaDigest != "" &&
				contract.OutputSchemaDigest != "" &&
				freshness.MatchesDigest(fn.PreviousInputSchema, contract.InputSchemaDigest) &&
				freshness.MatchesDigest(fn.PreviousOutputSchema, contract.OutputSchemaDigest)
		} else {
			syncOpts.PrevTrusted = false
		}
		report, syncedBinding := spec.PlanBindingSelectorSync(pageSpec, binding, fn, syncOpts)
		if hasContract {
			for _, stale := range freshness.EvaluateBinding(syncedBinding, contract, functions) {
				switch stale.Status {
				case spec.BindingFreshnessGovernanceStale, spec.BindingFreshnessFunctionVersionStale:
					stale.Diagnostic.Field = "bindings." + binding.ID
					report.Manual = append(report.Manual, stale.Diagnostic)
				}
			}
		}
		reports = append(reports, report)
		synced.Bindings[i] = syncedBinding
	}

	return &selectorSyncPlan{
		pageSpec:  pageSpec,
		synced:    synced,
		reports:   reports,
		remaining: s.ValidatePageSpecInScope(ctx, gameID, env, synced, true),
	}, nil
}

// autoPublishAfterSync implements "automation closing the loop" (2026-09):
// when a single-page sync succeeds with all selectors adapted (no manual
// leftovers) and the page is published, publish automatically follows,
// refreshing the contract snapshot and restoring console execution — users no
// longer need the two-step "sync → publish". Missing publish permission or a
// failed publish degrades to an AutoPublishError notice; the draft stays
// synced.
func (s *Service) autoPublishAfterSync(ctx context.Context, resp *PageSyncSelectorsResponse, gameID, env, actor string, publishedVersion int, draftRevision int) {
	if resp == nil || !resp.Applied || publishedVersion == 0 || countManualEntries(resp.SyncedBindings) > 0 {
		return
	}
	if err := s.requirePagePublish(ctx); err != nil {
		resp.AutoPublishError = "publish_permission_required"
		return
	}
	rev := draftRevision
	if _, err := s.publishFromEntry(ctx, pagePublishEntry{
		Caller:           pagePublishCallerAPI,
		Actor:            actor,
		AllowsAutoPolicy: false,
		RequiresPublish:  false,
		GameID:           gameID,
		Env:              env,
	}, &PagePublishRequest{PageKey: resp.PageKey, DraftRevision: &rev}); err != nil {
		resp.AutoPublishError = err.Error()
		return
	}
	resp.AutoPublished = true
}

type selectorSyncPlan struct {
	pageSpec  spec.PageSpec
	synced    spec.PageSpec
	reports   []spec.BindingSelectorSyncReport
	remaining []spec.Diagnostic
}

// publishedContractsForSync fetches binding contracts from the latest publish
// snapshot (needed both for prev-accuracy checks and for passing through
// unfixable items); pages with no publish history return an empty map.
func (s *Service) publishedContractsForSync(ctx context.Context, p *model.PageSpec) map[string]spec.BindingContractSnapshot {
	out := map[string]spec.BindingContractSnapshot{}
	if s == nil || s.svcCtx == nil || s.svcCtx.PublishedPageSpecModel == nil || p == nil || p.PublishedVersion == 0 {
		return out
	}
	published, err := s.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, p.GameID, p.Env, p.PageKey)
	if err != nil {
		return out
	}
	_, contracts := parsePublishedPageForFreshness(*published)
	for _, contract := range contracts {
		if id := strings.TrimSpace(contract.BindingID); id != "" {
			out[id] = contract
		}
	}
	return out
}

func countChangedBindings(reports []spec.BindingSelectorSyncReport) int {
	n := 0
	for _, report := range reports {
		if report.Changed {
			n++
		}
	}
	return n
}

func countManualEntries(reports []spec.BindingSelectorSyncReport) int {
	n := 0
	for _, report := range reports {
		for _, entry := range report.Input {
			if entry.Action == spec.SelectorSyncManual {
				n++
			}
		}
		for _, entry := range report.Output {
			if entry.Action == spec.SelectorSyncManual {
				n++
			}
		}
		n += len(report.Manual)
	}
	return n
}

func (s *Service) findDraft(ctx context.Context, pageKey string) (*model.PageSpec, error) {
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, gameID, env, pageKey)
	if err != nil {
		return nil, ErrPageNotFound(pageKey)
	}
	return p, nil
}

// BulkSyncSelectors syncs stale selectors in bulk (the draft-side closing of
// the contract-change queue): it runs the same planner/apply core as
// single-page SyncSelectors, page by page. Differences from single-page:
//   - when pageKeys is empty, take all pageKeys from the approval inbox's
//     ContractChanges (both published and draft — sync only touches drafts;
//     going live still goes through bulk-republish);
//   - revision is read by the server from the current draft (concurrent edits
//     produce a 409 inside the core transaction, counted per page in Failed
//     while the remaining pages continue);
//   - a dry-run gate first: pages with Manual entries (drift that selector
//     sync cannot fix, e.g. governance/version) are skipped entirely with
//     diagnostics passed through — no half-applied syncs;
//   - strictly draft-only writes (published_page_specs untouched), no auto
//     publish.
func (s *Service) BulkSyncSelectors(ctx context.Context, req *PageBulkSyncSelectorsRequest) (*PageBulkSyncSelectorsResult, error) {
	if err := s.requirePageEdit(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	actor, err := currentUsername(ctx)
	if err != nil {
		return nil, err
	}

	// Dedupe pageKeys: the inbox's ContractChanges may attach both a published
	// and a draft change for the same page; a duplicate sync would produce a
	// spurious 409 because the revision is stale.
	pageKeys := make([]string, 0, len(req.PageKeys))
	seen := map[string]bool{}
	appendKey := func(key string) {
		if key = strings.TrimSpace(key); key == "" || seen[key] {
			return
		}
		seen[key] = true
		pageKeys = append(pageKeys, key)
	}
	for _, key := range req.PageKeys {
		appendKey(key)
	}
	if len(pageKeys) == 0 {
		proposalSvc := contractsvc.NewProposalService(s.svcCtx.DB)
		inbox, err := proposalSvc.Inbox(ctx, gameID, env, contractsvc.ProposalListFilter{})
		if err != nil {
			return nil, err
		}
		for _, change := range inbox.ContractChanges {
			appendKey(change.PageKey)
		}
	}

	result := &PageBulkSyncSelectorsResult{Total: len(pageKeys)}
	for _, pageKey := range pageKeys {
		p, err := s.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, gameID, env, pageKey)
		if err != nil {
			result.Failed = append(result.Failed, map[string]string{
				"pageKey": pageKey,
				"error":   ErrPageNotFound(pageKey).Error(),
			})
			continue
		}
		// Dry-run gate: non-empty Manual (drift that selector sync cannot fix)
		// → skip the whole page and pass diagnostics through; a human decides
		// whether to rebind, retire, or republish.
		dry, err := s.syncSelectorsCore(ctx, gameID, env, actor, p, nil, true, p.DraftRevision)
		if err != nil {
			result.Failed = append(result.Failed, map[string]string{
				"pageKey": pageKey,
				"error":   err.Error(),
			})
			continue
		}
		if manual := collectManualDiagnostics(dry.SyncedBindings); len(manual) > 0 {
			result.Skipped = append(result.Skipped, PageBulkSyncSelectorsSkipped{
				PageKey: pageKey,
				Reason:  "manual_required",
				Manual:  manual,
			})
			continue
		}
		if _, err := s.syncSelectorsCore(ctx, gameID, env, actor, p, nil, false, p.DraftRevision); err != nil {
			result.Failed = append(result.Failed, map[string]string{
				"pageKey": pageKey,
				"error":   err.Error(),
			})
			continue
		}
		result.Synced = append(result.Synced, pageKey)
	}
	return result, nil
}

// collectManualDiagnostics aggregates the Manual diagnostics across binding
// reports (the pass-through reason for bulk-sync skips).
func collectManualDiagnostics(reports []spec.BindingSelectorSyncReport) []spec.Diagnostic {
	var manual []spec.Diagnostic
	for _, report := range reports {
		manual = append(manual, report.Manual...)
	}
	return manual
}

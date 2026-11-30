package page

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// staleHealActor is the actor identity used by the system heal loop when
// writing audit records, proposals, and publish snapshots.
const staleHealActor = "system:contract-heal"

const staleHealGeneratorVersion = "contract-selector-sync"

type healStaleOptions struct {
	AllowAutoPublish bool
}

// StartStaleHealLoop periodically handles "contract drift → published page
// stale". Production routes pass zero-value options: by default the system
// only generates change proposals with stable keys; only when the caller
// explicitly sets AllowAutoPublish=true does it generate independent
// revisions based on the current PublishedPageSpec.
//
// Semantic boundaries:
//   - Unpublished manual drafts (title/layout/buttons etc.) are never read as
//     heal input, and are never synced or co-published by the system;
//   - selector adaptation only allows the unambiguous subset; manual items
//     such as renamed/added/type_changed or governance/function-version drift
//     always require human handling;
//   - auto publish re-validates the publish baseline within the same
//     transaction and lands an independent revision using the global next
//     version from page_versions (never reuses/advances DraftRevision);
//     concurrent publishes simply conflict;
//   - the default path only writes page_proposals (+version snapshot), never
//     page_specs or page_versions; an existing proposal with the same content
//     is not rebuilt (human accept/reject decisions are respected);
//   - each round runs under a 60s ctx timeout; errors are only logged
//     (same degradation tier as proposal rebuild).
func (s *Service) StartStaleHealLoop(ctx context.Context, interval time.Duration, options healStaleOptions) {
	// When the DB is not wired (tests register routes with a zero-value
	// ServiceContext) the loop must not enter the ticker: the first tick after
	// 5 minutes would call WithContext on a nil *gorm.DB inside healScopes and
	// panic directly (and since later cases in the package are still running,
	// the panic would blow up the whole test binary).
	if s == nil || s.svcCtx == nil || s.svcCtx.DB == nil {
		return
	}
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.healStalePublishedPagesOnce(ctx, options)
		}
	}
}

type healScope struct {
	GameID string `gorm:"column:game_id"`
	Env    string `gorm:"column:env"`
}

// healScopes enumerates the (game,env) scopes to scan, branched by deployment
// shape (U1):
//   - Single-DB mode (Router not wired): the meta DB is the game DB, so query
//     distinct scopes from page_specs directly — only scopes with publish
//     snapshots are scanned, matching historical behavior;
//   - database-per-game mode: page_specs lives in the game DB and the meta DB
//     has no such table; the old implementation queried the meta DB directly,
//     returned a no-such-table error every round, and the heal never ran. Now
//     scopes are enumerated from the game_envs binding table (the single
//     source of truth on the meta side, same source as migration fanout), and
//     page-level queries land in the corresponding game DB via scopeDBContext.
//     When a binding exists but the game DB has not been lazily created yet,
//     Resolve creates it on first access — a scope with published pages must
//     have had its DB created; a binding-only scope without pages just idles
//     through an empty page-level query with no side effects.
func (s *Service) healScopes(ctx context.Context, metaDB *gorm.DB) ([]healScope, error) {
	if s.svcCtx.Router == nil {
		var scopes []healScope
		err := metaDB.WithContext(ctx).
			Table("page_specs").
			Where("deleted_at IS NULL AND published_version > 0").
			Distinct("game_id", "env").
			Scan(&scopes).Error
		return scopes, err
	}
	bindings, err := model.NewGameModel(metaDB).ListAllEnvBindings(ctx)
	if err != nil {
		return nil, err
	}
	scopes := make([]healScope, 0, len(bindings))
	for _, b := range bindings {
		scopes = append(scopes, healScope{GameID: b.GameID, Env: b.Env})
	}
	return scopes, nil
}

// healStalePublishedPagesOnce runs one scan round (exported only within the
// package; tests call it directly).
func (s *Service) healStalePublishedPagesOnce(ctx context.Context, options healStaleOptions) {
	if s == nil || s.svcCtx == nil || s.svcCtx.DB == nil {
		return
	}
	loopCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	loopCtx = context.WithValue(loopCtx, "username", staleHealActor)
	defer cancel()

	metaDB := s.svcCtx.DB
	scopes, err := s.healScopes(loopCtx, metaDB)
	if err != nil {
		slog.Warn("stale heal: list scopes failed", "error", err)
		return
	}

	proposed, published, skipped := 0, 0, 0
	for _, sc := range scopes {
		scopeCtx, err := s.scopeDBContext(loopCtx, sc.GameID, sc.Env)
		if err != nil {
			slog.Warn("stale heal: resolve scope db failed", "gameId", sc.GameID, "env", sc.Env, "error", err)
			continue
		}
		pages, err := s.svcCtx.PageSpecModel.ListByScope(scopeCtx, sc.GameID, sc.Env)
		if err != nil {
			slog.Warn("stale heal: list pages failed", "gameId", sc.GameID, "env", sc.Env, "error", err)
			continue
		}
		for i := range pages {
			p := pages[i]
			if p.PublishedVersion == 0 {
				continue
			}
			if len(s.bindingFreshnessForPublishedDraft(scopeCtx, &p)) == 0 {
				continue
			}
			// Reload precisely (the objects from ListByScope may lack the
			// latest fields); the core carries an optimistic lock internally:
			// concurrent saves conflict and are skipped, retried next round.
			fresh, err := s.svcCtx.PageSpecModel.FindByScopeAndPageKey(scopeCtx, sc.GameID, sc.Env, p.PageKey)
			if err != nil {
				continue
			}
			revision, err := s.planStaleHealRevision(scopeCtx, sc.GameID, sc.Env, fresh)
			if err != nil {
				continue
			}
			if revision == nil {
				continue
			}
			// Auto publish is only allowed for "unambiguous selector fixes +
			// no other publish-grade page errors" and when the caller
			// explicitly enables it; everything else lands as a proposal.
			// Neither path writes page_specs: unpublished manual drafts are
			// never part of planning and never synced or co-published.
			if options.AllowAutoPublish && revision.Safe && countErrors(revision.Remaining) == 0 {
				if _, perr := s.publishStaleHealRevision(scopeCtx, sc.GameID, sc.Env, revision); perr != nil {
					continue
				}
				published++
				continue
			}
			created, perr := s.upsertStaleHealProposal(scopeCtx, sc.GameID, sc.Env, revision)
			if perr != nil {
				continue
			}
			if created {
				proposed++
			} else {
				skipped++
			}
		}
	}
	if proposed > 0 || published > 0 || skipped > 0 {
		slog.Info("stale heal round done", "proposals", proposed, "autoPublished", published, "awaitingManual", skipped)
	}
}

// scopeDBContext rebuilds a request-equivalent context for the background
// loop: injects GameScope (normalized Functions / requireScope dependency) and
// the game DB (lazily loaded via Router in multiGame mode; single-DB mode
// injects only the scope).
func (s *Service) scopeDBContext(ctx context.Context, gameID, env string) (context.Context, error) {
	scopeCtx := svc.WithGameScope(ctx, svc.GameScope{GameID: gameID, Env: env})
	if s.svcCtx.Router == nil {
		return scopeCtx, nil
	}
	scopeCtx, gdb, err := s.svcCtx.Router.Resolve(scopeCtx, gameID, env)
	if err != nil {
		return nil, err
	}
	return dbctx.WithDB(scopeCtx, gdb), nil
}

// healSafeReports is the strict auto-publish gate of the system heal loop
// (more conservative than user-initiated manual sync). Rename looks like
// mechanical following but is really a semantic judgment (a single-candidate
// rename inference was observed mapping uid onto couponCode — the
// prev-unique-candidate heuristic cannot tell "renamed" from "dropped old +
// added new"), therefore:
//   - input side only allows kept / removed (no new semantics);
//   - output side allows kept / removed / shape_updated (shape following, no
//     field semantics);
//   - renamed / added / type_changed / manual_required only ever sync the
//     draft; publishing is left to humans (the editor's one-click sync with
//     publish permission can auto-continue to publish).
func healSafeReports(reports []spec.BindingSelectorSyncReport) bool {
	for _, r := range reports {
		if len(r.Manual) > 0 {
			return false
		}
		for _, e := range r.Input {
			if e.Action != spec.SelectorSyncKept && e.Action != spec.SelectorSyncRemoved {
				return false
			}
		}
		for _, e := range r.Output {
			switch e.Action {
			case spec.SelectorSyncKept, spec.SelectorSyncRemoved, spec.SelectorSyncShapeUpdated:
			default:
				return false
			}
		}
	}
	return true
}

type staleHealRevision struct {
	BaseVersion   int
	Safe          bool
	Page          spec.PageSpec
	SpecJSON      string
	Contracts     []spec.BindingContractSnapshot
	ContractsJSON string
	Reports       []spec.BindingSelectorSyncReport
	Remaining     []spec.Diagnostic
	PublishSource pagePublishSource
}

// planStaleHealRevision reads the sole heal input from the currently active
// PublishedPageSpec. Manual drafts do not participate in planning, so changes
// to their title, layout, or buttons never enter the auto-fix result.
func (s *Service) planStaleHealRevision(ctx context.Context, gameID, env string, p *model.PageSpec) (*staleHealRevision, error) {
	published, err := s.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, gameID, env, p.PageKey)
	if err != nil {
		return nil, err
	}
	// The old contract digests in the snapshot only serve to judge "was the
	// baseline trustworthy before drift" and must not be written back into the
	// new snapshot: after an auto-fix the contract snapshot must be rebuilt
	// from current function contracts, otherwise the page is judged stale
	// again right after publishing.
	basePage, _ := parsePublishedPageForFreshness(*published)
	baseModel := model.PageSpec{PageKey: p.PageKey}
	if err := applyPageSpecToModel(&baseModel, basePage); err != nil {
		return nil, err
	}
	baseModel.GameID = gameID
	baseModel.Env = env
	baseModel.PublishedVersion = p.PublishedVersion
	baseModel.BaseProposalKey = published.BaseProposalKey
	baseModel.BaseProposalVersion = published.BaseProposalVersion

	plan, err := s.planSelectorSync(ctx, gameID, env, &baseModel, nil)
	if err != nil {
		return nil, err
	}
	if countChangedBindings(plan.reports) == 0 && countManualEntries(plan.reports) == 0 {
		return nil, nil
	}
	specJSON, err := marshalPageSpec(plan.synced)
	if err != nil {
		return nil, err
	}
	contracts, err := buildBindingContracts(plan.synced.Bindings, s.normalizedFunctions(ctx))
	if err != nil {
		return nil, err
	}
	contractsJSON, err := pageJSONMarshal(contracts)
	if err != nil {
		return nil, err
	}
	return &staleHealRevision{
		BaseVersion:   published.Version,
		Safe:          healSafeReports(plan.reports),
		Page:          plan.synced,
		SpecJSON:      specJSON,
		Contracts:     contracts,
		ContractsJSON: string(contractsJSON),
		Reports:       plan.reports,
		Remaining:     plan.remaining,
		PublishSource: pagePublishSource{
			BaseProposalKey:     published.BaseProposalKey,
			BaseProposalVersion: published.BaseProposalVersion,
			FunctionDigest:      published.FunctionDigest,
			SemanticsDigest:     published.SemanticsDigest,
			GeneratorVersion:    staleHealGeneratorVersion,
		},
	}, nil
}

// publishStaleHealRevision routes immutable published-base revisions through
// the canonical snapshot transaction. Stale-heal semantics are limited to
// base-version conflict detection and the system caller audit record.
func (s *Service) publishStaleHealRevision(ctx context.Context, gameID, env string, revision *staleHealRevision) (*PagePublishResponse, error) {
	if revision == nil {
		return nil, errorx.NewBadRequest("stale heal revision is required")
	}
	response, err := s.publishPublishedBaseRevision(ctx, gameID, env, staleHealActor, revision)
	if err != nil {
		return nil, err
	}
	s.auditPageEvent(ctx, audit.EventPagePublish, gameID, env, revision.Page.PageKey, map[string]interface{}{
		"action":                 "stale_heal",
		"caller":                 pagePublishCallerStaleHeal,
		"base_published_version": revision.BaseVersion,
		"published_version":      response.PublishedVersion,
		"safe_bindings":          countChangedBindings(revision.Reports),
	})
	return response, nil
}

func (s *Service) publishPublishedBaseRevision(ctx context.Context, gameID, env, actor string, revision *staleHealRevision) (*PagePublishResponse, error) {
	now := time.Now()
	response := &PagePublishResponse{}
	err := s.withPageTransaction(ctx, func(txCtx context.Context, pageModel *model.PageSpecModel, publishedModel *model.PublishedPageSpecModel, versionModel *model.PageVersionModel) error {
		base, err := publishedModel.FindLatestByScopeAndPageKey(txCtx, gameID, env, revision.Page.PageKey)
		if err != nil {
			return err
		}
		if base.Version != revision.BaseVersion {
			return errorx.NewConflictWithDetails("published base changed", map[string]any{
				"expected": revision.BaseVersion,
				"current":  base.Version,
			})
		}
		nextRevision, err := versionModel.GetNextVersion(txCtx, gameID, env, revision.Page.PageKey)
		if err != nil {
			return err
		}
		if err := publishedModel.DeactivatePage(txCtx, gameID, env, revision.Page.PageKey, now); err != nil {
			return err
		}
		if err := publishedModel.Create(txCtx, &model.PublishedPageSpec{
			GameID:                gameID,
			Env:                   env,
			PageKey:               revision.Page.PageKey,
			Version:               nextRevision,
			SpecJSON:              revision.SpecJSON,
			BindingContractsJSON:  revision.ContractsJSON,
			RendererSchemaVersion: rendererSchemaVersion,
			BaseProposalKey:       revision.PublishSource.BaseProposalKey,
			BaseProposalVersion:   revision.PublishSource.BaseProposalVersion,
			FunctionDigest:        revision.PublishSource.FunctionDigest,
			SemanticsDigest:       revision.PublishSource.SemanticsDigest,
			GeneratorVersion:      revision.PublishSource.GeneratorVersion,
			Active:                true,
			PublishedAt:           now,
			PublishedBy:           actor,
		}); err != nil {
			return err
		}
		if err := versionModel.UpsertByScopePageKeyVersion(txCtx, &model.PageVersion{
			GameID:    gameID,
			Env:       env,
			PageKey:   revision.Page.PageKey,
			Version:   nextRevision,
			SpecJSON:  revision.SpecJSON,
			Status:    "published",
			Message:   "publish revision from published base " + strconv.Itoa(revision.BaseVersion),
			CreatedBy: actor,
			CreatedAt: now,
		}); err != nil {
			return err
		}
		if err := pageModel.UpdatePublishedPointer(txCtx, gameID, env, revision.Page.PageKey, nextRevision, now); err != nil {
			return err
		}
		response.PageKey = revision.Page.PageKey
		response.Published = true
		response.PublishedVersion = nextRevision
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

// staleHealProposalKey generates a deterministic key: one published baseline +
// one selector sync result maps to exactly one proposal, so repeated scans of
// the same drift never pile up new proposals. Only when the drift content
// changes again (contract changes producing a different synced spec) does a
// new key appear.
func staleHealProposalKey(pageKey string, baseVersion int, specJSON string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("stale-heal:%s:%d:%s", pageKey, baseVersion, specJSON)))
	return "stale-heal:" + hex.EncodeToString(sum[:])
}

// upsertStaleHealProposal is the sole output of the default path: one pending
// change proposal. It never reads or writes manual drafts (page_specs) and
// never touches page_versions; an existing proposal with the same key
// (including ones a human accepted or rejected) is never rebuilt, so auto-fix
// cannot flip a human decision back to pending. The return value reports
// whether this round created a new proposal.
func (s *Service) upsertStaleHealProposal(ctx context.Context, gameID, env string, revision *staleHealRevision) (bool, error) {
	if revision == nil {
		return false, errorx.NewBadRequest("stale heal revision is required")
	}
	specJSON, err := pageJSONMarshal(revision.Page)
	if err != nil {
		return false, err
	}
	proposalKey := staleHealProposalKey(revision.Page.PageKey, revision.BaseVersion, string(specJSON))
	proposalModel := model.NewPageProposalModel(s.svcCtx.DB)
	if existing, findErr := proposalModel.FindByScopeAndKey(ctx, gameID, env, proposalKey); findErr == nil && existing != nil {
		return false, nil
	} else if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return false, findErr
	}
	reportsJSON, err := pageJSONMarshal(revision.Reports)
	if err != nil {
		return false, err
	}
	proposal := &model.PageProposal{
		GameID:           gameID,
		Env:              env,
		ProposalKey:      proposalKey,
		PageKey:          revision.Page.PageKey,
		PageType:         string(revision.Page.Type),
		ResourceKey:      strings.TrimSpace(revision.Page.ResourceKey),
		Quality:          string(spec.GeneratedPageQualityReady),
		GeneratorVersion: staleHealGeneratorVersion,
		CategoryKey:      revision.Page.Category.Key,
		PageSpec:         model.JSON(specJSON),
		Diagnostics:      model.JSON(reportsJSON),
		Status:           dbenum.ProposalStatusPending,
		UpdatedBy:        staleHealActor,
	}
	title, err := pageJSONMarshal(normalizeLocaleKeys(revision.Page.Title))
	if err != nil {
		return false, err
	}
	var titleMap datatypes.JSONMap
	if err := json.Unmarshal(title, &titleMap); err != nil {
		return false, err
	}
	proposal.Title = titleMap
	if countErrors(revision.Remaining) > 0 {
		proposal.Quality = string(spec.GeneratedPageQualityNeedsReview)
	}
	if err := proposalModel.UpsertProposal(ctx, proposal); err != nil {
		return false, err
	}
	if err := model.NewPageProposalVersionModel(s.svcCtx.DB).CreateVersion(ctx, &model.PageProposalVersion{
		ProposalID:      proposal.ID,
		Version:         1,
		Proposal:        model.JSON(json.RawMessage(specJSON)),
		FunctionDigest:  revision.PublishSource.FunctionDigest,
		SemanticsDigest: revision.PublishSource.SemanticsDigest,
		ChangeReason:    "stale heal from published base " + strconv.Itoa(revision.BaseVersion),
		CreatedBy:       staleHealActor,
	}); err != nil && !errors.Is(err, gorm.ErrDuplicatedKey) {
		return false, err
	}
	return true, nil
}

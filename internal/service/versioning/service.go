package versioning

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	logicutils "github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

// Service provides versioning and change management operations.
type Service struct {
	db                   *gorm.DB
	contractModel        *model.FunctionContractModel
	semanticsModel       *model.CapabilitySemanticsModel
	proposalModel        *model.PageProposalModel
	proposalVersionModel *model.PageProposalVersionModel
	pageModel            *model.PageSpecModel
	publishedModel       *model.PublishedPageSpecModel
	pageVersionModel     *model.PageVersionModel
	// T10 publish grading: the policy and auto publish callbacks are injected when
	// routes are wired (the callback form keeps dependencies one-directional --
	// versioning does not import api/page). Without them the save chain keeps the
	// "proposal only" status quo.
	publishReviewPolicy func(env string) string
	autoPublish         func(ctx context.Context, gameID, env, proposalKey string) error
	publishDraft        VersionDraftPublisher
	publishRollback     VersionRollbackValidator
	permissionGuard     func(context.Context, string) error
}

// VersionDraftPublisher and VersionRollbackValidator route version-owned
// publish semantics through the canonical PageSpec core without importing it.
type VersionDraftPublisher interface {
	PublishVersioningDraft(ctx context.Context, gameID, env, actor, pageKey string, expectedDraftRevision int, reason string) (int, error)
}

type VersionRollbackValidator interface {
	ValidateVersioningRollbackTarget(ctx context.Context, gameID, env, pageKey string, targetVersion int) error
}

// NewService creates the service.
func NewService(db *gorm.DB) *Service {
	return &Service{
		db:                   db,
		contractModel:        model.NewFunctionContractModel(db),
		semanticsModel:       model.NewCapabilitySemanticsModel(db),
		proposalModel:        model.NewPageProposalModel(db),
		proposalVersionModel: model.NewPageProposalVersionModel(db),
		pageModel:            model.NewPageSpecModel(db),
		publishedModel:       model.NewPublishedPageSpecModel(db),
		pageVersionModel:     model.NewPageVersionModel(db),
	}
}

// SetPublishReviewHooks injects the publish grading policy and the auto publish
// callback (T10/D5). policy returns config.PublishReviewAuto/Required; autoPublish
// is bound by routes to the page service (AutoPublishComposite).
func (s *Service) SetPublishReviewHooks(
	policy func(env string) string,
	autoPublish func(ctx context.Context, gameID, env, proposalKey string) error,
) {
	s.publishReviewPolicy = policy
	s.autoPublish = autoPublish
}

func (s *Service) SetCanonicalPublishers(
	publishDraft VersionDraftPublisher,
	publishRollback VersionRollbackValidator,
) {
	s.publishDraft = publishDraft
	s.publishRollback = publishRollback
}

func (s *Service) SetPermissionGuard(guard func(context.Context, string) error) {
	s.permissionGuard = guard
}

func (s *Service) requirePublishPermission(ctx context.Context) error {
	if s.permissionGuard == nil {
		return nil
	}
	return s.permissionGuard(ctx, actorFromContext(ctx))
}

func actorFromContext(ctx context.Context) string {
	actor, err := logicutils.CurrentUsername(ctx)
	if err != nil {
		return "system"
	}
	return actor
}

func (s *Service) withTransaction(ctx context.Context, fn func(context.Context) error) error {
	db := dbctx.Resolve(ctx, s.db)
	// Under high load on file-backed sqlite, a deferred transaction's read->write
	// upgrade collides with concurrent write locks: the upgrade deadlock-avoidance
	// path bypasses busy_handler and SQLITE_BUSY returns immediately (proven on CI
	// by the E2E safe-auto-merge case 500ing within 0.1ms). Once the transaction
	// rolls back, all of fn's side effects are void, so a short backoff retry is
	// safe.
	const maxAttempts = 5
	for attempt := 1; ; attempt++ {
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return fn(dbctx.WithDB(ctx, tx))
		})
		if err == nil || !isSQLiteBusyErr(err) || attempt >= maxAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
		}
	}
}

func isSQLiteBusyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked")
}

// DeletePage deletes a page's draft, published versions and pending proposals
// (cleanup of obsolete page schemas).
func (s *Service) DeletePage(ctx context.Context, gameID, env, pageKey string) error {
	pageKey = strings.TrimSpace(pageKey)
	if pageKey == "" {
		return errorx.NewBadRequest("pageKey is required")
	}
	if err := s.pageModel.Delete(ctx, gameID, env, pageKey); err != nil {
		return fmt.Errorf("delete page draft: %w", err)
	}
	if err := s.publishedModel.DeleteByScopeAndPageKey(ctx, gameID, env, pageKey); err != nil {
		return fmt.Errorf("delete published page: %w", err)
	}
	if err := s.proposalModel.DeleteByScopeAndPageKey(ctx, gameID, env, pageKey); err != nil {
		return fmt.Errorf("delete page proposals: %w", err)
	}
	return nil
}

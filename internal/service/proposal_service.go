package service

import (
	"context"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

// ProposalService manages page proposals.
type ProposalService struct {
	db             *gorm.DB
	proposalModel  *model.PageProposalModel
	pageModel      *model.PageSpecModel
	versionModel   *model.PageVersionModel
	contractModel  *model.FunctionContractModel
	publishedModel *model.PublishedPageSpecModel
	blockedModel   *model.BlockedProposalIssueModel
	// Publish tiering (T10 extension): under auto env, AcceptProposal automatically
	// continues publishing after dropping the draft. The policy and publish callback
	// are injected at routes assembly time (the callback form keeps the dependency
	// one-way — ProposalService does not import api/page). By default accept keeps the "draft only" status quo.
	publishReviewPolicy func(env string) string
	autoPublish         func(ctx context.Context, gameID, env, proposalKey string) error
	publishDraft        ProposalDraftPublisher
	publishValidator    PagePublishValidator
	permissionGuard     func(context.Context, string) (string, error)
}

// ProposalDraftPublisher isolates proposal acceptance from the dashboard
// service package while still delegating to the single page publish core.
type ProposalDraftPublisher interface {
	PublishProposalDraft(ctx context.Context, gameID, env, actor, pageKey string, expectedDraftRevision int, proposalKey string) error
}

type PagePublishValidator interface {
	ValidatePageSpecInScope(ctx context.Context, gameID, env string, page spec.PageSpec, publish bool) []spec.Diagnostic
}

func (s *ProposalService) SetProposalDraftPublisher(publisher ProposalDraftPublisher) {
	s.publishDraft = publisher
}

func (s *ProposalService) SetPublishValidator(validator PagePublishValidator) {
	s.publishValidator = validator
}

func (s *ProposalService) SetPermissionGuard(guard func(context.Context, string) (string, error)) {
	s.permissionGuard = guard
}

// SetPublishReviewHooks injects the publish tiering policy and the auto publish
// callback (mirroring versioning.Service.SetPublishReviewHooks). policy returns
// config.PublishReviewAuto/Required; autoPublish is bound by routes to the page
// service (AutoPublishComposite).
func (s *ProposalService) SetPublishReviewHooks(
	policy func(env string) string,
	autoPublish func(ctx context.Context, gameID, env, proposalKey string) error,
) {
	s.publishReviewPolicy = policy
	s.autoPublish = autoPublish
}

// NewProposalService creates the service.
func NewProposalService(db *gorm.DB) *ProposalService {
	service := &ProposalService{
		db:             db,
		proposalModel:  model.NewPageProposalModel(db),
		pageModel:      model.NewPageSpecModel(db),
		versionModel:   model.NewPageVersionModel(db),
		contractModel:  model.NewFunctionContractModel(db),
		publishedModel: model.NewPublishedPageSpecModel(db),
		blockedModel:   model.NewBlockedProposalIssueModel(db),
	}
	service.permissionGuard = serviceProposalPermissionGuard(service)
	return service
}

const rendererSchemaVersion = "page-spec:1"

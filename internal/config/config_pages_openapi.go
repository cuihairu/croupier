package config

import (
	"strings"
)

// PagesConfig is the page publish grading config.
type PagesConfig struct {
	// PublishReview is the global policy: auto | required. When empty, use the built-in per-env default
	// (dev -> auto, all other envs -> required).
	PublishReview string `json:"publishReview,omitempty" yaml:"publishReview,omitempty"`
	// PublishReviewByEnv is the per-env override (takes precedence over PublishReview and the built-in default),
	// e.g. {dev: required, staging: auto}.
	PublishReviewByEnv map[string]string `json:"publishReviewByEnv,omitempty" yaml:"publishReviewByEnv,omitempty"`
}

// ResolvePublishReview resolves the publish policy for an env (T10/D5).
//
// Priority: publishReviewByEnv[env] > publishReview > built-in default (dev -> auto,
// others -> required). Missing env (no X-Env header in request) and invalid values always fall back to strict required.
func (c PagesConfig) ResolvePublishReview(env string) string {
	env = strings.TrimSpace(env)
	if env == "" {
		return PublishReviewRequired
	}
	if v, ok := c.PublishReviewByEnv[env]; ok && validPublishReview(v) {
		return v
	}
	if validPublishReview(c.PublishReview) {
		return c.PublishReview
	}
	if env == "dev" {
		return PublishReviewAuto
	}
	return PublishReviewRequired
}

func validPublishReview(v string) bool {
	return v == PublishReviewAuto || v == PublishReviewRequired
}

// DefaultPipelineOperationGuard is the default threshold for the large-document warning (M6).
const DefaultPipelineOperationGuard = 500

// OpenAPIConfig is the OpenAPI upload pipeline config.
type OpenAPIConfig struct {
	// PipelineOperationGuard is the large-document warning threshold: when the number of operations exceeds
	// this value, the upload gets a warn-level large_document_pipeline diagnostic in the pipeline summary
	// (suggest batching/splitting the source; the sync pipeline risks timeouts) without blocking the upload. 0 = default 500,
	// negative = disabled.
	PipelineOperationGuard int `json:"pipelineOperationGuard,omitempty" yaml:"pipelineOperationGuard,omitempty"`
}

// PipelineOperationGuardThreshold resolves the effective threshold. Returning (0, false) means the guard is
// disabled; a zero-value config falls back to DefaultPipelineOperationGuard.
func (c OpenAPIConfig) PipelineOperationGuardThreshold() (int, bool) {
	if c.PipelineOperationGuard < 0 {
		return 0, false
	}
	if c.PipelineOperationGuard == 0 {
		return DefaultPipelineOperationGuard, true
	}
	return c.PipelineOperationGuard, true
}

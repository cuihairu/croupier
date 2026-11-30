// Package cicd defines a pluggable provider abstraction for external CI/CD
// systems (OPEN-ISSUES #58): trigger builds, query status, list artifacts, webhook
// write-back. Jenkins, GitLab CI, GitHub Actions and generic (custom REST) are
// all registered providers; no single system's protocol details may leak out.
//
// Layering: this package holds only interfaces and the registry; providers
// live in internal/cicd/providers (self-register via init); consumers import it.
package cicd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Closed set of build statuses (matches model.NormalizeCicdBuildStatus;
// separate constants avoid a cicd -> model import; webhook normalization follows model).
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSuccess   = "success"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusUnknown   = "unknown"
)

// TriggerRequest describes a build trigger.
type TriggerRequest struct {
	// Pipeline ID: Jenkins job name / GitLab ref (branch or tag) / GH workflow
	// file name / generic pass-through
	Pipeline string
	// Params (Jenkins buildWithParameters / GH dispatch inputs / GitLab
	// variables / generic merges into trigger body)
	Params map[string]string
}

// BuildRef is the trigger result and query target (provider-side build ID).
type BuildRef struct {
	Pipeline   string
	ExternalID string // Jenkins queue/build URL, GitLab pipeline ID, GH run ID, generic ID
	WebURL     string
}

// BuildStatus is a snapshot of a build's current status.
type BuildStatus struct {
	Pipeline         string
	ExternalID       string
	Status           string // this package's Status* closed set
	WebURL           string
	ArtifactURL      string
	ArtifactChecksum string
	StartedAt        *time.Time
	FinishedAt       *time.Time
}

// Artifact is a build artifact entry.
type Artifact struct {
	Name string
	Path string
	URL  string
	Size int64
}

// Provider adapts a single external CI/CD system. Implementations must be safe for concurrent use.
type Provider interface {
	// Kind returns the registered type (jenkins/gitlab-ci/github-actions/generic).
	Kind() string
	// TriggerBuild triggers a build and returns a provider-side reference.
	TriggerBuild(ctx context.Context, req TriggerRequest) (*BuildRef, error)
	// GetBuild fetches build status. If ExternalID is empty, the provider picks
	// a default target (e.g. the latest run) and fills ExternalID in the result.
	GetBuild(ctx context.Context, ref BuildRef) (*BuildStatus, error)
	// ListArtifacts lists artifacts; returns an empty slice if none or unsupported.
	ListArtifacts(ctx context.Context, ref BuildRef) ([]Artifact, error)
}

// Config is the provider construction settings (from a CicdIntegration row; the API layer handles masking).
type Config struct {
	Endpoint string            // base URL (http/https)
	Token    string            // credential (may be empty -- some self-hosted systems allow anonymous reads)
	Extra    map[string]string // provider-specific keys (see implementation docs)
	// HTTP injects a test client; when nil the consumer constructs one (production
	// paths should pass a client guarded by secguard.HTTPClient).
	HTTP *http.Client
	// Now injects a clock (for tests); nil uses time.Now.
	Now func() time.Time
}

// Factory builds a provider from Config; invalid config (missing keys, bad URL) returns an error.
type Factory func(cfg Config) (Provider, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

// ErrUnknownKind is returned by New when the kind is not registered.
var ErrUnknownKind = errors.New("unknown cicd provider kind")

// Register registers a provider factory; registering the same kind twice is a programming error -- panic to fail fast.
func Register(kind string, f Factory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	// panic-ok: init-time registration invariant (same convention as internal/drivers);
	// fail fast on wiring errors during development (CR-FIX-22 exemption list).
	if kind == "" || f == nil {
		panic("cicd: Register requires kind and factory")
	}
	if _, dup := registry[kind]; dup {
		panic("cicd: provider registered twice: " + kind)
	}
	registry[kind] = f
}

// New builds a provider by kind.
func New(kind string, cfg Config) (Provider, error) {
	registryMu.RLock()
	f, ok := registry[kind]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	return f(cfg)
}

// Kinds returns registered kinds in stable ascending order.
func Kinds() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

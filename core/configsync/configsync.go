// Package configsync handles config pull and hot-apply (agent-core K4,
// generalized from sidecar-agent's extension sync puller): poll version, pull, hot apply.
// Callers inject Fetch (HTTP/gRPC/file, with wire decoding) and Apply (hot-apply action);
// this package only handles poll pacing, version skipping and error callbacks. First example:
// extension sync puller migration; capture allowlist/threshold and devops rules reuse the channel.
package configsync

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultInterval is the default poll interval (aligned with extension puller precedent).
const DefaultInterval = 30 * time.Second

// Versioned is the versioned payload of one pull. An empty Version means the
// caller cannot determine a version and Apply runs each time; non-empty equal to the last applied version is skipped.
type Versioned[T any] struct {
	Version string
	Payload T
}

// FetchFunc pulls a versioned payload (wire contract and decoding belong to the caller).
type FetchFunc[T any] func(ctx context.Context) (*Versioned[T], error)

// ApplyFunc applies the payload hot. On error the version cursor does not advance and the next poll retries.
type ApplyFunc[T any] func(ctx context.Context, payload T) error

// Puller is a versioned config poller.
type Puller[T any] struct {
	interval time.Duration
	fetch    FetchFunc[T]
	apply    ApplyFunc[T]
	onError  func(error)          // pull/apply failure callback (alert hook, consumed by herald)
	onApply  func(version string) // hot-apply callback (metrics/logging)

	mu          sync.Mutex
	lastVersion string
	// pullSlot is a capacity-1 pull slot: the whole "pull -> apply -> commit cursor"
	// round is exclusive, shared by the timer loop and manual PullOnce, so late responses cannot overwrite newer config.
	pullSlot chan struct{}
	// seq is monotonic; each PullOnce entry takes a number for its initiation order.
	// appliedSeq records the seq of the last successfully applied round. Together they form a
	// request epoch so a late response from an earlier request cannot overwrite a later applied update.
	seq        atomic.Uint64
	appliedSeq atomic.Uint64
}

// Option is a Puller assembly option.
type Option[T any] func(*Puller[T])

// WithOnError sets the failure callback.
func WithOnError[T any](fn func(error)) Option[T] {
	return func(p *Puller[T]) { p.onError = fn }
}

// WithOnApply sets the hot-apply callback (argument is the applied version).
func WithOnApply[T any](fn func(version string)) Option[T] {
	return func(p *Puller[T]) { p.onApply = fn }
}

// New assembles a poller. interval<=0 uses DefaultInterval; fetch/apply are
// required, missing either makes PullOnce error and Start idle without panicking.
func New[T any](interval time.Duration, fetch FetchFunc[T], apply ApplyFunc[T], opts ...Option[T]) *Puller[T] {
	if interval <= 0 {
		interval = DefaultInterval
	}
	p := &Puller[T]{interval: interval, fetch: fetch, apply: apply, pullSlot: make(chan struct{}, 1)}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// LastVersion returns the last applied version (empty if none applied).
func (p *Puller[T]) LastVersion() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastVersion
}

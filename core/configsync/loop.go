package configsync

import (
	"context"
	"fmt"
	"time"
)

// PullOnce runs one round: fetch -> compare version -> hot apply -> commit
// cursor. Unchanged version returns (false, nil); fetch/apply errors propagate.
//
// Two layers keep config and cursor consistent for concurrent scheduled/manual
// pulls, so a late response cannot overwrite an already-applied update:
//  1. pullSlot (capacity 1) serializes the whole "fetch -> apply -> commit"
//     round, so at most one pull is in flight at any time;
//  2. seq/appliedSeq is a monotonic epoch: a round that sees a later pull
//     already committed skips this apply (late response discarded), no overwrite.
//
// Waiting for the slot holds no mu and no locks, so ctx cancellation can exit
// without deadlock; callbacks (onError/onApply) fire after the slot is released.
func (p *Puller[T]) PullOnce(ctx context.Context) (bool, error) {
	if p == nil || p.fetch == nil || p.apply == nil {
		return false, fmt.Errorf("configsync: puller not initialized (fetch/apply required)")
	}
	if p.pullSlot == nil {
		return false, fmt.Errorf("configsync: puller not initialized (pullSlot missing)")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// the request epoch is allocated before the serialized region: seq is monotonic by initiation order.
	seq := p.seq.Add(1)
	select {
	case p.pullSlot <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	applied, version, err := func() (bool, string, error) {
		defer func() { <-p.pullSlot }()
		return p.pullOnceLocked(ctx, seq)
	}()
	if err != nil {
		p.fail(err)
		return false, err
	}
	if !applied {
		return false, nil
	}
	p.mu.Lock()
	onApply := p.onApply
	p.mu.Unlock()
	if onApply != nil {
		onApply(version)
	}
	return true, nil
}

// pullOnceLocked runs one round under pullSlot: read version -> fetch ->
// apply -> commit cursor. Apply failure keeps the cursor; caller holds the slot.
func (p *Puller[T]) pullOnceLocked(ctx context.Context, seq uint64) (bool, string, error) {
	v, err := p.fetch(ctx)
	if err != nil {
		return false, "", err
	}
	if v == nil {
		return false, "", nil
	}
	// discard late responses: a later pull already committed while this was in flight -> no overwrite.
	if p.appliedSeq.Load() > seq {
		return false, "", nil
	}
	if v.Version != "" && v.Version == p.LastVersion() {
		return false, "", nil
	}
	if err := p.apply(ctx, v.Payload); err != nil {
		return false, "", fmt.Errorf("configsync: apply version %q: %w", v.Version, err)
	}
	p.mu.Lock()
	p.lastVersion = v.Version
	p.mu.Unlock()
	p.appliedSeq.Store(seq)
	return true, v.Version, nil
}

// Start starts the polling loop: one round now, then per interval until ctx is
// cancelled. A failed round only calls onError. It does not start without fetch/apply.
func (p *Puller[T]) Start(ctx context.Context) {
	if p == nil || p.fetch == nil || p.apply == nil {
		return
	}
	go func() {
		_, _ = p.PullOnce(ctx)
		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = p.PullOnce(ctx)
			}
		}
	}()
}

func (p *Puller[T]) fail(err error) {
	p.mu.Lock()
	onError := p.onError
	p.mu.Unlock()
	if onError != nil {
		onError(err)
	}
}

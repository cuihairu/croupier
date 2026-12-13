package svc

import "context"

// RetentionRecomputer is the manual cohort-retention recompute capability
// (DATA-005). The periodic runner lives in the server process; this interface
// lets the analytics API trigger the same pass on demand without the svc
// package importing the analytics layers (which import svc).
//
// It is nil when the analytics warehouse is disabled: a deployment without
// ClickHouse has nothing to recompute from, and the endpoint reports 503
// instead of fabricating an empty success.
type RetentionRecomputer interface {
	// RecomputeRetention runs one recompute pass and reports how many scopes
	// were visited, how many cohort rows were written, and how many scopes
	// failed. A non-nil error means the pass itself could not start or a
	// scope failed; the counts are still meaningful.
	RecomputeRetention(ctx context.Context) (scopes, persisted, failed int, err error)
}

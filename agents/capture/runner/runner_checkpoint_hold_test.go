package runner

// AUD-059: keep replayable progress when alert persistence fails — when
// routing an event-context hit fails (spool write failure / no-spool queue
// full), consume bubbles up and the checkpoint does not advance; after the
// source redelivers, the gate re-evaluates, the hit is regenerated and the
// route retried. Covers the retry replay for both journal / no-journal
// assemblies, plus the boundary where a reconciliation hit (no source event
// to redeliver) keeps counting as a drop.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/agents/capture/gate"
	cdcfilter "github.com/cuihairu/croupier/pkg/cdc/filter"
	cdjournal "github.com/cuihairu/croupier/pkg/cdc/journal"
	"github.com/stretchr/testify/require"
)

// lineageHitFixture assembles a lineage whitelist gate (only the app account
// is allowed on game.items); events from non-whitelisted accounts produce a
// hit at Evaluate time (the event-context hit source).
func lineageHitFixture(t *testing.T) *Runner {
	t.Helper()
	r := New(testConfig(t, true), nil)
	lineageJSON := `{"lineage":{"rules":[{"name":"gw","table":"game.items","allowAccounts":["app"]}]}}`
	require.NoError(t, r.applyGates(context.Background(), []byte(lineageJSON)))
	return r
}

// lineageIntruderEvent builds a write event from an account outside the
// whitelist (triggers a lineage hit).
// OpInsert carries the event body itself, which is enough to enter the
// journal (UPDATE needs before/after row images).
// TsUnixMs must be fixed: the journal dedupes by content hash, so
// redelivering the same logical event requires byte-identical payloads in
// both rounds (when a real source redelivers, the event body comes from the
// binlog and does not change with the replay wall clock).
func lineageIntruderEvent(pos string) connector.ChangeEvent {
	return connector.ChangeEvent{
		SourceID: "s1", SourceType: "mysql", Database: "game", Table: "items",
		Operation: connector.OpInsert, Account: "intruder",
		Position: connector.Position{Kind: "gtid", Value: pos},
		TsUnixMs: 1700000000000,
	}
}

// brokenSpool injects a spool write failure (disk-full semantics).
func brokenSpool(r *Runner) {
	r.hitSpool.writeFile = func(string, []byte) error {
		return errors.New("disk unavailable")
	}
}

func TestConsumeDurable_NoJournalRouteFailureHoldsCheckpoint(t *testing.T) {
	r := lineageHitFixture(t)
	brokenSpool(r)
	stub := &stubSource{events: []connector.ChangeEvent{lineageIntruderEvent("g-1")}}
	r.newConnector = func() connector.SourceConnector { return stub }

	err := r.runSourceOnce(context.Background())
	require.ErrorContains(t, err, "advance checkpoint")
	require.Equal(t, 0, stub.ackCnt, "checkpoint must not advance when hit persistence fails")
	require.EqualValues(t, 1, r.Stats().AlertPersistFailed)
	require.EqualValues(t, 0, r.Stats().AlertDropped)
	require.Equal(t, 1, stub.closeCnt, "source released for reopen")
}

func TestConsumeDurable_JournalAssemblyReplayRetriesHit(t *testing.T) {
	r := lineageHitFixture(t)
	journal, err := cdjournal.Open(filepath.Join(t.TempDir(), "events.jsonl"))
	require.NoError(t, err)
	defer func() { _ = journal.Close() }()
	r.eventJournal = journal
	r.journalFilter = cdcfilter.Filter{Include: []cdcfilter.Selector{{Database: "game", Table: "items"}}}

	stub := &stubSource{events: []connector.ChangeEvent{lineageIntruderEvent("g-1")}}
	r.newConnector = func() connector.SourceConnector { return stub }

	// Round 1: hit persistence fails → checkpoint does not advance (the
	// event is already journaled, Append is idempotent)
	brokenSpool(r)
	err = r.runSourceOnce(context.Background())
	require.ErrorContains(t, err, "advance checkpoint")
	require.Equal(t, 0, stub.ackCnt)
	require.EqualValues(t, 1, journal.LastSequence(), "event journaled before consume failed")

	// Round 2 (reopen and redeliver the same event): spool recovers → the hit
	// is rerouted successfully and the checkpoint advances; the journal's
	// idempotent dedup does not record it twice (after event delivery the
	// stream closes with errStreamEnded, which is reopenable)
	r.hitSpool.writeFile = writeFileAtomic
	stub = &stubSource{events: []connector.ChangeEvent{lineageIntruderEvent("g-1")}}
	r.newConnector = func() connector.SourceConnector { return stub }
	err = r.runSourceOnce(context.Background())
	require.ErrorIs(t, err, errStreamEnded)
	require.Equal(t, 1, stub.ackCnt, "checkpoint advances after hit persistence recovers")
	require.EqualValues(t, 1, journal.LastSequence(), "journal append idempotent on redelivery")
	require.Equal(t, 1, r.spoolCount(), "regenerated hit deduped by spool key")
}

func TestConsumeDurable_NoSpoolQueueFullHoldsCheckpoint(t *testing.T) {
	r := lineageHitFixture(t)
	r.hitSpool = nil // in-memory-only queue semantics
	for i := 0; i < hitQueueSize; i++ {
		r.hitCh <- gate.Hit{Rule: "filler"}
	}
	stub := &stubSource{events: []connector.ChangeEvent{lineageIntruderEvent("g-1")}}
	r.newConnector = func() connector.SourceConnector { return stub }

	err := r.runSourceOnce(context.Background())
	require.ErrorContains(t, err, "advance checkpoint")
	require.Equal(t, 0, stub.ackCnt, "checkpoint must not advance on queue-full drop")
	require.EqualValues(t, 1, r.Stats().AlertPersistFailed)
}

func TestSweepHitsRouteFailureCountsDropNotHold(t *testing.T) {
	// A reconciliation hit has no source event to redeliver: a route failure
	// counts as a drop and does not block the sweep.
	r := lineageHitFixture(t)
	brokenSpool(r)
	r.recordHits([]gate.Hit{r.pendingHit()}, false)
	require.EqualValues(t, 1, r.Stats().AlertDropped)
	require.EqualValues(t, 0, r.Stats().AlertPersistFailed)
}

func TestConsumeHappyPathStillAcks(t *testing.T) {
	// A whitelisted account (no hit) → consumption acknowledges progress as
	// usual (existing semantics do not regress).
	// After event delivery the stream closes with errStreamEnded (reopenable)
	// and the checkpoint has advanced.
	r := lineageHitFixture(t)
	stub := &stubSource{events: []connector.ChangeEvent{{
		SourceID: "s1", SourceType: "mysql", Database: "game", Table: "items",
		Operation: connector.OpInsert, Account: "app",
		Position: connector.Position{Kind: "gtid", Value: "g-ok"},
	}}}
	r.newConnector = func() connector.SourceConnector { return stub }
	err := r.runSourceOnce(context.Background())
	require.ErrorIs(t, err, errStreamEnded)
	require.Equal(t, 1, stub.ackCnt)
}

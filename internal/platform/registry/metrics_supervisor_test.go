// Supervisor event ring tests: piggybacked reporting ingestion, retransmission
// dedup, re-ingesting after an agent restart zeroes seq, incremental pull and
// limit, and Clear cleanup.
package registry

import (
	"testing"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func supReport(events ...*opsv1.SupervisorEvent) *opsv1.MetricsReport {
	return &opsv1.MetricsReport{AgentId: "a1", SupervisorEvents: events}
}

func TestMetricsStoreSupervisorEventsIngest(t *testing.T) {
	s := NewMetricsStore()
	s.Add("a1", supReport(
		&opsv1.SupervisorEvent{Seq: 1, TsUnix: 100, Process: "app", Event: "detect_down"},
		&opsv1.SupervisorEvent{Seq: 2, TsUnix: 110, Process: "app", Event: "auto_restart"},
	))

	evs := s.GetSupervisorEvents("a1", 0, 0)
	require.Len(t, evs, 2)
	assert.Equal(t, "detect_down", evs[0].Event)
	assert.Equal(t, int64(2), s.SupervisorLatestSeq("a1"))

	// Incremental cursor: the subset after sinceSeq.
	evs = s.GetSupervisorEvents("a1", 1, 0)
	require.Len(t, evs, 1)
	assert.Equal(t, "auto_restart", evs[0].Event)

	// limit takes the newest.
	evs = s.GetSupervisorEvents("a1", 0, 1)
	require.Len(t, evs, 1)
	assert.Equal(t, int64(2), evs[0].Seq)

	assert.Empty(t, s.GetSupervisorEvents("ghost", 0, 0))
	assert.Empty(t, s.GetSupervisorEvents("", 0, 0))
	assert.Equal(t, int64(0), s.SupervisorLatestSeq("ghost"))
}

func TestMetricsStoreSupervisorEventsDedupRetransmit(t *testing.T) {
	s := NewMetricsStore()
	report := supReport(
		&opsv1.SupervisorEvent{Seq: 1, TsUnix: 100, Event: "detect_down"},
		&opsv1.SupervisorEvent{Seq: 2, TsUnix: 110, Event: "auto_restart"},
	)
	s.Add("a1", report)
	// The same events retransmitted with the next report: neither seq nor ts is
	// newer → discarded.
	s.Add("a1", report)
	assert.Len(t, s.GetSupervisorEvents("a1", 0, 0), 2)

	// Partially new events: only the new ones are appended.
	s.Add("a1", supReport(
		&opsv1.SupervisorEvent{Seq: 2, TsUnix: 110, Event: "auto_restart"},
		&opsv1.SupervisorEvent{Seq: 3, TsUnix: 120, Event: "manual_stop"},
	))
	evs := s.GetSupervisorEvents("a1", 0, 0)
	require.Len(t, evs, 3)
	assert.Equal(t, "manual_stop", evs[2].Event)
}

func TestMetricsStoreSupervisorEventsSeqResetAfterAgentRestart(t *testing.T) {
	s := NewMetricsStore()
	s.Add("a1", supReport(&opsv1.SupervisorEvent{Seq: 5, TsUnix: 100, Event: "detect_down"}))
	// Agent restart zeroes the cursor: seq rolls back but ts is newer → ingest
	// as a new event.
	s.Add("a1", supReport(&opsv1.SupervisorEvent{Seq: 1, TsUnix: 900, Event: "manual_start"}))
	evs := s.GetSupervisorEvents("a1", 0, 0)
	require.Len(t, evs, 2)
	assert.Equal(t, "manual_start", evs[1].Event)
	assert.Equal(t, int64(1), s.SupervisorLatestSeq("a1"))

	// A retransmission with an older ts is still deduped (seq=2 assumed absent;
	// seq=1 with an older ts → discarded).
	s.Add("a1", supReport(&opsv1.SupervisorEvent{Seq: 1, TsUnix: 100, Event: "manual_start"}))
	assert.Len(t, s.GetSupervisorEvents("a1", 0, 0), 2)
}

func TestMetricsStoreSupervisorEventsRingCapAndClear(t *testing.T) {
	s := NewMetricsStore()
	for i := int64(1); i <= supervisorEventRingSize+5; i++ {
		s.Add("a1", supReport(&opsv1.SupervisorEvent{Seq: i, TsUnix: 100 + i, Event: "auto_restart"}))
	}
	evs := s.GetSupervisorEvents("a1", 0, 0)
	assert.Len(t, evs, supervisorEventRingSize)
	assert.Equal(t, int64(6), evs[0].Seq)

	// Clear also removes supervisor events.
	s.Clear("a1")
	assert.Empty(t, s.GetSupervisorEvents("a1", 0, 0))
	assert.Equal(t, int64(0), s.SupervisorLatestSeq("a1"))
}

func TestMetricsStoreSupervisorEventsNilSkipped(t *testing.T) {
	s := NewMetricsStore()
	s.Add("a1", supReport(nil, &opsv1.SupervisorEvent{Seq: 1, TsUnix: 1, Event: "detect_down"}, nil))
	assert.Len(t, s.GetSupervisorEvents("a1", 0, 0), 1)
}

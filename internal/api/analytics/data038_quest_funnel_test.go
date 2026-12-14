package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// ---------------------------------------------------------------------------
// DATA-038: the quest completion funnel's first reconcilable sample.
//
// One quest lifecycle = quest_start (claim) -> quest_progress -> quest_complete,
// grouped per (user, quest_id) inside an explicit conversion window.
// The sample covers: multi-quest entities, duplicate claims, a completion past
// the conversion window, out-of-order arrival, a missing quest_id, and an
// entirely uninstrumented step — where a 0% conversion or 0% drop-off would be
// a lie (D9: missing is not zero).
// ---------------------------------------------------------------------------

func seedQuestFunnelSample(t *testing.T, bm *model.BehaviorModel) (time.Time, time.Time) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	base := now.Add(-2 * time.Hour)

	evs := []model.BehaviorEvent{
		// q-main-1 / u1: claims twice (deduped chain), progresses, completes.
		createTestEvent("quest_start", "u1", "game1", "prod", base, map[string]any{"quest_id": "q-main-1"}),
		createTestEvent("quest_start", "u1", "game1", "prod", base.Add(time.Minute), map[string]any{"quest_id": "q-main-1"}),
		createTestEvent("quest_progress", "u1", "game1", "prod", base.Add(5*time.Minute), map[string]any{"quest_id": "q-main-1", "pct": 50}),
		createTestEvent("quest_complete", "u1", "game1", "prod", base.Add(10*time.Minute), map[string]any{"quest_id": "q-main-1"}),

		// q-main-1 / u2: skips progress -> only reaches step 0 in an ordered funnel.
		createTestEvent("quest_start", "u2", "game1", "prod", base.Add(2*time.Minute), map[string]any{"quest_id": "q-main-1"}),
		createTestEvent("quest_complete", "u2", "game1", "prod", base.Add(4*time.Minute), map[string]any{"quest_id": "q-main-1"}),

		// q-main-1 / u3: completes 50 minutes after claim — outside a 30m window.
		createTestEvent("quest_start", "u3", "game1", "prod", base.Add(3*time.Minute), map[string]any{"quest_id": "q-main-1"}),
		createTestEvent("quest_progress", "u3", "game1", "prod", base.Add(15*time.Minute), map[string]any{"quest_id": "q-main-1"}),
		createTestEvent("quest_complete", "u3", "game1", "prod", base.Add(53*time.Minute), map[string]any{"quest_id": "q-main-1"}),

		// q-daily-7 / u4: full chain (integer quest id on the wire).
		createTestEvent("quest_start", "u4", "game1", "prod", base.Add(10*time.Minute), map[string]any{"quest_id": "q-daily-7"}),
		createTestEvent("quest_progress", "u4", "game1", "prod", base.Add(20*time.Minute), map[string]any{"quest_id": "q-daily-7"}),
		createTestEvent("quest_complete", "u4", "game1", "prod", base.Add(25*time.Minute), map[string]any{"quest_id": "q-daily-7"}),

		// q-daily-7 / u5: claims only.
		createTestEvent("quest_start", "u5", "game1", "prod", base.Add(30*time.Minute), map[string]any{"quest_id": "q-daily-7"}),

		// Missing quest_id: excluded from per-quest chains and disclosed.
		createTestEvent("quest_complete", "u6", "game1", "prod", base.Add(35*time.Minute), nil),

		// Out-of-order DB arrival: u7's progress row is inserted before its
		// claim row, but its timestamp is later.
		createTestEvent("quest_progress", "u7", "game1", "prod", base.Add(20*time.Minute), map[string]any{"quest_id": 9001}),
		createTestEvent("quest_start", "u7", "game1", "prod", base.Add(18*time.Minute), map[string]any{"quest_id": 9001}),
		createTestEvent("quest_complete", "u7", "game1", "prod", base.Add(28*time.Minute), map[string]any{"quest_id": 9001}),
	}

	// 120 newer filler events push the whole funnel onto older pages
	// (DATA-024 full-window scan must still see every step).
	for i := 0; i < 120; i++ {
		evs = append(evs, createTestEvent("heartbeat", "filler", "game1", "prod", now.Add(-time.Duration(i)*time.Second), nil))
	}
	seedBehaviorWindow(t, bm, "game1", evs)
	return now.Add(-24 * time.Hour), now
}

func TestDATA038_QuestFunnelSampleReconciles(t *testing.T) {

	db := setupBehaviorTestDB(t)
	svcCtx := setupBehaviorServiceContext(t, db)
	start, end := seedQuestFunnelSample(t, svcCtx.BehaviorModel)

	resp, err := behaviorFunnel(context.Background(), svcCtx, &BehaviorFunnelRequest{
		GameId:        "game1",
		Env:           "prod",
		StartDate:     start.Format(time.RFC3339),
		EndDate:       end.Format(time.RFC3339),
		Preset:        "quest",
		WindowMinutes: 30,
	})
	require.NoError(t, err)

	// Preset expands to the three lifecycle steps and the quest_id entity key.
	require.Len(t, resp.Steps, 3)
	assert.Equal(t, "quest_id", resp.EntityProp)
	assert.EqualValues(t, 30, resp.WindowMinutes)
	assert.Empty(t, resp.MissingSteps, "all three lifecycle events occurred in the sample")
	assert.Equal(t, 1, resp.UnattributedEvents, "the completion without quest_id is disclosed, not merged")

	// Step users across all quests:
	// - q-main-1: u1, u2, u3 claimed; u1 progressed (u3's 15m progress is also
	//   inside the 30m window); only u1 completed inside 30m.
	// - q-daily-7: u4, u5 claimed; u4 progressed and completed.
	// - 9001: u7 claimed and progressed; its completion is 10m after claim.
	assert.Equal(t, 6, resp.Steps[0].Users, "5 unique claimants (u1 counted once despite two claims)")
	assert.Equal(t, 4, resp.Steps[1].Users)
	assert.Equal(t, 3, resp.Steps[2].Users)
	assert.Equal(t, "ok", resp.Steps[0].State)
	assert.Equal(t, "ok", resp.Steps[2].State)
	require.NotNil(t, resp.Steps[2].ConversionRate)
	assert.InDelta(t, 75.0, *resp.Steps[2].ConversionRate, 0.01, "3 of the 4 progressors completed inside 30m")
	require.NotNil(t, resp.Steps[2].DropOffRate)
	assert.InDelta(t, 25.0, *resp.Steps[2].DropOffRate, 0.01)

	// Without a conversion window, u3's 53m completion also counts.
	openResp, err := behaviorFunnel(context.Background(), svcCtx, &BehaviorFunnelRequest{
		GameId: "game1", Env: "prod",
		StartDate: start.Format(time.RFC3339), EndDate: end.Format(time.RFC3339),
		Preset: "quest",
	})
	require.NoError(t, err)
	assert.Equal(t, 4, openResp.Steps[2].Users, "u3 completes when no conversion window caps the chain")

	// Per-entity reconciliation: each quest stands on its own numbers.
	require.Len(t, resp.Entities, 3)
	assert.Equal(t, "9001", resp.Entities[0].Entity)
	assert.Equal(t, 1, resp.Entities[0].StartedUsers)
	assert.Equal(t, 1, resp.Entities[0].CompletedUsers)
	assert.Equal(t, "q-daily-7", resp.Entities[1].Entity)
	assert.Equal(t, 2, resp.Entities[1].StartedUsers)
	assert.Equal(t, 1, resp.Entities[1].CompletedUsers)
	assert.Equal(t, "q-main-1", resp.Entities[2].Entity)
	assert.Equal(t, 3, resp.Entities[2].StartedUsers)
	assert.Equal(t, 1, resp.Entities[2].CompletedUsers)
	require.NotNil(t, resp.Entities[2].OverallConversion)
	assert.InDelta(t, 33.33, *resp.Entities[2].OverallConversion, 0.01)
}

func TestDATA038_QuestFunnelReportsMissingProgressEvents(t *testing.T) {

	db := setupBehaviorTestDB(t)
	svcCtx := setupBehaviorServiceContext(t, db)
	now := time.Now().UTC().Truncate(time.Second)
	base := now.Add(-time.Hour)

	// The game emits quest_start and quest_complete but never quest_progress.
	evs := []model.BehaviorEvent{
		createTestEvent("quest_start", "u1", "game1", "prod", base, map[string]any{"quest_id": "q1"}),
		createTestEvent("quest_complete", "u1", "game1", "prod", base.Add(5*time.Minute), map[string]any{"quest_id": "q1"}),
		createTestEvent("quest_start", "u2", "game1", "prod", base, map[string]any{"quest_id": "q1"}),
	}
	seedBehaviorWindow(t, svcCtx.BehaviorModel, "game1", evs)

	resp, err := behaviorFunnel(context.Background(), svcCtx, &BehaviorFunnelRequest{
		GameId: "game1", Env: "prod", Preset: "quest",
		StartDate: now.Add(-2 * time.Hour).Format(time.RFC3339),
		EndDate:   now.Format(time.RFC3339),
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"quest_progress"}, resp.MissingSteps)
	assert.Equal(t, 2, resp.Steps[0].Users)
	assert.Equal(t, "ok", resp.Steps[0].State)

	// The uninstrumented middle step is `missing`, NOT 0 users / 0% conversion.
	mid := resp.Steps[1]
	assert.Equal(t, "missing", mid.State)
	assert.EqualValues(t, 0, mid.ObservedEvents)
	assert.Nil(t, mid.ConversionRate, "a missing event must not read as 0% conversion")
	assert.Nil(t, mid.DropOffRate)

	// The ordered chain cannot skip the missing step, so completions are 0 —
	// and the next step's conversion is `unavailable` (denominator unknown),
	// never a fabricated 0% drop-off.
	last := resp.Steps[2]
	assert.Equal(t, 0, last.Users)
	assert.Equal(t, "unavailable", last.State)
	assert.Nil(t, last.ConversionRate)
	assert.Nil(t, last.DropOffRate)
	assert.Empty(t, resp.Entities[0].OverallConversion)
}

func TestDATA038_FunnelZeroUpstreamIsNotZeroPercentDropOff(t *testing.T) {

	db := setupBehaviorTestDB(t)
	svcCtx := setupBehaviorServiceContext(t, db)
	now := time.Now().UTC().Truncate(time.Second)
	base := now.Add(-time.Hour)

	// Step 1 (checkout) has events from a user who never viewed/payed, so
	// step 1's ordered count is 0 while its observed event count is > 0.
	evs := []model.BehaviorEvent{
		createTestEvent("login", "u1", "game1", "prod", base, nil),
		createTestEvent("checkout", "stranger", "game1", "prod", base, nil),
	}
	seedBehaviorWindow(t, svcCtx.BehaviorModel, "game1", evs)

	resp, err := behaviorFunnel(context.Background(), svcCtx, &BehaviorFunnelRequest{
		GameId: "game1", Env: "prod", Steps: []string{"login", "checkout", "purchase"},
		StartDate: now.Add(-2 * time.Hour).Format(time.RFC3339),
		EndDate:   now.Format(time.RFC3339),
	})
	require.NoError(t, err)

	assert.Equal(t, 0, resp.Steps[1].Users)
	assert.Equal(t, 1, resp.Steps[1].ObservedEvents)
	require.NotNil(t, resp.Steps[1].ConversionRate)
	assert.Zero(t, *resp.Steps[1].ConversionRate)
	require.NotNil(t, resp.Steps[1].DropOffRate)
	assert.InDelta(t, 100.0, *resp.Steps[1].DropOffRate, 0.01, "everyone dropped between login and checkout")

	// With 0 upstream users, the legacy code emitted 0% drop-off (implying
	// nobody left!). It must now be null + no_data.
	last := resp.Steps[2]
	assert.Equal(t, 0, last.ObservedEvents)
	assert.Equal(t, "missing", last.State)
	assert.Nil(t, last.ConversionRate)
	assert.Nil(t, last.DropOffRate)
}

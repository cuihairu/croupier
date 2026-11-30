package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Invalid range endpoints (non-numeric / missing) -> parsePart's "invalid range" branch.
func TestParseCronInvalidRangeEndpoints(t *testing.T) {
	for _, expr := range []string{
		"x-5 * * * *", // lower bound non-numeric
		"5-x * * * *", // upper bound non-numeric
		"1- * * * *",  // upper bound missing
		"-5 * * * *",  // lower bound missing
	} {
		_, err := ParseCron(expr)
		require.Error(t, err, expr)
		assert.Contains(t, err.Error(), "非法区间", expr)
	}
}

// When MaxFailedRuns <= 0 it falls back to default 5: failure count 4 should still dispatch, not enter dead_letter.
func TestManager_TriggerDefaultsMaxFailedRuns(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	// Last run failed (failures 3+1=4), MaxFailedRuns=0 -> default limit 5, 4 < 5 keeps dispatching.
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-failed", 3, 0, Slot(now))}
	d := &fakeDispatcher{}
	NewManager(store, d).tick(now)

	require.Len(t, d.calls, 1)
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	assert.Equal(t, 4, updates[len(updates)-1]["consecutive_failures"])
}

// A schedule carrying Metadata: on trigger it is unpacked into the dispatch request with scope fields added.
func TestManager_TriggerUnpacksMetadata(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	schedule := dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))
	schedule.Metadata = model.JSON([]byte(`{"customKey":"customValue"}`))
	store.schedules = []model.TaskSchedule{schedule}

	var captured *sdkv1.InvokeRequest
	d := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		captured = req
		return &sdkv1.StartTaskResponse{TaskId: "run-ok"}, nil
	})
	NewManager(store, d).tick(now)

	require.NotNil(t, captured)
	assert.Equal(t, "customValue", captured.Metadata["customKey"])
	assert.Equal(t, "demo", captured.Metadata["gameId"])
	assert.Equal(t, "prod", captured.Metadata["env"])
	assert.Equal(t, "1", captured.Metadata["scheduleId"])
}

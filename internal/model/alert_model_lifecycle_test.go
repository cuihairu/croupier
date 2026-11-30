package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UpdateLifecycle persists a lifecycle transition in one shot: status + message + details are updated
// in a single statement (consumer of probe window open/close transitions, internal/server/probe_lifecycle.go).
func TestAlertModelUpdateLifecycle(t *testing.T) {
	ctx := context.Background()
	db := setupAllModelsDB(t)
	m := NewAlertModel(db)

	require.NoError(t, m.Create(ctx, &Alert{
		AlertID: "probe:agent-1:redis", Type: "probe", Level: "warning",
		Message: "探针目标 redis 探测不可用（readiness）", Source: "probe",
		Status: "firing", Details: map[string]interface{}{"windowKind": "unavailable"},
		GameID: "demo", Env: "prod",
	}))

	// Open window -> closed window: status/message/details refresh together, no new row.
	newDetails := map[string]interface{}{
		"windowKind": "recovered", "durationMs": 12000,
		"recentFailures": []map[string]interface{}{{"err": "timeout"}},
	}
	require.NoError(t, m.UpdateLifecycle(ctx, "probe:agent-1:redis", "resolved", "探针目标 redis 恢复可用（故障持续 12000ms）", newDetails))

	row, err := m.FindByAlertID(ctx, "probe:agent-1:redis")
	require.NoError(t, err)
	assert.Equal(t, "resolved", row.Status)
	assert.Equal(t, "探针目标 redis 恢复可用（故障持续 12000ms）", row.Message)
	assert.Equal(t, "recovered", row.Details["windowKind"])

	failures, ok := row.Details["recentFailures"].([]interface{})
	require.True(t, ok, "recentFailures round-trips as array, got %T", row.Details["recentFailures"])
	first, ok := failures[0].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "timeout", first["err"])

	// Reject an empty idempotency key.
	require.Error(t, m.UpdateLifecycle(ctx, " ", "resolved", "x", nil))
}

// Wrapping details in datatypes.JSONMap is a hard requirement for serialization: a raw map update is not accepted by the driver
// (sqlite reports unsupported type map). Regression anchor: if anyone switches back to a raw map, this test fails.
func TestAlertModelUpdateLifecycleJSONRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := setupAllModelsDB(t)
	m := NewAlertModel(db)

	require.NoError(t, m.Create(ctx, &Alert{
		AlertID: "probe:agent-1:db", Type: "probe", Level: "warning",
		Message: "m1", Source: "probe", Status: "firing",
	}))
	require.NoError(t, m.UpdateLifecycle(ctx, "probe:agent-1:db", "resolved", "m2",
		map[string]interface{}{"latencyBuckets": []int64{1, 2, 3}}))
	row, err := m.FindByAlertID(ctx, "probe:agent-1:db")
	require.NoError(t, err)
	assert.Equal(t, "resolved", row.Status)
	assert.Equal(t, "m2", row.Message)
	assert.NotNil(t, row.Details["latencyBuckets"])
}

package analytics

import (
	"context"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// groupCounter feeds hand-set group progress readings: miniredis's lag is not
// faithful to real Redis, so DATA-047 asserts through this fake.
type groupCounter struct {
	retained  int64
	groups    []redis.XInfoGroup
	groupsErr error
}

func (c *groupCounter) XLen(context.Context, string) *redis.IntCmd {
	return redis.NewIntResult(c.retained, nil)
}

func (c *groupCounter) XInfoGroups(_ context.Context, stream string) *redis.XInfoGroupsCmd {
	cmd := redis.NewXInfoGroupsCmd(context.Background(), stream)
	if c.groupsErr != nil {
		cmd.SetErr(c.groupsErr)
		return cmd
	}
	cmd.SetVal(c.groups)
	return cmd
}

func createdAlert(t *testing.T, sink *fakeAlertSinkV9, alertID string) *model.Alert {
	t.Helper()
	for _, a := range sink.created {
		if a.AlertID == alertID {
			return a
		}
	}
	return nil
}

func newBacklogMonitor(t *testing.T, dead DeadLetterCounter, limit int64) (*PipelineMonitor, *fakeAlertSinkV9) {
	t.Helper()
	sink := &fakeAlertSinkV9{}
	m := NewPipelineMonitor(sink, dead)
	m.cfg.WorkerGroup = "analytics-worker"
	m.cfg.MQBacklogLimit = limit
	return m, sink
}

// Acceptance: after the whole stream is consumed and ACKed, no backlog is reported even when the physical length (XLEN) is large.
func TestMonitorBacklogNotFiredAfterFullConsume(t *testing.T) {
	m, sink := newBacklogMonitor(t, &groupCounter{
		retained: 10000,
		groups:   []redis.XInfoGroup{{Name: "analytics-worker", Pending: 0, Lag: 0}},
	}, 10)
	m.checkMQBacklog(context.Background())
	assert.Nil(t, createdAlert(t, sink, "pipe:mq_backlog:events"), "fully consumed stream must not be reported as backlog")
}

func TestMonitorBacklogFiresOnProgressWithSplit(t *testing.T) {
	m, sink := newBacklogMonitor(t, &groupCounter{
		retained: 10000,
		groups:   []redis.XInfoGroup{{Name: "analytics-worker", Pending: 4, Lag: 8}},
	}, 10)
	m.checkMQBacklog(context.Background())
	alert := createdAlert(t, sink, "pipe:mq_backlog:events")
	require.NotNil(t, alert)
	assert.Equal(t, PipelineAlertStatusFiring, alert.Status)
	// Split disclosure: 8 undelivered + 4 delivered-but-unacked (the retained 10000 is not the backlog count)
	assert.Equal(t, int64(8), *alert.Details["undelivered"].(*int64))
	assert.Equal(t, int64(4), *alert.Details["pendingAck"].(*int64))
	assert.Equal(t, int64(10000), alert.Details["retained"])
}

// lag unknown (Redis < 7) but pending over threshold → pending alone is evidence of a stall, so it still fires;
// undelivered in details is null (unknown), not 0.
func TestMonitorBacklogUnknownLagPendingEvidence(t *testing.T) {
	m, sink := newBacklogMonitor(t, &groupCounter{
		retained: 10000,
		groups:   []redis.XInfoGroup{{Name: "analytics-worker", Pending: 12, Lag: -1}},
	}, 10)
	m.checkMQBacklog(context.Background())
	alert := createdAlert(t, sink, "pipe:mq_backlog:events")
	require.NotNil(t, alert)
	assert.Equal(t, PipelineAlertStatusFiring, alert.Status)
	assert.Nil(t, alert.Details["undelivered"])
	assert.Equal(t, int64(12), *alert.Details["pendingAck"].(*int64))
}

// lag unknown and pending below threshold → no verdict: neither fire nor resolve the existing alert
// (DATA-022: an unknown round is not positive recovery evidence).
func TestMonitorBacklogUnknownRoundKeepsFiring(t *testing.T) {
	sink := &fakeAlertSinkV9{}
	m := NewPipelineMonitor(sink, &groupCounter{
		retained: 10000,
		groups:   []redis.XInfoGroup{{Name: "analytics-worker", Pending: 0, Lag: -1}},
	})
	m.cfg.WorkerGroup = "analytics-worker"
	m.cfg.MQBacklogLimit = 10
	sink.existing = &model.Alert{ID: 1, AlertID: "pipe:mq_backlog:events", Status: PipelineAlertStatusFiring}

	m.checkMQBacklog(context.Background())
	assert.Empty(t, sink.created)
	assert.Empty(t, sink.updated, "unknown round must neither fire nor resolve")
}

// Group info read failure → unknown round: no firing, no resolving.
func TestMonitorBacklogGroupErrorIsUnknown(t *testing.T) {
	sink := &fakeAlertSinkV9{}
	m := NewPipelineMonitor(sink, &groupCounter{retained: 10000, groupsErr: errors.New("x")})
	m.cfg.WorkerGroup = "analytics-worker"
	m.cfg.MQBacklogLimit = 10
	sink.existing = &model.Alert{ID: 2, AlertID: "pipe:mq_backlog:events", Status: PipelineAlertStatusFiring}

	m.checkMQBacklog(context.Background())
	assert.Empty(t, sink.created)
	assert.Empty(t, sink.updated)
}

// No consumer group → the group has not been created yet (DATA-023 creates groups from 0), so all retained entries count as undelivered.
func TestMonitorBacklogMissingGroupCountsAllRetained(t *testing.T) {
	m, sink := newBacklogMonitor(t, &groupCounter{retained: 50}, 10)
	m.checkMQBacklog(context.Background())
	alert := createdAlert(t, sink, "pipe:mq_backlog:events")
	require.NotNil(t, alert)
	assert.Equal(t, PipelineAlertStatusFiring, alert.Status)
	assert.Equal(t, int64(50), *alert.Details["undelivered"].(*int64))
	assert.Equal(t, int64(0), *alert.Details["pendingAck"].(*int64))
}

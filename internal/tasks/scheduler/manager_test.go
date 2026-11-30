package scheduler

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// fakeStore is an in-memory ScheduleStore stand-in (with a lock: ARCH-023 concurrent claim tests need
// multiple goroutines calling CreateRunLog at once).
type fakeStore struct {
	mu        sync.Mutex
	schedules []model.TaskSchedule
	runLogs   map[string]model.TaskScheduleRunLog // key: scheduleID|slot
	updates   map[uint][]map[string]interface{}
	nextID    uint // gorm auto-increment primary key stand-in (cursor pagination relies on id)
	// runLookups records the arguments LastRunStatus received (AUD-087: assert re-check routes by
	// the schedule's (gameID, env)).
	runLookups []runLookup
	// failRunLookup, when non-nil, is the error LastRunStatus returns (injection point for the AUD-087
	// query-failure branch).
	failRunLookup error
}

// runLookup holds the routing arguments of one terminal re-check.
type runLookup struct {
	gameID    string
	env       string
	taskRunID string
}

func newFakeStore(schedules ...model.TaskSchedule) *fakeStore {
	return &fakeStore{runLogs: map[string]model.TaskScheduleRunLog{}, updates: map[uint][]map[string]interface{}{}}
}

func (f *fakeStore) ListDue(ctx context.Context, now time.Time, limit int) ([]model.TaskSchedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.TaskSchedule
	for i := range f.schedules {
		s := &f.schedules[i]
		if s.Status != model.ScheduleStatusActive || s.NextTriggeredAt == nil || s.NextTriggeredAt.After(now) {
			continue
		}
		out = append(out, *s)
	}
	return out, nil
}

func (f *fakeStore) UpdateSchedule(ctx context.Context, id uint, updates map[string]interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates[id] = append(f.updates[id], updates)
	for i := range f.schedules {
		if f.schedules[i].ID == id {
			if v, ok := updates["status"].(string); ok {
				f.schedules[i].Status = v
			}
			if v, ok := updates["consecutive_failures"].(int); ok {
				f.schedules[i].ConsecutiveFailures = v
			}
		}
	}
	return nil
}

func (f *fakeStore) HasRunLog(ctx context.Context, scheduleID uint, slot time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.runLogs[fmt.Sprintf("%d|%s", scheduleID, slot.Format(time.RFC3339))]
	return ok, nil
}

func (f *fakeStore) CreateRunLog(ctx context.Context, log *model.TaskScheduleRunLog) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := fmt.Sprintf("%d|%s", log.ScheduleID, log.Slot.Format(time.RFC3339))
	if _, ok := f.runLogs[key]; ok {
		return false, nil
	}
	// gorm fills CreatedAt on Create; lease checks read it, so the stand-in must match.
	if log.CreatedAt.IsZero() {
		log.CreatedAt = time.Now()
	}
	if log.ID == 0 {
		f.nextID++
		log.ID = f.nextID
	}
	f.runLogs[key] = *log
	return true, nil
}

func (f *fakeStore) GetRunLog(ctx context.Context, scheduleID uint, slot time.Time) (*model.TaskScheduleRunLog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.runLogs[fmt.Sprintf("%d|%s", scheduleID, slot.Format(time.RFC3339))]; ok {
		return &l, nil
	}
	return nil, nil
}

func (f *fakeStore) UpdateRunLog(ctx context.Context, scheduleID uint, slot time.Time, taskRunID, status, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := fmt.Sprintf("%d|%s", scheduleID, slot.Format(time.RFC3339))
	if l, ok := f.runLogs[key]; ok {
		l.TaskRunID = taskRunID
		l.Status = status
		l.Message = message
		f.runLogs[key] = l
	}
	return nil
}

// seedRunLog writes a run-log straight into the stand-in (simulating a claimed row left by a crash)
// and assigns a primary key id (gorm auto-increment stand-in) - cursor pagination relies on id, so direct inserts need one.
func (f *fakeStore) seedRunLog(l model.TaskScheduleRunLog) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l.ID == 0 {
		f.nextID++
		l.ID = f.nextID
	}
	f.runLogs[fmt.Sprintf("%d|%s", l.ScheduleID, l.Slot.Format(time.RFC3339))] = l
}

func (f *fakeStore) ListStaleClaimsAfter(ctx context.Context, before time.Time, cursor uint, limit int) ([]model.TaskScheduleRunLog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.TaskScheduleRunLog
	for _, l := range f.runLogs {
		if l.Status == model.RunLogClaimed && l.CreatedAt.Before(before) &&
			l.ID > cursor {
			out = append(out, l)
		}
	}
	// Matches SQL: ascending id (cursor pagination relies on it).
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeStore) LastRunStatus(ctx context.Context, gameID, env, taskRunID string) (string, error) {
	f.mu.Lock()
	f.runLookups = append(f.runLookups, runLookup{gameID: gameID, env: env, taskRunID: taskRunID})
	fail := f.failRunLookup
	f.mu.Unlock()
	if fail != nil {
		return "", fail
	}
	if taskRunID == "" {
		return "", nil
	}
	if taskRunID == "run-failed" {
		return "failed", nil
	}
	if taskRunID == "run-ok" {
		return "succeeded", nil
	}
	return "", nil
}

// fakeDispatcher records dispatch requests.
type fakeDispatcher struct {
	calls []string
	err   error
}

func (f *fakeDispatcher) StartTask(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
	f.calls = append(f.calls, req.FunctionId)
	if f.err != nil {
		return nil, f.err
	}
	return &sdkv1.StartTaskResponse{TaskId: "run-ok"}, nil
}

func dueSchedule(id uint, cron string, lastRunID string, failures, maxFailed int, now time.Time) model.TaskSchedule {
	return model.TaskSchedule{
		Model:               gormModelID(id),
		CronExpr:            cron,
		GameID:              "demo",
		Env:                 "prod",
		FunctionID:          "player.cleanup",
		Status:              model.ScheduleStatusActive,
		MaxFailedRuns:       maxFailed,
		ConsecutiveFailures: failures,
		LastRunID:           lastRunID,
		NextTriggeredAt:     &now,
	}
}

func TestManager_TriggerHappyPath(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-ok", 0, 5, Slot(now))}
	d := &fakeDispatcher{}
	m := NewManager(store, d)

	m.tick(now)

	require.Len(t, d.calls, 1)
	// Next trigger time advances to tomorrow 10:30.
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	last := updates[len(updates)-1]
	next, ok := last["next_triggered_at"].(time.Time)
	require.True(t, ok)
	assert.Equal(t, now.Add(24*time.Hour), next)
	// Success resets the failure count.
	assert.Equal(t, 0, last["consecutive_failures"])
	// The trigger record has been written.
	logged, _ := store.HasRunLog(context.Background(), 1, Slot(now))
	assert.True(t, logged)
}

func TestManager_IdempotentSlot(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "* * * * *", "", 0, 5, Slot(now))}
	d := &fakeDispatcher{}
	m := NewManager(store, d)

	_, _ = store.CreateRunLog(context.Background(), &model.TaskScheduleRunLog{ScheduleID: 1, Slot: Slot(now)})
	m.tick(now)
	// Slot already recorded: no dispatch, only advance the time.
	assert.Empty(t, d.calls)
}

func TestManager_FailureCountingAndDeadLetter(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)

	t.Run("failure increments", func(t *testing.T) {
		store := newFakeStore()
		// Last run failed (LastRunID=run-failed), 1 failure so far, limit 3.
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-failed", 1, 3, Slot(now))}
		d := &fakeDispatcher{}
		NewManager(store, d).tick(now)
		updates := store.updates[1]
		require.NotEmpty(t, updates)
		assert.Equal(t, 2, updates[len(updates)-1]["consecutive_failures"])
		assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)
	})

	t.Run("reaches limit enters dead_letter", func(t *testing.T) {
		store := newFakeStore()
		store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "run-failed", 2, 3, Slot(now))}
		d := &fakeDispatcher{}
		NewManager(store, d).tick(now)
		// Limit reached: stop dispatch, dead_letter directly.
		assert.Empty(t, d.calls)
		assert.Equal(t, model.ScheduleStatusDeadLetter, store.schedules[0].Status)
	})
}

func TestManager_InvalidCronDeadLetters(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "not-a-cron", "", 0, 5, Slot(now))}
	d := &fakeDispatcher{}
	NewManager(store, d).tick(now)
	assert.Empty(t, d.calls)
	assert.Equal(t, model.ScheduleStatusDeadLetter, store.schedules[0].Status)
}

func TestManager_DispatchErrorStillAdvances(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	d := &fakeDispatcher{err: fmt.Errorf("agent unreachable")}
	NewManager(store, d).tick(now)

	require.Len(t, d.calls, 1)
	// A dispatch failure also advances the next time (retry next cycle, don't block the scheduling loop).
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	_, has := updates[len(updates)-1]["next_triggered_at"]
	assert.True(t, has)
	// The run log is marked failed.
	for _, l := range store.runLogs {
		assert.Equal(t, "failed", l.Status)
	}
}

func TestManager_MetadataCarriesScope(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueSchedule(1, "30 10 * * *", "", 0, 5, Slot(now))}
	var captured *sdkv1.InvokeRequest
	d2 := dispatcherFunc(func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
		captured = req
		return &sdkv1.StartTaskResponse{TaskId: "x"}, nil
	})
	NewManager(store, d2).tick(now)

	require.NotNil(t, captured)
	assert.Equal(t, "player.cleanup", captured.FunctionId)
	assert.Equal(t, "demo", captured.Metadata["gameId"])
	assert.Equal(t, "prod", captured.Metadata["env"])
	assert.Equal(t, "1", captured.Metadata["scheduleId"])
}

// gormModelID builds a gorm.Model with an ID (test convenience).
func gormModelID(id uint) gorm.Model { return gorm.Model{ID: id} }

// dispatcherFunc adapts a function to the dispatcher signature.
type dispatcherFunc func(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error)

func (f dispatcherFunc) StartTask(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
	return f(ctx, req)
}

// localRunnerStub records server-local calls (Kind=incident_report routing test).
type localRunnerStub struct {
	calls []uint // schedule IDs
	err   error
}

func (l *localRunnerStub) Run(_ context.Context, s *model.TaskSchedule) error {
	l.calls = append(l.calls, s.ID)
	return l.err
}

func localSchedule(id uint, now time.Time) model.TaskSchedule {
	s := dueSchedule(id, "30 10 * * *", "", 0, 5, Slot(now))
	s.Kind = model.ScheduleKindIncidentReport
	s.FunctionID = model.FunctionIDIncidentReport
	return s
}

func TestManager_LocalRunnerRoutesByKind(t *testing.T) {
	now := time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{localSchedule(1, Slot(now))}
	d := &fakeDispatcher{}
	lr := &localRunnerStub{}
	m := NewManager(store, d)
	m.SetLocalRunner(lr)

	m.tick(now)

	// Kind=incident_report: executed locally, bypassing the Dispatcher chain.
	require.Len(t, lr.calls, 1)
	assert.Equal(t, uint(1), lr.calls[0])
	assert.Empty(t, d.calls)
	// run-log dispatched (no TaskRunID), failure reset and next time advanced.
	logged, _ := store.HasRunLog(context.Background(), 1, Slot(now))
	assert.True(t, logged)
	for _, l := range store.runLogs {
		assert.Equal(t, "dispatched", l.Status)
		assert.Empty(t, l.TaskRunID)
	}
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	last := updates[len(updates)-1]
	assert.Equal(t, 0, last["consecutive_failures"])
	_, has := last["next_triggered_at"]
	assert.True(t, has)
}

func TestManager_LocalRunnerFailureCounts(t *testing.T) {
	now := time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{localSchedule(1, Slot(now))}
	lr := &localRunnerStub{err: fmt.Errorf("aggregate failed")}
	m := NewManager(store, &fakeDispatcher{})
	m.SetLocalRunner(lr)

	m.tick(now)

	// Failure: run-log failed + consecutive_failures +1, no dead_letter (limit 5).
	for _, l := range store.runLogs {
		assert.Equal(t, "failed", l.Status)
		assert.Contains(t, l.Message, "aggregate failed")
	}
	last := store.updates[1][len(store.updates[1])-1]
	assert.Equal(t, 1, last["consecutive_failures"])
	assert.Equal(t, model.ScheduleStatusActive, store.schedules[0].Status)
}

func TestManager_LocalKindFallsBackToDispatchWithoutRunner(t *testing.T) {
	now := time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{localSchedule(1, Slot(now))}
	d := &fakeDispatcher{}
	NewManager(store, d).tick(now)

	// No LocalRunner injected: falls back to the existing dispatch chain (the schedule still triggers).
	require.Len(t, d.calls, 1)
	assert.Equal(t, model.FunctionIDIncidentReport, d.calls[0])
}

func TestManager_SetLocalRunnerNilClears(t *testing.T) {
	now := time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{localSchedule(1, Slot(now))}
	d := &fakeDispatcher{}
	m := NewManager(store, d)
	m.SetLocalRunner(&localRunnerStub{})
	m.SetLocalRunner(nil)

	m.tick(now)
	assert.Empty(t, (&localRunnerStub{}).calls)
	assert.Len(t, d.calls, 1)
}

package provision

// AUD-027 regression: on CAS contention failure (another call changed state between Get and CAS),
// the failure branch must not dereference a nil current row (the real DB adapter used to drop it
// and return nil here); reading current.State directly in ResumeAsync/Destroy/DestroyResume would
// nil-pointer panic. Fix: the adapter faithfully reads back the current row (see the CAS contract
// cases in internal/svc provision_wiring_test) + callers format safely via casConflict (no state when nil).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// casLostNilStore mimics the real DB adapter's old defect shape on CAS contention failure: Get still
// reads the pre-CAS state snapshot (the caller's precheck passes), but CompareAndSwapState fails with
// a nil current row (the old provisionDBStore dropped it). This reproduces the "another call claimed
// first" race window — the caller's failure branch reading current.State directly panics (AUD-027).
type casLostNilStore struct {
	*fakeStore
}

func (s *casLostNilStore) CompareAndSwapState(context.Context, string, string, string) (bool, *Run, error) {
	return false, nil, nil
}

// TestResumeAsync_CASConflictNilCurrent_NoPanic covers beginResume (ResumeAsync)'s
// CAS failure branch: with current nil it returns a stable conflict error (ErrRunNotPending),
// without a state segment, and does not panic.
func TestResumeAsync_CASConflictNilCurrent_NoPanic(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-nil"`}}
	reg := &fakeRegistry{ids: []string{`"i-nil"`}}
	app := &fakeApproval{approved: true}
	st := &casLostNilStore{fakeStore: newFakeStore()}
	o := newOrchestrator(t, runner, reg, app, st)

	req := baseRequest()
	req.Policy = PolicyTicket
	run, err := o.Submit(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, StatePending, run.State)

	// Another call changed state between Get and CAS: CAS fails and the current row is nil.
	_, err = o.ResumeAsync(context.Background(), run.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRunNotPending)
	assert.Contains(t, err.Error(), "run not pending")
	assert.NotContains(t, err.Error(), "(state=") // current nil: stable conflict without state
	assert.Equal(t, 0, runner.applied)            // state gate: apply not executed
}

// TestDestroy_CASConflictNilCurrent_NoPanic covers Destroy's CAS failure branch:
// with current nil it returns a stable conflict error (ErrRunNotDestroyable), no panic.
func TestDestroy_CASConflictNilCurrent_NoPanic(t *testing.T) {
	runner := &fakeRunner{}
	st := &casLostNilStore{fakeStore: newFakeStore()}
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	require.Equal(t, StateAdopted, run.State)

	err = o.Destroy(context.Background(), run.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRunNotDestroyable)
	assert.Contains(t, err.Error(), "run not destroyable")
	assert.NotContains(t, err.Error(), "(state=")
	assert.Equal(t, 0, runner.destroy) // state gate: terraform destroy not executed
}

// TestDestroyResume_CASConflictNilCurrent_NoPanic covers DestroyResume's CAS failure
// branch: with current nil it returns a stable conflict error (ErrRunNotDestroyPending), no panic.
func TestDestroyResume_CASConflictNilCurrent_NoPanic(t *testing.T) {
	runner := &fakeRunner{}
	app := &fakeApproval{approved: true}
	st := &casLostNilStore{fakeStore: newFakeStore()}
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, app, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)

	_, err = o.DestroyResume(context.Background(), run.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRunNotDestroyPending)
	assert.Contains(t, err.Error(), "not destroy pending")
	assert.NotContains(t, err.Error(), "(state=")
	assert.Equal(t, 0, runner.destroy)
}

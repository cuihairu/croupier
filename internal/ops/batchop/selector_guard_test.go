package batchop

// RegistrySelector preflight guards (nil receiver / empty store / missing gameId/env) and
// Execute selector decode failure landing in the failed branch: previously untested.

import (
	"context"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistrySelector_GuardErrors(t *testing.T) {
	ctx := context.Background()
	var nilSel *RegistrySelector
	if _, err := nilSel.Select(ctx, "g", "e", nil, nil); err == nil || !strings.Contains(err.Error(), "registry store unavailable") {
		t.Fatalf("nil selector err = %v, want registry store unavailable", err)
	}
	empty := &RegistrySelector{}
	if _, err := empty.Select(ctx, "g", "e", nil, nil); err == nil || !strings.Contains(err.Error(), "registry store unavailable") {
		t.Fatalf("nil store err = %v, want registry store unavailable", err)
	}
	withStore := NewRegistrySelector(reg.NewStore())
	if _, err := withStore.Select(ctx, "", "", nil, nil); err == nil || !strings.Contains(err.Error(), "gameId and env required") {
		t.Fatalf("empty scope err = %v, want gameId and env required", err)
	}
}

func TestExecute_UndecodableSelectorsMarksFailed(t *testing.T) {
	store := newFakeStore()
	o := New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, store, nil)
	op, err := o.Create(context.Background(), &CreateRequest{
		GameID: "g", Env: "e", Kind: "exec", AgentIDs: []string{"agent-1"},
		Exec: &ExecPayload{Command: "echo"},
	})
	require.NoError(t, err)

	// selector tags stored as invalid JSON: decode failure must land the batch in failed and return an error.
	store.ops[op.BatchID].LabelsJSON = "not-json"
	_, err = o.Execute(context.Background(), "g", "e", op.BatchID, false)
	require.Error(t, err)
	// decode failure must land the batch in failed (fakeStore does not model results_json, only the status is asserted).
	assert.Equal(t, model.BatchOpStatusFailed, store.ops[op.BatchID].Status)
}

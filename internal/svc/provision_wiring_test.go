package svc

// Extra tests for provision_wiring.go: bidirectional Run <-> model mapping (including optional JSON sections and guard-rail fields),
// DB store CRUD/CAS adapter, marshalJSON fallback for unserializable inputs, approval gate adapter
// (MemStore create/approve/get), and agent registration waiting (hit/timeout/ctx cancel).

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/provision"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newProvisionWiringModel(t *testing.T) *model.ProvisionRunModel {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "prov.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ProvisionRun{}))
	return model.NewProvisionRunModel(db)
}

func wiringRunFixture() *provision.Run {
	return &provision.Run{
		ID: "run-1",
		Request: provision.Request{
			Provider: provision.Provider("hetzner"), Region: "eu-central", Count: 2,
			Spec:           provision.Spec{InstanceType: "cx21", Image: "ubuntu-24.04", DiskSizeGB: 40},
			GameID:         "demo",
			Env:            "prod",
			Policy:         provision.PolicyMode("ticket"),
			Labels:         map[string]string{"tier": "core"},
			CloudInitExtra: "#extra",
			RequestedBy:    "ops-lead",
		},
		State:    provision.StatePending,
		Outputs:  map[string]string{"ip": "10.0.0.1"},
		AgentIDs: []string{"a-1"},
	}
}

func TestProvisionDBStoreRoundtripAndCAS(t *testing.T) {
	ctx := context.Background()
	store := newProvisionDBStore(newProvisionWiringModel(t))
	run := wiringRunFixture()

	require.NoError(t, store.Create(ctx, run))

	got, err := store.Get(ctx, "run-1")
	require.NoError(t, err)
	require.Equal(t, "run-1", got.ID)
	require.Equal(t, provision.StatePending, got.State)
	require.Equal(t, provision.Provider("hetzner"), got.Request.Provider)
	require.Equal(t, "cx21", got.Request.Spec.InstanceType)
	require.Equal(t, "ubuntu-24.04", got.Request.Spec.Image)
	require.Equal(t, 40, got.Request.Spec.DiskSizeGB)
	require.Equal(t, 2, got.Request.Count)
	require.Equal(t, "ticket", string(got.Request.Policy))
	require.Equal(t, map[string]string{"tier": "core"}, got.Request.Labels)
	require.Equal(t, "#extra", got.Request.CloudInitExtra)
	require.Equal(t, "ops-lead", got.Request.RequestedBy)
	require.Equal(t, map[string]string{"ip": "10.0.0.1"}, got.Outputs)
	require.Equal(t, []string{"a-1"}, got.AgentIDs)

	// The Update path is covered by TestProvisionDBStoreUpdateByBusinessKey (AUD-019:
	// runToModel does not backfill the numeric primary key; Update now rewrites the existing row by the business key run_id).

	// List mapping
	runs, err := store.List(ctx, 10)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, "run-1", runs[0].ID)

	// CAS: from mismatch -> false + current row (AUD-027: the adapter no longer discards the current row; the caller's
	// failure branch must read current.State to report a stable conflict; current is non-nil while the row still exists)
	ok, cur, err := store.CompareAndSwapState(ctx, "run-1", "pending-x", "applying")
	require.NoError(t, err)
	require.False(t, ok)
	require.NotNil(t, cur)
	require.Equal(t, provision.StatePending, cur.State)

	// CAS: hit -> true + run in the new state
	ok, cur, err = store.CompareAndSwapState(ctx, "run-1", "pending", "applying")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, provision.StateApplying, cur.State)

	// Nonexistent run
	_, err = store.Get(ctx, "no-such-run")
	require.Error(t, err)
}

// TestProvisionDBStoreCASDeletedRow covers AUD-027's "row already deleted concurrently" edge: the model
// returns (false, nil, nil) when RowsAffected==0 and the row is gone, so the adapter must faithfully pass through
// a nil current row (the caller formats safely via casConflict and must not panic on deref).
func TestProvisionDBStoreCASDeletedRow(t *testing.T) {
	ctx := context.Background()
	// Own db handle: simulating concurrent deletion requires writing directly, bypassing the model (the model exposes no Delete).
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "prov-del.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ProvisionRun{}))
	store := newProvisionDBStore(model.NewProvisionRunModel(db))
	run := wiringRunFixture()
	require.NoError(t, store.Create(ctx, run))

	// Simulate another call deleting the row inside the CAS window (concurrent deletion).
	require.NoError(t, db.WithContext(ctx).Where("run_id = ?", "run-1").Delete(&model.ProvisionRun{}).Error)

	ok, cur, err := store.CompareAndSwapState(ctx, "run-1", "pending", "applying")
	require.NoError(t, err)
	require.False(t, ok)
	require.Nil(t, cur, "行已删时 CAS 失败回传 nil 当前行，调用方须安全处理")
}

// AUD-019: the adapter's Update rewrites the existing record by business key. It replicates the production orchestration shape — Create
// followed by repeated changes to the same *provision.Run (which has no numeric primary key field) with repeated Updates: the ticket
// approval association plus persistence of each post-apply state must hit the existing row rather than implicitly re-inserting.
func TestProvisionDBStoreUpdateByBusinessKey(t *testing.T) {
	ctx := context.Background()
	store := newProvisionDBStore(newProvisionWiringModel(t))
	run := wiringRunFixture()

	require.NoError(t, store.Create(ctx, run))

	// Ticket approval association (tail of orchestrator.CreateTicket: Create -> CreateApproval -> Update).
	run.ApprovalID = "ap-ticket"
	run.UpdatedAt = time.Now()
	require.NoError(t, store.Update(ctx, run))

	got, err := store.Get(ctx, "run-1")
	require.NoError(t, err)
	require.Equal(t, "ap-ticket", got.ApprovalID)
	require.Equal(t, provision.StatePending, got.State)

	// Persistence of each post-apply state: waiting_register -> adopted, including outputs/agent_ids.
	run.State = provision.StateWaitingRegister
	run.Outputs = map[string]string{"ip": "10.0.0.1"}
	run.UpdatedAt = time.Now()
	require.NoError(t, store.Update(ctx, run))

	run.State = provision.StateAdopted
	run.AgentIDs = []string{"a-1"}
	run.UpdatedAt = time.Now()
	require.NoError(t, store.Update(ctx, run))

	got, err = store.Get(ctx, "run-1")
	require.NoError(t, err)
	require.Equal(t, provision.StateAdopted, got.State)
	require.Equal(t, map[string]string{"ip": "10.0.0.1"}, got.Outputs)
	require.Equal(t, []string{"a-1"}, got.AgentIDs)

	// Exactly one row throughout (implicit re-insertion would hit the run_id unique key or create a second row).
	runs, err := store.List(ctx, 10)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, "run-1", runs[0].ID)

	// Nonexistent run: the adapter surfaces an error and must not insert.
	err = store.Update(ctx, &provision.Run{ID: "run-missing", State: provision.StatePending})
	require.Error(t, err)
}

func TestMarshalJSONUnmarshalableInput(t *testing.T) {
	require.Nil(t, marshalJSON(make(chan int)))
	require.NotNil(t, marshalJSON(map[string]string{"k": "v"}))
}

// idAssigningStore: MemStore requires the caller to supply the approval ID, which the gate adapter does not fill in —
// production uses SQLStore auto-generation; this test shim assigns IDs in sequence, keeping focus on the adapter's field-mapping semantics.
type idAssigningStore struct {
	approvals.Store
	seq int
}

func (s *idAssigningStore) Create(a *approvals.Approval) (*approvals.Approval, error) {
	if a.ID == "" {
		s.seq++
		a.ID = "ap-" + string(rune('0'+s.seq))
	}
	if a.State == "" {
		a.State = "pending" // on the SQLStore side, the column default fills in pending
	}
	return s.Store.Create(a)
}

func TestProvisionApprovalGateAdapter(t *testing.T) {
	ctx := context.Background()
	mem := &idAssigningStore{Store: approvals.NewMemStore()}
	gate := newProvisionApprovalGate(mem)

	req := &provision.Request{GameID: "demo", Env: "prod", RequestedBy: "ops-lead"}
	id, err := gate.CreateApproval(ctx, req, "run-9")
	require.NoError(t, err)
	require.NotEmpty(t, id)

	// Metadata carries the run id plus the mode/route surface
	a, err := mem.Get(id)
	require.NoError(t, err)
	require.Equal(t, "ops.provision", a.FunctionID)
	require.Equal(t, "run-9", a.Metadata["provisionRunId"])
	require.Equal(t, "provision", a.Mode)

	ok, err := gate.Approved(ctx, id)
	require.NoError(t, err)
	require.False(t, ok, "fresh approval must be pending")

	_, err = mem.Approve(id, "approver")
	require.NoError(t, err)
	ok, err = gate.Approved(ctx, id)
	require.NoError(t, err)
	require.True(t, ok)

	_, err = gate.Approved(ctx, "missing-id")
	require.Error(t, err)

	destroyID, err := gate.CreateDestroyApproval(ctx, wiringRunFixture())
	require.NoError(t, err)
	require.NotEmpty(t, destroyID)
	da, err := mem.Get(destroyID)
	require.NoError(t, err)
	require.Equal(t, "ops.provision.destroy", da.FunctionID)
	require.Equal(t, "destroy", da.Metadata["action"])
}

func TestWaitRegistered_HitTimeoutAndCancel(t *testing.T) {
	ctx := context.Background()
	registry := newProvisionAgentRegistry(reg.NewStore())

	// Timeout: no matching registration -> (nil, nil)
	ids, err := registry.WaitRegistered(ctx, "prov.run", "run-1", 20*time.Millisecond)
	require.NoError(t, err)
	require.Nil(t, ids)

	// Hit: a registered session carrying the matching label
	registry.store.Mu().Lock()
	registry.store.AgentsUnsafe()["a-1"] = &reg.AgentSession{
		AgentID: "a-1", Labels: map[string]string{"prov.run": "run-1"},
	}
	registry.store.AgentsUnsafe()["a-2"] = &reg.AgentSession{
		AgentID: "a-2", Labels: map[string]string{"prov.run": "run-other"},
	}
	registry.store.Mu().Unlock()
	ids, err = registry.WaitRegistered(ctx, "prov.run", "run-1", time.Second)
	require.NoError(t, err)
	require.Equal(t, []string{"a-1"}, ids)

	// ctx cancel: no matching label + not yet expired -> early exit
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	ids, err = registry.WaitRegistered(cancelled, "prov.run", "run-gone", 10*time.Second)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, ids)
}

func TestServiceContextNilSetterSafe(t *testing.T) {
	var ctx *ServiceContext
	ctx.SetReportRunner(nil) // must not panic
}

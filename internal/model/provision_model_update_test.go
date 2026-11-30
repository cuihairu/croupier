package model

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// AUD-019: ProvisionRunModel.Update updates existing records by the business key run_id.
//
// The incoming row is remapped from provision.Run (see svc.runToModel): it has no numeric primary-key
// field, so ID is always zero after mapping; previously Update called Save(ID=0), degrading into another
// INSERT and triggering a run_id unique-key conflict. This case reproduces that production shape with an ID=0 write-back.
func TestProvisionRunModel_UpdateByBusinessKey(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ProvisionRun{}))
	m := NewProvisionRunModel(db)
	ctx := context.Background()

	created := &ProvisionRun{
		RunID: "prov-upd", Provider: "hetzner", Region: "eu-central", GameID: "demo", Env: "prod",
		Policy: "ticket", Count: 2, State: "pending", RequestedBy: "ops-lead",
	}
	require.NoError(t, m.Create(ctx, created))
	require.NotZero(t, created.ID)

	// ticket approval association: remapped row (ID=0) writes back the approval id.
	link := &ProvisionRun{
		RunID: "prov-upd", Provider: "hetzner", Region: "eu-central", GameID: "demo", Env: "prod",
		Policy: "ticket", Count: 2, State: "pending", ApprovalID: "ap-1", RequestedBy: "ops-lead",
	}
	require.NoError(t, m.Update(ctx, link))

	got, err := m.FindByRunID(ctx, "prov-upd")
	require.NoError(t, err)
	require.Equal(t, "ap-1", got.ApprovalID)
	require.Equal(t, created.ID, got.ID, "业务键更新不得换行/换主键")

	var count int64
	require.NoError(t, db.Model(&ProvisionRun{}).Where("run_id = ?", "prov-upd").Count(&count).Error)
	require.EqualValues(t, 1, count, "Create→Update→Get 必须只保留一行")

	// post-apply state persistence: status, outputs, agent_ids, error message written back in full.
	got.State = "adopted"
	got.OutputsJSON = []byte(`{"ip":"10.0.0.1"}`)
	got.AgentIDsJSON = []byte(`["a-1"]`)
	require.NoError(t, m.Update(ctx, got))

	again, err := m.FindByRunID(ctx, "prov-upd")
	require.NoError(t, err)
	assert.Equal(t, "adopted", again.State)
	assert.JSONEq(t, `{"ip":"10.0.0.1"}`, string(again.OutputsJSON))
	assert.JSONEq(t, `["a-1"]`, string(again.AgentIDsJSON))

	require.NoError(t, db.Model(&ProvisionRun{}).Count(&count).Error)
	require.EqualValues(t, 1, count)

	// nonexistent run: reports ErrRecordNotFound and must not implicitly insert a new row.
	err = m.Update(ctx, &ProvisionRun{RunID: "prov-none", State: "pending"})
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.NoError(t, db.Model(&ProvisionRun{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

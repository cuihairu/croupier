package ops

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/powerops"
	"github.com/cuihairu/croupier/internal/svc"
)

// ---------------------------------------------------------------------------
// Test doubles: the ops layer depends only on the powerops exported interfaces
// (ApprovalGate/Provider/Store), and a real Orchestrator is constructed so the
// same orchestration code path runs. The approval side uses approvals.MemStore
// directly (isomorphic to the poweropsApprovalGate svc wires up); approve/
// reject go through the store's real state.
// ---------------------------------------------------------------------------

type powerTestGate struct {
	store approvals.Store
	// created counts approval records the gate minted — the PWR-005 status
	// query must leave it at zero (no approval record for a read).
	created int
}

func (g *powerTestGate) CreateApproval(_ context.Context, action powerops.Action, requestID, requestedBy, reason string, targetCount int) (string, error) {
	g.created++
	a, err := g.store.Create(&approvals.Approval{
		ID:         "apr-" + requestID,
		FunctionID: action.FunctionID(),
		Actor:      requestedBy,
		Mode:       "powerops",
		State:      "pending",
		Metadata: map[string]string{
			"powerRequestId": requestID,
			"action":         string(action),
			"targets":        strconv.Itoa(targetCount),
			"reason":         reason,
		},
	})
	if err != nil {
		return "", err
	}
	return a.ID, nil
}

func (g *powerTestGate) Approved(_ context.Context, approvalID string) (bool, error) {
	a, err := g.store.Get(approvalID)
	if err != nil {
		return false, err
	}
	return a.State == "approved", nil
}

// fakePowerProvider is an IPMI stand-in with scriptable Status (action
// execution always succeeds).
type fakePowerProvider struct {
	mu       sync.Mutex
	statuses []string // returned in order, the last one repeats
	calls    int      // Status call count (must stay 0 on reject paths)
}

func (p *fakePowerProvider) Kind() string { return powerops.ProviderIPMI }

func (p *fakePowerProvider) PowerOn(context.Context, powerops.Machine) (string, error) {
	return "on sent", nil
}

func (p *fakePowerProvider) PowerOff(context.Context, powerops.Machine, bool) (string, error) {
	return "off sent", nil
}

func (p *fakePowerProvider) Reboot(context.Context, powerops.Machine) (string, error) {
	return "reboot sent", nil
}

func (p *fakePowerProvider) Status(context.Context, powerops.Machine) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if len(p.statuses) == 0 {
		return "on", nil
	}
	st := p.statuses[0]
	if len(p.statuses) > 1 {
		p.statuses = p.statuses[1:]
	}
	return st, nil
}

func (p *fakePowerProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type powerHarness struct {
	service   *Service
	handler   *Handler
	store     *powerops.GormStore
	gate      *powerTestGate
	approvals approvals.Store
	provider  *fakePowerProvider
	db        *gorm.DB
}

func newPowerHarness(t *testing.T, enabled bool, statuses []string) *powerHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1) // :memory: single connection (test-infra pitfall)
	require.NoError(t, db.AutoMigrate(&model.PowerRequest{}, &model.PowerRequestTarget{}, &model.Node{},
		&model.Admin{}, &model.Role{}, &model.AdminRole{}, &model.RolePermission{}))
	seedPowerSuperAdmin(t, db) // AUD-017: the power-domain permission gate reads the identity surface

	approvalsStore := approvals.NewMemStore()
	provider := &fakePowerProvider{statuses: statuses}
	svcCtx := &svc.ServiceContext{
		Config:         config.Config{Powerops: config.PoweropsConfig{Enabled: enabled}},
		DB:             db,
		NodeModel:      model.NewNodeModel(db),
		AdminModel:     model.NewAdminModel(db),
		RoleModel:      model.NewRoleModel(db),
		ApprovalsStore: approvalsStore,
	}
	h := &powerHarness{
		store:     powerops.NewGormStore(db),
		approvals: approvalsStore,
		provider:  provider,
		db:        db,
	}
	if enabled {
		h.gate = &powerTestGate{store: approvalsStore}
		svcCtx.Powerops = &powerops.Orchestrator{
			Store:          h.store,
			Approval:       h.gate,
			Providers:      map[string]powerops.Provider{powerops.ProviderIPMI: provider},
			VerifyTimeout:  300 * time.Millisecond,
			VerifyInterval: 10 * time.Millisecond,
		}
	}
	h.service = NewService(svcCtx)
	h.handler = NewHandler(h.service)

	// Register two IPMI machines + one WOL machine (nodes.meta.power).
	seedPowerNode(t, db, "node-1", "ipmi", "10.0.0.7", "")
	seedPowerNode(t, db, "node-2", "ipmi", "10.0.0.8", "")
	seedPowerNode(t, db, "wol-1", "wol", "", "aa:bb:cc:dd:ee:01")
	return h
}

func seedPowerNode(t *testing.T, db *gorm.DB, nodeID, provider, bmcAddr, mac string) {
	t.Helper()
	meta := datatypes.JSONMap{"power": map[string]interface{}{"provider": provider}}
	if bmcAddr != "" {
		meta["power"].(map[string]interface{})["bmcAddr"] = bmcAddr
	}
	if mac != "" {
		meta["power"].(map[string]interface{})["mac"] = mac
	}
	require.NoError(t, db.Create(&model.Node{NodeID: nodeID, Name: nodeID, Status: "online", Meta: meta}).Error)
}

// powerSuperAdminUsername is a super-admin account: the power-domain
// permission gate (AUD-017) only recognizes the super-admin realm's admin:all,
// and super admins pass through HasAdminRole; used as an identity control for
// existing chains.
const powerSuperAdminUsername = "power_superadmin"

// seedPowerSuperAdmin idempotently creates the super-admin account (AUD-017):
// with service-layer authorization added to the power domain, existing cases
// all call under this identity to verify the data plane still works (a reject
// is not "missing environment").
func seedPowerSuperAdmin(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	adminModel := model.NewAdminModel(db)
	roleModel := model.NewRoleModel(db)

	admin, err := adminModel.FindByUsername(ctx, powerSuperAdminUsername)
	if err != nil {
		admin = &model.Admin{Username: powerSuperAdminUsername, Status: 1}
		require.NoError(t, adminModel.Create(ctx, admin, "password123"))
	}

	hasSuperAdmin := false
	roles, err := adminModel.GetAdminRoles(ctx, admin.ID)
	require.NoError(t, err)
	for _, r := range roles {
		if r.Name == "super_admin" {
			hasSuperAdmin = true
			break
		}
	}
	if !hasSuperAdmin {
		role := &model.Role{Name: "super_admin"}
		require.NoError(t, roleModel.Create(ctx, role))
		require.NoError(t, adminModel.AssignRole(ctx, admin.ID, role.ID))
	}
}

func withParam(c *gin.Context, key, value string) *gin.Context {
	c.Params = gin.Params{{Key: key, Value: value}}
	return c
}

func awaitPowerTerminal(t *testing.T, store *powerops.GormStore, requestID string) *model.PowerRequest {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		req, err := store.Get(requestID)
		require.NoError(t, err)
		switch req.State {
		case powerops.StateDone, powerops.StatePartial, powerops.StateFailed, powerops.StateRejected:
			return req
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("power request never reached a terminal state")
	return nil
}

func powerSubmitBody(nodeIDs ...string) string {
	quoted := make([]string, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		quoted = append(quoted, strconv.Quote(id))
	}
	return `{"nodeIds":[` + strings.Join(quoted, ",") + `],"action":"power_on","reason":"maintenance window"}`
}

// ---------------------------------------------------------------------------
// Unconfigured wiring: every endpoint honestly reports 503
// powerops_not_configured (no pretending it is enabled).
// ---------------------------------------------------------------------------

func TestPowerHandlers_NotConfigured_503(t *testing.T) {
	h := newPowerHarness(t, false, []string{"on"})

	cases := []struct {
		name   string
		fn     func(*gin.Context)
		method string
		target string
		body   string
		params bool
	}{
		{"submit", h.handler.PowerSubmit, http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1"), false},
		{"list", h.handler.PowerList, http.MethodGet, "/api/v1/ops/power", "", false},
		{"get", h.handler.PowerGet, http.MethodGet, "/api/v1/ops/power/pw-x", "", true},
		{"resume", h.handler.PowerResume, http.MethodPost, "/api/v1/ops/power/pw-x/resume", "", true},
		{"reject", h.handler.PowerReject, http.MethodPost, "/api/v1/ops/power/pw-x/reject", "", true},
		{"config", h.handler.PowerConfigPut, http.MethodPut, "/api/v1/ops/nodes/node-1/power-config", `{"provider":"ipmi"}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, rec := newOpsTestContext(c.method, c.target, c.body)
			if c.params {
				withParam(ctx, "requestId", "pw-x")
				withParam(ctx, "nodeId", "node-1")
			}
			c.fn(ctx)
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Contains(t, rec.Body.String(), "powerops_not_configured")
		})
	}
}

// ---------------------------------------------------------------------------
// Fully wired: submit → approval → resume execution → status confirmation
// closed loop; validation/state-conflict contracts.
// ---------------------------------------------------------------------------

func TestPowerSubmit_CreatesPendingWithApproval(t *testing.T) {
	h := newPowerHarness(t, true, []string{"on"})
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1", "node-2"))
	ctx.Set("username", "alice")
	h.handler.PowerSubmit(ctx)

	require.Equal(t, http.StatusAccepted, rec.Code)
	assert.Contains(t, rec.Body.String(), `"state":"pending"`)
	assert.Contains(t, rec.Body.String(), `"requestedBy":"alice"`)

	requests, err := h.store.List(10)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	assert.NotEmpty(t, requests[0].ApprovalID)
	assert.Equal(t, 2, requests[0].Total)

	// The approval record lands in the real approvals store (mode=powerops,
	// function=ops.power.power_on).
	a, err := h.approvals.Get(requests[0].ApprovalID)
	require.NoError(t, err)
	assert.Equal(t, "powerops", a.Mode)
	assert.Equal(t, "ops.power.power_on", a.FunctionID)
	assert.Equal(t, "pending", a.State)
}

// PWR-005: action=status is a read-only query — 200 synchronously returns the
// terminal request + per-machine results, with no approval record and no
// pending/executing/verifying (design §5: power.status is a query).
func TestPowerStatusSubmit_Synchronous_NoApproval(t *testing.T) {
	h := newPowerHarness(t, true, []string{"on"})
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power",
		`{"nodeIds":["node-1"],"action":"status","reason":"health check"}`)
	ctx.Set("username", "alice")
	h.handler.PowerSubmit(ctx)

	require.Equal(t, http.StatusOK, rec.Code, "a status query completes synchronously")
	body := rec.Body.String()
	assert.Contains(t, body, `"state":"done"`)
	assert.Contains(t, body, `"targets"`)
	assert.Contains(t, body, `"state":"on"`)
	assert.Contains(t, body, `"approvalId":""`, "no approval link on a status query")

	requests, err := h.store.List(10)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	assert.Equal(t, "status", requests[0].Action)
	assert.Equal(t, powerops.StateDone, requests[0].State)
	assert.Empty(t, requests[0].ApprovalID)

	require.Equal(t, 0, h.gate.created, "the approval gate must never be invoked")
}

func TestPowerSubmit_Validation_422(t *testing.T) {
	h := newPowerHarness(t, true, []string{"on"})

	// Unregistered machine.
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("ghost"))
	h.handler.PowerSubmit(ctx)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "validation_failed")
	assert.Contains(t, rec.Body.String(), "not registered")

	// WOL machines do not support power_off.
	ctx2, rec2 := newOpsTestContext(http.MethodPost, "/api/v1/ops/power",
		`{"nodeIds":["wol-1"],"action":"power_off","reason":"x"}`)
	h.handler.PowerSubmit(ctx2)
	assert.Equal(t, http.StatusUnprocessableEntity, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "does not support")

	// A failed validation must not persist any request row.
	requests, _ := h.store.List(10)
	assert.Empty(t, requests)
}

func TestPowerResume_Unapproved_409(t *testing.T) {
	h := newPowerHarness(t, true, []string{"on"})
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1"))
	h.handler.PowerSubmit(ctx)
	require.Equal(t, http.StatusAccepted, rec.Code)
	requestID := h.approvalRequestID(t, h)

	ctx2, rec2 := newOpsTestContext(http.MethodPost, "/api/v1/ops/power/"+requestID+"/resume", "")
	withParam(ctx2, "requestId", requestID)
	h.handler.PowerResume(ctx2)

	assert.Equal(t, http.StatusConflict, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "power_state_conflict")
	assert.Contains(t, rec2.Body.String(), "approval not granted")
}

func (h *powerHarness) approvalRequestID(t *testing.T, _ *powerHarness) string {
	t.Helper()
	requests, err := h.store.List(10)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	return requests[0].RequestID
}

func TestPowerFullChain_ApprovedExecutesAndVerifies(t *testing.T) {
	h := newPowerHarness(t, true, []string{"off", "on"})
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1"))
	h.handler.PowerSubmit(ctx)
	require.Equal(t, http.StatusAccepted, rec.Code)
	requestID := h.approvalRequestID(t, h)

	// Second-person approval (real approvals store state transition).
	req, err := h.store.Get(requestID)
	require.NoError(t, err)
	_, err = h.approvals.Approve(req.ApprovalID, "approver2")
	require.NoError(t, err)

	ctx2, rec2 := newOpsTestContext(http.MethodPost, "/api/v1/ops/power/"+requestID+"/resume", "")
	withParam(ctx2, "requestId", requestID)
	h.handler.PowerResume(ctx2)
	require.Equal(t, http.StatusAccepted, rec2.Code)

	final := awaitPowerTerminal(t, h.store, requestID)
	assert.Equal(t, powerops.StateDone, final.State)
	assert.Equal(t, 1, final.Succeeded)

	// GET returns the request + per-machine results (verified=true: status
	// confirmed on).
	ctx3, rec3 := newOpsTestContext(http.MethodGet, "/api/v1/ops/power/"+requestID, "")
	withParam(ctx3, "requestId", requestID)
	h.handler.PowerGet(ctx3)
	require.Equal(t, http.StatusOK, rec3.Code)
	assert.Contains(t, rec3.Body.String(), `"state":"done"`)
	assert.Contains(t, rec3.Body.String(), `"verified":true`)
	assert.GreaterOrEqual(t, h.provider.callCount(), 2, "verify must poll status")
}

func TestPowerReject_ExecutesNothing(t *testing.T) {
	h := newPowerHarness(t, true, []string{"off"})
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1"))
	h.handler.PowerSubmit(ctx)
	require.Equal(t, http.StatusAccepted, rec.Code)
	requestID := h.approvalRequestID(t, h)

	ctx2, rec2 := newOpsTestContext(http.MethodPost, "/api/v1/ops/power/"+requestID+"/reject", "")
	withParam(ctx2, "requestId", requestID)
	h.handler.PowerReject(ctx2)
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.Contains(t, rec2.Body.String(), `"state":"rejected"`)

	assert.Equal(t, 0, h.provider.callCount(), "rejected request must never touch providers")
	_, err := h.store.Get(requestID)
	require.NoError(t, err)

	// Resume after rejection is rejected (409).
	ctx3, rec3 := newOpsTestContext(http.MethodPost, "/api/v1/ops/power/"+requestID+"/resume", "")
	withParam(ctx3, "requestId", requestID)
	h.handler.PowerResume(ctx3)
	assert.Equal(t, http.StatusConflict, rec3.Code)
}

func TestPowerGet_LazyRejectSync(t *testing.T) {
	// A request rejected in the approval service: GET converges the pending
	// request to rejected (sync on read).
	h := newPowerHarness(t, true, []string{"off"})
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1"))
	h.handler.PowerSubmit(ctx)
	require.Equal(t, http.StatusAccepted, rec.Code)
	requestID := h.approvalRequestID(t, h)

	req, err := h.store.Get(requestID)
	require.NoError(t, err)
	_, err = h.approvals.Reject(req.ApprovalID, "not authorized window", "approver2")
	require.NoError(t, err)

	ctx2, rec2 := newOpsTestContext(http.MethodGet, "/api/v1/ops/power/"+requestID, "")
	withParam(ctx2, "requestId", requestID)
	h.handler.PowerGet(ctx2)
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.Contains(t, rec2.Body.String(), `"state":"rejected"`)

	// Persisted synchronously (not just the response changed).
	refreshed, err := h.store.Get(requestID)
	require.NoError(t, err)
	assert.Equal(t, powerops.StateRejected, refreshed.State)
}

func TestPowerConfigPut_RegistersMachineForSubmit(t *testing.T) {
	h := newPowerHarness(t, true, []string{"on"})

	// A new node registers its power info first.
	require.NoError(t, h.db.Create(&model.Node{NodeID: "node-9", Name: "node-9", Status: "online"}).Error)
	ctx, rec := newOpsTestContext(http.MethodPut, "/api/v1/ops/nodes/node-9/power-config",
		`{"provider":"ipmi","bmcAddr":"10.0.0.9","bmcPort":623}`)
	withParam(ctx, "nodeId", "node-9")
	h.handler.PowerConfigPut(ctx)
	require.Equal(t, http.StatusOK, rec.Code)

	// meta.power is written and meta's other keys are preserved.
	var row model.Node
	require.NoError(t, h.db.Where("node_id = ?", "node-9").First(&row).Error)
	require.Contains(t, row.Meta, "power")

	// After registration, submission works (the resolver reads
	// nodes.meta.power).
	ctx2, rec2 := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-9"))
	h.handler.PowerSubmit(ctx2)
	assert.Equal(t, http.StatusAccepted, rec2.Code)

	// Unknown node → 404.
	ctx3, rec3 := newOpsTestContext(http.MethodPut, "/api/v1/ops/nodes/ghost/power-config", `{"provider":"ipmi"}`)
	withParam(ctx3, "nodeId", "ghost")
	h.handler.PowerConfigPut(ctx3)
	assert.Equal(t, http.StatusNotFound, rec3.Code)

	// Unknown provider → 422.
	ctx4, rec4 := newOpsTestContext(http.MethodPut, "/api/v1/ops/nodes/node-9/power-config", `{"provider":"smoke"}`)
	withParam(ctx4, "nodeId", "node-9")
	h.handler.PowerConfigPut(ctx4)
	assert.Equal(t, http.StatusUnprocessableEntity, rec4.Code)
}

func TestPowerList_ReturnsRequests(t *testing.T) {
	h := newPowerHarness(t, true, []string{"on"})
	for i := 0; i < 3; i++ {
		ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/power", powerSubmitBody("node-1"))
		h.handler.PowerSubmit(ctx)
		require.Equal(t, http.StatusAccepted, rec.Code)
	}
	ctx, rec := newOpsTestContext(http.MethodGet, "/api/v1/ops/power?limit=2", "")
	h.handler.PowerList(ctx)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"requests"`)
	requests, err := h.store.List(10)
	require.NoError(t, err)
	require.Len(t, requests, 3)
}

package ops

import (
	"context"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/provision"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
)

// ---------------------------------------------------------------------------
// Test doubles: the ops layer only uses provision's exported interfaces
// (Runner/AgentRegistry/ApprovalGate/RunStore); a real Orchestrator is wired up
// so the same orchestration code path runs — no mocking of orchestration
// internals.
// ---------------------------------------------------------------------------

type inertRunner struct{}

func (inertRunner) Init(context.Context, string) error { return nil }
func (inertRunner) Apply(context.Context, string, map[string]string) (map[string]string, error) {
	return map[string]string{"instance_id": `"i-x"`}, nil
}
func (inertRunner) Destroy(context.Context, string) error { return nil }

// emptyRegistry returns an empty registration immediately (the background apply
// ends up failed, without affecting the 202 submit response).
type emptyRegistry struct{}

func (emptyRegistry) WaitRegistered(context.Context, string, string, time.Duration) ([]string, error) {
	return nil, nil
}

// fixedApproval returns a fixed approval status.
type fixedApproval struct{ approved bool }

func (f *fixedApproval) CreateApproval(context.Context, *provision.Request, string) (string, error) {
	return "approval-t", nil
}
func (f *fixedApproval) CreateDestroyApproval(context.Context, *provision.Run) (string, error) {
	return "destroy-approval-t", nil
}
func (f *fixedApproval) Approved(context.Context, string) (bool, error) { return f.approved, nil }

// memStore is a map-backed RunStore (test copy, kept separate from its
// counterpart inside the provision package).
// Get returns gorm.ErrRecordNotFound for misses — mirroring the production
// DBStore (which maps to the 404 contract).
type memStore struct {
	mu   sync.Mutex
	runs map[string]*provision.Run
}

func (m *memStore) Create(_ context.Context, r *provision.Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *r
	m.runs[r.ID] = &cp
	return nil
}
func (m *memStore) Update(_ context.Context, r *provision.Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *r
	m.runs[r.ID] = &cp
	return nil
}
func (m *memStore) CompareAndSwapState(_ context.Context, id, from, to string) (bool, *provision.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return false, nil, gorm.ErrRecordNotFound
	}
	if r.State != provision.State(from) {
		return false, r, nil
	}
	r.State = provision.State(to)
	r.UpdatedAt = time.Now()
	cp := *r
	return true, &cp, nil
}
func (m *memStore) Get(_ context.Context, id string) (*provision.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *r
	return &cp, nil
}
func (m *memStore) List(_ context.Context, _ int) ([]*provision.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*provision.Run, 0, len(m.runs))
	for _, r := range m.runs {
		cp := *r
		out = append(out, &cp)
	}
	return out, nil
}

func newProvisionService(t *testing.T, enabled bool, approved bool, store *memStore) *Service {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := config.Config{
		Provision: config.ProvisionConfig{
			Enabled:            enabled,
			HubAddr:            "hub:19090",
			BootstrapTokenEnv:  "CROUPIER_PROVISION_TEST_TOKEN",
			AgentInstallURL:    "https://dl.example.com/agent.sh",
			RegisterTimeoutSec: 1,
		},
	}
	ctx := &svc.ServiceContext{Config: cfg}
	if enabled {
		if store == nil {
			store = &memStore{runs: map[string]*provision.Run{}}
		}
		ctx.Provision = &provision.Orchestrator{
			Runner:          inertRunner{},
			Registry:        emptyRegistry{},
			Approval:        &fixedApproval{approved: approved},
			Store:           store,
			WorkDir:         t.TempDir(),
			InstallURL:      cfg.Provision.AgentInstallURL,
			RegisterTimeout: time.Second,
		}
	}
	return NewService(ctx)
}

func validSubmitBody() string {
	return `{"provider":"aws","region":"us-east-1","count":1,"spec":{"instanceType":"t3.micro"},"gameId":"demo","env":"prod","policy":"direct"}`
}

// ---------------------------------------------------------------------------
// Not configured: every endpoint honestly reports 503 provision_not_configured
// (no pretending the feature is on).
// ---------------------------------------------------------------------------

func TestProvisionHandlers_NotConfigured_503(t *testing.T) {
	h := NewHandler(newProvisionService(t, false, false, nil))

	cases := []struct {
		name   string
		fn     func(*gin.Context)
		method string
		target string
		body   string
	}{
		{"submit", h.ProvisionSubmit, http.MethodPost, "/api/v1/ops/provision", validSubmitBody()},
		{"list", h.ProvisionList, http.MethodGet, "/api/v1/ops/provision", ""},
		{"get", h.ProvisionGet, http.MethodGet, "/api/v1/ops/provision/prov-x", ""},
		{"resume", h.ProvisionResume, http.MethodPost, "/api/v1/ops/provision/prov-x/resume", ""},
		{"destroy", h.ProvisionDestroy, http.MethodDelete, "/api/v1/ops/provision/prov-x", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, rec := newOpsTestContext(c.method, c.target, c.body)
			c.fn(ctx)
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Contains(t, rec.Body.String(), "provision_not_configured")
		})
	}
}

// ---------------------------------------------------------------------------
// Fully wired: DTO mapping, 202 submit, 422 validation, 503 token, 404 run,
// 409 state.
// ---------------------------------------------------------------------------

func TestProvisionSubmit_Direct_Returns202Applying(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	h := NewHandler(newProvisionService(t, true, false, store))
	t.Setenv("CROUPIER_PROVISION_TEST_TOKEN", "tok-1")

	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision", validSubmitBody())
	ctx.Set("username", "alice")
	h.ProvisionSubmit(ctx)

	assert.Equal(t, http.StatusAccepted, rec.Code)
	require.Contains(t, rec.Body.String(), `"state":"applying"`)
	require.Contains(t, rec.Body.String(), `"provider":"aws"`)
	require.Contains(t, rec.Body.String(), `"requestedBy":"alice"`)
	// The response carries no sensitive token/hub (json:"-" keeps them out of
	// the response).
	assert.NotContains(t, rec.Body.String(), "tok-1")
	assert.NotContains(t, rec.Body.String(), "hub:19090")
	// The background apply runs to completion and ends failed (emptyRegistry
	// registers nothing) — the async terminal state is correct.
	require.Eventually(t, func() bool {
		runs, _ := store.List(context.Background(), 10)
		return len(runs) == 1 && runs[0].State == provision.StateFailed
	}, 3*time.Second, 20*time.Millisecond)
}

func TestProvisionSubmit_Validation_422(t *testing.T) {
	h := NewHandler(newProvisionService(t, true, false, nil))
	t.Setenv("CROUPIER_PROVISION_TEST_TOKEN", "tok-1")

	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision",
		`{"provider":"gcp","region":"r","count":1,"spec":{"instanceType":"t"},"gameId":"g","env":"e"}`)
	h.ProvisionSubmit(ctx)

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "validation_failed")
	assert.Contains(t, rec.Body.String(), "unsupported provider")
}

// Review finding: ProvisionSubmit takes the body's gameId/env directly without
// comparing against the authenticated scope — a scope-limited user could
// provision cloud resources for a game/env they do not own. Regression: a scope
// conflict must yield 403.
func TestProvisionSubmit_CrossScopeRejected_403(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	h := NewHandler(newProvisionService(t, true, false, store))
	t.Setenv("CROUPIER_PROVISION_TEST_TOKEN", "tok-1")

	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision", validSubmitBody())
	// The authenticated scope is demo/prod and so is the body — must pass.
	ctx.Request = ctx.Request.WithContext(svc.WithGameScope(ctx.Request.Context(),
		svc.GameScope{GameID: "demo", Env: "prod"}))
	ctx.Set("username", "alice")
	h.ProvisionSubmit(ctx)
	assert.NotEqual(t, http.StatusForbidden, rec.Code, "同 scope 提交不应被拒")

	// The body's gameId conflicts with the authenticated scope → 403 fail-closed.
	ctx2, rec2 := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision", validSubmitBody())
	ctx2.Request = ctx2.Request.WithContext(svc.WithGameScope(ctx2.Request.Context(),
		svc.GameScope{GameID: "other", Env: "prod"}))
	ctx2.Set("username", "alice")
	h.ProvisionSubmit(ctx2)
	assert.Equal(t, http.StatusForbidden, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "scope_mismatch")

	// The first submit (direct) already spawned the async apply: it writes into
	// WorkDir (t.TempDir) and waits ~1s for registration before reaching a
	// terminal state. Wait for the terminal state before returning, so TempDir
	// cleanup cannot race the background writes (same family as the
	// TestMainHeartbeatLoop cleanup race, two consecutive CI reds).
	require.Eventually(t, func() bool {
		runs, _ := store.List(context.Background(), 10)
		for _, r := range runs {
			if r.State != provision.StateFailed {
				return false
			}
		}
		return len(runs) >= 1
	}, 5*time.Second, 20*time.Millisecond)
}

func TestProvisionSubmit_MissingToken_503(t *testing.T) {
	// No token env var set: the server wiring is incomplete, so report 503
	// (not a client input error).
	h := NewHandler(newProvisionService(t, true, false, nil))
	t.Setenv("CROUPIER_PROVISION_TEST_TOKEN", "")

	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision", validSubmitBody())
	h.ProvisionSubmit(ctx)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_token_not_configured")
}

func TestProvisionGet_UnknownRun_404(t *testing.T) {
	h := NewHandler(newProvisionService(t, true, false, &memStore{runs: map[string]*provision.Run{}}))

	ctx, rec := newOpsTestContext(http.MethodGet, "/api/v1/ops/provision/prov-nope", "")
	h.ProvisionGet(ctx)

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), "not_found")
}

func TestProvisionList_ReturnsRuns(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{ID: "prov-1", State: provision.StateAdopted, CreatedAt: time.Now()})
	h := NewHandler(newProvisionService(t, true, false, store))

	ctx, rec := newOpsTestContext(http.MethodGet, "/api/v1/ops/provision?limit=10", "")
	h.ProvisionList(ctx)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"id":"prov-1"`)
	assert.Contains(t, rec.Body.String(), `"state":"adopted"`)
}

func TestProvisionResume_NotApproved_409(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	h := NewHandler(newProvisionService(t, true, false, store)) // approved=false
	t.Setenv("CROUPIER_PROVISION_TEST_TOKEN", "tok-1")

	// First create a pending run (ticket policy) — SubmitAsync's ticket path
	// goes through Submit without blocking.
	submitCtx, submitRec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision",
		`{"provider":"aws","region":"us-east-1","count":1,"spec":{"instanceType":"t3.micro"},"gameId":"demo","env":"prod","policy":"ticket"}`)
	h.ProvisionSubmit(submitCtx)
	require.Equal(t, http.StatusAccepted, submitRec.Code)
	require.Contains(t, submitRec.Body.String(), `"state":"pending"`)

	// Grab the real pending run id (auto-generated by Submit).
	require.Eventually(t, func() bool {
		runs, _ := store.List(context.Background(), 10)
		return len(runs) == 1
	}, 2*time.Second, 10*time.Millisecond)
	runs, _ := store.List(context.Background(), 10)
	realID := runs[0].ID

	// Not approved: resume → 409 provision_state_conflict (resource state
	// conflict).
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision/"+realID+"/resume", "")
	ctx.Params = gin.Params{{Key: "runId", Value: realID}}
	h.ProvisionResume(ctx)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_state_conflict")
}

func TestProvisionDestroy_Sync_Transitions(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-d", State: provision.StateAdopted, CreatedAt: time.Now(),
	})
	svc := newProvisionService(t, true, false, store)
	// The provision run has a work dir + main.tf (preconditions of the real
	// Destroy), and inertRunner's Destroy always returns nil → the state
	// advances to destroyed.
	workDir := t.TempDir()
	svc.svcCtx.Provision.WorkDir = workDir
	require.NoError(t, os.MkdirAll(workDir+"/prov-d", 0o755))
	require.NoError(t, os.WriteFile(workDir+"/prov-d/main.tf", []byte("# stub"), 0o600))
	h := NewHandler(svc)

	ctx, rec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-d", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-d"}}
	h.ProvisionDestroy(ctx)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"state":"destroyed"`)
}

// ---------------------------------------------------------------------------
// OPS-002 scale-down and drain guards (data-disk guardrail / in-flight task
// gate / drain gate) and the guardrail endpoint.
// ---------------------------------------------------------------------------

// newProvisionServiceGuarded builds a Service with an injectable DB (task_runs)
// and registry (agent sessions) for the three destroy-guard gate tests. A nil
// seedDB means no DB (runs with empty AgentIDs never touch the database); nil
// agents means no registry (the drain gate always passes).
func newProvisionServiceGuarded(t *testing.T, store *memStore, seedDB func(*gorm.DB), agents map[string]*reg.AgentSession) *Service {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := config.Config{
		Provision: config.ProvisionConfig{
			Enabled:            true,
			HubAddr:            "hub:19090",
			BootstrapTokenEnv:  "CROUPIER_PROVISION_TEST_TOKEN",
			RegisterTimeoutSec: 1,
		},
	}
	ctx := &svc.ServiceContext{Config: cfg}
	if seedDB != nil {
		db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, db.AutoMigrate(&model.TaskRun{}))
		seedDB(db)
		ctx.DB = db
	}
	if agents != nil {
		rs := reg.NewStore()
		for _, sess := range agents {
			require.NoError(t, rs.UpsertAgent(sess))
		}
		ctx.RegistryStore = rs
	}
	ctx.Provision = &provision.Orchestrator{
		Runner:          inertRunner{},
		Registry:        emptyRegistry{},
		Approval:        &fixedApproval{approved: false},
		Store:           store,
		WorkDir:         t.TempDir(),
		InstallURL:      cfg.Provision.AgentInstallURL,
		RegisterTimeout: time.Second,
	}
	return NewService(ctx)
}

// seedProvisionWorkdir prepares the run's work dir + main.tf (preconditions of
// the real Destroy).
func seedProvisionWorkdir(t *testing.T, svc *Service, runID string) {
	t.Helper()
	workDir := svc.svcCtx.Provision.WorkDir
	require.NoError(t, os.MkdirAll(workDir+"/"+runID, 0o755))
	require.NoError(t, os.WriteFile(workDir+"/"+runID+"/main.tf", []byte("# stub"), 0o600))
}

func TestProvisionDestroy_Protected_409(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-p", State: provision.StateAdopted, DestroyProtected: true, CreatedAt: time.Now(),
	})
	h := NewHandler(newProvisionServiceGuarded(t, store, nil, nil))

	ctx, rec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-p", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-p"}}
	h.ProvisionDestroy(ctx)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_destroy_protected")
}

func TestProvisionDestroy_InflightTasks_409(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-i", State: provision.StateAdopted, CreatedAt: time.Now(),
		AgentIDs: []string{"agent-a"},
		Request: provision.Request{
			Provider: provision.ProviderAWS, GameID: "demo", Env: "prod",
		},
	})
	// Target host agent-a has one running in-flight task (not drained).
	seedDB := func(db *gorm.DB) {
		require.NoError(t, model.NewTaskRunModel(db).Create(context.Background(), &model.TaskRun{
			TaskID: "t-inflight", AgentID: "agent-a", GameID: "demo", Env: "prod", Status: "running",
		}))
	}
	h := NewHandler(newProvisionServiceGuarded(t, store, seedDB, nil))

	ctx, rec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-i", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-i"}}
	h.ProvisionDestroy(ctx)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_tasks_inflight")
}

func TestProvisionDestroy_NotDrained_409(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-n", State: provision.StateAdopted, CreatedAt: time.Now(),
		AgentIDs: []string{"agent-a"},
		Request: provision.Request{
			Provider: provision.ProviderAWS, GameID: "demo", Env: "prod",
		},
	})
	// agent-a is online but not drained (no in-flight tasks, yet the drain
	// gate still fails).
	agents := map[string]*reg.AgentSession{
		"agent-a": {AgentID: "agent-a", GameID: "demo", Env: "prod", Draining: false},
	}
	h := NewHandler(newProvisionServiceGuarded(t, store, nil, agents))

	ctx, rec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-n", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-n"}}
	h.ProvisionDestroy(ctx)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_agents_not_drained")
}

func TestProvisionDestroy_DrainedClean_200(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-ok", State: provision.StateAdopted, CreatedAt: time.Now(),
		AgentIDs: []string{"agent-a"},
		Request: provision.Request{
			Provider: provision.ProviderAWS, GameID: "demo", Env: "prod",
		},
	})
	// agent-a is drained with no in-flight tasks (empty task_runs table) → all
	// three gates pass and destroy advances to destroyed.
	agents := map[string]*reg.AgentSession{
		"agent-a": {AgentID: "agent-a", GameID: "demo", Env: "prod", Draining: true},
	}
	svc := newProvisionServiceGuarded(t, store, func(*gorm.DB) {}, agents)
	seedProvisionWorkdir(t, svc, "prov-ok")
	h := NewHandler(svc)

	ctx, rec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-ok", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-ok"}}
	h.ProvisionDestroy(ctx)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"state":"destroyed"`)
}

func TestProvisionProtection_Toggle(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-t", State: provision.StateAdopted, CreatedAt: time.Now(),
		Request: provision.Request{Provider: provision.ProviderAWS, GameID: "demo", Env: "prod"},
	})
	h := NewHandler(newProvisionServiceGuarded(t, store, nil, nil))

	// Enable the guardrail: true.
	ctx, rec := newOpsTestContext(http.MethodPut, "/api/v1/ops/provision/prov-t/protection", `{"destroyProtected":true}`)
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-t"}}
	h.ProvisionProtection(ctx)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"destroyProtected":true`)

	// Disable the guardrail: false.
	ctx, rec = newOpsTestContext(http.MethodPut, "/api/v1/ops/provision/prov-t/protection", `{"destroyProtected":false}`)
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-t"}}
	h.ProvisionProtection(ctx)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"destroyProtected":false`)

	// Read back from persistence: the stored state matches the response.
	got, err := store.Get(context.Background(), "prov-t")
	require.NoError(t, err)
	assert.False(t, got.DestroyProtected)
}

func TestProvisionProtection_NonAdopted_409(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	// A destroyed run must not allow further guardrail changes.
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-x", State: provision.StateDestroyed, CreatedAt: time.Now(),
	})
	h := NewHandler(newProvisionServiceGuarded(t, store, nil, nil))

	ctx, rec := newOpsTestContext(http.MethodPut, "/api/v1/ops/provision/prov-x/protection", `{"destroyProtected":true}`)
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-x"}}
	h.ProvisionProtection(ctx)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_state_conflict")
}

// ---------------------------------------------------------------------------
// OPS-003 dual-mode approvals (workflow): submit is forced to ticket, destroy
// goes through a request ticket, and execution happens after approval
// (POST /provision/:runId/destroy).
// ---------------------------------------------------------------------------

// newProvisionServiceWorkflow builds a workflow-mode Service (network-level
// dual approval mode: both scale-up and destroy go through request tickets).
// approved controls the approval record's approved status.
func newProvisionServiceWorkflow(t *testing.T, approved bool, store *memStore) *Service {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := config.Config{
		Provision: config.ProvisionConfig{
			Enabled:            true,
			Approval:           config.ProvisionApprovalWorkflow,
			HubAddr:            "hub:19090",
			BootstrapTokenEnv:  "CROUPIER_PROVISION_TEST_TOKEN",
			AgentInstallURL:    "https://dl.example.com/agent.sh",
			RegisterTimeoutSec: 1,
		},
	}
	ctx := &svc.ServiceContext{Config: cfg}
	if store == nil {
		store = &memStore{runs: map[string]*provision.Run{}}
	}
	ctx.Provision = &provision.Orchestrator{
		Runner:          inertRunner{},
		Registry:        emptyRegistry{},
		Approval:        &fixedApproval{approved: approved},
		Store:           store,
		WorkDir:         t.TempDir(),
		InstallURL:      cfg.Provision.AgentInstallURL,
		RegisterTimeout: time.Second,
	}
	return NewService(ctx)
}

// TestProvisionSubmit_Workflow_ForcesTicket verifies that in workflow mode a
// client sending direct is forced to ticket (approvals cannot be bypassed) and
// the response is pending with an approval id.
func TestProvisionSubmit_Workflow_ForcesTicket(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	h := NewHandler(newProvisionServiceWorkflow(t, false, store))
	t.Setenv("CROUPIER_PROVISION_TEST_TOKEN", "tok-1")

	// policy=direct is overridden to ticket by workflow mode.
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision", validSubmitBody())
	h.ProvisionSubmit(ctx)

	assert.Equal(t, http.StatusAccepted, rec.Code)
	require.Contains(t, rec.Body.String(), `"state":"pending"`)
	require.Contains(t, rec.Body.String(), `"policy":"ticket"`)
	require.Contains(t, rec.Body.String(), `"approvalID":"approval-t"`)
}

// TestProvisionDestroy_Workflow_RequestsPending verifies that in workflow mode
// a DELETE destroy goes through a request ticket: the run advances to
// destroy_pending and the resources are not destroyed.
func TestProvisionDestroy_Workflow_RequestsPending(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-w", State: provision.StateAdopted, CreatedAt: time.Now(),
		Request: provision.Request{Provider: provision.ProviderAWS, GameID: "demo", Env: "prod"},
	})
	h := NewHandler(newProvisionServiceWorkflow(t, false, store))

	ctx, rec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-w", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-w"}}
	h.ProvisionDestroy(ctx)

	assert.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"state":"destroy_pending"`)
	require.Contains(t, rec.Body.String(), `"destroyApprovalID":"destroy-approval-t"`)
}

// TestProvisionDestroyResume_NotApproved_409 verifies that when a workflow
// destroy request has not been approved, POST /destroy returns 409
// provision_state_conflict.
func TestProvisionDestroyResume_NotApproved_409(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-wr", State: provision.StateAdopted, CreatedAt: time.Now(),
		Request: provision.Request{Provider: provision.ProviderAWS, GameID: "demo", Env: "prod"},
	})
	h := NewHandler(newProvisionServiceWorkflow(t, false, store)) // approved=false

	// First accept the destroy request.
	reqCtx, reqRec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-wr", "")
	reqCtx.Params = gin.Params{{Key: "runId", Value: "prov-wr"}}
	h.ProvisionDestroy(reqCtx)
	require.Equal(t, http.StatusOK, reqRec.Code)

	// Not approved: destroy resume → 409.
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision/prov-wr/destroy", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-wr"}}
	h.ProvisionDestroyResume(ctx)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_state_conflict")
}

// TestProvisionDestroyResume_Approved_200 verifies that once a workflow destroy
// request is approved, POST /destroy runs the terraform destroy primitive and
// advances to destroyed.
func TestProvisionDestroyResume_Approved_200(t *testing.T) {
	store := &memStore{runs: map[string]*provision.Run{}}
	_ = store.Create(context.Background(), &provision.Run{
		ID: "prov-da", State: provision.StateAdopted, CreatedAt: time.Now(),
		Request: provision.Request{Provider: provision.ProviderAWS, GameID: "demo", Env: "prod"},
	})
	svc := newProvisionServiceWorkflow(t, true, store) // approved=true
	seedProvisionWorkdir(t, svc, "prov-da")
	h := NewHandler(svc)

	reqCtx, reqRec := newOpsTestContext(http.MethodDelete, "/api/v1/ops/provision/prov-da", "")
	reqCtx.Params = gin.Params{{Key: "runId", Value: "prov-da"}}
	h.ProvisionDestroy(reqCtx)
	require.Equal(t, http.StatusOK, reqRec.Code)

	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision/prov-da/destroy", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-da"}}
	h.ProvisionDestroyResume(ctx)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"state":"destroyed"`)
}

// TestProvisionDestroyResume_NotConfigured_503 verifies that destroy resume
// honestly reports 503 when the engine is not wired up (no pretending the
// feature is on).
func TestProvisionDestroyResume_NotConfigured_503(t *testing.T) {
	h := NewHandler(newProvisionService(t, false, false, nil))
	ctx, rec := newOpsTestContext(http.MethodPost, "/api/v1/ops/provision/prov-x/destroy", "")
	ctx.Params = gin.Params{{Key: "runId", Value: "prov-x"}}
	h.ProvisionDestroyResume(ctx)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "provision_not_configured")
}

package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// regenCountingService is an observation fake for template convergence
// semantics: contract materialization is all no-op; it only counts
// RegenerateContractTemplates calls.
type regenCountingService struct {
	regenCalls int
	regenErr   error
	regenScope seenScope
	// Proposal rebuild observation (checkpoint 1: after moving out of the
	// transaction, still triggered per resource/per function as planned).
	resourceProposalCalls []string
	functionProposalCalls []string
	proposalErr           error
}

func (r *regenCountingService) RebuildContractFromFunctionMeta(context.Context, string, string, string, spec.FunctionContractInput) error {
	return nil
}

func (r *regenCountingService) RemoveFunctionContract(_ context.Context, _, _, functionID string) (string, error) {
	if functionID == "mail.query" {
		return "mail", nil
	}
	return "", nil
}

func (r *regenCountingService) MarkContractRemovalPending(context.Context, string, string, string) error {
	return nil
}

func (r *regenCountingService) FinalizeExpiredContractRemovals(context.Context, time.Duration) (int, error) {
	return 0, nil
}

func (r *regenCountingService) RebuildResourceCapability(context.Context, string, string, string) error {
	return nil
}

func (r *regenCountingService) RebuildProposalsForResource(_ context.Context, _, _, resourceKey string) error {
	r.resourceProposalCalls = append(r.resourceProposalCalls, resourceKey)
	return r.proposalErr
}

func (r *regenCountingService) RebuildProposalForFunction(_ context.Context, _, _, functionID string) error {
	r.functionProposalCalls = append(r.functionProposalCalls, functionID)
	return r.proposalErr
}

func (r *regenCountingService) RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	r.regenCalls++
	if seen, ok := ctx.Value(registryTestScopeKey{}).(seenScope); ok {
		r.regenScope = seen
	}
	return r.regenErr
}

func regenTestSession(functions map[string]FunctionMeta) *AgentSession {
	return &AgentSession{
		AgentID:   "agent-regen",
		GameID:    "demo-game",
		Env:       "development",
		Functions: functions,
	}
}

// T2 convergence (registration boundary): a registration carrying a function
// snapshot triggers template regeneration exactly once after a successful
// write; a re-registration with an unchanged function set (heartbeat/reconnect
// storm) must not trigger it again.
func TestUpsertAgentRegensTemplatesOncePerSnapshotChange(t *testing.T) {
	store := NewStore()
	counter := &regenCountingService{}
	store.SetContractService(counter)
	store.SetScopeContextResolver(func(gameID, env string) context.Context {
		return context.WithValue(context.Background(), registryTestScopeKey{}, seenScope{gameID: gameID, env: env})
	})

	require.NoError(t, store.UpsertAgent(regenTestSession(map[string]FunctionMeta{
		"player.query": {Enabled: true, Version: "1", Resource: "player", Capability: "collection_query", Execution: "sync"},
	})))
	assert.Equal(t, 1, counter.regenCalls, "首次注册应触发一次模板收口")
	assert.Equal(t, "demo-game", counter.regenScope.gameID)
	assert.Equal(t, "development", counter.regenScope.env)

	// Re-registration with a fully identical function set and metadata: no repeat trigger.
	require.NoError(t, store.UpsertAgent(regenTestSession(map[string]FunctionMeta{
		"player.query": {Enabled: true, Version: "1", Resource: "player", Capability: "collection_query", Execution: "sync"},
	})))
	assert.Equal(t, 1, counter.regenCalls, "快照未变的重注册不应触发收口")

	// Metadata change (version bump): triggers again.
	require.NoError(t, store.UpsertAgent(regenTestSession(map[string]FunctionMeta{
		"player.query": {Enabled: true, Version: "2", Resource: "player", Capability: "collection_query", Execution: "sync"},
	})))
	assert.Equal(t, 2, counter.regenCalls, "快照变化的重注册应再次触发收口")

	// Function removal: triggers.
	require.NoError(t, store.UpsertAgent(regenTestSession(map[string]FunctionMeta{})))
	assert.Equal(t, 3, counter.regenCalls, "函数移除应触发收口")
}

// Heartbeat-compat registration (Functions == nil, no snapshot): does not trigger convergence.
func TestUpsertAgentSkipsRegenWithoutFunctionSnapshot(t *testing.T) {
	store := NewStore()
	counter := &regenCountingService{}
	store.SetContractService(counter)

	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-hb", GameID: "demo-game", Env: "development",
	}))
	assert.Zero(t, counter.regenCalls, "无函数快照的注册不应触发模板收口")
}

// T2 fault tolerance: a convergence failure must not block the registration
// result (the committed session stays visible as usual; manual regenerate
// remains the fallback), and the failure is recorded in registrationWarnings
// (visible in the UI).
func TestUpsertAgentSurvivesRegenFailure(t *testing.T) {
	store := NewStore()
	counter := &regenCountingService{regenErr: errors.New("regen boom")}
	store.SetContractService(counter)

	require.NoError(t, store.UpsertAgent(regenTestSession(map[string]FunctionMeta{
		"player.query": {Enabled: true, Version: "1", Resource: "player", Capability: "collection_query", Execution: "sync"},
	})), "模板收口失败不应影响注册结果")
	require.NotNil(t, store.AgentsUnsafe()["agent-regen"])
	assert.Equal(t, 1, counter.regenCalls)

	warnings := store.ListRegistrationWarnings(RegistrationWarningFilter{Code: WarningCodeTemplateRegenFailed})
	require.Len(t, warnings, 1, "模板重建失败应产生 template_regen_failed 告警")
	assert.Equal(t, "regen boom", warnings[0].Message)
	assert.Equal(t, "agent-regen", warnings[0].AgentID)
	assert.Equal(t, 1, warnings[0].Count)

	// A re-registration with a changed snapshot failing again: the same warning is deduplicated by message and its Count increments.
	require.NoError(t, store.UpsertAgent(regenTestSession(map[string]FunctionMeta{
		"player.query": {Enabled: true, Version: "2", Resource: "player", Capability: "collection_query", Execution: "sync"},
	})))
	assert.Equal(t, 2, counter.regenCalls)
	warnings = store.ListRegistrationWarnings(RegistrationWarningFilter{Code: WarningCodeTemplateRegenFailed})
	require.Len(t, warnings, 1)
	assert.Equal(t, 2, warnings[0].Count, "重复失败应递增 Count 而非新增条目")
}

// Checkpoint 1 (proposals moved out of the registration transaction): after
// commit, proposal rebuilds are triggered per resource/per function as
// planned; a same-content re-registration re-runs the full idempotent
// recomputation exactly as the original in-transaction behavior did (proposals
// have no diff gating; heartbeat-storm cost is absorbed by idempotent upsert);
// failures only warn and never roll back.
func TestUpsertAgentRebuildsProposalsAfterCommit(t *testing.T) {
	store := NewStore()
	counter := &regenCountingService{}
	store.SetContractService(counter)

	session := func(version string) *AgentSession {
		return &AgentSession{
			AgentID: "agent-proposal",
			GameID:  "demo-game",
			Env:     "development",
			Functions: map[string]FunctionMeta{
				"mail.query": {Enabled: true, Version: version, Resource: "mail", Capability: "collection_query", Execution: "sync"},
				"mail.send":  {Enabled: true, Version: version},
			},
		}
	}

	require.NoError(t, store.UpsertAgent(session("1")))
	assert.Equal(t, []string{"mail"}, counter.resourceProposalCalls, "资源维度提案重建应在提交后触发")
	assert.Equal(t, []string{"mail.send"}, counter.functionProposalCalls, "standalone 提案重建应在提交后触发")

	// Same-content re-registration (heartbeat storm): proposal rebuilds have no
	// diff gating — materializeAgent collects everything and recomputes
	// idempotently as in the original in-transaction behavior (call count
	// increases, result stays idempotent).
	require.NoError(t, store.UpsertAgent(session("1")))
	assert.Len(t, counter.resourceProposalCalls, 2)
	assert.Len(t, counter.functionProposalCalls, 2)

	// Proposal rebuild failure: registration still succeeds; the failure is
	// downgraded to a proposal_rebuild_failed warning.
	counter.proposalErr = errors.New("proposal db down")
	require.NoError(t, store.UpsertAgent(session("2")))
	require.NotNil(t, store.AgentsUnsafe()["agent-proposal"])
	warnings := store.ListRegistrationWarnings(RegistrationWarningFilter{Code: WarningCodeProposalRebuildFailed})
	require.Len(t, warnings, 2, "资源与 standalone 两条失败各产生一条告警")
	assert.Contains(t, warnings[0].Message+warnings[1].Message, "resource mail")
	assert.Contains(t, warnings[0].Message+warnings[1].Message, "function mail.send")

	// Removed: after a function goes offline, the resourceKey returned by
	// RemoveFunctionContract enters the plan, and resource-dimension proposal
	// rebuilds (the cleanup path) are still triggered after commit; standalone
	// functions were already cascade-cleaned with their contracts inside the
	// transaction, so they no longer enter the plan.
	counter.proposalErr = nil
	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-proposal", GameID: "demo-game", Env: "development",
		Functions: map[string]FunctionMeta{},
	}))
	assert.Equal(t, []string{"mail", "mail", "mail", "mail"}, counter.resourceProposalCalls, "Removed 后资源维度应再次触发（清理路径）")
	assert.Len(t, counter.functionProposalCalls, 3, "standalone 已级联清理，不再触发函数维度重建")
}

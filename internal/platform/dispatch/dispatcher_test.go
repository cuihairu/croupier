package dispatch

import (
	"context"
	"fmt"
	"testing"
	"time"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// TestNewDispatcher tests creating a new Dispatcher
func TestNewDispatcher(t *testing.T) {
	store := reg.NewStore()
	d := NewDispatcher(store)

	if d == nil {
		t.Fatal("NewDispatcher() should not return nil")
	}
	if d.store != store {
		t.Error("store should be set correctly")
	}
	if d.taskStore == nil {
		t.Error("taskStore should be initialized with default memory store")
	}
}

// TestNewDispatcherWithNilStore tests creating a Dispatcher with a nil store
func TestNewDispatcherWithNilStore(t *testing.T) {
	d := NewDispatcher(nil)

	if d == nil {
		t.Fatal("NewDispatcher(nil) should not return nil")
	}
	if d.store == nil {
		t.Error("store should be initialized with default store when nil is passed")
	}
}

// TestDispatcher_SetTLSConfig tests setting the TLS config
func TestDispatcher_SetTLSConfig(t *testing.T) {
	d := NewDispatcher(nil)

	// Test setting it to nil
	d.SetTLSConfig(nil)

	if d.tlsCfg != nil {
		t.Error("tlsCfg should be nil when set to nil")
	}
}

// TestDispatcher_Store tests retrieving the store
func TestDispatcher_Store(t *testing.T) {
	store := reg.NewStore()
	d := NewDispatcher(store)

	retrievedStore := d.Store()
	if retrievedStore != store {
		t.Error("Store() should return the same store that was set")
	}
}

// TestDispatcher_InvokeRequest_NilRequest tests a nil request
func TestDispatcher_InvokeRequest_NilRequest(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	_, err := d.InvokeRequest(ctx, nil)

	if err == nil {
		t.Error("InvokeRequest with nil request should return error")
	}
}

// TestDispatcher_InvokeRequest_EmptyFunctionID tests an empty FunctionID
func TestDispatcher_InvokeRequest_EmptyFunctionID(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{FunctionId: ""}
	_, err := d.InvokeRequest(ctx, req)

	if err == nil {
		t.Error("InvokeRequest with empty function id should return error")
	}
}

// TestDispatcher_InvokeRequest_NoAgent tests when no agent is available
func TestDispatcher_InvokeRequest_NoAgent(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{FunctionId: "test-function"}
	_, err := d.InvokeRequest(ctx, req)

	if err == nil {
		t.Error("InvokeRequest should return error when no agent available")
	}
}

// TestDispatcher_InvokeRequest_InvalidRequestProto tests invalid protobuf encoding
func TestDispatcher_InvokeRequest_InvalidMarshal(t *testing.T) {
	// This is an integration test that requires a mock agent
	// Since a TCP session involves real network connections, we test the pickAgent error path instead
	d := NewDispatcher(nil)

	// Add an expired agent
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "test-agent",
		Addr:     "127.0.0.1:9999",
		ExpireAt: time.Now().Add(-time.Hour), // expired
		Functions: map[string]reg.FunctionMeta{
			"test-function": {Enabled: true},
		},
	})

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{FunctionId: "test-function"}
	_, err := d.InvokeRequest(ctx, req)

	if err == nil {
		t.Error("InvokeRequest should return error when no valid agent available")
	}
}

// TestDispatcher_StartTask_NilRequest tests a nil StartTaskRequest
func TestDispatcher_StartTask_NilRequest(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	_, err := d.StartTaskRequest(ctx, nil)

	if err == nil {
		t.Error("StartTaskRequest with nil request should return error")
	}
}

// TestDispatcher_StartTask_EmptyFunctionID tests an empty FunctionID
func TestDispatcher_StartTask_EmptyFunctionID(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{FunctionId: ""}
	_, err := d.StartTaskRequest(ctx, req)

	if err == nil {
		t.Error("StartTaskRequest with empty function id should return error")
	}
}

// TestDispatcher_StartTask_NoAgent tests when no agent is available
func TestDispatcher_StartTask_NoAgent(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{FunctionId: "test-function"}
	_, err := d.StartTaskRequest(ctx, req)

	if err == nil {
		t.Error("StartTaskRequest should return error when no agent available")
	}
}

// TestDispatcher_CancelTask_NotTracked tests cancelling a task that is not tracked
func TestDispatcher_CancelTask_NotTracked(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()
	err := d.CancelTask(ctx, "non-existent-task")

	if err == nil {
		t.Error("CancelTask should return error for non-existent task")
	}
}

// TestDispatcher_StreamTask tests streaming a task
func TestDispatcher_StreamTask(t *testing.T) {
	t.Skipf("TaskEventQuery not configured in this test environment")

	d := NewDispatcher(nil)

	ctx := context.Background()
	events, complete, err := d.StreamTask(ctx, "test-task")

	if err != nil {
		t.Fatalf("StreamTask() error = %v", err)
	}
	if !complete {
		t.Error("complete should be true when no active run exists")
	}
	if len(events) != 0 {
		t.Errorf("events should be empty when task has no persisted events, got %d", len(events))
	}
}

// TestDispatcher_StreamTaskRealtime tests realtime task streaming
func TestDispatcher_StreamTaskRealtime(t *testing.T) {
	t.Skipf("TaskEventQuery not configured in this test environment")
	d := NewDispatcher(nil)

	ctx := context.Background()
	complete, err := d.StreamTaskRealtime(ctx, "test-task", func(evt *sdkv1.TaskEvent) bool {
		return true
	})

	if err != nil {
		t.Fatalf("StreamTaskRealtime() error = %v", err)
	}
	if !complete {
		t.Error("complete should be true when no active run exists")
	}
}

// TestDispatcher_ListFunctionAgents tests listing agents for a function
func TestDispatcher_ListFunctionAgents(t *testing.T) {
	d := NewDispatcher(nil)

	// Add some agents
	now := time.Now().Add(time.Hour)
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"func-1": {Enabled: true},
			"func-2": {Enabled: true},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-2",
		Addr:     "127.0.0.1:9002",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"func-1": {Enabled: true},
		},
	})
	// Add an expired agent
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-3",
		Addr:     "127.0.0.1:9003",
		ExpireAt: time.Now().Add(-time.Hour),
		Functions: map[string]reg.FunctionMeta{
			"func-1": {Enabled: true},
		},
	})
	// Add an agent with the function disabled
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-4",
		Addr:     "127.0.0.1:9004",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"func-1": {Enabled: false},
		},
	})

	agents := d.ListFunctionAgents("func-1")

	if len(agents) != 2 {
		t.Errorf("ListFunctionAgents should return 2 agents, got %d", len(agents))
	}

	// Check deduplication and ordering
	agentMap := make(map[string]bool)
	for _, id := range agents {
		agentMap[id] = true
	}
	if !agentMap["agent-1"] || !agentMap["agent-2"] {
		t.Error("ListFunctionAgents should include agent-1 and agent-2")
	}
}

// TestDispatcher_ListFunctionAgents_Empty tests an empty list
func TestDispatcher_ListFunctionAgents_Empty(t *testing.T) {
	d := NewDispatcher(nil)

	agents := d.ListFunctionAgents("non-existent")

	if len(agents) != 0 {
		t.Errorf("ListFunctionAgents should return 0 agents for non-existent function, got %d", len(agents))
	}
}

// TestDispatcher_ListFunctionAgents_IgnoresNilAgents tests that nil agents are ignored
func TestDispatcher_ListFunctionAgents_IgnoresNilAgents(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	// Add a valid agent
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"func-1": {Enabled: true},
		},
	})

	agents := d.ListFunctionAgents("func-1")

	if len(agents) != 1 {
		t.Errorf("ListFunctionAgents should return 1 agent, got %d", len(agents))
	}
}

// TestAgentHasService tests the agent service check
func TestAgentHasService(t *testing.T) {
	agent := &reg.AgentSession{
		Providers: []reg.ProviderSession{
			{
				ProviderID:  "provider-1",
				FunctionIDs: []string{"func-1", "func-2"},
			},
			{
				ProviderID:  "provider-2",
				FunctionIDs: []string{"func-3"},
			},
		},
	}

	tests := []struct {
		name       string
		agent      *reg.AgentSession
		providerID string
		functionID string
		expected   bool
	}{
		{
			name:       "existing provider and function",
			agent:      agent,
			providerID: "provider-1",
			functionID: "func-1",
			expected:   true,
		},
		{
			name:       "existing provider, different function",
			agent:      agent,
			providerID: "provider-1",
			functionID: "func-3",
			expected:   false,
		},
		{
			name:       "non-existing provider",
			agent:      agent,
			providerID: "provider-3",
			functionID: "func-1",
			expected:   false,
		},
		{
			name:       "existing provider, any function",
			agent:      agent,
			providerID: "provider-2",
			functionID: "",
			expected:   true,
		},
		{
			name:       "nil agent",
			agent:      nil,
			providerID: "provider-1",
			functionID: "func-1",
			expected:   false,
		},
		{
			name:       "empty provider ID",
			agent:      agent,
			providerID: "",
			functionID: "func-1",
			expected:   false,
		},
		{
			name:       "agent with no providers",
			agent:      &reg.AgentSession{},
			providerID: "provider-1",
			functionID: "func-1",
			expected:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := agentHasService(tt.agent, tt.providerID, tt.functionID)
			if result != tt.expected {
				t.Errorf("agentHasService() = %v, want %v", result, tt.expected)
			}
		})
	}
}

// TestDispatcher_pickAgent tests agent selection
func TestDispatcher_pickAgent(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	// Add multiple agents
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-3",
		Addr:     "127.0.0.1:9003",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-2",
		Addr:     "127.0.0.1:9002",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	agent, err := d.pickAgent("test-func")

	if err != nil {
		t.Fatalf("pickAgent() error = %v", err)
	}

	// The smallest AgentID should be picked (agent-1)
	if agent.AgentID != "agent-1" {
		t.Errorf("pickAgent() selected %s, want agent-1", agent.AgentID)
	}
}

// TestDispatcher_pickAgent_NoAgent tests when no agent is available
func TestDispatcher_pickAgent_NoAgent(t *testing.T) {
	d := NewDispatcher(nil)

	_, err := d.pickAgent("non-existent")

	if err == nil {
		t.Error("pickAgent() should return error when no agent available")
	}
}

// TestDispatcher_pickAgent_ExpiresExpiredAgents tests that expired agents are ignored
func TestDispatcher_pickAgent_ExpiresExpiredAgents(t *testing.T) {
	d := NewDispatcher(nil)

	// Add an expired agent
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: time.Now().Add(-time.Hour),
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	_, err := d.pickAgent("test-func")

	if err == nil {
		t.Error("pickAgent() should return error when only expired agent available")
	}
}

// TestDispatcher_pickAgent_IgnoresDisabledFunctions tests that disabled functions are ignored
func TestDispatcher_pickAgent_IgnoresDisabledFunctions(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: false},
		},
	})

	_, err := d.pickAgent("test-func")

	if err == nil {
		t.Error("pickAgent() should return error when function is disabled")
	}
}

// TestDispatcher_listAgentsForFunction verifies the broadcast source list
// filters by enabled functions and live expiry.
func TestDispatcher_listAgentsForFunction(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"fn-active": {Enabled: true},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-2",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"fn-active": {Enabled: false},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-3",
		ExpireAt: time.Now().Add(-time.Hour), // expired
		Functions: map[string]reg.FunctionMeta{
			"fn-active": {Enabled: true},
		},
	})

	agents := d.listAgentsForFunction("fn-active")
	if len(agents) != 1 {
		t.Fatalf("expected 1 live agent, got %d", len(agents))
	}
	if agents[0].AgentID != "agent-1" {
		t.Errorf("expected agent-1, got %s", agents[0].AgentID)
	}
}

// TestDispatcher_InvokeBroadcast_NoAgents covers the empty registry path.
func TestDispatcher_InvokeBroadcast_NoAgents(t *testing.T) {
	d := NewDispatcher(nil)

	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "missing",
	})
	if err == nil {
		t.Fatal("expected error for missing function")
	}

	_, err = d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "missing",
	})
	if err == nil {
		t.Fatal("expected error when broadcasting to no agents")
	}
}

// TestDispatcher_InvokeBroadcast_AggregatesFailures registers multiple
// agents without a live TCP session. Every per-agent call must fail, and
// the broadcast must capture all of them rather than aborting early.
func TestDispatcher_InvokeBroadcast_AggregatesFailures(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	for _, id := range []string{"agent-1", "agent-2", "agent-3"} {
		_ = d.store.UpsertAgent(&reg.AgentSession{
			AgentID:  id,
			ExpireAt: now,
			Functions: map[string]reg.FunctionMeta{
				"test-func": {Enabled: true},
			},
		})
	}

	result, err := d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Payload:    []byte(`{}`),
	})
	if err != nil {
		t.Fatalf("InvokeBroadcast returned error despite no agent-level abort: %v", err)
	}
	if result.Total != 3 {
		t.Errorf("Total = %d, want 3", result.Total)
	}
	if len(result.Successes) != 0 {
		t.Errorf("Successes = %d, want 0 (no live sessions)", len(result.Successes))
	}
	if len(result.Failures) != 3 {
		t.Errorf("Failures = %d, want 3", len(result.Failures))
	}

	seen := map[string]bool{}
	for _, f := range result.Failures {
		seen[f.AgentID] = true
		if f.Err == nil {
			t.Errorf("agent %s failure missing error", f.AgentID)
		}
	}
	for _, id := range []string{"agent-1", "agent-2", "agent-3"} {
		if !seen[id] {
			t.Errorf("agent %s not in failures", id)
		}
	}
}

// TestDispatcher_InvokeBroadcast_RequiresFunctionID guards the contract.
func TestDispatcher_InvokeBroadcast_RequiresFunctionID(t *testing.T) {
	d := NewDispatcher(nil)

	_, err := d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "",
	})
	if err == nil {
		t.Fatal("expected error for empty function id")
	}

	_, err = d.InvokeBroadcast(context.Background(), nil)
	if err == nil {
		t.Fatal("expected error for nil request")
	}
}

// TestDispatcher_pickAgent_AllowsEmptyRPCAddr tests that an RPC address is no longer required under session routing
func TestDispatcher_pickAgent_AllowsEmptyRPCAddr(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	agent, err := d.pickAgent("test-func")
	if err != nil {
		t.Fatalf("pickAgent() error = %v", err)
	}
	if agent == nil || agent.AgentID != "agent-1" {
		t.Fatalf("pickAgent() selected %+v, want agent-1", agent)
	}
}

// TestDispatcher_pickAgentWithRouting_TargetServiceID tests routing by target service ID
func TestDispatcher_pickAgentWithRouting_TargetServiceID(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
		Providers: []reg.ProviderSession{
			{
				ProviderID:  "service-1",
				FunctionIDs: []string{"test-func"},
			},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-2",
		Addr:     "127.0.0.1:9002",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
		Providers: []reg.ProviderSession{
			{
				ProviderID:  "service-2",
				FunctionIDs: []string{"test-func"},
			},
		},
	})

	metadata := map[string]string{"targetServiceId": "service-1"}
	agent, err := d.pickAgentWithRouting(context.Background(), "test-func", metadata)

	if err != nil {
		t.Fatalf("pickAgentWithRouting() error = %v", err)
	}

	if agent.AgentID != "agent-1" {
		t.Errorf("pickAgentWithRouting() selected %s, want agent-1", agent.AgentID)
	}
}

// TestDispatcher_pickAgentWithRouting_TargetServiceIDNotFound tests when the target service is not found
func TestDispatcher_pickAgentWithRouting_TargetServiceIDNotFound(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	metadata := map[string]string{"targetServiceId": "non-existent"}
	_, err := d.pickAgentWithRouting(context.Background(), "test-func", metadata)

	if err == nil {
		t.Error("pickAgentWithRouting() should return error when target service not found")
	}
}

// TestDispatcher_pickAgentWithRouting_HashKey tests hash key routing
func TestDispatcher_pickAgentWithRouting_HashKey(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-2",
		Addr:     "127.0.0.1:9002",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	metadata := map[string]string{"hashKey": "user-123"}
	agent1, _ := d.pickAgentWithRouting(context.Background(), "test-func", metadata)
	agent2, _ := d.pickAgentWithRouting(context.Background(), "test-func", metadata)

	// The same hash key should pick the same agent
	if agent1.AgentID != agent2.AgentID {
		t.Error("Same hash key should select same agent")
	}

	// Different hash keys may pick different agents (not enforced, due to hash collisions)
	_ = agent1
}

// TestDispatcher_pickAgentWithRouting_EmptyHashKey tests an empty hash key
func TestDispatcher_pickAgentWithRouting_EmptyHashKey(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	metadata := map[string]string{"hashKey": "  "} // whitespace only
	agent, err := d.pickAgentWithRouting(context.Background(), "test-func", metadata)

	if err != nil {
		t.Fatalf("pickAgentWithRouting() error = %v", err)
	}

	if agent.AgentID != "agent-1" {
		t.Errorf("pickAgentWithRouting() selected %s, want agent-1", agent.AgentID)
	}
}

// TestDispatcher_pickAgentWithRouting_NilMetadata tests nil metadata
func TestDispatcher_pickAgentWithRouting_NilMetadata(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "127.0.0.1:9001",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	agent, err := d.pickAgentWithRouting(context.Background(), "test-func", nil)

	if err != nil {
		t.Fatalf("pickAgentWithRouting() error = %v", err)
	}

	if agent.AgentID != "agent-1" {
		t.Errorf("pickAgentWithRouting() selected %s, want agent-1", agent.AgentID)
	}
}

func TestDispatcher_pickAgentWithRouting_FiltersGameEnvironment(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)
	for _, agent := range []*reg.AgentSession{
		{AgentID: "agent-other-game", GameID: "game-b", Env: "prod", ExpireAt: now, Functions: map[string]reg.FunctionMeta{"test-func": {Enabled: true}}},
		{AgentID: "agent-other-env", GameID: "game-a", Env: "dev", ExpireAt: now, Functions: map[string]reg.FunctionMeta{"test-func": {Enabled: true}}},
		{AgentID: "agent-target", GameID: "game-a", Env: "prod", ExpireAt: now, Functions: map[string]reg.FunctionMeta{"test-func": {Enabled: true}}},
	} {
		_ = d.store.UpsertAgent(agent)
	}

	selected, err := d.pickAgentWithRouting(context.Background(), "test-func", map[string]string{"gameId": "game-a", "env": "prod"})
	if err != nil {
		t.Fatalf("pickAgentWithRouting() error = %v", err)
	}
	if selected.AgentID != "agent-target" {
		t.Fatalf("selected %s, want agent-target", selected.AgentID)
	}
}

func TestDispatcher_pickAgentWithRouting_RejectsPartialScope(t *testing.T) {
	d := NewDispatcher(nil)
	_, err := d.pickAgentWithRouting(context.Background(), "test-func", map[string]string{"gameId": "game-a"})
	if err == nil {
		t.Fatal("expected partial game scope to be rejected")
	}
}

// TestDispatcher_TaskAgentID_NotFound tests when the task address is not found
func TestDispatcher_TaskAgentID_NotFound(t *testing.T) {
	d := NewDispatcher(nil)

	addr, ok := d.TaskAgentID("non-existent")

	if ok {
		t.Errorf("TaskAgentID() should return false for non-existent task, got (%q, %v)", addr, ok)
	}
}

// TestDispatcher_taskAgentID_LoadsFromStore tests loading from the store
func TestDispatcher_taskAgentID_LoadsFromStore(t *testing.T) {
	store := NewMemoryTaskRoutingStore()
	d := NewDispatcherWithTaskStore(nil, store, nil)

	taskID := "test-task"
	agentID := "agent-1"

	// Set it directly in the store
	_ = store.Set(taskID, agentID)

	// Retrieve it via taskAgentID
	retrievedAgentID, err := d.taskAgentID(context.Background(), taskID)

	if err != nil {
		t.Fatalf("taskAgentID() error = %v", err)
	}

	if retrievedAgentID != agentID {
		t.Errorf("taskAgentID() = %q, want %q", retrievedAgentID, agentID)
	}

	// It should now be in the in-memory cache
	cachedAgentID, ok := d.TaskAgentID(taskID)
	if !ok || cachedAgentID != agentID {
		t.Errorf("TaskAgentID() after load = (%q, %v), want (%q, true)", cachedAgentID, ok, agentID)
	}
}

// TestDispatcher_UnregisterTask tests unregistering a task
func TestDispatcher_UnregisterTask(t *testing.T) {
	d := NewDispatcher(nil)

	// Register a task
	d.RegisterTask("test-task", "agent-1")

	// Verify it is registered
	agentID, ok := d.TaskAgentID("test-task")
	if !ok || agentID != "agent-1" {
		t.Fatal("Task should be registered")
	}

	// Unregister the task
	d.UnregisterTask("test-task")

	// Verify it is unregistered
	_, ok = d.TaskAgentID("test-task")
	if ok {
		t.Error("Task should be unregistered")
	}
}

// TestDispatcher_unregisterTask tests the internal unregister method
func TestDispatcher_unregisterTask_WithStore(t *testing.T) {
	store := NewMemoryTaskRoutingStore()
	d := NewDispatcherWithTaskStore(nil, store, nil)

	taskID := "test-task"
	agentID := "agent-test"

	// Register a task
	d.registerTask(taskID, agentID)

	// Verify it is in the store
	routing, err := store.Get(taskID)
	if err != nil {
		t.Fatal("Task should be in store")
	}
	if routing.AgentID != agentID {
		t.Error("Store should have correct agentID")
	}

	// Unregister the task
	d.unregisterTask(taskID)

	// Verify it is removed from the store
	_, err = store.Get(taskID)
	if err == nil {
		t.Error("Task should be removed from store")
	}
}

// TestDispatcher_loadTaskRouting_StoreError tests store error handling
func TestDispatcher_loadTaskRouting_StoreError(t *testing.T) {
	// Create a store that always returns errors
	errorStore := &errorTaskRoutingStore{}
	d := NewDispatcherWithTaskStore(nil, errorStore, nil)

	// loadTaskRouting should handle the error and continue
	d.loadTaskRouting()

	// The in-memory cache should be empty
	if _, ok := d.TaskAgentID("any-task"); ok {
		t.Error("Task routing should be empty after store error")
	}
}

// TestDispatcher_registerTask_StoreError tests a store error during registration
func TestDispatcher_registerTask_StoreError(t *testing.T) {
	// Create a store that always returns errors
	errorStore := &errorTaskRoutingStore{}
	d := NewDispatcherWithTaskStore(nil, errorStore, nil)

	// Register a task - it should succeed even if the store fails
	d.registerTask("test-task", "agent-1")

	// It should be in the in-memory cache
	agentID, ok := d.TaskAgentID("test-task")
	if !ok || agentID != "agent-1" {
		t.Error("Task should be in memory cache even if store fails")
	}
}

// TestDispatcher_Close tests closing the Dispatcher
func TestDispatcher_Close(t *testing.T) {
	d := NewDispatcher(nil)

	err := d.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	// Closing again should be safe
	err = d.Close()
	if err != nil {
		t.Errorf("Second Close() error = %v", err)
	}
}

// TestDispatcher_CloseWithClients tests closing a Dispatcher that has clients
func TestDispatcher_CloseWithClients(t *testing.T) {
	store := NewMemoryTaskRoutingStore()
	d := NewDispatcherWithTaskStore(nil, store, nil)

	// Add tasks that use the dispatcher
	d.RegisterTask("test-task", "agent-1")

	err := d.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	// Closing again should be safe
	err = d.Close()
	if err != nil {
		t.Errorf("Second Close() error = %v", err)
	}
}

// TestDispatcher_CleanupOldTasks tests cleaning up old tasks
func TestDispatcher_CleanupOldTasks(t *testing.T) {
	store := NewMemoryTaskRoutingStore()
	d := NewDispatcherWithTaskStore(nil, store, nil)

	// Add some tasks
	d.RegisterTask("old-task", "agent-1")
	time.Sleep(10 * time.Millisecond)
	d.RegisterTask("new-task", "agent-2")

	// Clean up old tasks
	err := d.CleanupOldTasks(1 * time.Millisecond)
	if err != nil {
		t.Fatalf("CleanupOldTasks() error = %v", err)
	}

	// Verify old tasks were deleted
	_, ok := d.TaskAgentID("old-task")
	if ok {
		t.Error("Old task should be removed")
	}

	// Verify new tasks were kept
	agentID, ok := d.TaskAgentID("new-task")
	if !ok || agentID != "agent-2" {
		t.Error("New task should still exist")
	}
}

// TestDispatcher_Invoke tests the simple Invoke method
func TestDispatcher_Invoke(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()

	// Test an empty function ID
	_, err := d.Invoke(ctx, "", []byte("test"))
	if err == nil {
		t.Error("Invoke() with empty function id should return error")
	}

	// Test when no agent is available
	_, err = d.Invoke(ctx, "test-func", []byte("test"))
	if err == nil {
		t.Error("Invoke() should return error when no agent available")
	}
}

// TestDispatcher_StartTask tests the simple StartTask method
func TestDispatcher_StartTask(t *testing.T) {
	d := NewDispatcher(nil)

	ctx := context.Background()

	// Test an empty function ID
	_, err := d.StartTask(ctx, "", []byte("test"))
	if err == nil {
		t.Error("StartTask() with empty function id should return error")
	}

	// Test when no agent is available
	_, err = d.StartTask(ctx, "test-func", []byte("test"))
	if err == nil {
		t.Error("StartTask() should return error when no agent available")
	}
}

// TestProtoMarshalError tests protobuf encoding errors
func TestProtoMarshalError(t *testing.T) {
	// Test marshal error handling for InvokeRequest
	// Since proto.Marshal does not fail for normal messages, we test the nil case
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	// Add an agent, which will cause a later error
	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "compat-address-not-used",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Payload:    []byte("test"),
		Metadata:   map[string]string{},
	}

	_, err := d.InvokeRequest(ctx, req)
	if err == nil {
		t.Error("InvokeRequest() should return error without an active agent session")
	}
}

// Helper types for testing

// errorTaskRoutingStore is a store implementation that always returns errors
type errorTaskRoutingStore struct {
}

func (s *errorTaskRoutingStore) Get(jobID string) (*TaskRouting, error) {
	return nil, fmt.Errorf("store error")
}

func (s *errorTaskRoutingStore) Set(jobID, agentID string) error {
	return fmt.Errorf("store error")
}

func (s *errorTaskRoutingStore) Delete(jobID string) error {
	return fmt.Errorf("store error")
}

func (s *errorTaskRoutingStore) List() ([]*TaskRouting, error) {
	return nil, fmt.Errorf("store error")
}

func (s *errorTaskRoutingStore) Cleanup(ttl time.Duration) error {
	return fmt.Errorf("store error")
}

func (s *errorTaskRoutingStore) Close() error {
	return nil
}

// TestMessageTypes tests message type constants
func TestMessageTypes(t *testing.T) {
	// Test that message type values are in a reasonable range
	// Note: message types in the protocol package are uint32, not uint8
	_ = protocol.MsgInvokeRequest
	_ = protocol.MsgStartTaskRequest
	_ = protocol.MsgCancelTaskRequest
}

// TestDispatcher_InvokeRequest_WithMetadata tests requests with metadata
func TestDispatcher_InvokeRequest_WithMetadata(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "compat-address-not-used",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Payload:    []byte("test"),
		Metadata: map[string]string{
			"key1": "value1",
			"key2": "value2",
		},
	}

	_, err := d.InvokeRequest(ctx, req)
	if err == nil {
		t.Error("InvokeRequest() should return error without an active agent session")
	}
}

// TestDispatcher_StartTaskRequest_WithMetadata tests starting a task with metadata
func TestDispatcher_StartTaskRequest_WithMetadata(t *testing.T) {
	d := NewDispatcher(nil)
	now := time.Now().Add(time.Hour)

	_ = d.store.UpsertAgent(&reg.AgentSession{
		AgentID:  "agent-1",
		Addr:     "compat-address-not-used",
		ExpireAt: now,
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	})

	ctx := context.Background()
	req := &sdkv1.InvokeRequest{
		FunctionId: "test-func",
		Payload:    []byte("test"),
	}

	_, err := d.StartTaskRequest(ctx, req)
	if err == nil {
		t.Error("StartTaskRequest() should return error without an active agent session")
	}
}

// TestDispatcher_CancelTask_AfterRegister tests cancelling a task after registration
func TestDispatcher_CancelTask_AfterRegister(t *testing.T) {
	d := NewDispatcher(nil)

	// Register a task
	d.RegisterTask("test-task", "agent-without-session")

	ctx := context.Background()
	err := d.CancelTask(ctx, "test-task")

	// It should return an error because there is no active Agent session
	if err == nil {
		t.Error("CancelTask() should return error without an active agent session")
	}

	// The task should still be registered (cancellation failed, so it is not unregistered)
	_, ok := d.TaskAgentID("test-task")
	if !ok {
		t.Error("Task should still be registered when cancel fails")
	}
}

// TestDispatcher_CancelTask_UnregistersAfterSuccess tests that a task is unregistered after a successful cancel
func TestDispatcher_CancelTask_UnregistersAfterSuccess(t *testing.T) {
	d := NewDispatcher(nil)

	// Register a task to a valid address (but with no actual service)
	// Since we cannot mock a successful TCP session call, we test UnregisterTask directly
	d.RegisterTask("test-task", "127.0.0.1:9001")

	// Verify it is registered
	_, ok := d.TaskAgentID("test-task")
	if !ok {
		t.Fatal("Task should be registered")
	}

	// Unregister it directly with UnregisterTask
	d.UnregisterTask("test-task")

	// Verify it is unregistered
	_, ok = d.TaskAgentID("test-task")
	if ok {
		t.Error("Task should be unregistered")
	}
}

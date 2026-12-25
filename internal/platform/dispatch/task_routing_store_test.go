package dispatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

func TestFileTaskRoutingStore_PersistsAcrossInstances(t *testing.T) {
	dataDir := t.TempDir()

	store1, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore: %v", err)
	}

	if err := store1.Set("task-1", "agent-1"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	store2, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore (second): %v", err)
	}

	routing, err := store2.Get("task-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got, want := routing.AgentID, "agent-1"; got != want {
		t.Fatalf("AgentID=%q want %q", got, want)
	}
}

func TestFileTaskRoutingStore_Cleanup(t *testing.T) {
	dataDir := t.TempDir()
	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore: %v", err)
	}

	if err := store.Set("task-old", "agent-old"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	if err := store.Cleanup(1 * time.Millisecond); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}

	routings, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := len(routings); got != 0 {
		t.Fatalf("len(List)=%d want 0", got)
	}
}

func TestDispatcher_LoadsTaskRoutingFromStore(t *testing.T) {
	dataDir := t.TempDir()
	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore: %v", err)
	}

	if err := store.Set("task-2", "agent-2"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	d := NewDispatcherWithTaskStore(nil, store, nil)
	if got, ok := d.TaskAgentID("task-2"); !ok || got != "agent-2" {
		t.Fatalf("TaskAgentID(task-2)=(%q,%v) want (%q,true)", got, ok, "agent-2")
	}
}

func TestDispatcher_CleanupOldTasksClearsMemoryCache(t *testing.T) {
	dataDir := t.TempDir()
	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore: %v", err)
	}

	d := NewDispatcherWithTaskStore(nil, store, nil)

	d.RegisterTask("task-old", "agent-old")
	time.Sleep(10 * time.Millisecond)

	if err := d.CleanupOldTasks(1 * time.Millisecond); err != nil {
		t.Fatalf("CleanupOldTasks: %v", err)
	}

	if agentID, ok := d.TaskAgentID("task-old"); ok {
		t.Fatalf("TaskAgentID(task-old)=(%q,%v) want (_,false)", agentID, ok)
	}
}

// TestMemoryTaskRoutingStore_BasicOperations tests the basic operations of the in-memory store
func TestMemoryTaskRoutingStore_BasicOperations(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	// Test Set and Get
	err := store.Set("task-1", "agent-1")
	if err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	routing, err := store.Get("task-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	if routing.TaskID != "task-1" {
		t.Errorf("TaskID = %q, want 'task-1'", routing.TaskID)
	}
	if routing.AgentID != "agent-1" {
		t.Errorf("AgentID = %q, want 'agent-1'", routing.AgentID)
	}
}

// TestMemoryTaskRoutingStore_GetNotFound tests getting a nonexistent task
func TestMemoryTaskRoutingStore_GetNotFound(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	_, err := store.Get("nonexistent")
	if err == nil {
		t.Error("Get() should return error for nonexistent task")
	}
}

// TestMemoryTaskRoutingStore_UpdatePreservesCreatedAt tests that updates preserve the creation time
func TestMemoryTaskRoutingStore_UpdatePreservesCreatedAt(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	_ = store.Set("task-1", "agent-1")
	time.Sleep(10 * time.Millisecond)

	_ = store.Set("task-1", "agent-2")

	routing, _ := store.Get("task-1")
	originalCreatedAt := routing.CreatedAt

	time.Sleep(10 * time.Millisecond)
	_ = store.Set("task-1", "agent-3")

	routing, _ = store.Get("task-1")
	if routing.CreatedAt != originalCreatedAt {
		t.Error("CreatedAt should be preserved across updates")
	}
	if routing.AgentID != "agent-3" {
		t.Errorf("AgentID = %q, want 'agent-3'", routing.AgentID)
	}
}

// TestMemoryTaskRoutingStore_Delete tests deleting a task routing
func TestMemoryTaskRoutingStore_Delete(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	_ = store.Set("task-1", "agent-1")
	_, err := store.Get("task-1")
	if err != nil {
		t.Fatal("Task should exist before delete")
	}

	err = store.Delete("task-1")
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	_, err = store.Get("task-1")
	if err == nil {
		t.Error("Task should not exist after delete")
	}
}

// TestMemoryTaskRoutingStore_List tests listing all task routings
func TestMemoryTaskRoutingStore_List(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	_ = store.Set("task-1", "agent-1")
	_ = store.Set("task-2", "agent-2")
	_ = store.Set("task-3", "agent-3")

	list, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(list) != 3 {
		t.Errorf("List() returned %d items, want 3", len(list))
	}
}

// TestMemoryTaskRoutingStore_ListEmpty tests listing an empty store
func TestMemoryTaskRoutingStore_ListEmpty(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	list, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(list) != 0 {
		t.Errorf("List() returned %d items, want 0", len(list))
	}
}

// TestMemoryTaskRoutingStore_Cleanup tests cleaning up expired tasks.
// The clock is injected so the cutoff never races scheduler delays (the
// wall-clock form flaked on loaded runners).
func TestMemoryTaskRoutingStore_Cleanup(t *testing.T) {
	store := NewMemoryTaskRoutingStore()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetNow(func() time.Time { return clock })

	_ = store.Set("old-task", "agent-old")
	clock = clock.Add(10 * time.Millisecond)

	_ = store.Set("new-task", "agent-new")

	err := store.Cleanup(1 * time.Millisecond)
	if err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}

	// old-task should have been cleaned up
	_, err = store.Get("old-task")
	if err == nil {
		t.Error("old-task should be cleaned up")
	}

	// new-task should still exist
	_, err = store.Get("new-task")
	if err != nil {
		t.Error("new-task should still exist")
	}
}

// TestMemoryTaskRoutingStore_CleanupAll tests cleaning up all tasks
func TestMemoryTaskRoutingStore_CleanupAll(t *testing.T) {
	store := NewMemoryTaskRoutingStore()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetNow(func() time.Time { return clock })

	_ = store.Set("task-1", "agent-1")
	_ = store.Set("task-2", "agent-2")
	clock = clock.Add(10 * time.Millisecond)

	_ = store.Cleanup(1 * time.Millisecond)

	list, _ := store.List()
	if len(list) != 0 {
		t.Errorf("After cleanup, List() should return 0 items, got %d", len(list))
	}
}

// TestMemoryTaskRoutingStore_Close tests closing the store
func TestMemoryTaskRoutingStore_Close(t *testing.T) {
	store := NewMemoryTaskRoutingStore()

	err := store.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	// Closing multiple times should be safe
	err = store.Close()
	if err != nil {
		t.Errorf("Second Close() error = %v", err)
	}
}

// TestFileTaskRoutingStore_EmptyDirectory tests an empty directory
func TestFileTaskRoutingStore_EmptyDirectory(t *testing.T) {
	dataDir := t.TempDir()

	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore() error = %v", err)
	}

	// An empty directory should create an empty store
	list, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(list) != 0 {
		t.Errorf("Empty store should have 0 items, got %d", len(list))
	}
}

// TestFileTaskRoutingStore_GetNotFound tests the file store getting a nonexistent task
func TestFileTaskRoutingStore_GetNotFound(t *testing.T) {
	dataDir := t.TempDir()

	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore() error = %v", err)
	}

	_, err = store.Get("nonexistent")
	if err == nil {
		t.Error("Get() should return error for nonexistent task")
	}
}

// TestFileTaskRoutingStore_Delete tests file store deletion
func TestFileTaskRoutingStore_Delete(t *testing.T) {
	dataDir := t.TempDir()

	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore() error = %v", err)
	}

	_ = store.Set("task-1", "agent-1")
	err = store.Delete("task-1")
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// Verify the file was deleted
	filePath := filepath.Join(dataDir, "task_routing.json")
	if _, err := os.Stat(filePath); err == nil {
		// The file may still exist but be empty (empty map)
		data, _ := os.ReadFile(filePath)
		if len(data) > 10 { // at least "{}"
			t.Error("Task routing file should be empty or deleted")
		}
	}
}

// TestFileTaskRoutingStore_CleanupNoOldEntries tests cleanup when there are no old entries
func TestFileTaskRoutingStore_CleanupNoOldEntries(t *testing.T) {
	dataDir := t.TempDir()

	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore() error = %v", err)
	}

	_ = store.Set("task-1", "agent-1")

	// Cleanup with a very short TTL should delete all entries
	time.Sleep(10 * time.Millisecond)
	err = store.Cleanup(1 * time.Millisecond)
	if err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}

	list, _ := store.List()
	if len(list) != 0 {
		t.Errorf("After cleanup, all entries should be removed, got %d", len(list))
	}
}

// TestFileTaskRoutingStore_Close tests closing the file store
func TestFileTaskRoutingStore_Close(t *testing.T) {
	dataDir := t.TempDir()

	store, err := NewFileTaskRoutingStore(dataDir)
	if err != nil {
		t.Fatalf("NewFileTaskRoutingStore() error = %v", err)
	}

	err = store.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}
}

// TestPickAgentByHash tests agent selection by hash
func TestPickAgentByHash(t *testing.T) {
	agents := []*reg.AgentSession{
		{AgentID: "agent-1", Addr: "127.0.0.1:9001"},
		{AgentID: "agent-2", Addr: "127.0.0.1:9002"},
		{AgentID: "agent-3", Addr: "127.0.0.1:9003"},
	}

	// The same key should select the same agent
	agent1 := pickAgentByHash(agents, "user-123")
	agent2 := pickAgentByHash(agents, "user-123")
	agent3 := pickAgentByHash(agents, "user-456")

	if agent1.AgentID != agent2.AgentID {
		t.Error("Same key should select same agent")
	}

	// Different keys may select different agents
	// Note: hash collisions are possible, so different agents are not enforced here
	_ = agent3
}

// TestPickAgentByHash_EmptyCandidates tests an empty candidate list
func TestPickAgentByHash_EmptyCandidates(t *testing.T) {
	var agents []*reg.AgentSession

	agent := pickAgentByHash(agents, "any-key")
	if agent != nil {
		t.Error("Should return nil for empty candidates")
	}
}

// TestPickAgentByHash_SingleCandidate tests a single candidate
func TestPickAgentByHash_SingleCandidate(t *testing.T) {
	agents := []*reg.AgentSession{
		{AgentID: "agent-1", Addr: "127.0.0.1:9001"},
	}

	agent := pickAgentByHash(agents, "any-key")
	if agent == nil {
		t.Fatal("Should return agent for single candidate")
	}
	if agent.AgentID != "agent-1" {
		t.Errorf("AgentID = %q, want 'agent-1'", agent.AgentID)
	}
}

// TestPickAgentByHash_EmptyKey tests an empty key
func TestPickAgentByHash_EmptyKey(t *testing.T) {
	agents := []*reg.AgentSession{
		{AgentID: "agent-1", Addr: "127.0.0.1:9001"},
		{AgentID: "agent-2", Addr: "127.0.0.1:9002"},
	}

	agent := pickAgentByHash(agents, "")
	if agent == nil {
		t.Fatal("Should return first agent for empty key")
	}
	// An empty key should return the first agent
	if agent.AgentID != "agent-1" {
		t.Errorf("AgentID = %q, want 'agent-1'", agent.AgentID)
	}
}

// TestIsTerminalEvent tests whether an event is a terminal event
func TestIsTerminalEvent(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		expected  bool
	}{
		{"done", "done", true},
		{"completed", "completed", true},
		{"error", "error", true},
		{"failed", "failed", true},
		{"cancelled", "cancelled", true},
		{"canceled", "canceled", true},
		{"succeeded", "succeeded", true},
		{"success", "success", true},
		{"DONE", "DONE", true},
		{"progress", "progress", false},
		{"log", "log", false},
		{"", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := &sdkv1.TaskEvent{Type: tt.eventType}
			result := isTerminalEvent(evt)
			if result != tt.expected {
				t.Errorf("isTerminalEvent(%q) = %v, want %v", tt.eventType, result, tt.expected)
			}
		})
	}
}

// BenchmarkMemoryTaskRoutingStore_Set performance benchmark
func BenchmarkMemoryTaskRoutingStore_Set(b *testing.B) {
	store := NewMemoryTaskRoutingStore()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = store.Set("task-id", "agent-1")
	}
}

// BenchmarkMemoryTaskRoutingStore_Get performance benchmark
func BenchmarkMemoryTaskRoutingStore_Get(b *testing.B) {
	store := NewMemoryTaskRoutingStore()
	_ = store.Set("task-id", "agent-1")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = store.Get("task-id")
	}
}

// BenchmarkPickAgentByHash performance benchmark
func BenchmarkPickAgentByHash(b *testing.B) {
	agents := make([]*reg.AgentSession, 100)
	for i := 0; i < 100; i++ {
		agents[i] = &reg.AgentSession{
			AgentID: string(rune('a' + i)),
			Addr:    "127.0.0.1:9001",
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = pickAgentByHash(agents, "test-key")
	}
}

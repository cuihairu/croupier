package registry

import (
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// TestNewMetricsStore tests creating a MetricsStore
func TestNewMetricsStore(t *testing.T) {
	store := NewMetricsStore()
	if store == nil {
		t.Fatal("NewMetricsStore() should return non-nil store")
	}
	if store.entries == nil {
		t.Error("entries should be initialized")
	}
	if store.byAgent == nil {
		t.Error("byAgent should be initialized")
	}
	if store.config.MaxMemoryEntries != 10 {
		t.Errorf("MaxMemoryEntries = %d, want 10", store.config.MaxMemoryEntries)
	}
	if store.config.MaxTotalEntries != 2000 {
		t.Errorf("MaxTotalEntries = %d, want 2000", store.config.MaxTotalEntries)
	}
}

// TestMetricsStore_Add_GetLatest tests adding and getting the latest metrics
func TestMetricsStore_Add_GetLatest(t *testing.T) {
	store := NewMetricsStore()

	// create a test report
	report := &opsv1.MetricsReport{
		Cpu: &opsv1.CpuMetrics{UsagePercent: 50.0},
	}

	// add the report
	store.Add("agent1", report)

	// get the latest report
	entry, ok := store.GetLatest("agent1")
	if !ok {
		t.Fatal("GetLatest() should return true for existing agent")
	}
	if entry == nil {
		t.Fatal("GetLatest() should return non-nil entry")
	}
	if entry.AgentID != "agent1" {
		t.Errorf("AgentID = %s, want 'agent1'", entry.AgentID)
	}

	// test a non-existent agent
	_, ok = store.GetLatest("nonexistent")
	if ok {
		t.Error("GetLatest() should return false for non-existent agent")
	}
}

// TestMetricsStore_Add_EmptyValues tests empty-value handling
func TestMetricsStore_Add(t *testing.T) {
	store := NewMetricsStore()
	report := &opsv1.MetricsReport{}

	// empty agentID should be ignored
	store.Add("", report)
	if len(store.ListAgents()) != 0 {
		t.Error("Add with empty agentID should not add entry")
	}

	// nil report should be ignored
	store.Add("agent1", nil)
	if len(store.ListAgents()) != 0 {
		t.Error("Add with nil report should not add entry")
	}

	// both empty
	store.Add("", nil)
	if len(store.ListAgents()) != 0 {
		t.Error("Add with both empty should not add entry")
	}

	// test getting with an empty agentID
	_, ok := store.GetLatest("")
	if ok {
		t.Error("GetLatest with empty agentID should return false")
	}
}

// TestMetricsStore_GetAgentMetrics tests getting all metrics of an agent
func TestMetricsStore_GetAgentMetrics(t *testing.T) {
	store := NewMetricsStore()

	// add multiple reports
	report1 := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: 10.0}}
	report2 := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: 20.0}}
	report3 := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: 30.0}}

	store.Add("agent1", report1)
	time.Sleep(5 * time.Millisecond) // ensure timestamps differ
	store.Add("agent1", report2)
	time.Sleep(5 * time.Millisecond)
	store.Add("agent1", report3)

	// get all metrics
	metrics := store.GetAgentMetrics("agent1", 0)
	if len(metrics) != 3 {
		t.Errorf("GetAgentMetrics() = %d entries, want 3", len(metrics))
	}

	// test limit
	metrics = store.GetAgentMetrics("agent1", 2)
	if len(metrics) != 2 {
		t.Errorf("GetAgentMetrics(limit=2) = %d entries, want 2", len(metrics))
	}

	// test empty agentID
	metrics = store.GetAgentMetrics("", 0)
	if metrics != nil {
		t.Error("GetAgentMetrics with empty agentID should return nil")
	}

	// test a non-existent agent
	metrics = store.GetAgentMetrics("nonexistent", 0)
	if metrics != nil {
		t.Error("GetAgentMetrics for non-existent agent should return nil")
	}
}

// TestMetricsStore_GetAllMetrics tests getting all metrics
func TestMetricsStore_GetAllMetrics(t *testing.T) {
	store := NewMetricsStore()

	report1 := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: 10.0}}
	report2 := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: 20.0}}

	store.Add("agent1", report1)
	store.Add("agent2", report2)

	// get all metrics - limit=0 means unlimited
	metrics := store.GetAllMetrics(time.Time{}, 100) // use a large limit instead of 0
	if len(metrics) < 2 {
		t.Errorf("GetAllMetrics() = %d entries, want at least 2", len(metrics))
	}

	// test limit
	metrics = store.GetAllMetrics(time.Time{}, 1)
	if len(metrics) != 1 {
		t.Errorf("GetAllMetrics(limit=1) = %d entries, want 1", len(metrics))
	}

	// test since filtering
	since := time.Now().Add(-time.Hour)
	metrics = store.GetAllMetrics(since, 100)
	if len(metrics) < 2 {
		t.Errorf("GetAllMetrics(since=1hour ago) = %d entries, want at least 2", len(metrics))
	}

	// test a future since (should return empty)
	since = time.Now().Add(time.Hour)
	metrics = store.GetAllMetrics(since, 100)
	if len(metrics) != 0 {
		t.Error("GetAllMetrics with future since should return empty")
	}
}

// TestMetricsStore_ListAgents tests listing all agents
func TestMetricsStore_ListAgents(t *testing.T) {
	store := NewMetricsStore()

	// empty store
	agents := store.ListAgents()
	if len(agents) != 0 {
		t.Errorf("ListAgents() of empty store = %d, want 0", len(agents))
	}

	// add agents
	store.Add("agent1", &opsv1.MetricsReport{})
	store.Add("agent2", &opsv1.MetricsReport{})
	store.Add("agent3", &opsv1.MetricsReport{})

	agents = store.ListAgents()
	if len(agents) != 3 {
		t.Errorf("ListAgents() = %d agents, want 3", len(agents))
	}

	// verify all agent IDs are contained
	agentMap := make(map[string]bool)
	for _, agent := range agents {
		agentMap[agent] = true
	}
	if !agentMap["agent1"] || !agentMap["agent2"] || !agentMap["agent3"] {
		t.Error("ListAgents() should contain all agent IDs")
	}
}

// TestMetricsStore_Clear tests clearing agent metrics
func TestMetricsStore_Clear(t *testing.T) {
	store := NewMetricsStore()

	// add metrics
	store.Add("agent1", &opsv1.MetricsReport{})
	store.Add("agent1", &opsv1.MetricsReport{})
	store.Add("agent2", &opsv1.MetricsReport{})

	// clear agent1
	store.Clear("agent1")

	// verify agent1 is cleared
	_, ok := store.GetLatest("agent1")
	if ok {
		t.Error("agent1 should be cleared")
	}

	// verify agent2 still exists
	_, ok = store.GetLatest("agent2")
	if !ok {
		t.Error("agent2 should still exist")
	}

	// verify the list no longer contains agent1
	agents := store.ListAgents()
	if len(agents) != 1 || agents[0] != "agent2" {
		t.Errorf("ListAgents() after Clear = %v, want [agent2]", agents)
	}

	// test clearing an empty agentID (should be a no-op)
	store.Clear("")
	// verify agent2 still exists
	_, ok = store.GetLatest("agent2")
	if !ok {
		t.Error("Clear with empty agentID should be no-op")
	}

	// test clearing a non-existent agent
	store.Clear("nonexistent")
	// verify agent2 still exists
	_, ok = store.GetLatest("agent2")
	if !ok {
		t.Error("Clear non-existent agent should be safe")
	}
}

// TestMetricsStore_Prune tests pruning old metrics
func TestMetricsStore_Prune(t *testing.T) {
	store := NewMetricsStore()

	// add some metrics
	for i := 0; i < 5; i++ {
		report := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: float64(i)}}
		store.Add("agent1", report)
	}

	// wait a short while
	time.Sleep(10 * time.Millisecond)

	// add one more metric
	report := &opsv1.MetricsReport{Cpu: &opsv1.CpuMetrics{UsagePercent: 99.0}}
	store.Add("agent2", report)

	// prune everything older than 1ms
	store.Prune(1 * time.Millisecond)

	// all of agent1's metrics should be pruned (all older than 10ms)
	_, ok := store.GetLatest("agent1")
	if ok {
		t.Error("agent1 metrics should be pruned")
	}

	// agent2 should still exist (just added)
	_, ok = store.GetLatest("agent2")
	if !ok {
		t.Error("agent2 metrics should still exist after prune")
	}

	// test invalid parameters
	store.Prune(0)
	store.Prune(-1)
	// verify agent2 still exists
	_, ok = store.GetLatest("agent2")
	if !ok {
		t.Error("Prune with invalid duration should be safe")
	}
}

// TestNewSystemInfoCache tests creating SystemInfoCache
func TestNewSystemInfoCache(t *testing.T) {
	cache := NewSystemInfoCache()
	if cache == nil {
		t.Fatal("NewSystemInfoCache() should return non-nil cache")
	}
	if cache.infos == nil {
		t.Error("infos should be initialized")
	}
}

// TestSystemInfoCache_Set_Get tests setting and getting system info
func TestSystemInfoCache_Set_Get(t *testing.T) {
	cache := NewSystemInfoCache()

	info := &opsv1.SystemInfo{
		Hostname:     "test-host",
		Os:           "linux",
		Arch:         "amd64",
		CpuCores:     4,
		AgentVersion: "1.0.0",
	}

	// set the info
	cache.Set("agent1", info)

	// get the info
	retrieved, ok := cache.Get("agent1")
	if !ok {
		t.Fatal("Get() should return true for existing agent")
	}
	if retrieved == nil {
		t.Fatal("Get() should return non-nil info")
	}
	if retrieved.Hostname != "test-host" {
		t.Errorf("Hostname = %s, want 'test-host'", retrieved.Hostname)
	}

	// test empty agentID
	cache.Set("", info)
	_, ok = cache.Get("")
	if ok {
		t.Error("Get/Set with empty agentID should not work")
	}

	// test nil info
	cache.Set("agent2", nil)
	_, ok = cache.Get("agent2")
	if ok {
		t.Error("Set nil info should not add entry")
	}
}

// TestSystemInfoCache_List tests listing all system info
func TestSystemInfoCache_List(t *testing.T) {
	cache := NewSystemInfoCache()

	// empty cache
	infos := cache.List()
	if len(infos) != 0 {
		t.Errorf("List() of empty cache = %d, want 0", len(infos))
	}

	// add multiple agents
	info1 := &opsv1.SystemInfo{Hostname: "host1"}
	info2 := &opsv1.SystemInfo{Hostname: "host2"}
	info3 := &opsv1.SystemInfo{Hostname: "host3"}

	cache.Set("agent1", info1)
	cache.Set("agent2", info2)
	cache.Set("agent3", info3)

	infos = cache.List()
	if len(infos) != 3 {
		t.Errorf("List() = %d infos, want 3", len(infos))
	}

	// verify all agents are contained
	if _, ok := infos["agent1"]; !ok {
		t.Error("List() should contain agent1")
	}
	if _, ok := infos["agent2"]; !ok {
		t.Error("List() should contain agent2")
	}
	if _, ok := infos["agent3"]; !ok {
		t.Error("List() should contain agent3")
	}
}

// TestSystemInfoCache_Remove tests removing system info
func TestSystemInfoCache_Remove(t *testing.T) {
	cache := NewSystemInfoCache()

	info := &opsv1.SystemInfo{Hostname: "test"}
	cache.Set("agent1", info)

	// remove
	cache.Remove("agent1")

	// verify removed
	_, ok := cache.Get("agent1")
	if ok {
		t.Error("agent1 should be removed")
	}

	// test removing with an empty agentID
	cache.Set("agent2", info)
	cache.Remove("")
	_, ok = cache.Get("agent2")
	if !ok {
		t.Error("Remove with empty agentID should be no-op")
	}

	// test removing a non-existent agent
	cache.Remove("nonexistent")
	// verify agent2 still exists
	_, ok = cache.Get("agent2")
	if !ok {
		t.Error("Remove non-existent agent should be safe")
	}
}

// TestSystemInfoCache_Prune tests pruning the system info cache
func TestSystemInfoCache_Prune(t *testing.T) {
	cache := NewSystemInfoCache()

	// add some info
	info1 := &opsv1.SystemInfo{Hostname: "host1"}
	cache.Set("agent1", info1)

	// wait a short while
	time.Sleep(10 * time.Millisecond)

	info2 := &opsv1.SystemInfo{Hostname: "host2"}
	cache.Set("agent2", info2)

	// prune all entries older than 1ms
	cache.Prune(1 * time.Millisecond)

	// agent1 should be pruned
	_, ok := cache.Get("agent1")
	if ok {
		t.Error("agent1 should be pruned")
	}

	// agent2 should still exist
	_, ok = cache.Get("agent2")
	if !ok {
		t.Error("agent2 should still exist after prune")
	}

	// test invalid parameters
	cache.Prune(0)
	cache.Prune(-1)
	_, ok = cache.Get("agent2")
	if !ok {
		t.Error("Prune with invalid duration should be safe")
	}
}

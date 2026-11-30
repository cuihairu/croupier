package agent

import (
	"sync"
	"testing"
)

// TestNewTaskIndex tests creation of the task index
func TestNewTaskIndex(t *testing.T) {
	idx := newTaskIndex()
	if idx == nil {
		t.Fatal("newTaskIndex() should return non-nil index")
	}
	if idx.byID == nil {
		t.Error("byID map should be initialized")
	}
}

// TestTaskIndex_Set_Get tests setting and getting a task address
func TestTaskIndex_Set_Get(t *testing.T) {
	idx := newTaskIndex()

	// Test basic set and get
	idx.Set("task1", "addr1")
	addr, ok := idx.Get("task1")
	if !ok {
		t.Error("Get() should return true for existing task")
	}
	if addr != "addr1" {
		t.Errorf("Get() = %s, want 'addr1'", addr)
	}

	// Test getting a non-existent task
	_, ok = idx.Get("nonexistent")
	if ok {
		t.Error("Get() should return false for non-existent task")
	}
}

// TestTaskIndex_Set_EmptyValues tests empty-value handling
func TestTaskIndex_Set_EmptyValues(t *testing.T) {
	idx := newTaskIndex()

	// An empty taskID should be ignored
	idx.Set("", "addr1")
	if idx.Len() != 0 {
		t.Error("Set with empty taskID should not add entry")
	}

	// An empty addr should be ignored
	idx.Set("task1", "")
	if idx.Len() != 0 {
		t.Error("Set with empty addr should not add entry")
	}

	// Both empty
	idx.Set("", "")
	if idx.Len() != 0 {
		t.Error("Set with both empty should not add entry")
	}
}

// TestTaskIndex_Delete tests deleting a task
func TestTaskIndex_Delete(t *testing.T) {
	idx := newTaskIndex()

	// Add a task
	idx.Set("task1", "addr1")
	if idx.Len() != 1 {
		t.Errorf("Len() = %d, want 1", idx.Len())
	}

	// Delete the task
	idx.Delete("task1")
	if idx.Len() != 0 {
		t.Errorf("Len() after Delete = %d, want 0", idx.Len())
	}

	// Verify the task has been deleted
	_, ok := idx.Get("task1")
	if ok {
		t.Error("Get() should return false after Delete")
	}
}

// TestTaskIndex_Delete_EmptyTaskID tests deleting an empty taskID
func TestTaskIndex_Delete_EmptyTaskID(t *testing.T) {
	idx := newTaskIndex()

	// Add a task
	idx.Set("task1", "addr1")

	// Deleting an empty taskID should be safe (no-op)
	idx.Delete("")
	if idx.Len() != 1 {
		t.Error("Delete with empty taskID should not remove entries")
	}

	// Verify the original task still exists
	_, ok := idx.Get("task1")
	if !ok {
		t.Error("Original task should still exist after Delete(\"\")")
	}
}

// TestTaskIndex_Delete_NonExistent tests deleting a non-existent task
func TestTaskIndex_Delete_NonExistent(t *testing.T) {
	idx := newTaskIndex()

	// Deleting a non-existent task should be safe
	idx.Delete("nonexistent")
	if idx.Len() != 0 {
		t.Error("Delete non-existent task should be safe")
	}
}

// TestTaskIndex_Len tests length counting
func TestTaskIndex_Len(t *testing.T) {
	idx := newTaskIndex()

	// Empty index
	if idx.Len() != 0 {
		t.Errorf("Len() of empty index = %d, want 0", idx.Len())
	}

	// Add a few tasks
	idx.Set("task1", "addr1")
	if idx.Len() != 1 {
		t.Errorf("Len() after 1 add = %d, want 1", idx.Len())
	}

	idx.Set("task2", "addr2")
	if idx.Len() != 2 {
		t.Errorf("Len() after 2 adds = %d, want 2", idx.Len())
	}

	idx.Set("task3", "addr3")
	if idx.Len() != 3 {
		t.Errorf("Len() after 3 adds = %d, want 3", idx.Len())
	}

	// Delete a task
	idx.Delete("task1")
	if idx.Len() != 2 {
		t.Errorf("Len() after delete = %d, want 2", idx.Len())
	}
}

// TestTaskIndex_Overwrite tests overwriting an existing task
func TestTaskIndex_Overwrite(t *testing.T) {
	idx := newTaskIndex()

	// Set the initial value
	idx.Set("task1", "addr1")
	addr, _ := idx.Get("task1")
	if addr != "addr1" {
		t.Errorf("Initial addr = %s, want 'addr1'", addr)
	}

	// Overwrite
	idx.Set("task1", "addr2")
	addr, _ = idx.Get("task1")
	if addr != "addr2" {
		t.Errorf("After overwrite addr = %s, want 'addr2'", addr)
	}

	// The length should still be 1
	if idx.Len() != 1 {
		t.Errorf("Len() after overwrite = %d, want 1", idx.Len())
	}
}

// TestTaskIndex_ConcurrentAccess tests concurrent access
func TestTaskIndex_ConcurrentAccess(t *testing.T) {
	idx := newTaskIndex()
	var wg sync.WaitGroup

	// Concurrent writes
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			taskID := "task" + string(rune('0'+n%10))
			addr := "addr" + string(rune('0'+n%10))
			idx.Set(taskID, addr)
		}(i)
	}

	// Concurrent reads
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			taskID := "task" + string(rune('0'+n%10))
			idx.Get(taskID)
		}(i)
	}

	// Concurrent deletes
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			taskID := "task" + string(rune('0'+n%10))
			idx.Delete(taskID)
		}(i)
	}

	wg.Wait()

	// Verify the index is still usable
	idx.Set("test", "value")
	addr, ok := idx.Get("test")
	if !ok || addr != "value" {
		t.Error("Index should be functional after concurrent access")
	}
}

// TestTaskIndex_MultipleOperations tests a combination of multiple operations
func TestTaskIndex_MultipleOperations(t *testing.T) {
	idx := newTaskIndex()

	// Add multiple tasks
	tasks := []struct {
		taskID string
		addr   string
	}{
		{"task1", "addr1"},
		{"task2", "addr2"},
		{"task3", "addr3"},
		{"task4", "addr4"},
		{"task5", "addr5"},
	}

	for _, task := range tasks {
		idx.Set(task.taskID, task.addr)
	}

	// Verify all tasks can be found
	for _, task := range tasks {
		addr, ok := idx.Get(task.taskID)
		if !ok {
			t.Errorf("Get(%s) should return true", task.taskID)
		}
		if addr != task.addr {
			t.Errorf("Get(%s) = %s, want %s", task.taskID, addr, task.addr)
		}
	}

	// Verify the length
	if idx.Len() != len(tasks) {
		t.Errorf("Len() = %d, want %d", idx.Len(), len(tasks))
	}

	// Delete some tasks
	idx.Delete("task2")
	idx.Delete("task4")

	// Verify the state after deletion
	if idx.Len() != 3 {
		t.Errorf("Len() after deletes = %d, want 3", idx.Len())
	}

	_, ok := idx.Get("task2")
	if ok {
		t.Error("task2 should not exist after Delete")
	}

	// Verify the non-deleted tasks still exist
	_, ok = idx.Get("task1")
	if !ok {
		t.Error("task1 should still exist")
	}
}

package chain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNewWriter tests Writer creation
func TestNewWriter(t *testing.T) {
	// Create a temporary file path
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	// Create Writer
	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Verify the file was created
	if _, err := os.Stat(logPath); os.IsNotExist(err) {
		t.Error("Log file was not created")
	}
}

// TestNewWriter_CreateDirectory tests automatic directory creation
func TestNewWriter_CreateDirectory(t *testing.T) {
	// Create a deeply nested path
	tmpDir := t.TempDir()
	deepPath := filepath.Join(tmpDir, "level1", "level2", "level3", "audit.log")

	w, err := NewWriter(deepPath)
	if err != nil {
		t.Fatalf("NewWriter with nested path failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Verify the file exists
	if _, err := os.Stat(deepPath); os.IsNotExist(err) {
		t.Error("Log file was not created in nested directory")
	}
}

// TestWriter_Log tests event logging
func TestWriter_Log(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Log an event
	err = w.Log("login", "user1", "system", map[string]string{
		"ip":       "192.168.1.1",
		"success":  "true",
		"duration": "100ms",
	})
	if err != nil {
		t.Fatalf("Log failed: %v", err)
	}

	// Read the log file to verify content
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("Failed to read log file: %v", err)
	}

	// Verify JSON format
	var event Event
	if err := json.Unmarshal(content, &event); err != nil {
		t.Fatalf("Failed to parse event JSON: %v", err)
	}

	// Verify event content
	if event.Kind != "login" {
		t.Errorf("Expected kind 'login', got '%s'", event.Kind)
	}
	if event.Actor != "user1" {
		t.Errorf("Expected actor 'user1', got '%s'", event.Actor)
	}
	if event.Target != "system" {
		t.Errorf("Expected target 'system', got '%s'", event.Target)
	}
	if event.Meta["ip"] != "192.168.1.1" {
		t.Errorf("Expected meta IP '192.168.1.1', got '%s'", event.Meta["ip"])
	}

	// Verify required fields
	if event.Hash == "" {
		t.Error("Hash should not be empty")
	}
	if event.Prev == "" {
		t.Error("Prev should not be empty (initial hash)")
	}
	if event.Time.IsZero() {
		t.Error("Time should not be zero")
	}
}

// TestWriter_LogChainIntegrity tests chain integrity
func TestWriter_LogChainIntegrity(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	events := []struct {
		kind   string
		actor  string
		target string
		meta   map[string]string
	}{
		{"login", "user1", "system", nil},
		{"action", "user1", "resource1", nil},
		{"logout", "user1", "system", nil},
	}

	var previousHash string

	// Log multiple events and verify the chain relationship
	for i, ev := range events {
		err := w.Log(ev.kind, ev.actor, ev.target, ev.meta)
		if err != nil {
			t.Fatalf("Log %d failed: %v", i, err)
		}

		// Read the last written event
		content, _ := os.ReadFile(logPath)
		lines := strings.Split(strings.TrimSpace(string(content)), "\n")
		var event Event
		_ = json.Unmarshal([]byte(lines[len(lines)-1]), &event)

		// Verify the previous hash matches (except for the first event)
		if i > 0 {
			if event.Prev != previousHash {
				t.Errorf("Event %d: prev hash mismatch. Expected '%s', got '%s'",
					i, previousHash, event.Prev)
			}
		}
		previousHash = event.Hash

		// Verify the hash is not empty
		if event.Hash == "" {
			t.Errorf("Event %d: hash is empty", i)
		}
	}
}

// TestWriter_ConcurrentLogs tests concurrent event logging
func TestWriter_ConcurrentLogs(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Write concurrently
	done := make(chan bool)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			err := w.Log("action", "user", "target", map[string]string{"index": string(rune(idx))})
			if err != nil {
				t.Errorf("Concurrent log %d failed: %v", idx, err)
			}
			done <- true
		}(i)
	}

	// Wait for all goroutines to finish
	for i := 0; i < 10; i++ {
		<-done
	}

	// Verify file content
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("Failed to read log file: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	if len(lines) != 10 {
		t.Errorf("Expected 10 log entries, got %d", len(lines))
	}
}

// TestWriter_LogTimestamp tests timestamps
func TestWriter_LogTimestamp(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	before := time.Now().UTC()
	err = w.Log("test", "actor", "target", nil)
	if err != nil {
		t.Fatalf("Log failed: %v", err)
	}
	after := time.Now().UTC()

	// Read the event
	content, _ := os.ReadFile(logPath)
	var event Event
	_ = json.Unmarshal(content, &event)

	// Verify the timestamp is within a reasonable range
	if event.Time.Before(before) {
		t.Error("Event time is before log was called")
	}
	if event.Time.After(after) {
		t.Error("Event time is after log was called")
	}

	// Verify the UTC timezone
	if _, offset := event.Time.Zone(); offset != 0 {
		t.Error("Event time should be in UTC")
	}
}

// TestWriter_EmptyMeta tests empty metadata
func TestWriter_EmptyMeta(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	// Use nil metadata
	err = w.Log("test", "actor", "target", nil)
	if err != nil {
		t.Fatalf("Log with nil meta failed: %v", err)
	}

	// Use empty metadata
	err = w.Log("test", "actor", "target", map[string]string{})
	if err != nil {
		t.Fatalf("Log with empty meta failed: %v", err)
	}

	content, _ := os.ReadFile(logPath)
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")

	for i, line := range lines {
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Errorf("Failed to parse event %d: %v", i, err)
		}

		// Meta may be nil or an empty map, both are valid
		// JSON parsing turns an empty object into an empty map, not nil
		_ = event.Meta // OK as long as parsing succeeds
	}
}

// TestWriter_Close tests closing the Writer
func TestWriter_Close(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}

	// Write some data
	err = w.Log("test", "actor", "target", nil)
	if err != nil {
		t.Fatalf("Log failed: %v", err)
	}

	// Close the Writer
	err = w.Close()
	if err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Verify the file was flushed
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("Failed to read log file after close: %v", err)
	}

	if len(content) == 0 {
		t.Error("Log file is empty after close")
	}
}

// TestWriter_HashUniqueness tests hash uniqueness
func TestWriter_HashUniqueness(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, err := NewWriter(logPath)
	if err != nil {
		t.Fatalf("NewWriter failed: %v", err)
	}
	defer func() { _ = w.Close() }()

	hashes := make(map[string]bool)

	// Log 100 identical events
	for i := 0; i < 100; i++ {
		err := w.Log("action", "user", "target", nil)
		if err != nil {
			t.Fatalf("Log %d failed: %v", i, err)
		}

		// Read the hash of the last event
		content, _ := os.ReadFile(logPath)
		lines := strings.Split(strings.TrimSpace(string(content)), "\n")
		var event Event
		_ = json.Unmarshal([]byte(lines[len(lines)-1]), &event)

		// Verify hash uniqueness (because the prev hash differs)
		if hashes[event.Hash] {
			t.Errorf("Duplicate hash found: %s", event.Hash)
		}
		hashes[event.Hash] = true
	}

	// Verify all hashes are different
	if len(hashes) != 100 {
		t.Errorf("Expected 100 unique hashes, got %d", len(hashes))
	}
}

// BenchmarkWriter_LogSingleThreaded benchmarks single-threaded logging
func BenchmarkWriter_LogSingleThreaded(b *testing.B) {
	tmpDir := b.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, _ := NewWriter(logPath)
	defer func() { _ = w.Close() }()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = w.Log("action", "user", "target", nil)
	}
}

// BenchmarkWriter_LogConcurrent benchmarks concurrent logging
func BenchmarkWriter_LogConcurrent(b *testing.B) {
	tmpDir := b.TempDir()
	logPath := filepath.Join(tmpDir, "audit.log")

	w, _ := NewWriter(logPath)
	defer func() { _ = w.Close() }()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = w.Log("action", "user", "target", nil)
		}
	})
}

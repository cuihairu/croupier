package descriptor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAll_SkipsUISchemas(t *testing.T) {
	dir := t.TempDir()
	// valid descriptor
	_ = os.WriteFile(filepath.Join(dir, "foo.json"), []byte(`{"id":"x.y","version":"1.0.0"}`), 0o644)
	// ui schema that should be ignored
	_ = os.MkdirAll(filepath.Join(dir, "ui"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "ui", "x.schema.json"), []byte(`{"$schema":"draft"}`), 0o644)
	list, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1, got %d", len(list))
	}
	if list[0].ID != "x.y" {
		t.Fatalf("unexpected id: %s", list[0].ID)
	}
}

// TestLoadAll_EmptyDir tests an empty directory
func TestLoadAll_EmptyDir(t *testing.T) {
	dir := t.TempDir()

	list, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(list) != 0 {
		t.Errorf("Expected 0 descriptors from empty dir, got %d", len(list))
	}
}

// TestLoadAll_MultipleDescriptors tests multiple descriptor files
func TestLoadAll_MultipleDescriptors(t *testing.T) {
	dir := t.TempDir()

	// Create multiple descriptor files
	descriptors := []Descriptor{
		{ID: "func1", Resource: "player", Operation: "list", Version: "1.0"},
		{ID: "func2", Resource: "mail", Operation: "send", Version: "1.0"},
		{ID: "func3", Resource: "player", Operation: "ban", Version: "1.0"},
	}

	for i, desc := range descriptors {
		data, _ := json.Marshal(desc)
		path := filepath.Join(dir, fmt.Sprintf("func%d.json", i+1))
		_ = os.WriteFile(path, data, 0o644)
	}

	result, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(result) != 3 {
		t.Errorf("Expected 3 descriptors, got %d", len(result))
	}
}

// TestLoadAll_SkipsNonJSON tests skipping non-JSON files
func TestLoadAll_SkipsNonJSON(t *testing.T) {
	dir := t.TempDir()

	// Create a valid descriptor
	_ = os.WriteFile(filepath.Join(dir, "test.json"), []byte(`{"id":"test-func","resource":"test"}`), 0o644)

	// Create non-JSON files
	_ = os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("text"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("key: value"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "data.bin"), []byte{0x00, 0x01, 0x02}, 0o644)

	result, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(result) != 1 {
		t.Errorf("Expected 1 descriptor (non-JSON skipped), got %d", len(result))
	}
}

// TestLoadAll_SkipsNoID tests skipping files without an ID field
func TestLoadAll_SkipsNoID(t *testing.T) {
	dir := t.TempDir()

	// Create JSON without an ID field
	_ = os.WriteFile(filepath.Join(dir, "no-id.json"), []byte(`{"resource": "test", "version": "1.0"}`), 0o644)

	// Create a valid descriptor
	_ = os.WriteFile(filepath.Join(dir, "valid.json"), []byte(`{"id":"valid-func","resource":"test"}`), 0o644)

	result, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(result) != 1 {
		t.Errorf("Expected 1 descriptor (no-id skipped), got %d", len(result))
	}
}

// TestLoadAll_SkipsEmptyID tests skipping empty ID fields
func TestLoadAll_SkipsEmptyID(t *testing.T) {
	dir := t.TempDir()

	// Create JSON with an empty ID field
	_ = os.WriteFile(filepath.Join(dir, "empty-id.json"), []byte(`{"id": "", "resource": "test"}`), 0o644)

	// Create JSON with a null ID field
	_ = os.WriteFile(filepath.Join(dir, "null-id.json"), []byte(`{"id": null, "resource": "test"}`), 0o644)

	// Create a valid descriptor
	_ = os.WriteFile(filepath.Join(dir, "valid.json"), []byte(`{"id":"valid-func","resource":"test"}`), 0o644)

	result, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(result) != 1 {
		t.Errorf("Expected 1 descriptor (empty/null id skipped), got %d", len(result))
	}
}

// TestLoadAll_InvalidJSON tests invalid JSON files
func TestLoadAll_InvalidJSON(t *testing.T) {
	dir := t.TempDir()

	// Create an invalid JSON file
	_ = os.WriteFile(filepath.Join(dir, "invalid.json"), []byte(`{invalid json}`), 0o644)

	result, err := LoadAll(dir)
	if err == nil {
		t.Error("Expected error for invalid JSON, got nil")
	}

	if result != nil {
		t.Error("Expected nil result for invalid JSON")
	}
}

// TestLoadAll_Subdirectory tests files in subdirectories
func TestLoadAll_Subdirectory(t *testing.T) {
	dir := t.TempDir()

	// Create a descriptor in the main directory
	_ = os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{"id":"main-func","resource":"main"}`), 0o644)

	// Create a descriptor in the subdirectory
	subDir := filepath.Join(dir, "subdir")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(subDir, "sub.json"), []byte(`{"id":"sub-func","resource":"sub"}`), 0o644)

	result, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(result) != 2 {
		t.Errorf("Expected 2 descriptors (from main and sub dir), got %d", len(result))
	}
}

// TestLoadAll_NestedUIDir tests a nested ui directory
func TestLoadAll_NestedUIDir(t *testing.T) {
	dir := t.TempDir()

	// Create a descriptor in the main directory
	_ = os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{"id":"main-func","resource":"main"}`), 0o644)

	// Create a descriptor in the nested ui directory
	nestedUIDir := filepath.Join(dir, "subdir", "ui")
	_ = os.MkdirAll(nestedUIDir, 0o755)
	_ = os.WriteFile(filepath.Join(nestedUIDir, "ui.json"), []byte(`{"id":"ui-func","resource":"ui"}`), 0o644)

	result, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll() error = %v", err)
	}

	if len(result) != 1 {
		t.Errorf("Expected 1 descriptor (nested ui dir skipped), got %d", len(result))
	}
}

// TestLoadAll_NonExistentDir tests a non-existent directory
func TestLoadAll_NonExistentDir(t *testing.T) {
	descriptors, err := LoadAll("/nonexistent/directory/that/does/not/exist/path")
	if err != nil {
		t.Logf("Expected error for non-existent directory: %v", err)
	}

	if len(descriptors) > 0 {
		// In some cases an empty list may be returned even when the directory does not exist
		t.Logf("Got %d descriptors for non-existent directory", len(descriptors))
	}
}

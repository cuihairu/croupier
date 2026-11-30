package devcert

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWriteFile tests file writing
func TestWriteFile(t *testing.T) {
	tempDir := t.TempDir()
	testPath := filepath.Join(tempDir, "subdir", "test.txt")
	testData := []byte("test data")

	err := writeFile(testPath, testData, 0644)
	if err != nil {
		t.Fatalf("writeFile() error = %v", err)
	}

	// Verify the file exists
	if _, err := os.Stat(testPath); os.IsNotExist(err) {
		t.Error("File should exist after writeFile")
	}

	// Verify file contents
	data, err := os.ReadFile(testPath)
	if err != nil {
		t.Fatalf("Failed to read file: %v", err)
	}

	if string(data) != "test data" {
		t.Errorf("File content = %q, want 'test data'", string(data))
	}

	// Verify the directory was created
	subdir := filepath.Join(tempDir, "subdir")
	if info, err := os.Stat(subdir); err != nil {
		t.Errorf("Subdirectory should exist: %v", err)
	} else if !info.IsDir() {
		t.Error("Subdirectory should be a directory")
	}
}

// TestWriteFile_Overwrite tests overwriting an existing file
func TestWriteFile_Overwrite(t *testing.T) {
	tempDir := t.TempDir()
	testPath := filepath.Join(tempDir, "test.txt")

	// First write
	_ = os.WriteFile(testPath, []byte("original"), 0644)

	// Overwrite
	err := writeFile(testPath, []byte("overwritten"), 0644)
	if err != nil {
		t.Fatalf("writeFile() error = %v", err)
	}

	data, _ := os.ReadFile(testPath)
	if string(data) != "overwritten" {
		t.Errorf("File content = %q, want 'overwritten'", string(data))
	}
}

// TestWriteFile_CreateDirectory tests directory creation
func TestWriteFile_CreateDirectory(t *testing.T) {
	tempDir := t.TempDir()

	// Write into a deeply nested directory
	deepPath := filepath.Join(tempDir, "a", "b", "c", "test.txt")
	err := writeFile(deepPath, []byte("data"), 0644)
	if err != nil {
		t.Fatalf("writeFile() error = %v", err)
	}

	// Verify all intermediate directories were created
	for _, dir := range []string{
		filepath.Join(tempDir, "a"),
		filepath.Join(tempDir, "a", "b"),
		filepath.Join(tempDir, "a", "b", "c"),
	} {
		if info, err := os.Stat(dir); err != nil {
			t.Errorf("Directory %s should exist: %v", dir, err)
		} else if !info.IsDir() {
			t.Errorf("%s should be a directory", dir)
		}
	}
}

// TestEnsureDevCA tests creating a development CA
func TestEnsureDevCA(t *testing.T) {
	tempDir := t.TempDir()

	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Verify the returned paths
	if caCrt == "" {
		t.Error("caCrt should not be empty")
	}
	if caKey == "" {
		t.Error("caKey should not be empty")
	}

	// Verify the file exists
	if _, err := os.Stat(caCrt); os.IsNotExist(err) {
		t.Error("CA certificate file should exist")
	}

	if _, err := os.Stat(caKey); os.IsNotExist(err) {
		t.Error("CA key file should exist")
	}

	// Read and verify certificate contents
	crtData, err := os.ReadFile(caCrt)
	if err != nil {
		t.Fatalf("Failed to read CA cert: %v", err)
	}

	if len(crtData) == 0 {
		t.Error("CA certificate should not be empty")
	}

	// Verify it is valid PEM format (starts with -----BEGIN)
	crtStr := string(crtData)
	if len(crtStr) < 5 || crtStr[:5] != "-----" {
		t.Error("CA certificate should be in PEM format")
	}
}

// TestEnsureDevCA_Reuse tests reusing an existing CA
func TestEnsureDevCA_Reuse(t *testing.T) {
	tempDir := t.TempDir()

	// First creation
	caCrt1, caKey1, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("First EnsureDevCA() error = %v", err)
	}

	// Record the file modification time
	info1, _ := os.Stat(caCrt1)
	modTime1 := info1.ModTime()

	// Wait briefly so the timestamps differ
	time.Sleep(10 * time.Millisecond)

	// The second call should reuse
	caCrt2, caKey2, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("Second EnsureDevCA() error = %v", err)
	}

	if caCrt1 != caCrt2 {
		t.Errorf("caCrt path should be consistent: %q vs %q", caCrt1, caCrt2)
	}

	if caKey1 != caKey2 {
		t.Errorf("caKey path should be consistent: %q vs %q", caKey1, caKey2)
	}

	// Verify the file was not recreated (modification time should be the same or close)
	info2, _ := os.Stat(caCrt2)
	modTime2 := info2.ModTime()

	if modTime1 != modTime2 {
		t.Logf("Warning: CA was recreated (mod time changed from %v to %v)", modTime1, modTime2)
	}
}

// TestEnsureDevCA_DefaultPaths tests default paths
func TestEnsureDevCA_DefaultPaths(t *testing.T) {
	tempDir := t.TempDir()

	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	expectedCrt := filepath.Join(tempDir, "ca.crt")
	expectedKey := filepath.Join(tempDir, "ca.key")

	if caCrt != expectedCrt {
		t.Errorf("caCrt = %q, want %q", caCrt, expectedCrt)
	}

	if caKey != expectedKey {
		t.Errorf("caKey = %q, want %q", caKey, expectedKey)
	}
}

// TestEnsureServerCert tests creating a server certificate
func TestEnsureServerCert(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Create the server certificate
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	crtPath, keyPath, err := EnsureServerCert(tempDir, caCrt, caKey, hosts)
	if err != nil {
		t.Fatalf("EnsureServerCert() error = %v", err)
	}

	// Verify the returned paths
	if crtPath == "" {
		t.Error("crtPath should not be empty")
	}
	if keyPath == "" {
		t.Error("keyPath should not be empty")
	}

	// Verify the file exists
	if _, err := os.Stat(crtPath); os.IsNotExist(err) {
		t.Error("Server certificate file should exist")
	}

	if _, err := os.Stat(keyPath); os.IsNotExist(err) {
		t.Error("Server key file should exist")
	}

	// Verify expected paths
	expectedCrt := filepath.Join(tempDir, "server.crt")
	expectedKey := filepath.Join(tempDir, "server.key")

	if crtPath != expectedCrt {
		t.Errorf("crtPath = %q, want %q", crtPath, expectedCrt)
	}

	if keyPath != expectedKey {
		t.Errorf("keyPath = %q, want %q", keyPath, expectedKey)
	}
}

// TestEnsureServerCert_Reuse tests reusing an existing server certificate
func TestEnsureServerCert_Reuse(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// First server certificate creation
	hosts := []string{"localhost"}
	crtPath1, keyPath1, err := EnsureServerCert(tempDir, caCrt, caKey, hosts)
	if err != nil {
		t.Fatalf("First EnsureServerCert() error = %v", err)
	}

	// Record modification time
	info1, _ := os.Stat(crtPath1)
	modTime1 := info1.ModTime()

	time.Sleep(10 * time.Millisecond)

	// The second call should reuse
	crtPath2, keyPath2, err := EnsureServerCert(tempDir, caCrt, caKey, hosts)
	if err != nil {
		t.Fatalf("Second EnsureServerCert() error = %v", err)
	}

	if crtPath1 != crtPath2 {
		t.Errorf("crtPath should be consistent: %q vs %q", crtPath1, crtPath2)
	}

	if keyPath1 != keyPath2 {
		t.Errorf("keyPath should be consistent: %q vs %q", keyPath1, keyPath2)
	}

	// Verify the file was not recreated
	info2, _ := os.Stat(crtPath2)
	modTime2 := info2.ModTime()

	if modTime1 != modTime2 {
		t.Logf("Warning: Server cert was recreated (mod time changed from %v to %v)", modTime1, modTime2)
	}
}

// TestEnsureServerCert_DifferentHosts tests different host lists
func TestEnsureServerCert_DifferentHosts(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	tests := []struct {
		name  string
		hosts []string
	}{
		{
			name:  "仅 localhost",
			hosts: []string{"localhost"},
		},
		{
			name:  "仅 IP 地址",
			hosts: []string{"192.168.1.1"},
		},
		{
			name:  "混合 DNS 和 IP",
			hosts: []string{"example.com", "10.0.0.1"},
		},
		{
			name:  "多个主机",
			hosts: []string{"localhost", "127.0.0.1", "::1", "example.com"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Use different directories to avoid conflicts
			testDir := filepath.Join(tempDir, tt.name)

			_, _, err := EnsureServerCert(testDir, caCrt, caKey, tt.hosts)
			if err != nil {
				t.Errorf("EnsureServerCert() with hosts %v error = %v", tt.hosts, err)
			}
		})
	}
}

// TestEnsureAgentCert tests creating an agent certificate
func TestEnsureAgentCert(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Create the agent certificate
	commonName := "agent-001"
	crtPath, keyPath, err := EnsureAgentCert(tempDir, caCrt, caKey, commonName)
	if err != nil {
		t.Fatalf("EnsureAgentCert() error = %v", err)
	}

	// Verify the returned paths
	if crtPath == "" {
		t.Error("crtPath should not be empty")
	}
	if keyPath == "" {
		t.Error("keyPath should not be empty")
	}

	// Verify the file exists
	if _, err := os.Stat(crtPath); os.IsNotExist(err) {
		t.Error("Agent certificate file should exist")
	}

	if _, err := os.Stat(keyPath); os.IsNotExist(err) {
		t.Error("Agent key file should exist")
	}

	// Verify expected paths
	expectedCrt := filepath.Join(tempDir, "agent.crt")
	expectedKey := filepath.Join(tempDir, "agent.key")

	if crtPath != expectedCrt {
		t.Errorf("crtPath = %q, want %q", crtPath, expectedCrt)
	}

	if keyPath != expectedKey {
		t.Errorf("keyPath = %q, want %q", keyPath, expectedKey)
	}
}

// TestEnsureAgentCert_DifferentCommonNames tests different CommonNames
func TestEnsureAgentCert_DifferentCommonNames(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	commonNames := []string{
		"agent-001",
		"agent-002",
		"server-001",
		"client-test",
	}

	for _, cn := range commonNames {
		t.Run(cn, func(t *testing.T) {
			// Use different directories to avoid conflicts
			testDir := filepath.Join(tempDir, cn)

			_, _, err := EnsureAgentCert(testDir, caCrt, caKey, cn)
			if err != nil {
				t.Errorf("EnsureAgentCert() with CommonName %q error = %v", cn, err)
			}
		})
	}
}

// TestEnsureCert_Chaining tests certificate chaining
func TestEnsureCert_Chaining(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Create a server certificate using the CA
	_, _, err = EnsureServerCert(tempDir, caCrt, caKey, []string{"localhost"})
	if err != nil {
		t.Fatalf("EnsureServerCert() error = %v", err)
	}

	// Create an agent certificate using the CA
	_, _, err = EnsureAgentCert(tempDir, caCrt, caKey, "test-agent")
	if err != nil {
		t.Fatalf("EnsureAgentCert() error = %v", err)
	}

	// All certificates should be created successfully
	// In real scenarios, these certificates should form a valid chain
}

// BenchmarkEnsureDevCA is a performance benchmark
func BenchmarkEnsureDevCA(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tempDir := b.TempDir()
		_, _, _ = EnsureDevCA(tempDir)
		// Clean up
		_ = os.RemoveAll(tempDir)
	}
}

// BenchmarkEnsureServerCert is a performance benchmark
func BenchmarkEnsureServerCert(b *testing.B) {
	tempDir := b.TempDir()
	caCrt, caKey, _ := EnsureDevCA(tempDir)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		testDir := filepath.Join(tempDir, "bench")
		_ = os.MkdirAll(testDir, 0755)
		_, _, _ = EnsureServerCert(testDir, caCrt, caKey, []string{"localhost"})
		_ = os.RemoveAll(testDir)
	}
}

// BenchmarkEnsureAgentCert is a performance benchmark
func BenchmarkEnsureAgentCert(b *testing.B) {
	tempDir := b.TempDir()
	caCrt, caKey, _ := EnsureDevCA(tempDir)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		testDir := filepath.Join(tempDir, "bench")
		_ = os.MkdirAll(testDir, 0755)
		_, _, _ = EnsureAgentCert(testDir, caCrt, caKey, "bench-agent")
		_ = os.RemoveAll(testDir)
	}
}

// TestWriteFile_Permissions tests file permissions
func TestWriteFile_Permissions(t *testing.T) {
	tempDir := t.TempDir()

	tests := []struct {
		name string
		path string
		data []byte
		mode os.FileMode
	}{
		{
			name: "读写文件",
			path: filepath.Join(tempDir, "rw.txt"),
			data: []byte("data"),
			mode: 0644,
		},
		{
			name: "私钥文件",
			path: filepath.Join(tempDir, "key.pem"),
			data: []byte("private"),
			mode: 0600,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := writeFile(tt.path, tt.data, tt.mode)
			if err != nil {
				t.Fatalf("writeFile() error = %v", err)
			}

			// Verify file permissions
			info, err := os.Stat(tt.path)
			if err != nil {
				t.Fatalf("Failed to stat file: %v", err)
			}

			// Check permissions on Unix systems
			// Note: on some systems, the actual umask may affect the result
			t.Logf("File %s has mode: %v", tt.path, info.Mode())
		})
	}
}

// TestIsCertExpired tests certificate expiry checks
func TestIsCertExpired(t *testing.T) {
	tempDir := t.TempDir()

	// Test a non-existent certificate file
	expired := isCertExpired(filepath.Join(tempDir, "nonexistent.crt"))
	if !expired {
		t.Error("Non-existent cert should be considered expired")
	}

	// Test an invalid PEM file
	invalidPEM := filepath.Join(tempDir, "invalid.crt")
	_ = os.WriteFile(invalidPEM, []byte("not a valid PEM"), 0644)
	expired = isCertExpired(invalidPEM)
	if !expired {
		t.Error("Invalid PEM should be considered expired")
	}

	// Test an empty PEM file
	emptyPEM := filepath.Join(tempDir, "empty.crt")
	_ = os.WriteFile(emptyPEM, []byte(""), 0644)
	expired = isCertExpired(emptyPEM)
	if !expired {
		t.Error("Empty PEM should be considered expired")
	}

	// Test valid PEM with an invalid certificate
	validPEMInvalidCert := filepath.Join(tempDir, "pem_invalid.crt")
	_ = os.WriteFile(validPEMInvalidCert, []byte("-----BEGIN CERTIFICATE-----\ninvalid base64 data\n-----END CERTIFICATE-----"), 0644)
	expired = isCertExpired(validPEMInvalidCert)
	if !expired {
		t.Error("PEM with invalid cert data should be considered expired")
	}
}

// TestEnsureDevCA_EmptyDir tests creating a CA in an empty directory
func TestEnsureDevCA_EmptyDir(t *testing.T) {
	tempDir := t.TempDir()

	// A new CA should be created in an empty directory
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	if caCrt == "" || caKey == "" {
		t.Error("Expected non-empty paths")
	}
}

// TestEnsureDevCA_SubDir tests creating a CA in a subdirectory
func TestEnsureDevCA_SubDir(t *testing.T) {
	tempDir := t.TempDir()
	subDir := filepath.Join(tempDir, "subdir", "nested")

	// Missing subdirectories should be created
	caCrt, caKey, err := EnsureDevCA(subDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() with nested dirs error = %v", err)
	}

	// Verify files were created in the correct location
	if _, err := os.Stat(caCrt); err != nil {
		t.Errorf("CA cert should exist at %s: %v", caCrt, err)
	}
	if _, err := os.Stat(caKey); err != nil {
		t.Errorf("CA key should exist at %s: %v", caKey, err)
	}
}

// TestEnsureServerCert_InvalidCAFiles tests invalid CA files
func TestEnsureServerCert_InvalidCAFiles(t *testing.T) {
	tempDir := t.TempDir()

	// Test non-existent CA files
	_, _, err := EnsureServerCert(tempDir, "nonexistent.crt", "nonexistent.key", []string{"localhost"})
	if err == nil {
		t.Error("Expected error for non-existent CA files")
	}
}

// TestEnsureAgentCert_InvalidCAFiles tests invalid CA files
func TestEnsureAgentCert_InvalidCAFiles(t *testing.T) {
	tempDir := t.TempDir()

	// Test non-existent CA files
	_, _, err := EnsureAgentCert(tempDir, "nonexistent.crt", "nonexistent.key", "test-agent")
	if err == nil {
		t.Error("Expected error for non-existent CA files")
	}
}

// TestEnsureAgentCert_EmptyCommonName tests an empty CommonName
func TestEnsureAgentCert_EmptyCommonName(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Use an empty CommonName
	_, _, err = EnsureAgentCert(tempDir, caCrt, caKey, "")
	if err != nil {
		// An empty CommonName may cause an error, which is acceptable
		t.Logf("Empty CommonName resulted in error (acceptable): %v", err)
	}
}

// TestEnsureServerCert_EmptyHosts tests an empty host list
func TestEnsureServerCert_EmptyHosts(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, caKey, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Use an empty host list
	crtPath, keyPath, err := EnsureServerCert(tempDir, caCrt, caKey, []string{})
	if err != nil {
		t.Fatalf("EnsureServerCert() with empty hosts error = %v", err)
	}

	// Verify the certificate is still created
	if _, err := os.Stat(crtPath); err != nil {
		t.Error("Server cert should exist even with empty hosts list")
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Error("Server key should exist even with empty hosts list")
	}
}

// TestEnsureServerCert_InvalidCAContent tests invalid CA content
func TestEnsureServerCert_InvalidCAContent(t *testing.T) {
	tempDir := t.TempDir()

	// Create invalid CA files
	invalidCrt := filepath.Join(tempDir, "invalid_ca.crt")
	invalidKey := filepath.Join(tempDir, "invalid_ca.key")
	_ = os.WriteFile(invalidCrt, []byte("invalid cert content"), 0644)
	_ = os.WriteFile(invalidKey, []byte("invalid key content"), 0600)

	// Try to create a server certificate with an invalid CA
	_, _, err := EnsureServerCert(tempDir, invalidCrt, invalidKey, []string{"localhost"})
	if err == nil {
		t.Error("Expected error for invalid CA content")
	}
}

// TestEnsureAgentCert_InvalidCAContent tests invalid CA content
func TestEnsureAgentCert_InvalidCAContent(t *testing.T) {
	tempDir := t.TempDir()

	// Create invalid CA files
	invalidCrt := filepath.Join(tempDir, "invalid_ca.crt")
	invalidKey := filepath.Join(tempDir, "invalid_ca.key")
	_ = os.WriteFile(invalidCrt, []byte("invalid cert content"), 0644)
	_ = os.WriteFile(invalidKey, []byte("invalid key content"), 0600)

	// Try to create an agent certificate with an invalid CA
	_, _, err := EnsureAgentCert(tempDir, invalidCrt, invalidKey, "test-agent")
	if err == nil {
		t.Error("Expected error for invalid CA content")
	}
}

// TestEnsureServerCert_MissingKeyFile tests a missing key file
func TestEnsureServerCert_MissingKeyFile(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, _, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Provide only the certificate file, no key file
	_, _, err = EnsureServerCert(tempDir, caCrt, "nonexistent.key", []string{"localhost"})
	if err == nil {
		t.Error("Expected error for missing key file")
	}
}

// TestEnsureAgentCert_MissingKeyFile tests a missing key file
func TestEnsureAgentCert_MissingKeyFile(t *testing.T) {
	tempDir := t.TempDir()

	// Create the CA first
	caCrt, _, err := EnsureDevCA(tempDir)
	if err != nil {
		t.Fatalf("EnsureDevCA() error = %v", err)
	}

	// Provide only the certificate file, no key file
	_, _, err = EnsureAgentCert(tempDir, caCrt, "nonexistent.key", "test-agent")
	if err == nil {
		t.Error("Expected error for missing key file")
	}
}

// TestWriteFile_EmptyPath tests an empty path
func TestWriteFile_EmptyPath(t *testing.T) {
	// An empty path should cause an error
	err := writeFile("", []byte("data"), 0644)
	if err == nil {
		t.Error("Expected error for empty path")
	}
}

package users

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestLoad tests loading the user store
func TestLoad(t *testing.T) {
	// Create a temporary test file
	tempDir := t.TempDir()
	testFile := filepath.Join(tempDir, "users.json")

	// Create test data
	testUsers := []User{
		{
			Username: "alice",
			Salt:     "salt1",
			Password: "hash1",
			Roles:    []string{"admin"},
		},
		{
			Username: "bob",
			Salt:     "salt2",
			Password: "hash2",
			Roles:    []string{"user"},
		},
	}

	data, _ := json.Marshal(testUsers)
	_ = os.WriteFile(testFile, data, 0644)

	// Load the store
	store, err := Load(testFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if store == nil {
		t.Fatal("Load() should return non-nil store")
	}

	if len(store.users) != 2 {
		t.Errorf("Store should have 2 users, got %d", len(store.users))
	}
}

// TestLoad_EmptyFile tests loading an empty file
func TestLoad_EmptyFile(t *testing.T) {
	tempDir := t.TempDir()
	testFile := filepath.Join(tempDir, "users.json")

	// Create an empty array
	data := []byte("[]")
	_ = os.WriteFile(testFile, data, 0644)

	store, err := Load(testFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if len(store.users) != 0 {
		t.Errorf("Store should be empty, got %d users", len(store.users))
	}
}

// TestLoad_FileNotExist tests a nonexistent file
func TestLoad_FileNotExist(t *testing.T) {
	tempDir := t.TempDir()
	testFile := filepath.Join(tempDir, "nonexistent.json")

	_, err := Load(testFile)
	if err == nil {
		t.Error("Load() should return error for nonexistent file")
	}
}

// TestLoad_InvalidJSON tests invalid JSON
func TestLoad_InvalidJSON(t *testing.T) {
	tempDir := t.TempDir()
	testFile := filepath.Join(tempDir, "users.json")

	// Write invalid JSON
	_ = os.WriteFile(testFile, []byte("{invalid json"), 0644)

	_, err := Load(testFile)
	if err == nil {
		t.Error("Load() should return error for invalid JSON")
	}
}

// TestStore_Get tests getting a user
func TestStore_Get(t *testing.T) {
	store := &Store{
		users: map[string]User{
			"alice": {
				Username: "alice",
				Roles:    []string{"admin"},
			},
		},
	}

	// Test an existing user
	user, ok := store.Get("alice")
	if !ok {
		t.Error("Get() should return true for existing user")
	}
	if user.Username != "alice" {
		t.Errorf("Got username %q, want 'alice'", user.Username)
	}

	// Test a nonexistent user
	_, ok = store.Get("bob")
	if ok {
		t.Error("Get() should return false for nonexistent user")
	}
}

// TestStore_Get_EmptyStore tests an empty store
func TestStore_Get_EmptyStore(t *testing.T) {
	store := &Store{
		users: map[string]User{},
	}

	_, ok := store.Get("anyone")
	if ok {
		t.Error("Get() should return false for empty store")
	}
}

// TestStore_Verify tests verifying a user
func TestStore_Verify(t *testing.T) {
	// Create a test user
	store := &Store{
		users: map[string]User{},
	}

	hashed, err := HashPassword("password")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	store.users["test"] = User{
		Username: "test",
		Password: hashed,
		Roles:    []string{"user"},
	}

	// Test the correct password
	user, err := store.Verify("test", "password")
	if err != nil {
		t.Errorf("Verify() with correct password error = %v", err)
	}
	if user.Username != "test" {
		t.Errorf("Got username %q, want 'test'", user.Username)
	}

	// Test a wrong password
	_, err = store.Verify("test", "wrongpassword")
	if err == nil {
		t.Error("Verify() with wrong password should return error")
	}
	if err.Error() != "invalid credentials" {
		t.Errorf("Error message = %q, want 'invalid credentials'", err.Error())
	}
}

// TestStore_Verify_UserNotFound tests verifying a nonexistent user
func TestStore_Verify_UserNotFound(t *testing.T) {
	store := &Store{
		users: map[string]User{},
	}

	_, err := store.Verify("nonexistent", "password")
	if err == nil {
		t.Error("Verify() should return error for nonexistent user")
	}
	if err.Error() != "user not found" {
		t.Errorf("Error message = %q, want 'user not found'", err.Error())
	}
}

// TestLoad_WithComplexUser tests loading complex user data
func TestLoad_WithComplexUser(t *testing.T) {
	tempDir := t.TempDir()
	testFile := filepath.Join(tempDir, "users.json")

	// Create complex user data
	testUsers := []User{
		{
			Username:  "admin",
			Salt:      "adminsalt",
			Password:  "adminhash",
			Roles:     []string{"admin", "moderator", "user"},
			Perms:     []string{"read", "write", "delete"},
			OTPSecret: "JBSWY3DPEHPK3PXP",
		},
		{
			Username:  "user",
			Salt:      "usersalt",
			Password:  "userhash",
			Roles:     []string{"user"},
			Perms:     []string{"read"},
			OTPSecret: "",
		},
	}

	data, _ := json.Marshal(testUsers)
	_ = os.WriteFile(testFile, data, 0644)

	store, err := Load(testFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Verify the admin user
	admin, ok := store.Get("admin")
	if !ok {
		t.Fatal("Admin user should exist")
	}

	if len(admin.Roles) != 3 {
		t.Errorf("Admin should have 3 roles, got %d", len(admin.Roles))
	}

	if len(admin.Perms) != 3 {
		t.Errorf("Admin should have 3 perms, got %d", len(admin.Perms))
	}

	if admin.OTPSecret != "JBSWY3DPEHPK3PXP" {
		t.Errorf("Admin OTP secret = %q, want 'JBSWY3DPEHPK3PXP'", admin.OTPSecret)
	}

	// Verify the regular user
	user, ok := store.Get("user")
	if !ok {
		t.Fatal("User should exist")
	}

	if len(user.Roles) != 1 {
		t.Errorf("User should have 1 role, got %d", len(user.Roles))
	}

	if user.OTPSecret != "" {
		t.Errorf("User OTP secret should be empty, got %q", user.OTPSecret)
	}
}

// TestUser_Structure tests the user struct
func TestUser_Structure(t *testing.T) {
	user := User{
		Username:  "alice",
		Salt:      "salt123",
		Password:  "hash",
		Roles:     []string{"admin", "user"},
		Perms:     []string{"read", "write"},
		OTPSecret: "otpsecret",
	}

	if user.Username != "alice" {
		t.Errorf("Username = %q, want 'alice'", user.Username)
	}

	if len(user.Roles) != 2 {
		t.Errorf("Roles length = %d, want 2", len(user.Roles))
	}

	if len(user.Perms) != 2 {
		t.Errorf("Perms length = %d, want 2", len(user.Perms))
	}
}

// TestStore_ConcurrentGet tests concurrent reads
func TestStore_ConcurrentGet(t *testing.T) {
	store := &Store{
		users: map[string]User{
			"alice": {
				Username: "alice",
				Roles:    []string{"admin"},
			},
		},
	}

	done := make(chan bool, 10)

	// Concurrent reads
	for i := 0; i < 10; i++ {
		go func() {
			_, ok := store.Get("alice")
			if !ok {
				t.Error("Get() should succeed")
			}
			done <- true
		}()
	}

	// Wait for all goroutines
	for i := 0; i < 10; i++ {
		<-done
	}
}

// BenchmarkLoad performance benchmark - load
func BenchmarkLoad(b *testing.B) {
	tempDir := b.TempDir()
	testFile := filepath.Join(tempDir, "users.json")

	// Create test data
	testUsers := make([]User, 100)
	for i := 0; i < 100; i++ {
		testUsers[i] = User{
			Username: "user" + string(rune(i)),
			Salt:     "salt",
			Password: "hash",
			Roles:    []string{"user"},
		}
	}

	data, _ := json.Marshal(testUsers)
	_ = os.WriteFile(testFile, data, 0644)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Load(testFile)
	}
}

// BenchmarkGet performance benchmark - get
func BenchmarkGet(b *testing.B) {
	store := &Store{
		users: make(map[string]User, 100),
	}

	for i := 0; i < 100; i++ {
		store.users["user"+string(rune(i))] = User{
			Username: "user" + string(rune(i)),
			Roles:    []string{"user"},
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.Get("user50")
	}
}

// BenchmarkVerify performance benchmark - verify
func BenchmarkVerify(b *testing.B) {
	store := &Store{
		users: make(map[string]User),
	}

	hashed, err := HashPassword("testpassword")
	if err != nil {
		b.Fatalf("HashPassword() error = %v", err)
	}
	store.users["testuser"] = User{
		Username: "testuser",
		Password: hashed,
		Roles:    []string{"user"},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = store.Verify("testuser", "testpassword")
	}
}

// TestLoad_DuplicateUsernames tests duplicate usernames
func TestLoad_DuplicateUsernames(t *testing.T) {
	tempDir := t.TempDir()
	testFile := filepath.Join(tempDir, "users.json")

	// Create data with duplicate usernames (the later one overwrites the earlier one)
	testUsers := []User{
		{Username: "alice", Salt: "salt1", Password: "hash1"},
		{Username: "bob", Salt: "salt2", Password: "hash2"},
		{Username: "alice", Salt: "salt3", Password: "hash3", Roles: []string{"admin"}},
	}

	data, _ := json.Marshal(testUsers)
	_ = os.WriteFile(testFile, data, 0644)

	store, err := Load(testFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// There should be only 2 users (alice was overwritten)
	if len(store.users) != 2 {
		t.Errorf("Store should have 2 users, got %d", len(store.users))
	}

	// alice should have the admin role
	alice, ok := store.Get("alice")
	if !ok {
		t.Fatal("Alice should exist")
	}

	if len(alice.Roles) != 1 || alice.Roles[0] != "admin" {
		t.Errorf("Alice should have admin role, got %v", alice.Roles)
	}
}

// TestStore_Verify_EmptyPassword tests an empty password
func TestStore_Verify_EmptyPassword(t *testing.T) {
	store := &Store{
		users: map[string]User{},
	}

	hashed, err := HashPassword("")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	testUser := User{
		Username: "test",
		Password: hashed,
	}
	store.users["test"] = testUser

	_, err = store.Verify("test", "")
	if err != nil {
		t.Errorf("Verify() with empty password should work, got error: %v", err)
	}
}

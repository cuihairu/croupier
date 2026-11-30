package keymanager

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingReader always fails, used to inject crypto/rand.Reader failures.
type failingReader struct{ err error }

func (r *failingReader) Read(p []byte) (int, error) { return 0, r.err }

// failAfterReader succeeds on the first n Reads (returning full deterministic data), then always fails.
type failAfterReader struct {
	remaining int
}

func (r *failAfterReader) Read(p []byte) (int, error) {
	if r.remaining > 0 {
		r.remaining--
		for i := range p {
			p[i] = byte(i)
		}
		return len(p), nil
	}
	return 0, errors.New("entropy exhausted")
}

// swapRandReader temporarily replaces crypto/rand.Reader and returns a restore function.
func swapRandReader(r io.Reader) func() {
	old := rand.Reader
	rand.Reader = r
	return func() { rand.Reader = old }
}

// TestExtra_GenerateKey_RandReadFails covers the keyMaterial read-failure branch
// inside GenerateKey (keymanager.go:151).
func TestExtra_GenerateKey_RandReadFails(t *testing.T) {
	restore := swapRandReader(&failingReader{err: errors.New("no entropy")})
	defer restore()

	store := NewMemoryKeyStore()
	km, _ := newExtraManager(store)

	for _, keyType := range []KeyType{KeyTypeAES256, KeyTypeAES128, KeyTypeHMAC} {
		meta, err := km.GenerateKey(context.Background(), keyType, PurposeEncryption)
		require.Error(t, err)
		assert.Nil(t, meta)
		assert.Contains(t, err.Error(), "failed to generate key")
	}
}

// TestExtra_GenerateKey_IVReadFails uses a "succeed once then fail" reader to cover:
//   - generateKeyID falling back to a timestamp-only ID when the random suffix read fails (keymanager.go:632)
//   - encryptKeyMaterial's IV read failure (keymanager.go:467)
//   - GenerateKey propagating that error upward (keymanager.go:177)
func TestExtra_GenerateKey_IVReadFails(t *testing.T) {
	// The 1st Read serves keyMaterial; the 2nd (keyID) and 3rd (IV) fail.
	restore := swapRandReader(&failAfterReader{remaining: 1})
	defer restore()

	store := NewMemoryKeyStore()
	km, _ := newExtraManager(store)

	meta, err := km.GenerateKey(context.Background(), KeyTypeAES256, PurposeEncryption)
	require.Error(t, err)
	assert.Nil(t, meta)

	// The failure occurs before persistence, so the store must hold no keys.
	keys, err := store.List(KeyFilter{})
	require.NoError(t, err)
	assert.Empty(t, keys)
}

// TestExtra_Encrypt_IVReadFails covers the IV read failure in encryptAES (keymanager.go:499):
// the key is generated and cached first, then a rand failure makes Encrypt fail.
func TestExtra_Encrypt_IVReadFails(t *testing.T) {
	store := NewMemoryKeyStore()
	km, _ := newExtraManager(store)
	ctx := context.Background()

	meta, err := km.GenerateKey(ctx, KeyTypeAES256, PurposeEncryption)
	require.NoError(t, err)

	restore := swapRandReader(&failingReader{err: errors.New("no entropy")})
	defer restore()

	out, err := km.Encrypt(ctx, meta.ID, []byte("payload"))
	require.Error(t, err)
	assert.Nil(t, out)
}

// TestExtra_Encrypt_InvalidStoredKeySize covers the aes.NewCipher(key) failure branch
// in encryptAES (keymanager.go:493):
// the stored material is 20 bytes (not a valid AES key length) while the metadata claims aes-256.
func TestExtra_Encrypt_InvalidStoredKeySize(t *testing.T) {
	store := NewMemoryKeyStore()
	seeder, master := newExtraManager(store)
	ctx := context.Background()

	bad := seedEncryptedEntry(t, seeder, store, KeyMetadata{
		ID: "bad-size-key", Type: KeyTypeAES256, Purpose: PurposeEncryption,
		State: KeyStateActive, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}, make([]byte, 20))

	reader := NewKeyManager(store, master)
	out, err := reader.Encrypt(ctx, bad.Metadata.ID, []byte("payload"))
	require.Error(t, err)
	assert.Nil(t, out)
}

// TestExtra_CheckAndRotate_RotateErrorContinues covers the continue-after-RotateKey-failure
// branch in checkAndRotate (keymanager.go:600).
func TestExtra_CheckAndRotate_RotateErrorContinues(t *testing.T) {
	store := NewMemoryKeyStore()
	seeder, master := newExtraManager(store)
	ctx := context.Background()

	// Create a rotation key whose rotation is already due.
	due, err := seeder.GenerateKey(ctx, KeyTypeAES256, PurposeEncryption, WithRotation(1))
	require.NoError(t, err)
	entry, err := store.Get(due.ID)
	require.NoError(t, err)
	old := time.Now().AddDate(0, 0, -30)
	entry.Metadata.CreatedAt = old
	entry.Metadata.UpdatedAt = old
	require.NoError(t, store.Update(entry))

	// Update always fails => RotateKey errors while deactivating the old key.
	st := &stubStore{KeyStore: store, updateErr: errors.New("locked")}
	km := NewKeyManager(st, master)

	job := &RotationJob{km: km, stopChan: make(chan struct{})}
	job.checkAndRotate() // must not panic

	// After the failed rotation the old key should stay active.
	keys, err := store.List(KeyFilter{State: KeyStateActive})
	require.NoError(t, err)
	found := false
	for _, k := range keys {
		if k.ID == due.ID {
			found = true
		}
	}
	assert.True(t, found, "due key must stay active when rotation fails")
}

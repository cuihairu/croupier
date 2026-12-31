package vault

// Additional vault tests: construction defaults (path / passphrase env / TTL / clock), Build going through
// registry closures and local.Name, the KDF failure arm of Unlock (N=0 in storage), loadOrCreate with corrupt
// JSON / unsupported format / path occupied by a directory / un-creatable parent directory, Read with decryption
// failure and illegal paths, the rename failure arm of persist, plus the env source's default prefix / Lock /
// illegal path.
//
// Honestly skipped:
//   - rand.Read failure arms (local.go 129-131/136-138/308-309/323-324 and nonce
//     generation): the crypto/rand entropy source is not injectable, so failure cannot be reproduced.
//   - newAEAD's NewGCM failure arm (363-364): the aes block size is always 16, GCM construction always succeeds.
//   - newAEAD error arms inside Unlock/Read/Write/Delete (125-126/207-208/233-234/
//     280-281): the session key is always scryptKeyLen=32 bytes, so aes.NewCipher always succeeds.
//   - persist's json.Marshal error arm (329-330): all localFile fields are serializable.
//   - persist's bufio Writer.Write / Flush / Close error arms (338-340/342-344/
//     346-347): tmp is a regular file and the payload is smaller than the buffer, so write errors only
//     occur on underlying I/O failure and cannot be reproduced under regular file semantics (OpenFile
//     failure is already covered by persist_error_test).

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Build goes through registry closures: the local/env keys are actually constructed (registry.go 44-45).
func TestBuild_LocalAndEnvClosures(t *testing.T) {
	t.Setenv("VAULT_BUILD_PASS", "build-pass")
	dir := t.TempDir()
	_, err := Build(ProviderLocal, SourceOptions{Path: filepath.Join(dir, "v.json")})
	require.NoError(t, err)
	_, err = Build(ProviderEnv, SourceOptions{Prefix: "VAULT_BUILD_"})
	require.NoError(t, err)
}

// NewLocalProvider: empty path / empty passphrase env / zero TTL / nil clock all fall back to defaults
// (79-80/83-84/86-88/90-92), and Name reports local (106).
func TestNewLocalProvider_DefaultsAndName(t *testing.T) {
	t.Chdir(t.TempDir())
	p, err := NewLocalProvider(SourceOptions{})
	require.NoError(t, err)
	assert.Equal(t, DefaultLocalPath, p.path)
	assert.Equal(t, DefaultPassphraseEnv, p.passphraseEnv)
	assert.Equal(t, DefaultSessionTTL, p.ttl)
	assert.NotNil(t, p.now)
	assert.Equal(t, ProviderLocal, p.Name())
}

// NewLocalProvider: parent directory cannot be created (occupied by a regular file) → construction fails (95-96).
func TestNewLocalProvider_MkdirFail(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	_, err := NewLocalProvider(SourceOptions{Path: filepath.Join(blocker, "vault.json")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vault store dir")
}

// Unlock: invalid KDF parameters (N=0 but format validation passes) → scrypt errors (121-122).
func TestUnlock_KDFError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v.json")
	store := localFile{Version: storeVersion,
		KDF:     localKDF{Algo: "scrypt", Salt: []byte("saltsaltsaltsalt"), N: 0, R: 8, P: 1},
		Entries: map[string]localBlob{}}
	raw, err := json.Marshal(store)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	t.Setenv("VAULT_TEST_PASS", "pass")
	p, err := NewLocalProvider(SourceOptions{Path: path, PassphraseEnv: "VAULT_TEST_PASS"})
	require.NoError(t, err)
	err = p.Unlock(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vault kdf")
}

// Unlock: storage file is corrupt JSON → loadOrCreate errors (296-297).
func TestUnlock_CorruptStoreJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v.json")
	require.NoError(t, os.WriteFile(path, []byte("{not-json"), 0o600))
	t.Setenv("VAULT_TEST_PASS", "pass")
	p, err := NewLocalProvider(SourceOptions{Path: path, PassphraseEnv: "VAULT_TEST_PASS"})
	require.NoError(t, err)
	require.ErrorContains(t, p.Unlock(context.Background()), "vault store")
}

// Unlock: unsupported storage format (version mismatch) → loadOrCreate errors (299-300).
func TestUnlock_UnsupportedFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version":99,"kdf":{"algo":"scrypt","salt":"c2FsdA=="}}`), 0o600))
	t.Setenv("VAULT_TEST_PASS", "pass")
	p, err := NewLocalProvider(SourceOptions{Path: path, PassphraseEnv: "VAULT_TEST_PASS"})
	require.NoError(t, err)
	require.ErrorContains(t, p.Unlock(context.Background()), "unsupported format")
}

// Unlock: storage path occupied by a directory → a non-ENOENT read error (304-305).
func TestUnlock_StorePathIsDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v.json")
	require.NoError(t, os.Mkdir(path, 0o700))
	t.Setenv("VAULT_TEST_PASS", "pass")
	p, err := NewLocalProvider(SourceOptions{Path: path, PassphraseEnv: "VAULT_TEST_PASS"})
	require.NoError(t, err)
	require.Error(t, p.Unlock(context.Background()))
}

// Unlock: first persist fails (persist's OpenFile error) → vault creation aborts (141-143).
func TestUnlock_CreatePersistFail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v.json")
	// A directory at the temporary file path blocks OpenFile, even on
	// Windows and when running as root, without blocking the initial read.
	require.NoError(t, os.Mkdir(path+".tmp", 0o700))

	t.Setenv("VAULT_TEST_PASS", "pass")
	p, err := NewLocalProvider(SourceOptions{Path: path, PassphraseEnv: "VAULT_TEST_PASS"})
	require.NoError(t, err)
	err = p.Unlock(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vault store write")
}

// Read: entry ciphertext tampered → decryption fails (211-212).
func TestRead_DecryptFailure(t *testing.T) {
	t.Setenv("VAULT_TEST_PASS", "pass")
	p := localTestProvider(t, filepath.Join(t.TempDir(), "v.json"), 0, nil)
	unlockOK(t, p)
	require.NoError(t, p.Write(context.Background(), "a/b", "secret"))

	p.mu.Lock()
	blob := p.file.Entries["a/b"]
	blob.Data[0] ^= 0xff
	p.file.Entries["a/b"] = blob
	p.mu.Unlock()

	_, err := p.Read(context.Background(), "a/b")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vault entry")
}

// Read / Delete: illegal paths are rejected at the validation layer (193-194/265-266).
func TestReadDelete_InvalidPath(t *testing.T) {
	t.Setenv("VAULT_TEST_PASS", "pass")
	p := localTestProvider(t, filepath.Join(t.TempDir(), "v.json"), 0, nil)
	unlockOK(t, p)
	for _, bad := range []string{"", "..", "a/../b", "a//b", "/abs", " spaced"} {
		_, err := p.Read(context.Background(), bad)
		require.ErrorIs(t, err, ErrInvalidPath)
		require.ErrorIs(t, p.Delete(context.Background(), bad), ErrInvalidPath)
	}
}

// persist: target path occupied by a directory → rename fails (349-351), and Write rolls back in-memory state.
func TestWrite_RenameFailRollsBack(t *testing.T) {
	t.Setenv("VAULT_TEST_PASS", "pass")
	dir := t.TempDir()
	path := filepath.Join(dir, "v.json")
	p := localTestProvider(t, path, 0, nil)
	unlockOK(t, p)
	require.NoError(t, p.Write(context.Background(), "a", "1"))

	// Replace the original storage file with a directory of the same name: renaming onto a directory → EISDIR.
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0o700))

	err := p.Write(context.Background(), "b", "2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vault store rename")

	p.mu.Lock()
	_, hasA := p.file.Entries["a"]
	_, hasB := p.file.Entries["b"]
	p.mu.Unlock()
	assert.True(t, hasA, "既有条目保留")
	assert.False(t, hasB, "新条目回滚")
}

// newAEAD: illegal key length → aes.NewCipher errors (359-360).
func TestNewAEAD_BadKeyLen(t *testing.T) {
	_, err := newAEAD([]byte("short"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vault cipher")
}

// Env source: default prefix, Lock no-op, illegal path (26-27/40/52-53).
func TestEnvProvider_DefaultsLockInvalidPath(t *testing.T) {
	p := NewEnvProvider(SourceOptions{})
	assert.Equal(t, DefaultEnvPrefix, p.prefix)
	p.Lock()
	require.NoError(t, p.Unlock(context.Background()))
	assert.False(t, p.Locked())

	_, err := p.Read(context.Background(), "a//b")
	require.ErrorIs(t, err, ErrInvalidPath)
}

// Locked: true after the sliding TTL expires (158), and true before being unlocked (first half of 155-158).
func TestLocked_ExpiryAndBeforeUnlock(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	clock := now
	p := localTestProvider(t, filepath.Join(t.TempDir(), "v.json"), 60*time.Second, func() time.Time { return clock })
	require.True(t, p.Locked(), "未解锁即为锁定态")
	t.Setenv("VAULT_TEST_PASS", "pass")
	unlockOK(t, p)
	require.False(t, p.Locked())

	clock = now.Add(61 * time.Second)
	require.True(t, p.Locked(), "TTL 过期后重新锁定")
}

// List: a locked session reports ErrLocked (first half of 247-252).
func TestList_Locked(t *testing.T) {
	t.Setenv("VAULT_TEST_PASS", "pass")
	p := localTestProvider(t, filepath.Join(t.TempDir(), "v.json"), 0, nil)
	unlockOK(t, p)
	p.Lock()
	_, err := p.List(context.Background())
	require.ErrorIs(t, err, ErrLocked)
}

// Env List: prefix filtering also lists variables with empty values (the 74-79 branch).
func TestEnvProvider_ListFiltersPrefix(t *testing.T) {
	t.Setenv("CROUPIER_VAULT_ENV_AAA", "1")
	t.Setenv("CROUPIER_VAULT_ENV_BBB", "")
	t.Setenv("OTHER_VAULT_ENV_CCC", "1")
	p := NewEnvProvider(SourceOptions{})
	metas, err := p.List(context.Background())
	require.NoError(t, err)
	require.Len(t, metas, 2)
	assert.Equal(t, "aaa", metas[0].Path)
	assert.Equal(t, "bbb", metas[1].Path)
}

// Read: environment variable not set (including the empty string) → ErrNotFound (the 54-57 branch).
func TestEnvProvider_ReadEmptyValueNotFound(t *testing.T) {
	t.Setenv("CROUPIER_VAULT_ENV_EMPTY", "")
	p := NewEnvProvider(SourceOptions{})
	_, err := p.Read(context.Background(), "empty")
	require.ErrorIs(t, err, ErrNotFound)
}

// Delete: the env read-only source reports ErrReadOnly (64).
func TestEnvProvider_DeleteReadOnly(t *testing.T) {
	p := NewEnvProvider(SourceOptions{})
	require.ErrorIs(t, p.Delete(context.Background(), "x/y"), ErrReadOnly)
}

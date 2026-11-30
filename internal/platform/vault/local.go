package vault

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
)

// Defaults for the local encrypted store (dir/file permissions 0600/0700; the
// passphrase can only be injected via an environment variable).
const (
	DefaultLocalPath     = "data/vault.json"
	DefaultPassphraseEnv = "CROUPIER_VAULT_PASSPHRASE"
	DefaultSessionTTL    = 900 * time.Second // 15-minute sliding window
	defaultScryptN       = 32768
	defaultScryptR       = 8
	defaultScryptP       = 1
	scryptKeyLen         = 32 // AES-256
	storeVersion         = 1
	checkPlaintext       = "croupier-vault-check"
)

// LocalProvider is the local encrypted-file vault (default implementation,
// todo 4250): scrypt master-passphrase-derived key + AES-256-GCM per-entry
// encryption, stored as a single JSON file (0600). Sliding session TTL —
// every successful read/write renews it; idle timeout locks automatically
// (Read/Write return ErrLocked; the caller must Unlock again). The write path
// does a full rewrite + tmp+rename atomic persist.
type LocalProvider struct {
	path          string
	passphraseEnv string
	ttl           time.Duration
	now           func() time.Time
	logger        *slog.Logger

	mu    sync.Mutex
	key   []byte     // session key (zeroed on Lock)
	until time.Time  // session expiry instant (sliding)
	file  *localFile // in-memory state (loaded on unlock)
}

// localFile is the store file shape (v1): KDF params + check block + entry
// ciphertexts. Plaintext credentials and the passphrase never appear in any
// field.
type localFile struct {
	Version   int                  `json:"version"`
	KDF       localKDF             `json:"kdf"`
	Check     localBlob            `json:"check"`
	Entries   map[string]localBlob `json:"entries"`
	UpdatedAt time.Time            `json:"updatedAt"`
}

type localKDF struct {
	Algo string `json:"algo"`
	Salt []byte `json:"salt"`
	N    int    `json:"n"`
	R    int    `json:"r"`
	P    int    `json:"p"`
}

// localBlob is a single ciphertext blob (nonce + ciphertext; GCM has no separate tag field).
type localBlob struct {
	Nonce []byte `json:"nonce"`
	Data  []byte `json:"data"`
}

// NewLocalProvider constructs the local vault (nothing written to disk; the store is created/loaded on first Unlock).
func NewLocalProvider(opts SourceOptions) (*LocalProvider, error) {
	path := opts.Path
	if path == "" {
		path = DefaultLocalPath
	}
	passphraseEnv := opts.PassphraseEnv
	if passphraseEnv == "" {
		passphraseEnv = DefaultPassphraseEnv
	}
	ttl := opts.SessionTTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("vault store dir: %w", err)
	}
	return &LocalProvider{
		path:          path,
		passphraseEnv: passphraseEnv,
		ttl:           ttl,
		now:           now,
		logger:        slog.Default(),
	}, nil
}

func (p *LocalProvider) Name() string { return ProviderLocal }

// Unlock takes the passphrase from the master passphrase env var: missing
// passphrase → ErrPassphraseMissing; a missing store is initialized (random
// salt + check block); the passphrase is verified by deriving it via scrypt
// and opening the check block, failure → ErrPassphraseMismatch (the message
// contains no passphrase). Success = a sliding-TTL session is established.
func (p *LocalProvider) Unlock(context.Context) error {
	pass := os.Getenv(p.passphraseEnv)
	if pass == "" {
		return ErrPassphraseMissing
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	file, created, err := p.loadOrCreate()
	if err != nil {
		return err
	}
	key, err := scrypt.Key([]byte(pass), file.KDF.Salt, file.KDF.N, file.KDF.R, file.KDF.P, scryptKeyLen)
	if err != nil {
		return fmt.Errorf("vault kdf: %w", err)
	}
	aead, err := newAEAD(key)
	if err != nil {
		clear(key)
		return err
	}
	if created {
		// new store: seal the check block with the derived key and persist (later
		// Unlocks verify the passphrase by opening the check block).
		nonce := make([]byte, aead.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			clear(key)
			return fmt.Errorf("vault nonce: %w", err)
		}
		file.Check = localBlob{Nonce: nonce, Data: aead.Seal(nil, nonce, []byte(checkPlaintext), nil)}
		if err := p.persist(file, aead); err != nil {
			clear(key)
			return err
		}
	} else if _, err := aead.Open(nil, file.Check.Nonce, file.Check.Data, nil); err != nil {
		clear(key)
		return ErrPassphraseMismatch
	}
	p.key = key
	p.until = p.now().Add(p.ttl)
	p.file = file
	return nil
}

// Locked reports whether the session is locked (not unlocked or the sliding TTL has passed).
func (p *LocalProvider) Locked() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.locked()
}

func (p *LocalProvider) locked() bool {
	return p.key == nil || !p.now().Before(p.until)
}

// Lock locks immediately and zeroes the session key.
func (p *LocalProvider) Lock() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lockNow()
}

func (p *LocalProvider) lockNow() {
	if p.key != nil {
		clear(p.key)
		p.key = nil
	}
	p.until = time.Time{}
	p.file = nil
}

// session returns the session key (locked = ErrLocked); a hit slides the renewal forward.
func (p *LocalProvider) session() ([]byte, *localFile, error) {
	if p.locked() {
		return nil, nil, ErrLocked
	}
	p.until = p.now().Add(p.ttl)
	return p.key, p.file, nil
}

// Read decrypts and returns the credential plaintext.
func (p *LocalProvider) Read(_ context.Context, path string) (string, error) {
	if err := ValidatePath(path); err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key, file, err := p.session()
	if err != nil {
		return "", err
	}
	blob, ok := file.Entries[path]
	if !ok {
		return "", ErrNotFound
	}
	aead, err := newAEAD(key)
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, blob.Nonce, blob.Data, []byte(path))
	if err != nil {
		return "", fmt.Errorf("vault entry %q: %w", path, err)
	}
	return string(plain), nil
}

// Write encrypts and writes/overwrites the credential and persists atomically.
func (p *LocalProvider) Write(_ context.Context, path, value string) error {
	if err := ValidatePath(path); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key, file, err := p.session()
	if err != nil {
		return err
	}
	aead, err := newAEAD(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("vault nonce: %w", err)
	}
	file.Entries[path] = localBlob{
		Nonce: nonce,
		Data:  aead.Seal(nil, nonce, []byte(value), []byte(path)),
	}
	if err := p.persist(file, aead); err != nil {
		delete(file.Entries, path) // persist failed: roll back in-memory state to stay consistent with the store
		return err
	}
	return nil
}

// List lists credential paths and update times (no plaintext).
func (p *LocalProvider) List(_ context.Context) ([]EntryMeta, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, file, err := p.session()
	if err != nil {
		return nil, err
	}
	metas := make([]EntryMeta, 0, len(file.Entries))
	for path := range file.Entries {
		metas = append(metas, EntryMeta{Path: path, UpdatedAt: file.UpdatedAt})
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].Path < metas[j].Path })
	return metas, nil
}

// Delete deletes the credential and persists atomically.
func (p *LocalProvider) Delete(_ context.Context, path string) error {
	if err := ValidatePath(path); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key, file, err := p.session()
	if err != nil {
		return err
	}
	if _, ok := file.Entries[path]; !ok {
		return ErrNotFound
	}
	removed := file.Entries[path]
	delete(file.Entries, path)
	aead, aeadErr := newAEAD(key)
	if aeadErr != nil {
		return aeadErr
	}
	if err := p.persist(file, aead); err != nil {
		file.Entries[path] = removed // persist failed: roll back in-memory state
		return err
	}
	return nil
}

// loadOrCreate loads the store; if the file does not exist it initializes
// (random salt + empty entries, not persisted — the check block is sealed by
// Unlock with the derived key and persisted for the first time).
func (p *LocalProvider) loadOrCreate() (*localFile, bool, error) {
	raw, err := os.ReadFile(p.path)
	if err == nil {
		var file localFile
		if err := json.Unmarshal(raw, &file); err != nil {
			return nil, false, fmt.Errorf("vault store %s: %w", p.path, err)
		}
		if file.Version != storeVersion || file.KDF.Algo != "scrypt" || len(file.KDF.Salt) == 0 {
			return nil, false, fmt.Errorf("vault store %s: unsupported format", p.path)
		}
		return &file, false, nil
	}
	if !os.IsNotExist(err) {
		return nil, false, fmt.Errorf("vault store %s: %w", p.path, err)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, false, fmt.Errorf("vault salt: %w", err)
	}
	file := &localFile{
		Version: storeVersion,
		KDF:     localKDF{Algo: "scrypt", Salt: salt, N: defaultScryptN, R: defaultScryptR, P: defaultScryptP},
		Entries: map[string]localBlob{},
	}
	return file, true, nil
}

// persist reseals the check block + full rewrite (tmp+rename atomic replace,
// 0600). The check block is resealed with the current session key — after
// reopening the store with a different passphrase the old check block
// naturally fails.
func (p *LocalProvider) persist(file *localFile, aead cipher.AEAD) error {
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("vault nonce: %w", err)
	}
	file.Check = localBlob{Nonce: nonce, Data: aead.Seal(nil, nonce, []byte(checkPlaintext), nil)}
	file.UpdatedAt = p.now().UTC()
	raw, err := json.Marshal(file)
	if err != nil {
		return fmt.Errorf("vault store marshal: %w", err)
	}
	tmp := p.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("vault store write: %w", err)
	}
	w := bufio.NewWriter(f)
	if _, err := w.Write(raw); err != nil {
		f.Close()
		return fmt.Errorf("vault store write: %w", err)
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return fmt.Errorf("vault store write: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("vault store write: %w", err)
	}
	if err := os.Rename(tmp, p.path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("vault store rename: %w", err)
	}
	return nil
}

// newAEAD AES-256-GCM (key must be exactly 32 bytes, guaranteed by scryptKeyLen).
func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("vault gcm: %w", err)
	}
	return aead, nil
}

// clear zeroes key bytes (best effort; swap/residue protection is best-effort semantics).
func clear(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

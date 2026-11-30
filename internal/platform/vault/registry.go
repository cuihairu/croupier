package vault

import (
	"fmt"
	"sync"
	"time"
)

// Closed set of provider keys (registry keys; maps to config vault.provider).
const (
	// ProviderLocal local encrypted file storage (AES-256-GCM + scrypt KDF).
	ProviderLocal = "local"
	// ProviderEnv environment variable source (read-only; paths map to prefixed environment variable names).
	ProviderEnv = "env"
)

// SourceOptions carries provider construction parameters (each implementation
// takes what it needs). It maps one-to-one to the config section
// vault.providers.<key>, wired from config in the svc assembly layer.
type SourceOptions struct {
	// Path local: encrypted storage file path (empty = implementation default).
	Path string
	// PassphraseEnv local: name of the environment variable holding the master
	// passphrase (empty = implementation default; the passphrase itself never
	// lands in the config file — same approach as herald tokenEnv).
	PassphraseEnv string
	// Prefix env: environment variable name prefix (empty = implementation default).
	Prefix string
	// SessionTTL idle timeout for the unlocked session (local; <=0 = implementation default).
	SessionTTL time.Duration
	// Now is the clock (injected in unit tests; nil = time.Now).
	Now func() time.Time
}

// Factory builds a provider (registered at compile time; config selects the implementation).
type Factory func(opts SourceOptions) (Provider, error)

// Compile-time factory registry (same shape as serverstatus/outlet): adding a
// provider = registering one entry with zero business-code changes; switching
// = changing the configured registry entry.
var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

func init() {
	RegisterFactory(ProviderLocal, func(opts SourceOptions) (Provider, error) { return NewLocalProvider(opts) })
	RegisterFactory(ProviderEnv, func(opts SourceOptions) (Provider, error) { return NewEnvProvider(opts), nil })
}

// RegisterFactory registers a provider factory (same-name overwrite; tests can inject fakes).
func RegisterFactory(name string, factory Factory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = factory
}

// Lookup returns the factory for a key; nil when the key is not registered.
func Lookup(name string) Factory {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return registry[name]
}

// Build constructs a provider by registry key; unregistered keys error out (naming the known keys).
func Build(name string, opts SourceOptions) (Provider, error) {
	factory := Lookup(name)
	if factory == nil {
		return nil, fmt.Errorf("vault provider %q not registered (known: %v)", name, Names())
	}
	return factory(opts)
}

// Names returns the registered keys (for diagnostics/docs; order not guaranteed).
func Names() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(registry))
	for k := range registry {
		names = append(names, k)
	}
	return names
}

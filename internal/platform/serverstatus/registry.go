package serverstatus

import (
	"sync"
	"time"
)

// Provider keys form a closed set (registry keys; mirrors the
// serverStatus.provider config).
const (
	ProviderNoop  = "noop"
	ProviderAtlas = "atlas"
	ProviderHTTP  = "http"
)

// Options holds status-source construction parameters (each implementation
// takes what it needs; no-op ignores everything). Maps one-to-one with the
// serverStatus.providers.<key> config section, translated from config by the
// svc assembly layer.
type Options struct {
	// BaseURL is the status-source service address (required for real
	// sources such as atlas).
	BaseURL string
	// Token is the credential in plain text (injected by the svc assembly
	// layer after resolving the tokenEnv environment variable; the status
	// source package itself never reads env vars, which keeps unit tests
	// simple).
	Token string
	// Timeout is the timeout for a single query; <=0 uses the implementation
	// default.
	Timeout time.Duration
	// Atlas holds common mapping options for the Atlas REST status source
	// (path template + field mapping; shared by atlas/http, ignored by no-op
	// — see NewHTTPProvider for the http source defaults).
	Atlas AtlasOptions
}

// Factory constructs a status source (registered at compile time, selected
// by configuration).
type Factory func(opts Options) Provider

// Compile-time factory registry (structured like Outlet): adding a status
// source means registering one entry with zero changes to gate business
// code; switching sources means changing the configured registry key.
var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

func init() {
	RegisterFactory(ProviderNoop, func(Options) Provider { return NewNoopProvider() })
	RegisterFactory(ProviderAtlas, func(opts Options) Provider { return NewAtlasProvider(opts) })
	RegisterFactory(ProviderHTTP, func(opts Options) Provider { return NewHTTPProvider(opts) })
}

// RegisterFactory registers a status-source factory (same name overwrites;
// tests can inject stand-ins).
func RegisterFactory(name string, factory Factory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = factory
}

// Lookup returns the factory for a key; unregistered keys return nil.
func Lookup(name string) Factory {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return registry[name]
}

// Names returns the registered keys (for the settings dropdown and
// diagnostics; order is not guaranteed).
func Names() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(registry))
	for k := range registry {
		names = append(names, k)
	}
	return names
}

// Package drivers is the driver layer for external platform integrations (#66 Provider plugin batch 2, P0 contract).
// Three-layer model: extension = installable plugin package (catalog+release); driver = a
// compile-time built-in implementation of one call protocol (closed set openapi/webhook);
// provider = a configured instance of a driver (carried by installation+runtime binding). Runtime
// truth lives in extension bindings; this package only holds the compile-time registry -- see
// docs/design/provider-plugin-design.md §5.3 for the unified registry decision.
//
// The interface semantics are narrowed from the archived internal/platform/provider.Provider
// (Call's JSON pass-through semantics are the driver Call prototype): Kind/Call/Close, with Init
// folded into the factory (invalid config returns an error there). IsEnabled/SupportedMethods are
// expressed by installation state and binding spec. The registry pattern follows internal/cicd
// (init self-registration + panic fail-fast on duplicate registration).
//
// P0 only lands the contract: interface + no-op registry + contract errors; driver implementations
// move in with P1 (the openapi driver lives in this package's openapi subdirectory).
package drivers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Config is the driver construction config (the config part of the provider binding spec;
// the API layer handles masking). Aligns with cicd.Config: Endpoint/Token/Extra + injectable HTTP
// and Now (for tests).
type Config struct {
	Endpoint string            // base URL (http/https)
	Token    string            // credential (may be empty -- some systems allow anonymous reads)
	Extra    map[string]string // driver-specific keys (see each implementation's docs)
	// Raw keeps the full JSON config from the provider instance surface. Endpoint/Token are
	// shortcuts for common keys; Raw is the lossless source of truth and wins on conflict.
	Raw map[string]any
	// HTTP injects a client for tests; when nil the consumer builds one (production paths must pass
	// a client guarded by secguard).
	HTTP *http.Client
	// Now injects a clock (for tests); nil uses time.Now.
	Now func() time.Time
}

// Driver adapts a single external system call protocol. Implementations must be concurrency-safe.
// Call's request/response are JSON-encoded/decoded bytes (pass-through; the driver does not interpret semantics).
type Driver interface {
	// Kind returns the registered type ("openapi" / "webhook").
	Kind() string
	// Call invokes method and returns the JSON response bytes.
	Call(ctx context.Context, method string, request []byte) ([]byte, error)
	// Close releases resources such as connection pools; idempotent.
	Close() error
}

// Factory builds a driver instance from Config; invalid config (missing required keys / bad URL shape)
// returns an error (Init folded into construction, following the cicd Factory precedent).
type Factory func(cfg Config) (Driver, error)

// ContextFactory builds a driver instance from a context and Config. Drivers that fetch remote
// spec/metadata must be able to carry the caller's cancellation/timeout semantics.
type ContextFactory func(ctx context.Context, cfg Config) (Driver, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]ContextFactory{}
)

// ErrUnknownKind is the error New returns when no registered kind matches.
var ErrUnknownKind = errors.New("unknown driver kind")

// Register registers a driver factory; duplicate registration of the same kind is a programming error and panics fail-fast.
// Each driver implementation self-registers in init (consumers register by importing this package).
func Register(kind string, f Factory) {
	if f == nil {
		RegisterContext(kind, nil)
		return
	}
	RegisterContext(kind, func(_ context.Context, cfg Config) (Driver, error) {
		return f(cfg)
	})
}

func RegisterContext(kind string, f ContextFactory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	// panic-ok: init-time registration invariants (empty kind/empty factory, duplicate registration),
	// development-time assembly errors; a running broken process is more dangerous than fast failure (CR-FIX-22 exemption list).
	if kind == "" || f == nil {
		panic("drivers: Register requires kind and factory")
	}
	if _, dup := registry[kind]; dup {
		panic("drivers: driver registered twice: " + kind)
	}
	registry[kind] = f
}

// New builds a driver instance by kind.
func New(kind string, cfg Config) (Driver, error) {
	return NewWithContext(context.Background(), kind, cfg)
}

func NewWithContext(ctx context.Context, kind string, cfg Config) (Driver, error) {
	registryMu.RLock()
	f, ok := registry[kind]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	return f(ctx, cfg)
}

// Kinds returns the registered kinds (stable ascending order).
func Kinds() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Contract errors (semantics carried over from the archived internal/platform/provider):
// NotFoundError = no hit in the runtime instance table; MethodNotSupportedError = method not in that
// provider's closed set of operations; DisabledError = the installation is disabled
// (enable/disable is expressed by installation state, not maintained by driver implementations).

// NotFoundError means no driver instance was found at runtime for the provider name.
type NotFoundError struct {
	Name string
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("provider not found: %s", e.Name)
}

// MethodNotSupportedError means the method is not in the provider's closed set of operations.
type MethodNotSupportedError struct {
	Provider string
	Method   string
}

func (e *MethodNotSupportedError) Error() string {
	return fmt.Sprintf("method %q not supported by provider %q", e.Method, e.Provider)
}

// DisabledError means the target provider's installation is in the disabled state.
type DisabledError struct {
	Name string
}

func (e *DisabledError) Error() string {
	return fmt.Sprintf("provider %q is disabled", e.Name)
}

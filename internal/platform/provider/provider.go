// Package provider is the legacy abstraction for third-party platform integrations (#66 P0 archived state).
//
// This package's Registry has been removed (it formed a dual registry center with
// extension runtime bindings; see the decision in docs/design/provider-plugin-design.md §5.3):
// the runtime source of truth is the extension bindings, and the driver layer
// (internal/drivers) is the new home of the interface.
//
// Retained artifacts and their destinations:
//   - The Provider interface is kept as a **blueprint for the driver contract** — its
//     Call(ctx, method, []byte) ([]byte, error) JSON pass-through semantics are the
//     prototype for drivers.Driver.Call; the two implementations
//     internal/extensions/official/externalplatform and internal/drivers/openapi
//     will migrate with P1 (mapping §2.3), after which this package will be deleted.
//   - The three error types ProviderNotFoundError / MethodNotSupportedError /
//     ProviderDisabledError keep their semantics in the drivers layer (drivers.NotFoundError etc.).
package provider

import (
	"context"
	"fmt"
)

// Provider defines the interface that all third-party platform integrations must implement.
//
// Deprecated: contract blueprint (#66 P0). New code should use internal/drivers.Driver;
// this interface is retained only for the quicksdk/openapi implementations until the P1 migration.
//
// A Provider represents a third-party service (like QuickSDK, ThinkingData, etc.)
// that can be called through the Croupier platform.
type Provider interface {
	// Name returns the unique identifier for this provider (e.g., "quicksdk", "thinkingdata").
	Name() string

	// Init initializes the provider with the given configuration.
	// This is called once when the provider is registered.
	Init(ctx context.Context, config ProviderConfig) error

	// IsEnabled returns whether this provider is currently enabled.
	IsEnabled() bool

	// SupportedMethods returns a list of method names that this provider supports.
	// For example: ["day_report", "user_live", "order_list"]
	SupportedMethods() []string

	// Call invokes a method on the provider with the given request and response.
	// The request and response are JSON encoded/decoded bytes.
	Call(ctx context.Context, method string, request []byte) ([]byte, error)

	// Close gracefully shuts down the provider and releases any resources.
	Close() error
}

// ProviderConfig holds the configuration for a provider.
type ProviderConfig struct {
	// Enabled determines whether the provider is active.
	Enabled bool `yaml:"enabled" json:"enabled"`

	// Type is the provider type identifier (e.g., "quicksdk").
	Type string `yaml:"type" json:"type"`

	// Config holds provider-specific configuration as a map.
	// Each provider is responsible for validating and extracting its own config.
	Config map[string]interface{} `yaml:"config" json:"config"`

	// RateLimit configures rate limiting for this provider.
	RateLimit *RateLimitConfig `yaml:"rate_limit" json:"rateLimit"`
}

// RateLimitConfig defines rate limiting parameters.
type RateLimitConfig struct {
	// RequestsPerMinute is the maximum number of requests allowed per minute.
	RequestsPerMinute int `yaml:"requests_per_minute" json:"requestsPerMinute"`

	// BurstSize allows temporary bursts above the sustained rate.
	BurstSize int `yaml:"burst_size" json:"burstSize"`
}

// ProviderNotFoundError is returned when a provider is not found in the registry.
type ProviderNotFoundError struct {
	Name string
}

func (e *ProviderNotFoundError) Error() string {
	return fmt.Sprintf("provider not found: %s", e.Name)
}

// MethodNotSupportedError is returned when a method is not supported by the provider.
type MethodNotSupportedError struct {
	Provider string
	Method   string
}

func (e *MethodNotSupportedError) Error() string {
	return fmt.Sprintf("method %q not supported by provider %q", e.Method, e.Provider)
}

// ProviderDisabledError is returned when attempting to call a disabled provider.
type ProviderDisabledError struct {
	Name string
}

func (e *ProviderDisabledError) Error() string {
	return fmt.Sprintf("provider %q is disabled", e.Name)
}

package provider

import registry "github.com/cuihairu/croupier/internal/platform/registry"

// Provider DTOs - canonical REST contracts for provider API operations.
type ProviderActionRequest struct {
	ID string `uri:"id"`
}

type ProviderDetailRequest struct {
	ID string `uri:"id"`
}

type ProvidersCapabilitiesRequest struct{}

type ProvidersDescriptorsRequest struct{}

type ProvidersResourcesRequest struct {
	ID string `uri:"id"`
}

type ProvidersListRequest struct {
	Page     int `form:"page"`
	PageSize int `form:"pageSize"`
}

// ProviderItem is the canonical provider metadata item returned by list/detail/capabilities.
type ProviderItem map[string]interface{}

// ProvidersListResponse is the canonical REST list response for providers.
type ProvidersListResponse struct {
	Items    []ProviderItem `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
}

// ProvidersCapabilitiesResponse is the canonical REST list response for provider capabilities.
type ProvidersCapabilitiesResponse struct {
	Items []ProviderItem `json:"items"`
	Total int            `json:"total"`
}

// ProvidersDescriptorsResponse contains provider OpenAPI manifests keyed by provider id.
type ProvidersDescriptorsResponse struct {
	ProviderManifests map[string]interface{} `json:"providerManifests"`
}

// ProviderDetailResponse returns the canonical detail payload for a single provider.
type ProviderDetailResponse = ProviderItem

// ProvidersResourcesResponse lists resources exported by one or more providers.
type ProvidersResourcesResponse struct {
	Items []map[string]interface{} `json:"items"`
	Total int                      `json:"total"`
}

// ProviderDeleteResponse confirms provider deletion.
type ProviderDeleteResponse struct {
	ID string `json:"id"`
}

// ProviderReloadResponse confirms provider reload and updated timestamp.
type ProviderReloadResponse struct {
	ID        string `json:"id"`
	UpdatedAt string `json:"updatedAt"`
}

// SdkVersionCount counts instances of a single SDK version.
type SdkVersionCount struct {
	Version string `json:"version"`
	Count   int    `json:"count"`
}

// SdkLanguageStats aggregates version distribution by SDK language.
type SdkLanguageStats struct {
	Language string            `json:"language"`
	Count    int               `json:"count"`
	Versions []SdkVersionCount `json:"versions"`
}

// SdkInstanceItem describes one online SDK instance.
type SdkInstanceItem struct {
	ProviderID    string            `json:"providerId"`
	AgentID       string            `json:"agentId"`
	GameID        string            `json:"gameId"`
	Env           string            `json:"env"`
	ServiceAddr   string            `json:"serviceAddr,omitempty"`
	SdkName       string            `json:"sdkName,omitempty"`
	SdkLanguage   string            `json:"sdkLanguage"`
	SdkVersion    string            `json:"sdkVersion"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	FirstSeenUnix int64             `json:"firstSeenUnix"`
	LastSeenUnix  int64             `json:"lastSeenUnix"`
}

// SdkStatsResponse is the response of GET /api/v1/providers/sdk-stats:
// the SDK language/version distribution of online provider instances.
type SdkStatsResponse struct {
	TotalInstances int                `json:"totalInstances"`
	Languages      []SdkLanguageStats `json:"languages"`
	Instances      []SdkInstanceItem  `json:"instances"`
}

// SdkStatsRequest query parameters: metaKey/metaValue substring-filter user
// instance metadata (case-insensitive; the value condition matches both key
// names and whole k=v pairs, see matchMetadata; online sessions are in-memory,
// so a linear filter suffices and no database index is needed).
type SdkStatsRequest struct {
	MetaKey   string `form:"metaKey,optional"`
	MetaValue string `form:"metaValue,optional"`
}

// ProviderMetaValueOption / ProviderMetaKeyOption are direct aliases of the
// registry aggregate result types (#2): options are produced by the registry
// Store aggregation (EAV tables / online sessions), and the wire shape (json
// tags) follows the registry-side definitions, so they are not redefined here
// to avoid drift.
type (
	ProviderMetaValueOption = registry.ProviderMetaValueOption
	ProviderMetaKeyOption   = registry.ProviderMetaKeyOption
)

// ProviderMetaOptionsResponse is the response of GET /api/v1/providers/meta-options:
// the deduplicated key/value aggregation of instance metadata in the current
// scope (#11 EAV table / online session aggregation).
type ProviderMetaOptionsResponse struct {
	Items []ProviderMetaKeyOption `json:"items"`
}

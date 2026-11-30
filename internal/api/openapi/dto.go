package openapi

import (
	"encoding/json"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	driveropenapi "github.com/cuihairu/croupier/internal/drivers/openapi"
)

// Descriptor represents a function descriptor
type Descriptor struct {
	Id          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Resource    string          `json:"resource,omitempty"`
	Operation   string          `json:"operation,omitempty"`
	Schema      json.RawMessage `json:"schema"`
}

// DescriptorsRequest is the request to get descriptors
type DescriptorsRequest struct {
	Type   string `form:"type"`
	GameId string `form:"gameId"`
}

// DescriptorsResponse is the response with descriptors
type DescriptorsResponse struct {
	Items []Descriptor `json:"items"`
}

// OpenAPIDocumentRequest is the request to get aggregated OpenAPI document
type OpenAPIDocumentRequest struct{}

// OpenAPIDocumentResponse is the response with aggregated OpenAPI document
type OpenAPIDocumentResponse struct {
	Spec json.RawMessage `json:"spec"` // OpenAPI 3.x Document
}

// OpenAPISpecRequest is the request to get function OpenAPI spec
type OpenAPISpecRequest struct {
	ID string `uri:"id" binding:"required"`
}

// OpenAPISpecResponse is the response with function OpenAPI spec
type OpenAPISpecResponse struct {
	Spec json.RawMessage `json:"spec"` // OpenAPI 3.x Operation Object
}

// GetSpecRequest is the request to get function OpenAPI spec
// Deprecated: Use OpenAPISpecRequest instead
type GetSpecRequest = OpenAPISpecRequest

// GetSpecResponse is the response with function OpenAPI spec
// Deprecated: Use OpenAPISpecResponse instead
type GetSpecResponse = OpenAPISpecResponse

type BatchGetSpecRequest struct {
	FunctionIDs []string `json:"functionIds" binding:"required"`
}

type BatchGetSpecResponse map[string]json.RawMessage

type OpenAPISourceCreateRequest struct {
	Name string          `json:"name,omitempty"`
	Spec json.RawMessage `json:"spec" binding:"required"`
}

type OpenAPISourceUpdateRequest struct {
	SourceID string          `uri:"sourceId" binding:"required"`
	Name     string          `json:"name,omitempty"`
	Spec     json.RawMessage `json:"spec" binding:"required"`
}

type OpenAPISourceSummary struct {
	SourceID        string            `json:"sourceId"`
	GameID          string            `json:"gameId,omitempty"`
	Env             string            `json:"env,omitempty"`
	Name            string            `json:"name"`
	Revision        int               `json:"revision"`
	Format          string            `json:"format"`
	OpenAPIVersion  string            `json:"openapiVersion"`
	InfoTitle       string            `json:"infoTitle,omitempty"`
	InfoVersion     string            `json:"infoVersion,omitempty"`
	ContentHash     string            `json:"contentHash"`
	OperationCount  int               `json:"operationCount"`
	DiagnosticCount int               `json:"diagnosticCount"`
	CreatedAt       string            `json:"createdAt"`
	UpdatedAt       string            `json:"updatedAt"`
	Diagnostics     []spec.Diagnostic `json:"diagnostics,omitempty"`
}

type OpenAPISourceOperation struct {
	Request      *driveropenapi.RequestContract `json:"request,omitempty"`
	requestInput string
	// RequestCompatibility is the SUI-011 tier this operation's request
	// contract can reach (direct / degraded / manual); its field-level
	// findings travel with the source diagnostics and with the contract.
	RequestCompatibility string                 `json:"requestCompatibility"`
	OperationID          string                 `json:"operationId"`
	Method               string                 `json:"method"`
	Path                 string                 `json:"path"`
	Summary              string                 `json:"summary,omitempty"`
	Description          string                 `json:"description,omitempty"`
	Tags                 []string               `json:"tags,omitempty"`
	Operation            string                 `json:"operation,omitempty"`
	Resource             string                 `json:"resource,omitempty"`
	Capability           spec.CapabilityKind    `json:"capability,omitempty"`
	Execution            spec.FunctionExecution `json:"execution,omitempty"`
	Approval             spec.ApprovalPolicy    `json:"approval"`
	Risk                 spec.RiskLevel         `json:"risk,omitempty"`
	Permission           string                 `json:"permission,omitempty"`
	// TimeoutMs is the synchronous call contract budget in milliseconds (x-timeout-ms extension); 0 = undeclared.
	TimeoutMs  int    `json:"timeoutMs,omitempty"`
	Bound      bool   `json:"bound"`
	BindingID  string `json:"bindingId,omitempty"`
	FunctionID string `json:"functionId,omitempty"`
}

type OpenAPISourceDetail struct {
	OpenAPISourceSummary
	Spec       json.RawMessage           `json:"spec,omitempty"`
	Operations []OpenAPISourceOperation  `json:"operations"`
	Bindings   []OpenAPISourceBindingDTO `json:"bindings,omitempty"`
}

type OpenAPISourceListRequest struct{}

type OpenAPISourceListResponse struct {
	Items []OpenAPISourceSummary `json:"items"`
}

type OpenAPISourceGetRequest struct {
	SourceID string `uri:"sourceId" binding:"required"`
}

type OpenAPISourceGetResponse struct {
	Source OpenAPISourceDetail `json:"source"`
	// Summary is the upload-to-page pipeline summary (second half of D4, T5): present
	// only in CreateSource/UpdateSource responses, always nil in GetSource (incremental wire field).
	Summary *OpenAPISourcePipelineSummary `json:"summary,omitempty"`
}

// OpenAPISourcePipelineSummary is the upload-to-page pipeline summary: observed
// counts after the full parse -> contract -> component template -> page proposal
// chain within a single request (lowerCamelCase contract naming convention).
// Counting rules:
//   - Operations: total operations parsed from the document;
//   - ContractsCreated: unbound contracts newly created by this upload (0 on an
//     idempotent re-upload);
//   - TemplatesUpdated: built-in component templates whose content was created
//     or changed (merged result of T2 contract linkage plus explicit post-commit
//     rebuild, diffed by key -> digest snapshots);
//   - ProposalsCreated: page proposals newly generated by this upload (diffed by
//     scoped proposal key snapshots; updates are not counted);
//   - Diagnostics: parsing diagnostics passed through (info/warning; error-level
//     ones are rejected at the upload entry point).
type OpenAPISourcePipelineSummary struct {
	Operations       int               `json:"operations"`
	ContractsCreated int               `json:"contractsCreated"`
	TemplatesUpdated int               `json:"templatesUpdated"`
	ProposalsCreated int               `json:"proposalsCreated"`
	Diagnostics      []spec.Diagnostic `json:"diagnostics,omitempty"`
}

type OpenAPISourceDiagnosticsResponse struct {
	SourceID    string            `json:"sourceId"`
	Diagnostics []spec.Diagnostic `json:"diagnostics"`
}

type OpenAPISourceBindingCreateRequest struct {
	SourceID    string `uri:"sourceId" binding:"required"`
	BindingID   string `json:"bindingId,omitempty"`
	OperationID string `json:"operationId" binding:"required"`
	Kind        string `json:"kind" binding:"required"`
	FunctionID  string `json:"functionId,omitempty"`
	ProviderID  string `json:"providerId,omitempty"`
}

type OpenAPISourceBindingDeleteRequest struct {
	SourceID  string `uri:"sourceId" binding:"required"`
	BindingID string `uri:"bindingId" binding:"required"`
}

type OpenAPISourceBindingDTO struct {
	BindingID   string `json:"bindingId"`
	OperationID string `json:"operationId"`
	Kind        string `json:"kind"`
	FunctionID  string `json:"functionId,omitempty"`
	ProviderID  string `json:"providerId,omitempty"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type OpenAPIBindingProposalDTO struct {
	ProposalKey string `json:"proposalKey"`
	PageKey     string `json:"pageKey"`
	PageType    string `json:"pageType"`
	ResourceKey string `json:"resourceKey,omitempty"`
	Quality     string `json:"quality"`
	Status      string `json:"status"`
}

type OpenAPISourceBindingResponse struct {
	Binding  OpenAPISourceBindingDTO    `json:"binding"`
	Proposal *OpenAPIBindingProposalDTO `json:"proposal,omitempty"`
}

// GetDocumentRequest is the request to get aggregated OpenAPI document
// Deprecated: Use OpenAPIDocumentRequest instead
type GetDocumentRequest = OpenAPIDocumentRequest

// GetDocumentResponse is the response with aggregated OpenAPI document
// Deprecated: Use OpenAPIDocumentResponse instead
type GetDocumentResponse = OpenAPIDocumentResponse

// RuntimeProviderItem is one runtime import: the set of functions registered by
// an Agent-side openapi provider (providers.yaml or extension-delivered) in the
// current scope. In contrast to an OpenAPI Source (contract candidates uploaded
// from the console), this shows function sources already registered at runtime
// and directly bindable as kind=provider.
type RuntimeProviderItem struct {
	ProviderID string `json:"providerId"`
	Name       string `json:"name"`
	AgentID    string `json:"agentId"`
	GameID     string `json:"gameId"`
	Env        string `json:"env"`
	Version    string `json:"version,omitempty"`
	// #27②③④: registration-chain observability additions -- instance metadata,
	// callee address, import time, and latest-version high-water mark. Server-side
	// normalization is applied: firstSeenUnix falls back to lastSeenUnix when no
	// observation exists, and latestVersion falls back to version when no parseable
	// history exists; all underlying data is in-memory and is lost on session expiry/restart.
	Metadata      map[string]string `json:"metadata,omitempty"`
	ServiceAddr   string            `json:"serviceAddr,omitempty"`
	FirstSeenUnix int64             `json:"firstSeenUnix"`
	LatestVersion string            `json:"latestVersion,omitempty"`
	FunctionCount int               `json:"functionCount"`
	Functions     []string          `json:"functions"`
	LastSeenUnix  int64             `json:"lastSeenUnix"`
}

type RuntimeSourcesListRequest struct{}

type RuntimeSourcesListResponse struct {
	Items []RuntimeProviderItem `json:"items"`
	Total int                   `json:"total"`
}

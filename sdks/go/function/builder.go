// Package function provides builder patterns for constructing function metadata.
package function

import (
	"encoding/json"
	"fmt"
	"strings"
)

// MetadataBuilder builds FunctionMetadata using the builder pattern.
type MetadataBuilder struct {
	metadata *FunctionMetadata
	errors   []error
}

// NewMetadataBuilder creates a new MetadataBuilder with default values.
func NewMetadataBuilder() *MetadataBuilder {
	return &MetadataBuilder{
		metadata: &FunctionMetadata{
			Tags:     []string{},
			Behavior: &FunctionBehavior{},
			Risk:     &FunctionRisk{Level: RiskMedium},
		},
		errors: []error{},
	}
}

// SetID sets the function ID.
func (b *MetadataBuilder) SetID(id string) *MetadataBuilder {
	b.metadata.ID = id
	return b
}

// SetVersion sets the function version.
func (b *MetadataBuilder) SetVersion(version string) *MetadataBuilder {
	b.metadata.Version = version
	return b
}

// SetResource sets the business resource/capability key.
func (b *MetadataBuilder) SetResource(resource string) *MetadataBuilder {
	b.metadata.Resource = resource
	return b
}

// SetOperation sets the business action key (e.g., "ban", "send", "list").
func (b *MetadataBuilder) SetOperation(operation string) *MetadataBuilder {
	b.metadata.Operation = operation
	return b
}

// SetPermission sets the optional permission identifier.
func (b *MetadataBuilder) SetPermission(permission string) *MetadataBuilder {
	b.metadata.Permission = permission
	return b
}

// SetApproval marks the function as requiring two-person approval.
// policyKey selects the approval policy; empty keeps the server default.
func (b *MetadataBuilder) SetApproval(policyKey string) *MetadataBuilder {
	b.metadata.ApprovalRequired = true
	b.metadata.ApprovalPolicyKey = policyKey
	return b
}

// SetDurableIdempotency declares the durable idempotency capability
// (GAME-009 D3): the game-side functions the platform may call for outcome
// convergence (query), cancellation confirmation (cancel) and optional
// compensation (undo). At least one name must be non-empty; high-risk
// functions cannot invoke without a declaration.
func (b *MetadataBuilder) SetDurableIdempotency(query, cancel, undo string) *MetadataBuilder {
	b.metadata.DurableQuery = query
	b.metadata.DurableCancel = cancel
	b.metadata.DurableUndo = undo
	return b
}

// SetCapability sets the capability kind.
// Valid values: collection_query, item_query, create, update, delete, action, task, report
func (b *MetadataBuilder) SetCapability(capability string) *MetadataBuilder {
	b.metadata.Capability = capability
	return b
}

// SetExecution sets the execution mode.
// Valid values: sync, task
func (b *MetadataBuilder) SetExecution(execution string) *MetadataBuilder {
	b.metadata.Execution = execution
	return b
}

// SetTags sets the function tags.
func (b *MetadataBuilder) SetTags(tags ...string) *MetadataBuilder {
	b.metadata.Tags = tags
	return b
}

// AddTag adds a single tag.
func (b *MetadataBuilder) AddTag(tag string) *MetadataBuilder {
	b.metadata.Tags = append(b.metadata.Tags, tag)
	return b
}

// SetName sets the function display name.
func (b *MetadataBuilder) SetName(name string) *MetadataBuilder {
	b.metadata.Name = name
	return b
}

// SetDescription sets the function description.
func (b *MetadataBuilder) SetDescription(description string) *MetadataBuilder {
	b.metadata.Description = description
	return b
}

// SetSummary sets the one-line summary.
func (b *MetadataBuilder) SetSummary(summary string) *MetadataBuilder {
	b.metadata.Summary = summary
	return b
}

// SetInputSchema sets the input JSON Schema.
func (b *MetadataBuilder) SetInputSchema(schema string) *MetadataBuilder {
	b.metadata.InputSchema = schema
	return b
}

// SetOutputSchema sets the output JSON Schema.
func (b *MetadataBuilder) SetOutputSchema(schema string) *MetadataBuilder {
	b.metadata.OutputSchema = schema
	return b
}

// SetBehavior sets the function behavior.
func (b *MetadataBuilder) SetBehavior(behavior *FunctionBehavior) *MetadataBuilder {
	b.metadata.Behavior = behavior
	return b
}

// SetFieldHint merges a single presentation hint into InputSchema's
// properties[field] (F14, SDK convenience layer for the x-ui-* presentation
// contract, docs/architecture/presentation-hints.md).
// An empty schema automatically gets an object skeleton; a missing property is
// created empty; repeated settings overwrite. The hint must be an x-/x_
// extension key (normalized to the x- form), otherwise it is recorded as a
// validation error.
func (b *MetadataBuilder) SetFieldHint(field, hint string, value interface{}) *MetadataBuilder {
	if strings.TrimSpace(field) == "" {
		b.errors = append(b.errors, fmt.Errorf("field key is required for SetFieldHint"))
		return b
	}
	normalizedHint, ok := normalizeHintKey(hint)
	if !ok {
		b.errors = append(b.errors, fmt.Errorf("hint %q must be an x- extension key (e.g. x-widget)", hint))
		return b
	}
	schema, err := ensureSchemaObject(b.metadata.InputSchema)
	if err != nil {
		b.errors = append(b.errors, err)
		return b
	}
	properties, _ := schema["properties"].(map[string]interface{})
	if properties == nil {
		properties = map[string]interface{}{}
		schema["properties"] = properties
	}
	property, _ := properties[field].(map[string]interface{})
	if property == nil {
		property = map[string]interface{}{}
		properties[field] = property
	}
	property[normalizedHint] = value
	out, err := json.Marshal(schema)
	if err != nil {
		b.errors = append(b.errors, fmt.Errorf("marshal input schema: %w", err))
		return b
	}
	b.metadata.InputSchema = string(out)
	return b
}

// SetFieldWidget is equivalent to SetFieldHint(field, "x-widget", widget).
func (b *MetadataBuilder) SetFieldWidget(field, widget string) *MetadataBuilder {
	if strings.TrimSpace(widget) == "" {
		b.errors = append(b.errors, fmt.Errorf("widget is required for SetFieldWidget"))
		return b
	}
	return b.SetFieldHint(field, "x-widget", widget)
}

// normalizeHintKey validates and normalizes a hint key: the x_/X- variants are
// unified into the x- form.
func normalizeHintKey(hint string) (string, bool) {
	trimmed := strings.TrimSpace(hint)
	if trimmed == "" {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "x_"):
		return "x-" + trimmed[2:], true
	case strings.HasPrefix(lower, "x-"):
		return trimmed, true
	default:
		return "", false
	}
}

// ensureSchemaObject parses the existing InputSchema (an empty string creates
// an object skeleton); invalid JSON returns an error.
func ensureSchemaObject(raw string) (map[string]interface{}, error) {
	schema := map[string]interface{}{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &schema); err != nil {
			return nil, fmt.Errorf("input schema is not valid JSON: %w", err)
		}
	}
	if schema["type"] == nil {
		schema["type"] = "object"
	}
	return schema, nil
}

// SetRisk sets the function risk.
func (b *MetadataBuilder) SetRisk(risk *FunctionRisk) *MetadataBuilder {
	b.metadata.Risk = risk
	return b
}

// Build validates and returns the FunctionMetadata.
func (b *MetadataBuilder) Build() (*FunctionMetadata, error) {
	// Validate required fields
	if b.metadata.ID == "" {
		b.errors = append(b.errors, fmt.Errorf("ID is required"))
	}
	if b.metadata.Behavior == nil {
		b.metadata.Behavior = &FunctionBehavior{}
	}
	if b.metadata.Risk == nil {
		b.metadata.Risk = &FunctionRisk{Level: RiskMedium}
	}

	if len(b.errors) > 0 {
		return nil, fmt.Errorf("validation failed: %v", b.errors)
	}

	return b.metadata, nil
}

// MustBuild returns the FunctionMetadata or panics if validation fails.
func (b *MetadataBuilder) MustBuild() *FunctionMetadata {
	metadata, err := b.Build()
	if err != nil {
		panic(err)
	}
	return metadata
}

// BehaviorBuilder builds FunctionBehavior using the builder pattern.
type BehaviorBuilder struct {
	behavior *FunctionBehavior
}

// NewBehaviorBuilder creates a new BehaviorBuilder with default values.
func NewBehaviorBuilder() *BehaviorBuilder {
	return &BehaviorBuilder{
		behavior: &FunctionBehavior{
			Mode:          ModeQuery,
			Idempotent:    false,
			TimeoutMs:     30000,
			RouteStrategy: RouteLB,
			Cacheable:     false,
		},
	}
}

// SetMode sets the execution mode.
func (b *BehaviorBuilder) SetMode(mode Mode) *BehaviorBuilder {
	b.behavior.Mode = mode
	return b
}

// SetQuery sets the mode to QUERY (read-only).
func (b *BehaviorBuilder) SetQuery() *BehaviorBuilder {
	b.behavior.Mode = ModeQuery
	return b
}

// SetCommand sets the mode to COMMAND (write operation).
func (b *BehaviorBuilder) SetCommand() *BehaviorBuilder {
	b.behavior.Mode = ModeCommand
	return b
}

// SetIdempotent marks the function as idempotent.
func (b *BehaviorBuilder) SetIdempotent(idempotent bool) *BehaviorBuilder {
	b.behavior.Idempotent = idempotent
	return b
}

// SetTimeoutMs sets the timeout in milliseconds.
func (b *BehaviorBuilder) SetTimeoutMs(timeoutMs int32) *BehaviorBuilder {
	b.behavior.TimeoutMs = timeoutMs
	return b
}

// SetRouteStrategy sets the routing strategy.
func (b *BehaviorBuilder) SetRouteStrategy(strategy RouteStrategy) *BehaviorBuilder {
	b.behavior.RouteStrategy = strategy
	return b
}

// SetCacheable enables caching with the given TTL.
func (b *BehaviorBuilder) SetCacheable(cacheTtlSeconds int32) *BehaviorBuilder {
	b.behavior.Cacheable = true
	b.behavior.CacheTtlSeconds = cacheTtlSeconds
	return b
}

// Build returns the FunctionBehavior.
func (b *BehaviorBuilder) Build() *FunctionBehavior {
	return b.behavior
}

// RiskBuilder builds FunctionRisk using the builder pattern.
type RiskBuilder struct {
	risk *FunctionRisk
}

// NewRiskBuilder creates a new RiskBuilder with default values.
func NewRiskBuilder() *RiskBuilder {
	return &RiskBuilder{
		risk: &FunctionRisk{
			Level: RiskMedium,
		},
	}
}

// SetLevel sets the risk level.
func (b *RiskBuilder) SetLevel(level RiskLevel) *RiskBuilder {
	b.risk.Level = level
	return b
}

// SetLow sets risk level to LOW.
func (b *RiskBuilder) SetLow() *RiskBuilder {
	b.risk.Level = RiskLow
	return b
}

// SetMedium sets risk level to MEDIUM.
func (b *RiskBuilder) SetMedium() *RiskBuilder {
	b.risk.Level = RiskMedium
	return b
}

// SetHigh sets risk level to HIGH.
func (b *RiskBuilder) SetHigh() *RiskBuilder {
	b.risk.Level = RiskHigh
	return b
}

// SetDanger sets risk level to DANGER.
func (b *RiskBuilder) SetDanger() *RiskBuilder {
	b.risk.Level = RiskDanger
	return b
}

// Build returns the FunctionRisk.
func (b *RiskBuilder) Build() *FunctionRisk {
	return b.risk
}

// ImportOptions controls OpenAPI import behavior.
type ImportOptions struct {
	// ResourcePrefix adds a prefix to all imported resources.
	ResourcePrefix string

	// TagPrefix adds a prefix to all imported tags
	TagPrefix string

	// DefaultTimeoutMs is the default timeout for imported functions
	DefaultTimeoutMs int32

	// ContinueOnError continues processing even if some functions fail
	ContinueOnError bool
}

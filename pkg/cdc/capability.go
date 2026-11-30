package cdc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Capability names a capability that a source adapter can provide.
type Capability string

const (
	CapBeforeImage         Capability = "beforeImage"         // can provide before images
	CapAfterImage          Capability = "afterImage"          // can provide after images
	CapTransactionMetadata Capability = "transactionMetadata" // transaction-boundary / gtid-level metadata
	CapSnapshot            Capability = "snapshot"            // table-level snapshot (prerequisite for backfill)
	CapResumableCheckpoint Capability = "resumableCheckpoint" // position persistence + resume from checkpoint
	CapPushdown            Capability = "pushdown"            // pushdown predicates to the source (log-subscription level filtering)
	CapSchemaHistory       Capability = "schemaHistory"       // continuous schema/DDL change history
)

// AllCapabilities returns all capability items (for closed-set iteration).
func AllCapabilities() []Capability {
	return []Capability{
		CapBeforeImage,
		CapAfterImage,
		CapTransactionMetadata,
		CapSnapshot,
		CapResumableCheckpoint,
		CapPushdown,
		CapSchemaHistory,
	}
}

// Capabilities is the declared capability set (reported when the connector starts; consumed by server publish validation).
// The JSON tags are the reporting contract keys (lowerCamelCase).
type Capabilities struct {
	BeforeImage         bool `json:"beforeImage"`
	AfterImage          bool `json:"afterImage"`
	TransactionMetadata bool `json:"transactionMetadata"`
	Snapshot            bool `json:"snapshot"`
	ResumableCheckpoint bool `json:"resumableCheckpoint"`
	Pushdown            bool `json:"pushdown"`
	SchemaHistory       bool `json:"schemaHistory"`
}

// Has is a single-item query.
func (c Capabilities) Has(cap Capability) bool {
	switch cap {
	case CapBeforeImage:
		return c.BeforeImage
	case CapAfterImage:
		return c.AfterImage
	case CapTransactionMetadata:
		return c.TransactionMetadata
	case CapSnapshot:
		return c.Snapshot
	case CapResumableCheckpoint:
		return c.ResumableCheckpoint
	case CapPushdown:
		return c.Pushdown
	case CapSchemaHistory:
		return c.SchemaHistory
	}
	return false
}

// Enabled is the declared capability list (report / panel display form).
func (c Capabilities) Enabled() []Capability {
	var out []Capability
	for _, cap := range AllCapabilities() {
		if c.Has(cap) {
			out = append(out, cap)
		}
	}
	return out
}

// Requires is a rule dependency check (contract surface for capability-aware publish
// validation): any missing listed capability returns an error naming it; nil/empty passes.
func (c Capabilities) Requires(needs ...Capability) error {
	var missing []string
	for _, need := range needs {
		if !c.Has(need) {
			missing = append(missing, string(need))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("connector: source lacks required capability %s", strings.Join(missing, ", "))
	}
	return nil
}

// ParseCapabilities strictly parses reporting JSON: unknown capability keys are rejected
// (not silently ignored); the closed set backs publish validation, so silently dropping
// them would hide newer connectors' extended capabilities and cause false compatibility.
func ParseCapabilities(data []byte) (Capabilities, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c Capabilities
	if err := dec.Decode(&c); err != nil {
		return Capabilities{}, fmt.Errorf("connector: parse capabilities: %w", err)
	}
	return c, nil
}

// Validate self-checks declared combinations: a source without resumableCheckpoint
// cannot claim snapshot (a finished snapshot cannot resume, so backfill does not hold).
func (c Capabilities) Validate() error {
	if c.Snapshot && !c.ResumableCheckpoint {
		return fmt.Errorf("connector: snapshot without resumableCheckpoint is not a valid capability set")
	}
	return nil
}

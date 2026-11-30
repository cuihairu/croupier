package manifest

import (
	"fmt"
)

// This document locks the `provider` block contract of the release manifest (#66 Provider plugin batch 2
// P0 contract finalization, see docs/design/provider-plugin-design.md section 3.2).
//
// Three-layer model: the provider block describes the provider capabilities an extension offers; at install time
// a default binding is derived from the manifest. **This block is declarative, not isomorphic to the binding
// instance surface**: the runtime binding spec_json field set is provider/type/operations/enabled/config;
// permissions are not passed through during derivation (they stay on the manifest for permission mapping, with no
// such key on the binding side), while provider/enabled/config are supplied by the installation side - field set
// changes on either side still require joint review to prevent drift. operations reaches the invocation surface via
// external.<provider>.<method> (current externalfunc.BuildFunctionID behavior).

// DefaultProviderType is the default value of provider.type (matching current ParseProviderBinding behavior).
const DefaultProviderType = "openapi"

// providerTypeClosure is the starting closed set of driver types (webhook is reserved for P2).
var providerTypeClosure = map[string]bool{
	"openapi": true,
	"webhook": true,
}

// providerPermissionTiers are the three-tier keys allowed for permissions (the unified mode permission surface
// <domain>.read/operate/admin; keys inside a block default to inheritance - not declaring them inherits).
var providerPermissionTiers = []string{"read", "operate", "admin"}

// ProviderBlock is the finalized field set of the manifest provider block - **exactly three keys**:
// type / operations / permissions. Any other key violates the contract (ParseProviderBlock
// errors out); the guard test TestManifestProviderBlockFieldSet locks down this closed set.
type ProviderBlock struct {
	Type        string            // driver type, closed set openapi|webhook; defaults to openapi
	Operations  []string          // method closed set (non-empty string array)
	Permissions map[string]string // optional permission override; keys subset of {read,operate,admin}
}

// providerBlockFields is the closed field set of ProviderBlock (locked down by the guard test).
var providerBlockFields = []string{"type", "operations", "permissions"}

// ParseProviderBlock extracts and validates the provider block from a manifest object.
// No provider block -> (ProviderBlock{}, nil) (normal for non-provider extensions).
// Unknown key / type outside the closed set / malformed operations / out-of-range permission tier -> error.
func ParseProviderBlock(m map[string]any) (ProviderBlock, error) {
	raw, present := m["provider"]
	if !present || raw == nil {
		return ProviderBlock{}, nil
	}
	block, ok := raw.(map[string]any)
	if !ok {
		return ProviderBlock{}, fmt.Errorf("manifest provider must be an object")
	}
	for key := range block {
		if !fieldInSet(key) {
			return ProviderBlock{}, fmt.Errorf("manifest provider has unknown field %q (allowed: %v)", key, providerBlockFields)
		}
	}

	pb := ProviderBlock{}
	if v, present := block["type"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return ProviderBlock{}, fmt.Errorf("manifest provider.type must be a string")
		}
		if !providerTypeClosure[s] {
			return ProviderBlock{}, fmt.Errorf("manifest provider.type %q not in closure (allowed: openapi, webhook)", s)
		}
		pb.Type = s
	}
	if pb.Type == "" {
		pb.Type = DefaultProviderType
	}

	ops, present := block["operations"]
	if !present || ops == nil {
		return ProviderBlock{}, fmt.Errorf("manifest provider.operations is required")
	}
	arr, ok := ops.([]any)
	if !ok || len(arr) == 0 {
		return ProviderBlock{}, fmt.Errorf("manifest provider.operations must be a non-empty array")
	}
	seen := map[string]bool{}
	for _, item := range arr {
		s, ok := item.(string)
		if !ok || s == "" {
			return ProviderBlock{}, fmt.Errorf("manifest provider.operations must contain non-empty strings")
		}
		if seen[s] {
			return ProviderBlock{}, fmt.Errorf("manifest provider.operations has duplicate %q", s)
		}
		seen[s] = true
		pb.Operations = append(pb.Operations, s)
	}

	if v, present := block["permissions"]; present && v != nil {
		perms, ok := v.(map[string]any)
		if !ok {
			return ProviderBlock{}, fmt.Errorf("manifest provider.permissions must be an object")
		}
		pb.Permissions = map[string]string{}
		for key, rawVal := range perms {
			if !tierAllowed(key) {
				return ProviderBlock{}, fmt.Errorf("manifest provider.permissions tier %q not allowed (allowed: %v)", key, providerPermissionTiers)
			}
			s, ok := rawVal.(string)
			if !ok || s == "" {
				return ProviderBlock{}, fmt.Errorf("manifest provider.permissions[%q] must be a non-empty string", key)
			}
			pb.Permissions[key] = s
		}
	}

	return pb, nil
}

func fieldInSet(key string) bool {
	for _, f := range providerBlockFields {
		if f == key {
			return true
		}
	}
	return false
}

func tierAllowed(key string) bool {
	for _, t := range providerPermissionTiers {
		if t == key {
			return true
		}
	}
	return false
}

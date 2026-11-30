package agentlocal

import (
	"testing"

	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// TestLocalStore_RegisterCopiesMetadata: when Register receives non-empty
// metadata, it must copy every entry into Instance.Metadata (defends against
// later modification of the external map).
func TestLocalStore_RegisterCopiesMetadata(t *testing.T) {
	t.Parallel()

	store := NewLocalStore()
	meta := map[string]string{"sdk_language": "go", "sdk_version": "1.2.3"}
	store.Register("provider-meta", "service-1", "127.0.0.1:19091", "v1", []*sdkv1.ProviderFunctionDescriptor{
		{Id: "fn-meta", Version: "1.0.0"},
	}, meta)

	list := store.List()
	instances := list["fn-meta"]
	if len(instances) != 1 {
		t.Fatalf("expected 1 instance, got %d", len(instances))
	}
	got := instances[0].Metadata
	if got["sdk_language"] != "go" || got["sdk_version"] != "1.2.3" {
		t.Fatalf("unexpected metadata copy: %v", got)
	}

	// Copy semantics: mutating the original map externally must not affect
	// the store's internal state.
	meta["sdk_language"] = "mutated"
	if instances[0].Metadata["sdk_language"] != "go" {
		t.Fatal("metadata must be copied, not aliased")
	}
}

// TestLocalStore_FunctionMetadataSkipsNilEntries: when a nil entry appears
// in funcMeta (defensive guard), the snapshot must skip it rather than
// panic on dereference.
func TestLocalStore_FunctionMetadataSkipsNilEntries(t *testing.T) {
	t.Parallel()

	store := NewLocalStore()
	store.Register("provider-live", "service-1", "127.0.0.1:19091", "v1", []*sdkv1.ProviderFunctionDescriptor{
		{Id: "fn-live", Version: "1.0.0", Summary: "live"},
	}, nil)

	// Inject a nil metadata entry directly (same package can access the
	// internal index).
	store.mu.Lock()
	store.funcMeta["fn-ghost"] = nil
	store.mu.Unlock()

	out := store.FunctionMetadata()
	if _, exists := out["fn-ghost"]; exists {
		t.Fatal("nil funcMeta entry must be skipped")
	}
	if len(out) != 1 {
		t.Fatalf("expected only the live entry, got %d: %v", len(out), out)
	}
	if out["fn-live"].Summary != "live" {
		t.Fatalf("live entry missing: %+v", out["fn-live"])
	}
}

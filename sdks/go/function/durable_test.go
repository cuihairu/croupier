package function

// GAME-010 slice 5: SDK-side unit tests for the x-durable-idempotency
// capability declaration (GAME-009 D3) --
// OpenAPI import extraction + builder declaration + descriptor passthrough,
// three segments.

import (
	"context"
	"testing"
)

// OpenAPI import path: the x-durable-idempotency object is extracted into
// the three metadata fields.
func TestImportExtractsDurableIdempotency(t *testing.T) {
	spec := []byte(`{
		"openapi": "3.0.3",
		"info": {"title": "Test API", "version": "1.0.0"},
		"paths": {
			"/players/ban": {
				"post": {
					"operationId": "player.ban",
					"summary": "Ban Player",
					"x-risk": "high",
					"x-durable-idempotency": {
						"query": "player.ban.query",
						"cancel": "player.ban.cancel",
						"undo": "player.ban.undo"
					},
					"responses": {"200": {"description": "Success"}}
				}
			}
		}
	}`)
	registry := NewRegistryWithLogger(newMockClient(), &NoOpLogger{})
	if err := registry.RegisterFromOpenAPI(spec, nil, func(operationID string) Handler {
		return func(ctx context.Context, input []byte) ([]byte, error) { return nil, nil }
	}); err != nil {
		t.Fatalf("import failed: %v", err)
	}
	metadata, ok := registry.GetMetadata("player.ban")
	if !ok {
		t.Fatal("player.ban not imported")
	}
	if metadata.DurableQuery != "player.ban.query" || metadata.DurableCancel != "player.ban.cancel" || metadata.DurableUndo != "player.ban.undo" {
		t.Fatalf("durable capability not extracted: %+v", metadata)
	}
}

// Extension not declared -> all three fields empty (= not declared, do
// not invent values).
func TestImportWithoutDurableIdempotency(t *testing.T) {
	spec := []byte(`{
		"openapi": "3.0.3",
		"info": {"title": "T", "version": "1"},
		"paths": {"/a": {"post": {"operationId": "a.run", "responses": {"200": {"description": "ok"}}}}}
	}`)
	registry := NewRegistryWithLogger(newMockClient(), &NoOpLogger{})
	if err := registry.RegisterFromOpenAPI(spec, nil, func(operationID string) Handler {
		return func(ctx context.Context, input []byte) ([]byte, error) { return nil, nil }
	}); err != nil {
		t.Fatalf("import failed: %v", err)
	}
	metadata, ok := registry.GetMetadata("a.run")
	if !ok {
		t.Fatal("a.run not imported")
	}
	if metadata.DurableQuery != "" || metadata.DurableCancel != "" || metadata.DurableUndo != "" {
		t.Fatalf("durable capability should be empty: %+v", metadata)
	}
}

// Builder declaration -> toFunctionDescriptor passes the three fields
// through (onto the registration wire).
func TestBuilderDurableIdempotencyPropagates(t *testing.T) {
	registry := NewRegistryWithLogger(newMockClient(), &NoOpLogger{})
	builder := NewMetadataBuilder().SetID("player.ban").SetVersion("1.0.0")
	builder.SetDurableIdempotency("player.ban.query", "player.ban.cancel", "")
	metadata, err := builder.Build()
	if err != nil {
		t.Fatalf("build failed: %v", err)
	}
	if err := registry.Register(metadata, func(ctx context.Context, input []byte) ([]byte, error) {
		return nil, nil
	}); err != nil {
		t.Fatalf("register failed: %v", err)
	}
	metadata, ok := registry.GetMetadata("player.ban")
	if !ok {
		t.Fatal("player.ban not registered")
	}
	desc := registry.toFunctionDescriptor(metadata)
	if desc.DurableQuery != "player.ban.query" || desc.DurableCancel != "player.ban.cancel" || desc.DurableUndo != "" {
		t.Fatalf("descriptor durable fields not propagated: %+v", desc)
	}
}
